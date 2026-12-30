package mcpserver_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/brendanv/float/gen/float/v1/floatv1connect"
	"github.com/brendanv/float/internal/auth"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/gitsnap"
	"github.com/brendanv/float/internal/hledger"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/server/mcpserver"
	"github.com/brendanv/float/internal/txlock"
)

const testPassphrase = "mcp-test-pass"

// journalWith returns a journal of n grocery transactions in January 2026.
func journalWith(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "2026-01-%02d * Grocery %d\n    expenses:food  %d.00 USD\n    assets:checking\n\n", i%28+1, i, i+1)
	}
	return b.String()
}

// startMCP serves the MCP endpoint backed by a real handler, hledger and
// gitsnap on a fresh data dir, gated by auth like floatd. It returns the
// endpoint URL and the data dir.
func startMCP(t *testing.T, journal string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}
	hl, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	lock := txlock.New(dir, hl)
	snap, err := gitsnap.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.SetSnap(snap)
	h := serverledger.NewHandler(hl, lock, dir, filepath.Join(dir, "config.toml"), nil, snap, &config.Config{}, nil)

	authn := auth.New(testPassphrase)
	limiter := auth.NewLimiter(auth.LimiterConfig{PerIPBurst: 1000, GlobalBurst: 1000})
	_, svc := floatv1connect.NewLedgerServiceHandler(h, connect.WithInterceptors(auth.NewServerInterceptor(authn, limiter)))
	inproc := mcpserver.NewInProcess(svc)
	t.Cleanup(func() { _ = inproc.Shutdown(t.Context()) })

	mh, err := mcpserver.NewHandler(inproc.LedgerClient(), true)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(authn.RequireBearer(limiter, mh))
	t.Cleanup(ts.Close)
	return ts.URL + mcpserver.Path, dir
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connectMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Transport: bearerTransport{token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// call invokes a tool and decodes its JSON result. It fails the test on a
// tool error unless wantErr is set, in which case it returns the error text.
func call(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d content blocks, want 1", name, len(res.Content))
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: result is not JSON: %v\n%s", name, err, text)
	}
	return out, ""
}

func mustCall(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	out, errText := call(t, s, name, args)
	if errText != "" {
		t.Fatalf("%s: tool error: %s", name, errText)
	}
	return out
}

func TestAuthRequired(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(1))
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for _, tc := range []struct {
		name, header string
	}{
		{"no credential", ""},
		{"wrong passphrase", "Bearer nope"},
		{"cookie only", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			if tc.name == "cookie only" {
				req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: auth.New(testPassphrase).Token()})
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", resp.StatusCode)
			}
			if resp.Header.Get("WWW-Authenticate") == "" {
				t.Error("missing WWW-Authenticate challenge")
			}
		})
	}

	t.Run("session token works", func(t *testing.T) {
		s := connectMCP(t, endpoint, auth.New(testPassphrase).Token())
		mustCall(t, s, "list_rules", nil)
	})
}

func TestListTools(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(1))
	s := connectMCP(t, endpoint, testPassphrase)

	if got := s.InitializeResult().Instructions; !strings.Contains(got, "import_structured_transactions") {
		t.Errorf("instructions missing workflow guidance:\n%s", got)
	}

	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
		if tool.Description == "" || tool.Title == "" {
			t.Errorf("%s: missing description or title", tool.Name)
		}
		schema := tool.InputSchema.(map[string]any)
		if schema["type"] != "object" {
			t.Errorf("%s: schema type = %v", tool.Name, schema["type"])
		}
	}
	want := []string{
		"add_rule", "apply_rules", "bulk_delete_transactions", "bulk_edit_transactions", "delete_rule", "get_credit_utilization", "get_document", "get_net_worth_breakdown", "import_structured_transactions", "list_documents", "list_rules",
		"list_transactions", "preview_apply_rules", "run_hledger_query", "update_document", "update_rule", "update_transaction",
	}
	if got := slices.Sorted(maps.Keys(byName)); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}

	for _, tc := range []struct {
		name                   string
		readOnly, destructive  bool
		destructiveHintPresent bool
		idempotent             bool
	}{
		{"list_transactions", true, false, false, true},
		{"import_structured_transactions", false, false, true, true},
		{"bulk_edit_transactions", false, true, true, false},
		{"update_rule", false, true, true, true},
		{"delete_rule", false, true, true, true},
		{"list_documents", true, false, false, true},
		{"get_document", true, false, false, true},
		{"get_net_worth_breakdown", true, false, false, true},
		{"get_credit_utilization", true, false, false, true},
		{"update_document", false, true, true, true},
	} {
		a := byName[tc.name].Annotations
		if a.ReadOnlyHint != tc.readOnly {
			t.Errorf("%s readOnlyHint = %v, want %v", tc.name, a.ReadOnlyHint, tc.readOnly)
		}
		if a.IdempotentHint != tc.idempotent {
			t.Errorf("%s idempotentHint = %v, want %v", tc.name, a.IdempotentHint, tc.idempotent)
		}
		if (a.DestructiveHint != nil) != tc.destructiveHintPresent || (a.DestructiveHint != nil && *a.DestructiveHint != tc.destructive) {
			t.Errorf("%s destructiveHint = %v, want present=%v value=%v", tc.name, a.DestructiveHint, tc.destructiveHintPresent, tc.destructive)
		}
	}

	// Field descriptions come from the .proto comments, nested messages are
	// expanded, and fields use proto names.
	schema, _ := json.Marshal(byName["import_structured_transactions"].InputSchema)
	for _, want := range []string{`"dry_run"`, `"include_duplicates"`, `"postings"`, `"balance_assertion"`, "Validate and preview only"} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("import_structured_transactions schema missing %s:\n%s", want, schema)
		}
	}
	schema, _ = json.Marshal(byName["get_document"].InputSchema)
	for _, want := range []string{`"id"`, `"first_page"`, `"max_pages"`, "next_first_page"} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("get_document schema missing %s:\n%s", want, schema)
		}
	}
	schema, _ = json.Marshal(byName["get_net_worth_breakdown"].InputSchema)
	for _, want := range []string{`"begin"`, "Day after the last day", "tomorrow to include today", "REPORT_INTERVAL_MONTH", "a month by default"} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("get_net_worth_breakdown schema missing %s:\n%s", want, schema)
		}
	}
	schema, _ = json.Marshal(byName["update_rule"].InputSchema)
	for _, want := range []string{`"auto_reviewed"`, "matched case-insensitively against the transaction description"} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("update_rule schema missing %s:\n%s", want, schema)
		}
	}
}

