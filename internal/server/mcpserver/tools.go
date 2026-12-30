package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/gen/float/v1/floatv1connect"
)

// defaultPageSize is the limit list_transactions applies when the caller
// leaves it at 0, which the RPC treats as "no limit". An unbounded
// transaction list can run to megabytes, far past what an agent can read.
const defaultPageSize = 100

// defaultDocumentPageSize is the limit list_documents applies when the caller
// leaves it at 0 ("no limit" at the RPC level). Document rows are small, but
// a years-long archive of statements and receipts should still be paged.
const defaultDocumentPageSize = 50

// tool is one LedgerService RPC exposed over MCP.
type tool struct {
	name        string
	title       string
	description string
	readOnly    bool
	destructive bool // may delete or overwrite existing data
	idempotent  bool // repeating the call with the same arguments changes nothing more
	maxResult   int  // result size cap in bytes; 0 means maxResultBytes
	// tooLargeHint says what to do about a result over the cap; "" means
	// defaultTooLargeHint.
	tooLargeHint string
	rpc          rpc
}

// rpc decodes tool arguments into a request message, calls the RPC with the
// given request headers and returns the response message.
type rpc struct {
	input protoreflect.MessageDescriptor
	call  func(ctx context.Context, header http.Header, args []byte) (any, error)
}

type protoPtr[T any] interface {
	*T
	proto.Message
}

// decodeRequest builds the Connect request for a tool call.
func decodeRequest[Req any, PReq protoPtr[Req]](header http.Header, args []byte) (*connect.Request[Req], error) {
	msg := PReq(new(Req))
	if err := decodeArgs(args, msg); err != nil {
		return nil, err
	}
	req := connect.NewRequest((*Req)(msg))
	forwardHeaders(header, req.Header())
	return req, nil
}

// unary adapts a generated unary client method.
func unary[Req, Res any, PReq protoPtr[Req], PRes protoPtr[Res]](
	fn func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error),
) rpc {
	return rpc{
		input: PReq(new(Req)).ProtoReflect().Descriptor(),
		call: func(ctx context.Context, header http.Header, args []byte) (any, error) {
			req, err := decodeRequest[Req, PReq](header, args)
			if err != nil {
				return nil, err
			}
			resp, err := fn(ctx, req)
			if err != nil {
				return nil, err
			}
			return PRes(resp.Msg), nil
		},
	}
}

// serverStream adapts a generated server-streaming client method. Progress
// messages are dropped; the tool result is the final message.
func serverStream[Req, Res any, PReq protoPtr[Req], PRes protoPtr[Res]](
	fn func(context.Context, *connect.Request[Req]) (*connect.ServerStreamForClient[Res], error),
) rpc {
	return rpc{
		input: PReq(new(Req)).ProtoReflect().Descriptor(),
		call: func(ctx context.Context, header http.Header, args []byte) (any, error) {
			req, err := decodeRequest[Req, PReq](header, args)
			if err != nil {
				return nil, err
			}
			stream, err := fn(ctx, req)
			if err != nil {
				return nil, err
			}
			defer func() { _ = stream.Close() }()
			last := PRes(new(Res))
			for stream.Receive() {
				last = PRes(stream.Msg())
			}
			return last, stream.Err()
		},
	}
}

// listTransactions applies defaultPageSize to ListTransactions.
func listTransactions(c floatv1connect.LedgerServiceClient) rpc {
	return unary(func(ctx context.Context, req *connect.Request[floatv1.ListTransactionsRequest]) (*connect.Response[floatv1.ListTransactionsResponse], error) {
		if req.Msg.Limit == 0 {
			req.Msg.Limit = defaultPageSize
		}
		return c.ListTransactions(ctx, req)
	})
}

// listDocuments applies defaultDocumentPageSize to ListDocuments.
func listDocuments(c floatv1connect.LedgerServiceClient) rpc {
	return unary(func(ctx context.Context, req *connect.Request[floatv1.ListDocumentsRequest]) (*connect.Response[floatv1.ListDocumentsResponse], error) {
		if req.Msg.Limit == 0 {
			req.Msg.Limit = defaultDocumentPageSize
		}
		return c.ListDocuments(ctx, req)
	})
}

// runHledgerQuery turns a failed hledger run into a tool error. The RPC
// reports it in an otherwise successful response, which an agent can read as a
// report with no data.
func runHledgerQuery(c floatv1connect.LedgerServiceClient) rpc {
	return unary(func(ctx context.Context, req *connect.Request[floatv1.RunHledgerQueryRequest]) (*connect.Response[floatv1.RunHledgerQueryResponse], error) {
		resp, err := c.RunHledgerQuery(ctx, req)
		if err != nil || resp.Msg.Success {
			return resp, err
		}
		// hledger explains itself on stderr; "check" may also use stdout.
		output := strings.TrimSpace(resp.Msg.Stderr + "\n" + resp.Msg.Stdout)
		return nil, fmt.Errorf("hledger query failed: %s", cmp.Or(output, "no output; check the quoting in args"))
	})
}

