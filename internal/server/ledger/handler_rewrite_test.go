package ledger_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/hledger"
	serverledger "github.com/brendanv/float/internal/server/ledger"
)

// rewriteJournal is in the form hledger prints, so rewriting a transaction
// should change nothing but what the edit asked for. eeee0001 has everything
// float's API doesn't model as an ordinary posting: a secondary date, a
// repeated tag, posting status marks and both kinds of virtual postings.
const rewriteJournal = `2026-01-05=2026-02-07 (eeee0001) Shop
    ; weekly run
    ; p:1
    ; p:2
    ; trip:paris
    ! expenses:food                               10.00 USD  ; date:2026-01-06, k:1
    * expenses:home                                5.00 USD
    assets:checking                              -15.00 USD
    [assets:budget]                                5.00 USD
    ! [assets:savings]                            -5.00 USD
    (memo:points)                                  7 PTS
    * (memo:miles)                                 3 MI  ; note

2026-01-06 * (eeee0002) Neighbour
    expenses:food            1.00 USD
    assets:checking

2026-01-09=2026-01-12 (eeee0003) Points only
    (memo:points)                                100 PTS

2026/1/10=1/13 (eeee0004) Short dates
    [assets:budget]          2.00 USD
    [assets:savings]        -2.00 USD

`

func rewriteFixture(t *testing.T) (*serverledger.Handler, *hledger.Client, string) {
	t.Helper()
	dir := serverledger.WriteDocsFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "2026", "01.journal"), []byte(rewriteJournal), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	return mustRealHandler(t, dir), c, dir
}

// rewriteBalances returns hledger's balances with and without virtual postings,
// and by secondary date.
func rewriteBalances(t *testing.T, c *hledger.Client) string {
	t.Helper()
	var out strings.Builder
	for _, q := range []string{"bal --flat", "bal --flat --real", "bal --flat --date2 --monthly"} {
		stdout, stderr, _, err := c.RunQuery(t.Context(), q)
		if err != nil {
			t.Fatalf("%s: %v\n%s", q, err, stderr)
		}
		out.Write(stdout)
	}
	return out.String()
}

var updatedAtRe = regexp.MustCompile(`(?m)^    ; float-updated-at:.*\n`)

func addTagOp(k, v string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_AddTag{AddTag: &floatv1.AddTagOperation{Key: k, Value: v}}}
}

func removeTagOp(k string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_RemoveTag{RemoveTag: &floatv1.RemoveTagOperation{Key: k}}}
}

func markReviewedOp(v bool) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_MarkReviewed{MarkReviewed: &floatv1.MarkReviewedOperation{Reviewed: v}}}
}

// echoUpdate builds an UpdateTransaction request that sends back what
// ListTransactions returned for fid.
func echoUpdate(t *testing.T, h *serverledger.Handler, fid string) *floatv1.UpdateTransactionRequest {
	t.Helper()
	resp, err := h.ListTransactions(t.Context(), connect.NewRequest(&floatv1.ListTransactionsRequest{Query: []string{"code:" + fid}}))
	if err != nil || len(resp.Msg.Transactions) != 1 {
		t.Fatalf("ListTransactions %s: %v", fid, err)
	}
	tx := resp.Msg.Transactions[0]
	req := &floatv1.UpdateTransactionRequest{Fid: fid, Description: tx.Description, Tags: tx.Tags}
	for _, p := range tx.Postings {
		req.Postings = append(req.Postings, &floatv1.PostingInput{
			Account:   p.Account,
			Commodity: p.Amounts[0].Commodity,
			Quantity:  p.Amounts[0].Quantity,
			Comment:   p.Comment,
			Type:      p.Type,
			Status:    p.Status,
		})
	}
	return req
}

