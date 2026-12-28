package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/categorize"
)

const evalJournal = `account assets:checking
account expenses:coffee
account expenses:groceries
account expenses:old  ; float-closed:
account expenses:unknown
account income:salary

2026-01-01 * (aa000001) Safeway | SAFEWAY #11
    expenses:groceries  20.00 USD
    assets:checking

2026-01-02 * (aa000002) Safeway | SAFEWAY #12
    expenses:groceries  21.00 USD
    assets:checking

2026-01-03 * (aa000003) OLD SHOP
    expenses:old  5.00 USD
    assets:checking

; newest first, the eval's targets start here
2026-01-04 * (aa000004) SecretPayee | SAFEWAY #13
    expenses:groceries  22.00 USD
    assets:checking

2026-01-05 * (aa000005) Philz | SQ *PHILZ 0412
    expenses:coffee  6.50 USD
    assets:checking

2026-01-05 * (aa000006) SameDay | SQ *PHILZ 0413
    expenses:coffee  7.50 USD
    assets:checking

; none of these can be tested
2026-01-06 (aa000007) UNREVIEWED
    expenses:coffee  1.00 USD
    assets:checking

2026-01-06 * (aa000008) NOT CATEGORIZED
    expenses:unknown  1.00 USD
    assets:checking

2026-01-06 * (aa000009) TRANSFER OUT
    equity:transfers  1.00 USD
    assets:checking

2026-01-06 * (aa00000a) SPLIT
    expenses:coffee     1.00 USD
    expenses:groceries  1.00 USD
    assets:checking
`

func evalDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte(evalJournal), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeDecisions serves the Decisions API and points the eval at it. handle gets
// each request's state; its result is the "answers.category" object.
type fakeDecisions struct {
	mu     sync.Mutex
	bodies []string
}

func (f *fakeDecisions) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies
}

func startFakeDecisions(t *testing.T, status int, answer func(description string) string) *fakeDecisions {
	t.Helper()
	f := &fakeDecisions{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, string(body))
		f.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key"}}`)
			return
		}
		var req struct {
			State struct{ Description string }
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		_, _ = fmt.Fprintf(w, `{"model":"m","answers":{"category":%s},"usage":{"input_tokens":100,"output_tokens":1,"cost":0.001}}`,
			answer(req.State.Description))
	}))
	t.Cleanup(srv.Close)
	decisionOptions = []ai.Option{ai.WithDecisionsURL(srv.URL)}
	t.Cleanup(func() { decisionOptions = nil })
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	return f
}

func answerCoffee(string) string {
	return `{"type":"choice","choice":"expenses:coffee","confidence":0.8,
		"probabilities":{"expenses:coffee":0.8,"expenses:groceries":0.2}}`
}

// setStdin makes os.Stdin read input.
func setStdin(t *testing.T, input string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(input), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = orig
		_ = f.Close()
	})
}

func runEvalCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	flush := captureStdout(t)
	err := runCategorizeEval(args)
	return flush(), err
}