func TestReadTools(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(120))
	s := connectMCP(t, endpoint, testPassphrase)

	t.Run("list_transactions defaults to a page of 100", func(t *testing.T) {
		out := mustCall(t, s, "list_transactions", nil)
		if n := len(out["transactions"].([]any)); n != 100 {
			t.Errorf("got %d transactions, want 100", n)
		}
		if out["total"] != float64(120) || out["has_next"] != true {
			t.Errorf("total=%v has_next=%v, want 120 true", out["total"], out["has_next"])
		}
	})

	t.Run("list_transactions honours query and limit", func(t *testing.T) {
		out := mustCall(t, s, "list_transactions", map[string]any{"query": []string{"desc:Grocery 7$"}, "limit": 5})
		txns := out["transactions"].([]any)
		if len(txns) != 1 || txns[0].(map[string]any)["description"] != "Grocery 7" {
			t.Errorf("transactions = %v, want only Grocery 7", txns)
		}
	})

	t.Run("run_hledger_query", func(t *testing.T) {
		out := mustCall(t, s, "run_hledger_query", map[string]any{"args": "bal expenses"})
		if stdout := out["stdout"].(string); !strings.Contains(stdout, "expenses:food") || !strings.Contains(stdout, "7260") {
			t.Errorf("stdout = %q, want expenses:food 7260", stdout)
		}
	})

	t.Run("failed hledger runs are tool errors", func(t *testing.T) {
		// The args must pass RunQuery's command/flag allowlist but still fail
		// when hledger runs them (an allowlisted flag given a bad value, or a
		// quoting error), so the failure comes back as a tool error rather than
		// an invalid_argument rejection.
		for args, want := range map[string]string{
			"reg --depth notanumber": "depth",
			`bal "unclosed`:          "check the quoting",
		} {
			_, errText := call(t, s, "run_hledger_query", map[string]any{"args": args})
			if !strings.HasPrefix(errText, "hledger query failed: ") || !strings.Contains(errText, want) {
				t.Errorf("%s: error = %q, want hledger query failed mentioning %q", args, errText, want)
			}
		}
	})

	t.Run("RPC errors are tool errors", func(t *testing.T) {
		_, errText := call(t, s, "update_transaction", map[string]any{})
		if !strings.HasPrefix(errText, "invalid_argument: ") || !strings.Contains(errText, "fid") {
			t.Errorf("error = %q, want invalid_argument about fid", errText)
		}
		_, errText = call(t, s, "run_hledger_query", map[string]any{"args": "add"})
		if !strings.HasPrefix(errText, "invalid_argument: ") {
			t.Errorf("write command error = %q, want invalid_argument", errText)
		}
	})

	t.Run("malformed arguments are tool errors", func(t *testing.T) {
		_, errText := call(t, s, "list_transactions", map[string]any{"limit": "lots"})
		if !strings.HasPrefix(errText, "invalid arguments: ") {
			t.Errorf("error = %q", errText)
		}
		_, errText = call(t, s, "list_transactions", map[string]any{"no_such_field": 1})
		if !strings.HasPrefix(errText, "invalid arguments: ") {
			t.Errorf("unknown field error = %q", errText)
		}
	})
}

// typedAccounts gives accounts types, liquidity and credit limits.
const typedAccounts = `account assets:bank  ; float-kind: cash, float-liquid: yes
account assets:broker  ; float-kind: investments, float-liquid: yes
account liabilities:cards  ; float-kind: credit-card, float-liquid: yes, float-credit-limit: 10000 USD
account liabilities:cards:store  ; float-credit-limit: 500 USD
account liabilities:home  ; float-kind: mortgage, float-liquid: no
`

const typedJournal = `include accounts.journal

P 2025-12-31 VTI 100 USD
P 2026-02-27 VTI 110 USD

2025-12-15 Opening
    assets:bank               5000.00 USD
    assets:broker                  10 VTI
    liabilities:cards:visa    -300.00 USD
    liabilities:cards:amex    -200.00 USD
    liabilities:cards:store     50.00 USD
    liabilities:home       -200000.00 USD
    liabilities:friend         -40.00 USD
    equity:opening

2026-01-20 Mortgage
    liabilities:home          1000.00 USD
    assets:bank

2026-02-20 Pay the card
    liabilities:cards:visa     100.00 USD
    assets:bank
`

// connectTyped returns a session on typedJournal.
func connectTyped(t *testing.T) *mcp.ClientSession {
	t.Helper()
	endpoint, dir := startMCP(t, typedJournal)
	if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(typedAccounts), 0o644); err != nil {
		t.Fatal(err)
	}
	return connectMCP(t, endpoint, testPassphrase)
}