func TestRewritePreservesTransaction(t *testing.T) {
	const doc = "dddd0001"
	bulk := func(ops ...*floatv1.BulkEditOperation) func(*testing.T, *serverledger.Handler) error {
		return func(t *testing.T, h *serverledger.Handler) error {
			_, err := bulkEdit(t, h, []string{"eeee0001"}, ops...)
			return err
		}
	}
	modifyTags := func(tags map[string]string) func(*testing.T, *serverledger.Handler) error {
		return func(t *testing.T, h *serverledger.Handler) error {
			_, err := h.ModifyTags(t.Context(), connect.NewRequest(&floatv1.ModifyTagsRequest{Fid: "eeee0001", Tags: tags}))
			return err
		}
	}
	rule := func(in *floatv1.RuleInput) func(*testing.T, *serverledger.Handler) error {
		return func(t *testing.T, h *serverledger.Handler) error {
			if _, err := h.AddRule(t.Context(), connect.NewRequest(&floatv1.AddRuleRequest{Rules: []*floatv1.RuleInput{in}})); err != nil {
				return err
			}
			res, _, err := applyRules(t, h, &floatv1.ApplyRulesRequest{})
			if err == nil && res.AppliedCount != 1 {
				t.Errorf("AppliedCount = %d, want 1", res.AppliedCount)
			}
			return err
		}
	}

	const (
		header = "2026-01-05=2026-02-07 (eeee0001) Shop\n"
		tags   = "    ; p:1\n    ; p:2\n    ; trip:paris\n"
	)
	tests := []struct {
		name string
		edit func(*testing.T, *serverledger.Handler) error
		// old and new are the only expected change to the file, besides the
		// float-updated-at stamp.
		old, new string
	}{
		{"mark reviewed", bulk(markReviewedOp(true)), "2026-02-07 (eeee0001)", "2026-02-07 * (eeee0001)"},
		{"mark unreviewed", bulk(markReviewedOp(false)), "", ""},
		{"update status", func(t *testing.T, h *serverledger.Handler) error {
			_, err := h.UpdateTransactionStatus(t.Context(), connect.NewRequest(&floatv1.UpdateTransactionStatusRequest{Fid: "eeee0001", Status: "Pending"}))
			return err
		}, "2026-02-07 (eeee0001)", "2026-02-07 ! (eeee0001)"},
		{"set payee", bulk(&floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_SetPayee{SetPayee: &floatv1.SetPayeeOperation{Payee: "Acme"}}}), " Shop\n", " Acme | Shop\n"},
		{"add tag", bulk(addTagOp("q", "x")), tags, "    ; p:1\n    ; p:2\n    ; q:x\n    ; trip:paris\n"},
		{"add tag over single value", bulk(addTagOp("trip", "rome")), "trip:paris", "trip:rome"},
		{"add another value to repeated tag", bulk(addTagOp("p", "3")), "    ; p:2\n", "    ; p:2\n    ; p:3\n"},
		{"add existing value of repeated tag", bulk(addTagOp("p", "1")), "", ""},
		{"remove other tag", bulk(removeTagOp("trip")), "    ; trip:paris\n", ""},
		{"remove repeated tag", bulk(removeTagOp("p")), "    ; p:1\n    ; p:2\n", ""},
		{"remove then set repeated tag", bulk(removeTagOp("p"), addTagOp("p", "9")), "    ; p:1\n    ; p:2\n", "    ; p:9\n"},
		{"modify tags", modifyTags(map[string]string{"p": "2", "trip": "rome"}), "trip:paris", "trip:rome"},
		{"modify tags without repeated tag", modifyTags(map[string]string{"trip": "paris"}), "    ; p:1\n    ; p:2\n", ""},
		{"attach document", bulk(attachOp(doc)), tags, tags + "    ; float-docs:" + doc + "\n"},
		{"attach and detach document", func(t *testing.T, h *serverledger.Handler) error {
			if err := bulk(attachOp(doc))(t, h); err != nil {
				return err
			}
			return bulk(detachOp(doc))(t, h)
		}, "", ""},
		{"rule with payee, tag and review", rule(&floatv1.RuleInput{Pattern: "Shop", Payee: "Acme", Tags: map[string]string{"q": "x"}, AutoReviewed: true}),
			header + "    ; weekly run\n" + tags,
			"2026-01-05=2026-02-07 * (eeee0001) Acme | Shop\n    ; weekly run\n    ; p:1\n    ; p:2\n    ; q:x\n    ; trip:paris\n"},
		{"rule adding to repeated tag", rule(&floatv1.RuleInput{Pattern: "Shop", Tags: map[string]string{"p": "3"}}), "    ; p:2\n", "    ; p:2\n    ; p:3\n"},
		{"rule matching a value of repeated tag", rule(&floatv1.RuleInput{Pattern: "Shop", Tags: map[string]string{"p": "1", "trip": "rome"}}), "trip:paris", "trip:rome"},
		{"update sending postings back", func(t *testing.T, h *serverledger.Handler) error {
			req := echoUpdate(t, h, "eeee0001")
			req.Description = "Market"
			_, err := h.UpdateTransaction(t.Context(), connect.NewRequest(req))
			return err
		}, " Shop\n", " Market\n"},
		{"short dates are normalized", func(t *testing.T, h *serverledger.Handler) error {
			_, err := bulkEdit(t, h, []string{"eeee0004"}, markReviewedOp(true))
			return err
		}, "2026/1/10=1/13 (eeee0004) Short dates\n    [assets:budget]          2.00 USD\n    [assets:savings]        -2.00 USD\n",
			"2026-01-10=2026-01-13 * (eeee0004) Short dates\n    [assets:budget]                                2.00 USD\n    [assets:savings]                              -2.00 USD\n"},
		{"only an unbalanced virtual posting", func(t *testing.T, h *serverledger.Handler) error {
			_, err := bulkEdit(t, h, []string{"eeee0003"}, markReviewedOp(true))
			return err
		}, "2026-01-12 (eeee0003)", "2026-01-12 * (eeee0003)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, c, dir := rewriteFixture(t)
			serverledger.SeedTestDocument(t, dir, doc)
			before := rewriteBalances(t, c)
			want := rewriteJournal
			if tt.old != "" {
				if strings.Count(want, tt.old) != 1 {
					t.Fatalf("%q must occur once in the fixture", tt.old)
				}
				want = strings.Replace(want, tt.old, tt.new, 1)
			}

			if err := tt.edit(t, h); err != nil {
				t.Fatalf("edit: %v", err)
			}
			got := readMonth(t, dir)
			if got == rewriteJournal {
				t.Error("nothing was rewritten")
			}
			if got := updatedAtRe.ReplaceAllString(got, ""); got != want {
				t.Errorf("journal after edit:\n%s\nwant:\n%s", got, want)
			}
			if after := rewriteBalances(t, c); after != before {
				t.Errorf("balances changed:\n%s\nbefore:\n%s", after, before)
			}
		})
	}
}