// getNetWorthBreakdown gives GetNetWorthBreakdown a range when the caller sets
// none: the current month and the 12 before it, which always include the end of
// last year. The RPC would return the whole history, at about 1 KB a month.
func getNetWorthBreakdown(c floatv1connect.LedgerServiceClient) rpc {
	return unary(func(ctx context.Context, req *connect.Request[floatv1.GetNetWorthBreakdownRequest]) (*connect.Response[floatv1.GetNetWorthBreakdownResponse], error) {
		monthly := req.Msg.Interval == floatv1.ReportInterval_REPORT_INTERVAL_UNSPECIFIED || req.Msg.Interval == floatv1.ReportInterval_REPORT_INTERVAL_MONTH
		if monthly && req.Msg.Begin == "" && req.Msg.End == "" {
			year, month, _ := time.Now().Date()
			firstOf := func(m time.Month) string {
				return time.Date(year, m, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
			}
			req.Msg.Begin, req.Msg.End = firstOf(month-12), firstOf(month+1)
		}
		return c.GetNetWorthBreakdown(ctx, req)
	})
}

// tools returns the tool set: find transactions, report on them, write them,
// categorize them, and organize the documents they came from. Reports
// (balances, income statement, registers, account/payee/tag lists) go through
// run_hledger_query rather than a tool per report, except the two built on
// float's own account types and credit limits (see CLAUDE.md); UI-only RPCs
// (settings, Stripe, CSV upload, document upload and delete, snapshots,
// templates) are left out.
func tools(c floatv1connect.LedgerServiceClient) []tool {
	return []tool{
		{
			name:  "list_transactions",
			title: "List transactions",
			description: "List transactions matching hledger query tokens, oldest first, with fid, date, description, payee, status, tags and postings. " +
				"limit defaults to 100; page with offset (the response has total and has_next).",
			readOnly: true,
			rpc:      listTransactions(c),
		},
		{
			name:  "run_hledger_query",
			title: "Run hledger report",
			description: "Run a read-only hledger command and get its text output. Use it for every report: " +
				"\"accounts\", \"payees\", \"bal expenses -M date:2026 --depth 2\", \"bal assets -V\", \"is -M\", \"bs\", \"reg acct:visa date:lastmonth\". " +
				"Omit the binary and -f. Add -O json for JSON output. " +
				"Only canonical report flags are accepted, written out in full and separately: use --depth 2 or -M -V, not abbreviations (--dep), bundles (-MV), or attached values (-pthismonth); " +
				"flags that choose input/output/rules/format files (-f, -o, --rules, --format) are rejected.",
			readOnly: true,
			rpc:      runHledgerQuery(c),
		},
		{
			name:  "get_net_worth_breakdown",
			title: "Net worth by account type",
			description: "Net worth, assets and debts at the end of each period, by the account type the user set in float (cash, investments, mortgage, credit-card, ...), with totals and liquid net worth, valued in USD. " +
				"Use it for \"how has my debt changed this year?\"; for single accounts, other groupings or another currency use run_hledger_query. " +
				"With neither begin nor end it covers the last 12 months and the current one. " +
				"To measure a change since a date, begin one period earlier: that period's balance is the starting point. Prefer months: each period adds about 1 KB.",
			readOnly:     true,
			tooLargeHint: "use a shorter range or REPORT_INTERVAL_MONTH",
			rpc:          getNetWorthBreakdown(c),
		},
		{
			name:  "get_credit_utilization",
			title: "Credit utilization",
			description: "What is owed today against the credit limits the user set in float: per limit, with the accounts sharing it, and in total. Utilization is used / limit. " +
				"Use this rather than run_hledger_query, which doesn't show when accounts share a limit. Closed accounts are left out; the result is empty when no limit is set.",
			readOnly: true,
			rpc:      unary(c.GetCreditUtilization),
		},
		{
			name:  "import_structured_transactions",
			title: "Import transactions",
			description: "Add transactions as one import batch. Validates the whole batch with hledger first (errors name the transaction index); dry_run previews without writing. " +
				"Transactions already in the ledger are skipped as duplicates, so re-sending is safe. apply_rules categorizes with float rules. " +
				"New transactions are Unmarked so the user can review them. Use this for any new transactions, even one. " +
				"Set document_id (from list_documents) to link every written transaction to the uploaded statement or receipt they were read from. " +
				"The result is a compact summary, not the transactions: counts, import_batch_id, fids (one per input, in order; \"\" for skipped duplicates), duplicates (input indices), rule_matches (what a rule changed, by input index) " +
				"unchecked_assertions (duplicates carrying a balance_assertion, which was therefore not checked), " +
				"and, with document_id, document_id and linked_count (transactions written with the link). " +
				"To see what was written, list_transactions with query [\"tag:float-import=<import_batch_id>\"].",
			idempotent: true,
			rpc:        importStructured(c),
		},
		{
			name:  "update_transaction",
			title: "Update a transaction",
			description: "Replace one transaction's description and postings (by fid), e.g. to recategorize it. Postings are replaced wholesale; comment and tags are kept unless given or replace_comment/replace_tags is set. " +
				"Fetch it with list_transactions (query [\"code:FID\"]) first and send back what should stay.",
			destructive: true,
			idempotent:  true,
			rpc:         unary(c.UpdateTransaction),
		},
		{
			name:  "bulk_edit_transactions",
			title: "Bulk edit transactions",
			description: "Apply operations to transactions by fid: mark reviewed/unreviewed, add/remove a tag, set/clear the payee, set_category_account (changes the category posting of two-posting transactions and leaves the status alone; fails for splits and transfers), replace an account containing \"unknown\" (also marks reviewed), " +
				"or attach_document/detach_document to link or unlink an uploaded document (from list_documents), e.g. a receipt for an existing charge. " +
				"Each operations entry sets exactly one operation (not delete: use bulk_delete_transactions).",
			destructive: true,
			rpc:         unary(c.BulkEditTransactions),
		},
		{
			name:        "bulk_delete_transactions",
			title:       "Delete transactions",
			description: "Delete transactions by fid, e.g. the fids an import returned, to undo it.",
			destructive: true,
			idempotent:  true,
			rpc:         serverStream(c.BulkDeleteTransactions),
		},
		{
			name:        "list_rules",
			title:       "List categorization rules",
			description: "float categorization rules: a regex on the description that sets payee, category account and tags, optionally marking matches reviewed.",
			readOnly:    true,
			rpc:         unary(c.ListRules),
		},
		{
			name:        "add_rule",
			title:       "Add categorization rules",
			description: "Add one or more categorization rules. They apply to future imports; use preview_apply_rules and apply_rules for existing transactions.",
			rpc:         unary(c.AddRule),
		},
		{
			name:  "update_rule",
			title: "Update a categorization rule",
			description: "Change a categorization rule by id (from list_rules). Only the fields you send change; send \"\", 0, false or {} to clear one. tags, if sent, replaces the rule's whole tag map. Returns the updated rule. " +
				"The change applies to future imports and apply_rules; transactions the rule already changed keep those changes until you re-run preview_apply_rules and apply_rules.",
			destructive: true,
			idempotent:  true,
			rpc:         updateRule(c),
		},
		{
			name:  "delete_rule",
			title: "Delete a categorization rule",
			description: "Delete a categorization rule by id (from list_rules). Transactions it already categorized keep those changes; " +
				"fix them with bulk_edit_transactions or update_transaction.",
			destructive: true,
			idempotent:  true,
			rpc:         unary(c.DeleteRule),
		},
		{
			name:        "preview_apply_rules",
			title:       "Preview applying rules",
			description: "Show what applying categorization rules (all, or rule_ids) to existing transactions matching query would change, without writing.",
			readOnly:    true,
			rpc:         unary(c.PreviewApplyRules),
		},
		{
			name:        "apply_rules",
			title:       "Apply categorization rules",
			description: "Apply rules to existing transactions: pass the fids from preview_apply_rules with the same rule_ids and query.",
			idempotent:  true,
			rpc:         serverStream(c.ApplyRules),
		},
		{
			name:  "list_documents",
			title: "List documents",
			description: "List documents: files the user uploaded in float's web UI (bank statements, receipts, invoices) as evidence for transactions. Agents cannot upload. " +
				"Returns metadata only (id, filename, title, date, labels, linked_fids), newest first; read a document's content with get_document. " +
				"link_filter DOCUMENT_LINK_FILTER_UNLINKED is the work queue: documents not yet linked to any transaction. " +
				"limit defaults to 50; page with offset (the response has total).",
			readOnly: true,
			rpc:      listDocuments(c),
		},
		{
			name:  "get_document",
			title: "Read a document",
			description: "Read an uploaded document (statement, receipt) by id (from list_documents) so you can transcribe its transactions. " +
				"The first block is its metadata (incl. linked_fids). Images come back as an image; PDFs as extracted text per page, about 64 KiB per call " +
				"(plus the original file on the first call when small enough, for clients that pass PDFs to the model); text files (content_type text/csv, text/plain, text/markdown or application/json: an import's original CSV, with import_batch_id, or a file the user attached) as text, first 64 KiB. " +
				"If the metadata has next_first_page, the text stopped early: call again with first_page set to it until it is absent. " +
				"Always cross-check totals (e.g. the statement closing balance) and follow the Documents workflows in the server instructions.",
			readOnly:     true,
			maxResult:    getDocumentMaxResultBytes,
			tooLargeHint: "ask the user for the figures you need",
			rpc:          getDocument(c),
		},
		{
			name:  "update_document",
			title: "Update document metadata",
			description: "Set a document's title, date, notes or labels by id, after reading it: e.g. add_labels [\"statement\"], title \"Chase Sapphire 2026-11\", date = the statement end date (or the receipt date). " +
				"Omitted fields stay unchanged; \"\" clears title, date or notes. Never changes the file or its transaction links: " +
				"link with import_structured_transactions document_id or bulk_edit_transactions attach_document.",
			destructive: true, // overwrites or clears the user's title, date and notes
			idempotent:  true,
			rpc:         unary(c.UpdateDocument),
		},
	}
}