// amountLists renders a list of protojson AmountLists, one string per period.
func amountLists(v any) []string {
	var out []string
	for _, period := range v.([]any) {
		amounts, _ := period.(map[string]any)["amounts"].([]any)
		out = append(out, amountText(amounts))
	}
	return out
}

func amountText(amounts []any) string {
	var parts []string
	for _, a := range amounts {
		m := a.(map[string]any)
		parts = append(parts, m["quantity"].(string)+" "+m["commodity"].(string))
	}
	return strings.Join(parts, ", ")
}

func TestNetWorthBreakdownTool(t *testing.T) {
	s := connectTyped(t)

	t.Run("by month", func(t *testing.T) {
		// A partial last month is reported in full.
		out := mustCall(t, s, "get_net_worth_breakdown", map[string]any{"begin": "2025-12-01", "end": "2026-02-26"})
		var asOf []string
		for _, p := range out["periods"].([]any) {
			asOf = append(asOf, p.(map[string]any)["as_of_date"].(string))
		}
		if want := []string{"2025-12-31", "2026-01-31", "2026-02-28"}; !slices.Equal(asOf, want) {
			t.Errorf("as_of_dates = %v, want %v", asOf, want)
		}
		rows := map[string][]string{}
		for _, r := range out["rows"].([]any) {
			row := r.(map[string]any)
			kind, _ := row["kind"].(string)
			rows[strings.TrimPrefix(row["section"].(string), "ACCOUNT_SECTION_")+"/"+kind] = amountLists(row["per_period_amounts"])
		}
		wantRows := map[string][]string{
			"ASSETS/cash":             {"5000.00 USD", "4000.00 USD", "3900.00 USD"},
			"ASSETS/investments":      {"1000 USD", "1000 USD", "1100 USD"},
			"LIABILITIES/credit-card": {"450.00 USD", "450.00 USD", "350.00 USD"},
			"LIABILITIES/mortgage":    {"200000.00 USD", "199000.00 USD", "199000.00 USD"},
			"LIABILITIES/":            {"40.00 USD", "40.00 USD", "40.00 USD"},
		}
		if !maps.EqualFunc(rows, wantRows, slices.Equal) {
			t.Errorf("rows = %v, want %v", rows, wantRows)
		}
		for field, want := range map[string][]string{
			"assets":           {"6000.00 USD", "5000.00 USD", "5000.00 USD"},
			"liabilities":      {"200490.00 USD", "199490.00 USD", "199390.00 USD"},
			"net_worth":        {"-194490.00 USD", "-194490.00 USD", "-194390.00 USD"},
			"liquid_net_worth": {"5550.00 USD", "4550.00 USD", "4650.00 USD"},
		} {
			if got := amountLists(out[field]); !slices.Equal(got, want) {
				t.Errorf("%s = %v, want %v", field, got, want)
			}
		}
		if out["has_liquid_accounts"] != true {
			t.Errorf("has_liquid_accounts = %v, want true", out["has_liquid_accounts"])
		}
	})

	// Without a range: the current month and the 12 before it, whatever the
	// journal spans.
	for _, args := range []map[string]any{nil, {"interval": "REPORT_INTERVAL_MONTH"}} {
		t.Run(fmt.Sprintf("no range %v", args), func(t *testing.T) {
			periods := mustCall(t, s, "get_net_worth_breakdown", args)["periods"].([]any)
			now := time.Now()
			first := time.Date(now.Year(), now.Month()-12, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
			last := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
			if len(periods) != 13 || periods[0].(map[string]any)["start_date"] != first || periods[12].(map[string]any)["as_of_date"] != last {
				t.Errorf("periods = %v, want 13 from %s to %s", periods, first, last)
			}
		})
	}

	t.Run("one bound keeps the RPC's meaning", func(t *testing.T) {
		periods := mustCall(t, s, "get_net_worth_breakdown", map[string]any{"end": "2026-02-01"})["periods"].([]any)
		if len(periods) != 2 || periods[0].(map[string]any)["start_date"] != "2025-12-01" {
			t.Errorf("periods = %v, want December and January", periods)
		}
	})

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"inverted range", map[string]any{"begin": "2026-03-01", "end": "2026-01-01"}, "must be before end"},
		{"not a date", map[string]any{"begin": "thisyear"}, "thisyear"},
		{"days without a range", map[string]any{"interval": "REPORT_INTERVAL_DAY"}, "begin and end are required"},
		{"too many days", map[string]any{"begin": "2024-01-01", "end": "2026-01-01", "interval": "REPORT_INTERVAL_DAY"}, "shorter range or a longer interval"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errText := call(t, s, "get_net_worth_breakdown", tc.args)
			if !strings.HasPrefix(errText, "invalid_argument: ") || !strings.Contains(errText, tc.want) {
				t.Errorf("error = %q, want invalid_argument with %q", errText, tc.want)
			}
		})
	}

	t.Run("result too large says what to do", func(t *testing.T) {
		_, errText := call(t, s, "get_net_worth_breakdown", map[string]any{"begin": "2026-01-01", "end": "2110-01-01"})
		if !strings.HasPrefix(errText, "result too large") || !strings.Contains(errText, "use a shorter range") {
			t.Errorf("error = %q, want result too large with advice", errText)
		}
	})
}