// normalizeSpace makes assertions independent of table padding.
func normalizeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestRunCategorizeEvalArgs(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "")
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"missing data dir", nil, "missing"},
		{"no key", []string{evalDataDir(t)}, "--history-only"},
		{"bad n", []string{evalDataDir(t), "--n", "0"}, "--n"},
		{"nothing to test", []string{emptyDataDir(t), "--history-only"}, "no reviewed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runEvalCmd(t, tc.args...); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func emptyDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRunCategorizeEvalHistoryOnly(t *testing.T) {
	fake := startFakeDecisions(t, http.StatusOK, answerCoffee)
	dir := evalDataDir(t)
	out, err := runEvalCmd(t, dir, "--history-only")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(fake.requests()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	got := normalizeSpace(out)
	for _, want := range []string{
		"Testing the 6 newest reviewed transactions, 2026-01-01 to 2026-01-05.",
		"All (6) top-1 top-3 coverage most used 33.3% (2) 33.3% (2) 83.3% (5) history only 33.3% (2) 33.3% (2) 33.3% (2)",
		"Seen merchants (2) top-1 top-3 coverage most used 100.0% (2) 100.0% (2) 100.0% (2) history only 100.0% (2)",
		"New merchants (4) top-1 top-3 coverage most used 0.0% (0) 0.0% (0) 75.0% (3) history only 0.0% (0)",
		"CAUTION: only 4 new-merchant transactions",
		"Rules were not used",
		`"Most used" ignores the merchant`,
		"1 transactions use a category account that is now closed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "model only") || strings.Contains(out, "tiered") {
		t.Errorf("output has model results:\n%s", out)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Errorf("data dir has %d entries after a read-only command (%v)", len(files), err)
	}
}

func TestRunCategorizeEvalSeenOnlyAsPayee(t *testing.T) {
	dir := t.TempDir()
	journal := `account assets:checking
account expenses:groceries
account expenses:household

2026-01-01 * (aa000001) Corner Grocer | Weekly groceries
    expenses:groceries  20.00 USD
    assets:checking

2026-01-02 * (aa000002) Corner Grocer | Party snacks
    expenses:groceries  21.00 USD
    assets:checking

2026-01-03 * (aa000003) Corner Grocer | CORNER GROCER #0042
    expenses:groceries  22.00 USD
    assets:checking

2026-01-04 * (aa000004) Corner Grocer | CORNER GROCER #0043
    expenses:groceries  23.00 USD
    assets:checking
`
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runEvalCmd(t, dir, "--history-only")
	if err != nil {
		t.Fatal(err)
	}
	got := normalizeSpace(out)
	for _, want := range []string{
		"Seen merchants (1) top-1",
		"Seen only as a payee (1) top-1 top-3 coverage most used 100.0% (1) 100.0% (1) 100.0% (1) history only 100.0% (1)",
		"New merchants (2) top-1",
		"History was decisive for 0 seen merchants",
		"it was as consistent for 1 (never preselected), and right for 100.0% (1) of those.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
}

func TestRunCategorizeEvalModel(t *testing.T) {
	fake := startFakeDecisions(t, http.StatusOK, answerCoffee)
	out, err := runEvalCmd(t, evalDataDir(t), "--n", "3", "--model", "some/model", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	got := normalizeSpace(out)
	for _, want := range []string{
		"This sends 3 requests to some/model",
		"All (3) top-1 top-3 coverage most used 33.3% (1) 33.3% (1) 100.0% (3) history only 33.3% (1) 33.3% (1) 33.3% (1)" +
			" model only 66.7% (2) 100.0% (3) 100.0% (3) tiered 100.0% (3) 100.0% (3) 100.0% (3)",
		"New merchants (2)",
		"Preselected by tiered: 1, right for 100.0% (1) of those.",
		"0.7 - 0.9 3 66.7% (2)",
		"Failed: 0",
		"Tokens: 300 in, 3 out",
		"Cost: $0.0030",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}

	// Once per target, though model-only and tiered both use the answer.
	requests := fake.requests()
	if len(requests) != 3 {
		t.Fatalf("sent %d requests, want 3", len(requests))
	}
	for _, body := range requests {
		// SecretPayee is on a target that is also history for later targets.
		target := strings.Contains(body, `"description":"SAFEWAY #13","amount"`)
		if target && strings.Contains(body, "SecretPayee") {
			t.Errorf("request leaks the target's payee: %s", body)
		}
		for _, leak := range []string{"Philz", "SameDay", "expenses:old", "expenses:unknown"} {
			if strings.Contains(body, leak) {
				t.Errorf("request contains %q: %s", leak, body)
			}
		}
		if !target && !strings.Contains(body, "SecretPayee") {
			t.Errorf("request has no example from earlier history: %s", body)
		}
		var req struct{ State json.RawMessage }
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		if !target && strings.Contains(string(req.State), "expenses:coffee") {
			t.Errorf("state contains the hidden category: %s", req.State)
		}
	}
}

func TestRunCategorizeEvalPrompt(t *testing.T) {
	for _, tc := range []struct {
		input string
		sent  int
	}{{"", 0}, {"\n", 0}, {"n\n", 0}, {"y\n", 2}} {
		t.Run(fmt.Sprintf("%q", tc.input), func(t *testing.T) {
			fake := startFakeDecisions(t, http.StatusOK, answerCoffee)
			setStdin(t, tc.input)
			out, err := runEvalCmd(t, evalDataDir(t), "--n", "2")
			if err != nil {
				t.Fatal(err)
			}
			if n := len(fake.requests()); n != tc.sent {
				t.Errorf("sent %d requests, want %d", n, tc.sent)
			}
			if aborted := strings.Contains(out, "aborted"); aborted != (tc.sent == 0) {
				t.Errorf("output = %s", out)
			}
		})
	}
}

func TestRunCategorizeEvalStopsWhenEverythingFails(t *testing.T) {
	fake := startFakeDecisions(t, http.StatusUnauthorized, nil)
	_, err := runEvalCmd(t, evalDataDir(t), "--yes", "--concurrency", "1")
	if err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Errorf("err = %v", err)
	}
	if n := len(fake.requests()); n != abortAfterFailures {
		t.Errorf("sent %d requests, want %d", n, abortAfterFailures)
	}
}

// cancelingDecider cancels the eval on its first call, like Ctrl-C.
type cancelingDecider struct{ cancel context.CancelFunc }

func (d cancelingDecider) DecideChoice(ctx context.Context, _ string, _ any, _ ai.ChoiceQuestion) (*ai.ChoiceAnswer, error) {
	d.cancel()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRunEvalInterrupted(t *testing.T) {
	client, err := newHledgerClient(evalDataDir(t))
	if err != nil {
		t.Fatal(err)
	}
	set, err := loadEvalSet(t.Context(), client, 10)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &categorize.Suggester{History: set.history, Accounts: set.accounts, Decider: cancelingDecider{cancel}}
	if _, err := runEval(ctx, s, set, 2); err == nil || !strings.Contains(err.Error(), "interrupted after 0 of 6") {
		t.Errorf("err = %v", err)
	}
}