func TestUpdateTransactionDatePreservesTransaction(t *testing.T) {
	h, c, dir := rewriteFixture(t)
	before, _, _, err := c.RunQuery(t.Context(), "bal --flat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.UpdateTransactionDate(t.Context(), connect.NewRequest(&floatv1.UpdateTransactionDateRequest{Fid: "eeee0001", NewDate: "2026-02-03"})); err != nil {
		t.Fatalf("UpdateTransactionDate: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "2026", "02.journal"))
	if err != nil {
		t.Fatal(err)
	}
	block, rest, _ := strings.Cut(rewriteJournal, "\n\n")
	want := "; float: 2026/02\n" + strings.Replace(block, "2026-01-05=", "2026-02-03=", 1)
	if got := strings.TrimSpace(updatedAtRe.ReplaceAllString(string(b), "")); got != want {
		t.Errorf("moved transaction:\n%s\nwant:\n%s", got, want)
	}
	if got := readMonth(t, dir); got != rest {
		t.Errorf("old month file:\n%s\nwant:\n%s", got, rest)
	}
	after, _, _, err := c.RunQuery(t.Context(), "bal --flat")
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("balances changed:\n%s\nbefore:\n%s", after, before)
	}
}

func TestDeleteTransactionWithSecondaryDate(t *testing.T) {
	h, _, dir := rewriteFixture(t)
	if _, err := h.DeleteTransaction(t.Context(), connect.NewRequest(&floatv1.DeleteTransactionRequest{Fid: "eeee0001"})); err != nil {
		t.Fatalf("DeleteTransaction: %v", err)
	}
	if _, want, _ := strings.Cut(rewriteJournal, "\n\n"); readMonth(t, dir) != want {
		t.Errorf("journal:\n%s\nwant:\n%s", readMonth(t, dir), want)
	}
}

// Edits that can't keep everything are refused and write nothing.
func TestRewriteRefused(t *testing.T) {
	update := func(fid string, change func(*floatv1.UpdateTransactionRequest)) func(*testing.T, *serverledger.Handler) error {
		return func(t *testing.T, h *serverledger.Handler) error {
			req := echoUpdate(t, h, fid)
			change(req)
			_, err := h.UpdateTransaction(t.Context(), connect.NewRequest(req))
			return err
		}
	}
	tests := []struct {
		name string
		edit func(*testing.T, *serverledger.Handler) error
		code connect.Code
		want string
	}{
		{"update without posting types", update("eeee0004", func(r *floatv1.UpdateTransactionRequest) {
			for _, p := range r.Postings {
				p.Type = floatv1.PostingType_POSTING_TYPE_UNSPECIFIED
			}
		}), connect.CodeFailedPrecondition, "virtual postings"},
		{"update with one posting type missing", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			r.Postings[2].Type = floatv1.PostingType_POSTING_TYPE_UNSPECIFIED
		}), connect.CodeFailedPrecondition, "posting 2 (assets:checking)"},
		{"update without posting statuses", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			for _, p := range r.Postings {
				p.Status = nil
			}
		}), connect.CodeFailedPrecondition, "their own status"},
		{"update changing repeated tag", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			r.Tags["p"] = "9"
		}), connect.CodeFailedPrecondition, `tag "p" has 2 values (1, 2)`},
		{"modify repeated tag", func(t *testing.T, h *serverledger.Handler) error {
			_, err := h.ModifyTags(t.Context(), connect.NewRequest(&floatv1.ModifyTagsRequest{Fid: "eeee0001", Tags: map[string]string{"p": "1"}}))
			return err
		}, connect.CodeFailedPrecondition, `tag "p" has 2 values (1, 2)`},
		{"brackets contradicting the type", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			r.Postings[3].Account = "(assets:budget)"
		}), connect.CodeInvalidArgument, "brackets"},
		{"unknown posting status", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			s := "Done"
			r.Postings[0].Status = &s
		}), connect.CodeInvalidArgument, "posting 0"},
		{"unknown posting type", update("eeee0001", func(r *floatv1.UpdateTransactionRequest) {
			r.Postings[0].Type = 42
		}), connect.CodeInvalidArgument, "posting 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _, dir := rewriteFixture(t)
			err := tt.edit(t, h)
			if connect.CodeOf(err) != tt.code {
				t.Fatalf("error = %v, want code %v", err, tt.code)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
			if got := readMonth(t, dir); got != rewriteJournal {
				t.Errorf("journal changed:\n%s", got)
			}
		})
	}
}