func TestCreditUtilizationTool(t *testing.T) {
	s := connectTyped(t)

	out := mustCall(t, s, "get_credit_utilization", nil)
	utilization := out["utilization"].([]any)
	if len(utilization) != 1 {
		t.Fatalf("utilization = %v, want one currency", utilization)
	}
	total := utilization[0].(map[string]any)
	got := []string{fmt.Sprintf("total: %s of %s", amountText(total["used"].([]any)), amountText([]any{total["limit"]}))}
	for _, l := range total["lines"].([]any) {
		line := l.(map[string]any)
		for _, a := range line["accounts"].([]any) {
			account := a.(map[string]any)
			got = append(got, fmt.Sprintf("%s (%s): %s %s", line["account"], amountText([]any{line["limit"]}), account["account"], amountText(account["used"].([]any))))
		}
	}
	// visa and amex share the limit on their parent; store has its own.
	want := []string{
		"total: 350.00 USD of 10500 USD",
		"liabilities:cards (10000 USD): liabilities:cards:amex 200.00 USD",
		"liabilities:cards (10000 USD): liabilities:cards:visa 200.00 USD",
		"liabilities:cards:store (500 USD): liabilities:cards:store -50.00 USD",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	endpoint, _ := startMCP(t, journalWith(1))
	if out := mustCall(t, connectMCP(t, endpoint, testPassphrase), "get_credit_utilization", nil); len(out) != 0 {
		t.Errorf("without limits = %v, want an empty result", out)
	}
}

func TestWriteToolsRoundTrip(t *testing.T) {
	endpoint, dir := startMCP(t, journalWith(2))
	s := connectMCP(t, endpoint, testPassphrase)

	importArgs := map[string]any{
		"source": "agent",
		"transactions": []map[string]any{{
			"date":        "2026-02-03",
			"description": "Coffee shop",
			"postings": []map[string]any{
				{"account": "expenses:coffee", "quantity": "4.50", "commodity": "USD"},
				{"account": "assets:checking"},
			},
		}},
	}

	dry := mustCall(t, s, "import_structured_transactions", withArg(importArgs, "dry_run", true))
	if dry["import_batch_id"] != nil || dry["count"] != float64(1) || dry["dry_run"] != true {
		t.Fatalf("dry run = %v, want count 1 and no batch", dry)
	}
	if strings.Contains(readJournals(t, dir), "Coffee shop") {
		t.Fatal("dry run wrote to the journal")
	}

	res := mustCall(t, s, "import_structured_transactions", importArgs)
	if res["imported_count"] != float64(1) {
		t.Fatalf("import = %v, want imported_count 1", res)
	}
	fid := res["fids"].([]any)[0].(string)
	listed := mustCall(t, s, "list_transactions", map[string]any{"query": []string{"tag:float-import=" + res["import_batch_id"].(string)}})
	if got := listed["transactions"].([]any)[0].(map[string]any)["fid"]; got != fid {
		t.Fatalf("list by batch = %v, want fid %s", listed, fid)
	}
	if !strings.Contains(readJournals(t, dir), "Coffee shop") {
		t.Fatal("import did not reach the journal")
	}

	again := mustCall(t, s, "import_structured_transactions", importArgs)
	if again["skipped_duplicate_count"] != float64(1) || again["imported_count"] != nil {
		t.Fatalf("re-import = %v, want the duplicate skipped", again)
	}

	mustCall(t, s, "add_rule", map[string]any{"rules": []map[string]any{{"pattern": "Coffee", "account": "expenses:cafe"}}})
	preview := mustCall(t, s, "preview_apply_rules", nil)
	if previews, _ := preview["previews"].([]any); len(previews) != 1 {
		t.Fatalf("preview_apply_rules = %v, want one match", preview)
	}
	// Server-streaming RPC: the tool returns the final message.
	applied := mustCall(t, s, "apply_rules", map[string]any{"fids": []string{fid}})
	if applied["result"].(map[string]any)["applied_count"] != float64(1) {
		t.Fatalf("apply_rules = %v, want applied_count 1", applied)
	}
	if !strings.Contains(readJournals(t, dir), "expenses:cafe") {
		t.Fatal("apply_rules did not recategorize the transaction")
	}

	edited := mustCall(t, s, "bulk_edit_transactions", map[string]any{"fids": []string{fid}, "operations": []map[string]any{{"mark_reviewed": map[string]any{"reviewed": true}}}})
	if status := edited["transactions"].([]any)[0].(map[string]any)["status"]; status != "Cleared" {
		t.Fatalf("bulk edit status = %v, want Cleared", status)
	}

	del := mustCall(t, s, "bulk_delete_transactions", map[string]any{"fids": []string{fid}})
	if del["result"].(map[string]any)["deleted_count"] != float64(1) {
		t.Fatalf("bulk delete = %v, want deleted_count 1", del)
	}
	if strings.Contains(readJournals(t, dir), "Coffee shop") {
		t.Fatal("bulk delete left the transaction in the journal")
	}
}

func TestRuleEditTools(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(1))
	s := connectMCP(t, endpoint, testPassphrase)

	added := mustCall(t, s, "add_rule", map[string]any{"rules": []map[string]any{{
		"pattern": "Coffee", "payee": "Cafe", "account": "expenses:cafe", "tags": map[string]string{"kind": "coffee"},
		"priority": 5, "auto_reviewed": true, "match_account": "assets:",
	}}})
	id := added["rules"].([]any)[0].(map[string]any)["id"].(string)

	// Only the sent field changes.
	got := mustCall(t, s, "update_rule", map[string]any{"id": id, "account": "expenses:coffee"})["rule"].(map[string]any)
	want := map[string]any{
		"id": id, "pattern": "Coffee", "payee": "Cafe", "account": "expenses:coffee", "tags": map[string]any{"kind": "coffee"},
		"priority": float64(5), "auto_reviewed": true, "match_account": "assets:",
	}
	if !maps.EqualFunc(got, want, func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) }) {
		t.Fatalf("update account: rule = %v, want %v", got, want)
	}

	// Zero values clear fields, by proto or JSON name; unsent fields stay.
	got = mustCall(t, s, "update_rule", map[string]any{"id": id, "payee": "", "autoReviewed": false, "tags": map[string]string{}})["rule"].(map[string]any)
	want = map[string]any{"id": id, "pattern": "Coffee", "account": "expenses:coffee", "priority": float64(5), "match_account": "assets:"}
	if !maps.EqualFunc(got, want, func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) }) {
		t.Fatalf("clear fields: rule = %v, want %v", got, want)
	}
	listed := mustCall(t, s, "list_rules", nil)["rules"].([]any)
	if len(listed) != 1 || fmt.Sprint(listed[0]) != fmt.Sprint(want) {
		t.Fatalf("list_rules = %v, want only %v", listed, want)
	}

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing id", map[string]any{"account": "expenses:x"}, "invalid_argument"},
		{"unknown id", map[string]any{"id": "nope0000", "account": "expenses:x"}, "not_found"},
		{"bad pattern", map[string]any{"id": id, "pattern": "("}, "invalid_argument"},
		{"unknown field", map[string]any{"id": id, "colour": "red"}, "invalid arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, errText := call(t, s, "update_rule", tc.args); !strings.Contains(errText, tc.want) {
				t.Fatalf("update_rule error = %q, want %q", errText, tc.want)
			}
		})
	}

	mustCall(t, s, "delete_rule", map[string]any{"id": id})
	if rules := mustCall(t, s, "list_rules", nil)["rules"]; rules != nil {
		t.Fatalf("list_rules after delete = %v, want none", rules)
	}
	if _, errText := call(t, s, "delete_rule", map[string]any{"id": id}); !strings.Contains(errText, "not_found") {
		t.Fatalf("second delete_rule error = %q, want not_found", errText)
	}
}

func TestImportSummaryLargeBatch(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(1))
	s := connectMCP(t, endpoint, testPassphrase)

	mustCall(t, s, "add_rule", map[string]any{"rules": []map[string]any{{"pattern": "^Cafe", "payee": "Cafe", "account": "expenses:cafe", "tags": map[string]string{"kind": "coffee"}}}})

	const n = 300
	txns := make([]map[string]any, n)
	for i := range n {
		desc := fmt.Sprintf("Shop %d", i)
		if i%10 == 0 {
			desc = fmt.Sprintf("Cafe %d", i)
		}
		txns[i] = map[string]any{
			"date":        fmt.Sprintf("2026-03-%02d", i%28+1),
			"description": desc,
			"postings": []map[string]any{
				{"account": "expenses:misc", "quantity": fmt.Sprintf("%d.25", i+1), "commodity": "USD"},
				{"account": "assets:checking"},
			},
		}
	}
	txns[5] = map[string]any{
		"date":        "2026-01-01",
		"description": "Grocery 0",
		"status":      "Cleared",
		"postings": []map[string]any{
			{"account": "expenses:food", "quantity": "1.00", "commodity": "USD"},
			{"account": "assets:checking"},
		},
	}
	args := map[string]any{"source": "agent", "apply_rules": true, "transactions": txns}

	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "import_structured_transactions", Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("import: %v %v", err, res.Content)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if len(text) > 32<<10 {
		t.Errorf("summary of %d transactions is %d bytes, want it compact", n, len(text))
	}
	var sum struct {
		Count                 int      `json:"count"`
		ImportedCount         int      `json:"imported_count"`
		SkippedDuplicateCount int      `json:"skipped_duplicate_count"`
		Duplicates            []int    `json:"duplicates"`
		FIDs                  []string `json:"fids"`
		RuleMatches           []struct {
			Index    int
			Payee    string
			Accounts []string
			Tags     map[string]string
		} `json:"rule_matches"`
	}
	if err := json.Unmarshal([]byte(text), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Count != n || sum.ImportedCount != n-1 || sum.SkippedDuplicateCount != 1 || !slices.Equal(sum.Duplicates, []int{5}) {
		t.Fatalf("summary = %s", text)
	}
	if len(sum.FIDs) != n || sum.FIDs[5] != "" || sum.FIDs[0] == "" || sum.FIDs[n-1] == "" {
		t.Fatalf("fids = %v, want one per input with \"\" for the duplicate", sum.FIDs)
	}
	if len(sum.RuleMatches) != n/10 {
		t.Fatalf("rule_matches = %d, want %d", len(sum.RuleMatches), n/10)
	}
	if m := sum.RuleMatches[1]; m.Index != 10 || m.Payee != "Cafe" || !slices.Equal(m.Accounts, []string{"expenses:cafe"}) || m.Tags["kind"] != "coffee" {
		t.Fatalf("rule match = %+v", m)
	}

	got := mustCall(t, s, "list_transactions", map[string]any{"query": []string{"code:" + sum.FIDs[42]}})
	if d := got["transactions"].([]any)[0].(map[string]any)["description"]; d != "Shop 42" {
		t.Fatalf("fid 42 is %v, want Shop 42", d)
	}
}