// Ordinary transactions don't carry the posting type and status in responses,
// and updating them doesn't require either.
func TestPostingTypeAndStatusOnlyWhenNeeded(t *testing.T) {
	h, _, _ := rewriteFixture(t)
	req := echoUpdate(t, h, "eeee0002")
	for i, p := range req.Postings {
		if p.Type != floatv1.PostingType_POSTING_TYPE_UNSPECIFIED || p.Status != nil {
			t.Errorf("posting %d: type %v, status %v, want neither", i, p.Type, p.Status)
		}
	}
	if _, err := h.UpdateTransaction(t.Context(), connect.NewRequest(req)); err != nil {
		t.Errorf("UpdateTransaction: %v", err)
	}
}

func TestAddTransactionPostingTypeAndStatus(t *testing.T) {
	h, _, dir := rewriteFixture(t)
	pending := "Pending"
	req := &floatv1.AddTransactionRequest{
		Date: "2026-01-20", Description: "Virtual",
		Postings: []*floatv1.PostingInput{
			{Account: "expenses:food", Commodity: "USD", Quantity: "4.00", Status: &pending},
			{Account: "assets:checking"},
			{Account: "assets:budget", Commodity: "USD", Quantity: "4.00", Type: floatv1.PostingType_POSTING_TYPE_BALANCED_VIRTUAL},
			{Account: "assets:savings", Type: floatv1.PostingType_POSTING_TYPE_BALANCED_VIRTUAL},
			{Account: "memo:points", Commodity: "PTS", Quantity: "4", Type: floatv1.PostingType_POSTING_TYPE_VIRTUAL},
			{Account: "(memo:miles)", Commodity: "MI", Quantity: "4"}, // brackets state the type too
			{Account: "(memo:stars)", Commodity: "STAR", Quantity: "4", Type: floatv1.PostingType_POSTING_TYPE_VIRTUAL},
		},
	}
	if _, err := h.AddTransaction(t.Context(), connect.NewRequest(req)); err != nil {
		t.Fatalf("AddTransaction: %v", err)
	}
	got := readMonth(t, dir)
	got = got[strings.Index(got, "2026-01-20"):]
	for _, want := range []string{"\n    ! expenses:food ", "\n    [assets:budget] ", "\n    [assets:savings] ", "\n    (memo:points) ", "\n    (memo:miles) ", "\n    (memo:stars) "} {
		if !strings.Contains(got, want) {
			t.Errorf("journal lacks %q:\n%s", want, got)
		}
	}
}