// seedDocuments stores docs (with a small PDF blob each) in dir the way
// UploadDocument would.
func seedDocuments(t *testing.T, dir string, docs ...documents.Document) {
	t.Helper()
	content := []byte("%PDF-1.4\n%seed\n")
	for i := range docs {
		docs[i].ContentType = "application/pdf"
		docs[i].Size = int64(len(content))
		docs[i].SHA256 = fmt.Sprintf("%064x", i+1)
		if docs[i].UploadedAt.IsZero() {
			docs[i].UploadedAt = time.Date(2026, 12, 1, 0, 0, i, 0, time.UTC)
		}
		if err := documents.WriteBlob(dir, docs[i], content); err != nil {
			t.Fatal(err)
		}
	}
	if err := documents.Save(dir, docs); err != nil {
		t.Fatal(err)
	}
}

func documentIDs(out map[string]any) []string {
	var ids []string
	docs, _ := out["documents"].([]any)
	for _, d := range docs {
		ids = append(ids, d.(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

func TestDocumentTools(t *testing.T) {
	endpoint, dir := startMCP(t, journalWith(2)) // assets:checking ends at -3.00 USD
	s := connectMCP(t, endpoint, testPassphrase)

	const stmt, receipt = "aaaa0001", "bbbb0002"
	docs := []documents.Document{{ID: stmt, Filename: "statement.pdf"}, {ID: receipt, Filename: "receipt.pdf"}}
	for i := range 53 {
		docs = append(docs, documents.Document{ID: fmt.Sprintf("cccc%04d", i), Filename: "old.pdf", Labels: []string{"archive"}})
	}
	seedDocuments(t, dir, docs...)

	t.Run("list_documents defaults to a page of 50", func(t *testing.T) {
		out := mustCall(t, s, "list_documents", nil)
		if n := len(out["documents"].([]any)); n != 50 || out["total"] != float64(55) {
			t.Fatalf("got %d documents, total %v; want 50 of 55", n, out["total"])
		}
		out = mustCall(t, s, "list_documents", map[string]any{"limit": 100})
		if n := len(out["documents"].([]any)); n != 55 {
			t.Fatalf("limit 100: got %d documents, want 55", n)
		}
	})

	updated := mustCall(t, s, "update_document", map[string]any{
		"id": stmt, "title": "Chase Sapphire 2026-01", "date": "2026-01-31", "add_labels": []string{"statement"},
	})["document"].(map[string]any)
	if updated["title"] != "Chase Sapphire 2026-01" || updated["date"] != "2026-01-31" || fmt.Sprint(updated["labels"]) != "[statement]" {
		t.Fatalf("update_document = %v", updated)
	}
	listed := mustCall(t, s, "list_documents", map[string]any{"labels": []string{"statement"}})
	if got := listed["documents"].([]any); len(got) != 1 || got[0].(map[string]any)["title"] != "Chase Sapphire 2026-01" {
		t.Fatalf("list_documents by label = %v, want the updated statement", listed)
	}
	if _, errText := call(t, s, "update_document", map[string]any{"id": "dddd0000", "title": "x"}); !strings.Contains(errText, "not_found") {
		t.Fatalf("update_document unknown id error = %q, want not_found", errText)
	}

	statementImport := func(asserted string) map[string]any {
		return map[string]any{
			"source":      "agent",
			"document_id": stmt,
			"transactions": []map[string]any{{
				"date":        "2026-01-20",
				"description": "Coffee shop",
				"postings": []map[string]any{
					{"account": "expenses:coffee", "quantity": "4.50", "commodity": "USD"},
					{"account": "assets:checking", "quantity": "-4.50", "commodity": "USD",
						"balance_assertion": map[string]any{"amount": map[string]any{"quantity": asserted, "commodity": "USD"}}},
				},
			}},
		}
	}

	dry := mustCall(t, s, "import_structured_transactions", withArg(statementImport("-7.50"), "dry_run", true))
	if dry["document_id"] != stmt || dry["linked_count"] != nil {
		t.Fatalf("dry run summary = %v, want document_id and no linked_count", dry)
	}

	// A wrong closing balance fails hledger check and writes nothing.
	if _, errText := call(t, s, "import_structured_transactions", statementImport("-7.00")); !strings.Contains(errText, "Balance assertion failed") {
		t.Fatalf("import with a wrong balance assertion: error = %q, want the hledger assertion failure", errText)
	}
	if strings.Contains(readJournals(t, dir), "Coffee shop") {
		t.Fatal("failed import left the transaction in the journal")
	}

	res := mustCall(t, s, "import_structured_transactions", statementImport("-7.50"))
	if res["document_id"] != stmt || res["linked_count"] != float64(1) {
		t.Fatalf("import summary = %v, want document_id %s and linked_count 1", res, stmt)
	}
	if res["unchecked_assertions"] != nil {
		t.Fatalf("import summary = %v, want no unchecked_assertions", res)
	}
	fid := res["fids"].([]any)[0].(string)

	// Re-sending the statement skips the asserting transaction as a
	// duplicate, so even a wrong closing balance "succeeds": the summary
	// must say the assertion was not checked.
	resent := mustCall(t, s, "import_structured_transactions", statementImport("-999.00"))
	if fmt.Sprint(resent["duplicates"]) != "[0]" || fmt.Sprint(resent["unchecked_assertions"]) != "[0]" {
		t.Fatalf("re-import summary = %v, want duplicates and unchecked_assertions [0]", resent)
	}
	if strings.Contains(readJournals(t, dir), "-999.00") {
		t.Fatal("skipped duplicate's assertion was written")
	}

	linked := mustCall(t, s, "list_transactions", map[string]any{"query": []string{"tag:float-docs=" + stmt}})
	if txns := linked["transactions"].([]any); len(txns) != 1 || txns[0].(map[string]any)["fid"] != fid {
		t.Fatalf("tag:float-docs=%s = %v, want only %s", stmt, linked, fid)
	}

	// Receipt: link an existing charge.
	charge := mustCall(t, s, "import_structured_transactions", map[string]any{"transactions": []map[string]any{{
		"date": "2026-01-22", "description": "Hardware store",
		"postings": []map[string]any{{"account": "expenses:home", "quantity": "12.00", "commodity": "USD"}, {"account": "assets:checking"}},
	}}})
	if charge["document_id"] != nil || charge["linked_count"] != nil {
		t.Fatalf("import without document_id = %v, want no document fields", charge)
	}
	charged := charge["fids"].([]any)[0].(string)
	edited := mustCall(t, s, "bulk_edit_transactions", map[string]any{
		"fids": []string{charged}, "operations": []map[string]any{{"attach_document": map[string]any{"document_id": receipt}}},
	})
	if ids := edited["transactions"].([]any)[0].(map[string]any)["document_ids"]; fmt.Sprint(ids) != "["+receipt+"]" {
		t.Fatalf("bulk edit document_ids = %v, want [%s]", ids, receipt)
	}

	unlinked := mustCall(t, s, "list_documents", map[string]any{"link_filter": "DOCUMENT_LINK_FILTER_UNLINKED", "limit": 100})
	if got := documentIDs(unlinked); slices.Contains(got, stmt) || slices.Contains(got, receipt) || len(got) != 53 {
		t.Fatalf("unlinked documents = %v, want only the 53 archive documents", got)
	}
	got := mustCall(t, s, "list_documents", map[string]any{"link_filter": "DOCUMENT_LINK_FILTER_LINKED"})
	if ids := documentIDs(got); !slices.Equal(ids, []string{stmt, receipt}) || got["total"] != float64(2) {
		t.Fatalf("linked documents = %v, want %s and %s", got, stmt, receipt)
	}
	for _, d := range got["documents"].([]any) {
		d := d.(map[string]any)
		want := map[string]string{stmt: fid, receipt: charged}[d["id"].(string)]
		if fmt.Sprint(d["linked_fids"]) != "["+want+"]" {
			t.Errorf("%s linked_fids = %v, want [%s]", d["id"], d["linked_fids"], want)
		}
	}
}

// seedFiles stores documents with the given content the way UploadDocument
// would (content type sniffed from the bytes).
type seedFile struct {
	doc     documents.Document
	content []byte
}

func seedFiles(t *testing.T, dir string, files ...seedFile) {
	t.Helper()
	var docs []documents.Document
	for _, f := range files {
		d, content := f.doc, f.content
		ct, _, err := documents.Sniff(content)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		d.ContentType, d.Size, d.SHA256 = ct, int64(len(content)), hex.EncodeToString(sum[:])
		d.UploadedAt = time.Date(2026, 12, 1, 0, 0, len(docs), 0, time.UTC)
		if err := documents.WriteBlob(dir, d, content); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, d)
	}
	if err := documents.Save(dir, docs); err != nil {
		t.Fatal(err)
	}
}

// getDocument calls get_document and returns its metadata block and the
// content blocks after it.
func getDocument(t *testing.T, s *mcp.ClientSession, id string) (map[string]any, []mcp.Content) {
	t.Helper()
	return getDocumentArgs(t, s, map[string]any{"id": id})
}

func getDocumentArgs(t *testing.T, s *mcp.ClientSession, args map[string]any) (map[string]any, []mcp.Content) {
	t.Helper()
	id := args["id"]
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_document", Arguments: args})
	if err != nil {
		t.Fatalf("get_document: %v", err)
	}
	if res.IsError {
		t.Fatalf("get_document %s: tool error: %s", id, res.Content[0].(*mcp.TextContent).Text)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &meta); err != nil {
		t.Fatalf("get_document metadata is not JSON: %v", err)
	}
	return meta, res.Content[1:]
}

func TestGetDocument(t *testing.T) {
	endpoint, dir := startMCP(t, journalWith(2))
	s := connectMCP(t, endpoint, testPassphrase)

	img := image.NewRGBA(image.Rect(0, 0, 3000, 1000))
	for x := range 3000 {
		for y := range 1000 {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	statement, err := os.ReadFile("../../documents/testdata/statement.pdf")
	if err != nil {
		t.Fatal(err)
	}
	scan, err := os.ReadFile("../../documents/testdata/scan.pdf")
	if err != nil {
		t.Fatal(err)
	}
	const receiptID, stmtID, scanID = "aaaa0001", "bbbb0002", "cccc0003"
	seedFiles(t, dir,
		seedFile{documents.Document{ID: receiptID, Filename: "receipt.png", Title: "Hardware store"}, pngBytes.Bytes()},
		seedFile{documents.Document{ID: stmtID, Filename: "Nov statement.pdf"}, statement},
		seedFile{documents.Document{ID: scanID, Filename: "scan.pdf"}, scan},
	)

	t.Run("image", func(t *testing.T) {
		charge := mustCall(t, s, "import_structured_transactions", map[string]any{"transactions": []map[string]any{{
			"date": "2026-01-22", "description": "Hardware store",
			"postings": []map[string]any{{"account": "expenses:home", "quantity": "12.00", "commodity": "USD"}, {"account": "assets:checking"}},
		}}})
		fid := charge["fids"].([]any)[0].(string)
		mustCall(t, s, "bulk_edit_transactions", map[string]any{
			"fids": []string{fid}, "operations": []map[string]any{{"attach_document": map[string]any{"document_id": receiptID}}},
		})

		meta, blocks := getDocument(t, s, receiptID)
		if meta["id"] != receiptID || meta["content_type"] != "image/png" || meta["title"] != "Hardware store" ||
			meta["size"] != float64(pngBytes.Len()) || fmt.Sprint(meta["linked_fids"]) != "["+fid+"]" || meta["how_to_read"] == "" {
			t.Fatalf("metadata = %v", meta)
		}
		if len(blocks) != 1 {
			t.Fatalf("%d content blocks after metadata, want 1 image", len(blocks))
		}
		ic, ok := blocks[0].(*mcp.ImageContent)
		if !ok || ic.MIMEType != "image/jpeg" {
			t.Fatalf("block = %#v, want a JPEG ImageContent", blocks[0])
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(ic.Data))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Width != documents.DefaultModelImageEdge || cfg.Height != 523 {
			t.Fatalf("image is %dx%d, want %dx523", cfg.Width, cfg.Height, documents.DefaultModelImageEdge)
		}
	})

	t.Run("statement PDF", func(t *testing.T) {
		meta, blocks := getDocument(t, s, stmtID)
		if meta["content_type"] != "application/pdf" || fmt.Sprint(meta["linked_fids"]) != "[]" {
			t.Fatalf("metadata = %v", meta)
		}
		if len(blocks) != 2 {
			t.Fatalf("%d content blocks after metadata, want text and resource", len(blocks))
		}
		text := blocks[0].(*mcp.TextContent).Text
		if !strings.Contains(text, "--- page 1 ---") {
			t.Errorf("text has no page marker:\n%s", text)
		}
		row := false
		for line := range strings.SplitSeq(text, "\n") {
			if strings.Contains(line, "2026-11-03") && strings.Contains(line, "-42.17") {
				row = true
			}
		}
		if !row {
			t.Errorf("no line with 2026-11-03 and -42.17:\n%s", text)
		}
		res := blocks[1].(*mcp.EmbeddedResource).Resource
		if res.MIMEType != "application/pdf" || !bytes.Equal(res.Blob, statement) || res.URI != "float://documents/"+stmtID+"/Nov%20statement.pdf" {
			t.Fatalf("resource = %s %s %d bytes, want the original PDF", res.URI, res.MIMEType, len(res.Blob))
		}
	})

	t.Run("statement PDF from page 2", func(t *testing.T) {
		meta, blocks := getDocumentArgs(t, s, map[string]any{"id": stmtID, "first_page": 2})
		if meta["page_count"] != float64(2) || meta["next_first_page"] != nil {
			t.Fatalf("metadata = %v, want page_count 2 and no next_first_page", meta)
		}
		if len(blocks) != 1 {
			t.Fatalf("%d content blocks after metadata, want text only (the PDF is attached on the first call)", len(blocks))
		}
		text := blocks[0].(*mcp.TextContent).Text
		if strings.Contains(text, "--- page 1 ---") || !strings.Contains(text, "--- page 2 ---") || !strings.Contains(text, "Closing balance") {
			t.Fatalf("page 2 text:\n%s", text)
		}
		meta, blocks = getDocumentArgs(t, s, map[string]any{"id": stmtID, "max_pages": 1})
		if meta["next_first_page"] != float64(2) || len(blocks) != 2 ||
			!strings.HasSuffix(blocks[0].(*mcp.TextContent).Text, "[pages 2–2 not shown; call get_document with first_page=2]\n") {
			t.Fatalf("max_pages 1: metadata = %v, %d blocks", meta, len(blocks))
		}
	})

	t.Run("scanned PDF", func(t *testing.T) {
		_, blocks := getDocument(t, s, scanID)
		if text := blocks[0].(*mcp.TextContent).Text; !strings.Contains(text, "no text layer") || !strings.Contains(text, "do not guess") {
			t.Fatalf("scan text = %q, want the no-text-layer message", text)
		}
	})

	for _, tc := range []struct{ name, id, want string }{
		{"unknown id", "dddd0004", "not_found"},
		{"invalid id", "nope", "invalid_argument"},
		{"missing id", "", "invalid_argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, errText := call(t, s, "get_document", map[string]any{"id": tc.id}); !strings.HasPrefix(errText, tc.want) {
				t.Fatalf("get_document %q error = %q, want %s", tc.id, errText, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"past the last page", map[string]any{"id": stmtID, "first_page": 3}, "first_page 3 is past the last page of text (2)"},
		{"negative max_pages", map[string]any{"id": stmtID, "max_pages": -1}, "must not be negative"},
		{"paging an image", map[string]any{"id": receiptID, "first_page": 2}, "first_page applies to PDFs only"},
		{"unknown argument", map[string]any{"id": stmtID, "page": 2}, "invalid arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, errText := call(t, s, "get_document", tc.args); !strings.Contains(errText, tc.want) {
				t.Fatalf("get_document %v error = %q, want %q", tc.args, errText, tc.want)
			}
		})
	}
}

// TestResultCap checks that ordinary tools keep the generic result cap.
func TestResultCap(t *testing.T) {
	endpoint, _ := startMCP(t, journalWith(1500))
	s := connectMCP(t, endpoint, testPassphrase)
	if _, errText := call(t, s, "list_transactions", map[string]any{"limit": 1500}); !strings.HasPrefix(errText, "result too large") {
		t.Fatalf("list_transactions of 1500 = %q, want result too large", errText)
	}
}

func withArg(m map[string]any, k string, v any) map[string]any {
	out := map[string]any{k: v}
	for key, val := range m {
		out[key] = val
	}
	return out
}

// readJournals concatenates every .journal file under dir.
func readJournals(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if strings.HasSuffix(path, ".journal") {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			b.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
