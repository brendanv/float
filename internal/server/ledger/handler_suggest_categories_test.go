package ledger_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/cache"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/rules"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/txlock"
)

const suggestAccounts = `account assets:checking
account assets:savings
account equity:transfers
account expenses:closed  ; float-closed: true
account expenses:dining
account expenses:groceries
account expenses:unknown
account income:salary
`

// Fresh Mart and Shut Shop have reviewed history. The Newco merchants have none.
const suggestTxns = `
2026-01-02 * (aa000001) FRESH MART 101
    expenses:groceries    20 USD
    assets:checking

2026-01-03 * (aa000002) FRESH MART 102
    expenses:groceries    30 USD
    assets:checking

2026-01-04 * (aa000003) SHUT SHOP
    expenses:closed    5 USD
    assets:checking

2026-01-05 * (aa000004) SHUT SHOP
    expenses:closed    5 USD
    assets:checking

2026-02-01 (bb000001) FRESH MART 103
    expenses:unknown    12 USD
    assets:checking

2026-02-02 (bb000002) RULED VENDOR
    expenses:unknown    13 USD
    assets:checking

2026-02-03 (bb000003) SPLIT PURCHASE
    expenses:groceries    5 USD
    expenses:dining    5 USD
    assets:checking

2026-02-04 (bb000004) MOVE TO SAVINGS
    assets:savings    50 USD
    assets:checking

2026-02-05 (bb000005) SHUT SHOP
    expenses:unknown    6 USD
    assets:checking

2026-02-10 (cc000001) NEWCO ALPHA
    expenses:dining    1 USD
    assets:checking

2026-02-11 (cc000002) NEWCO BRAVO
    expenses:unknown    2 USD
    assets:checking

2026-02-12 (cc000003) NEWCO CHARLIE
    expenses:unknown    3 USD
    assets:checking

2026-02-13 (cc000004) NEWCO DELTA
    expenses:unknown    4 USD
    assets:checking

2026-02-14 (cc000005) NEWCO ECHO
    expenses:unknown    5 USD
    assets:checking

2026-02-15 (cc000006) NEWCO FOXTROT
    expenses:unknown    6 USD
    assets:checking

2026-02-16 (cc000007) NEWCO GOLF
    expenses:unknown    7 USD
    assets:checking

2026-02-17 (cc000008) NEWCO HOTEL
    expenses:unknown    8 USD
    assets:checking

2026-02-18 (cc000009) NEWCO ALPHA
    expenses:unknown    9 USD
    assets:checking
`

// decisionServer is a fake Decisions API. It answers "expenses:dining" with
// probability 0.95 unless intercept handles the request itself.
type decisionServer struct {
	*httptest.Server
	intercept func(w http.ResponseWriter, r *http.Request, description string) (handled bool)

	mu     sync.Mutex
	bodies []string
}

type decisionBody struct {
	State struct {
		Description string `json:"description"`
	} `json:"state"`
	Questions struct {
		Category struct {
			Criteria map[string]any `json:"criteria"`
		} `json:"category"`
	} `json:"questions"`
}

func newDecisionServer(t *testing.T) *decisionServer {
	t.Helper()
	s := &decisionServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, string(raw))
		s.mu.Unlock()
		var body decisionBody
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if s.intercept != nil && s.intercept(w, r, body.State.Description) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"answers":{"category":{"type":"choice","choice":"expenses:dining","confidence":0.95,
			"probabilities":{"expenses:dining":0.95,"expenses:groceries":0.05}}}}`)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *decisionServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.bodies)
}

// suggestHandler returns a handler on the fixture ledger, with a cache that
// follows the lock's generation as in floatd, wired to a fake decision model.
func suggestHandler(t *testing.T, key, model string) (*serverledger.Handler, *decisionServer) {
	t.Helper()
	t.Setenv("OPENROUTER_API_KEY", key)
	dir := accountsDataDir(t, suggestAccounts, suggestTxns)
	if err := rules.Save(dir, []rules.Rule{{ID: "rule0001", Pattern: "RULED", Account: "expenses:dining"}}); err != nil {
		t.Fatal(err)
	}
	hl, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	lock := txlock.New(dir, hl)
	cfg := &config.Config{AI: config.AIConfig{DecisionModel: model}}
	h := serverledger.NewHandler(hl, lock, dir, filepath.Join(dir, "config.toml"), cache.New[any](lock.Generation), nil, cfg, nil)
	srv := newDecisionServer(t)
	h.AIDecisionsURL = srv.URL
	return h, srv
}

func suggest(t *testing.T, h *serverledger.Handler, fids ...string) []*floatv1.CategorySuggestions {
	t.Helper()
	resp, err := h.SuggestCategories(t.Context(), connect.NewRequest(&floatv1.SuggestCategoriesRequest{Fids: fids}))
	if err != nil {
		t.Fatalf("SuggestCategories(%v): %v", fids, err)
	}
	var got []string
	for _, s := range resp.Msg.Suggestions {
		got = append(got, s.Fid)
	}
	if !slices.Equal(got, fids) {
		t.Fatalf("results for %v, want the requested order %v", got, fids)
	}
	return resp.Msg.Suggestions
}

func wantFirst(t *testing.T, s *floatv1.CategorySuggestions, account string, source floatv1.SuggestionSource, confident bool) *floatv1.CategoryCandidate {
	t.Helper()
	if len(s.Candidates) == 0 {
		t.Fatalf("%s: no candidates (%q)", s.Fid, s.Unavailable)
	}
	c := s.Candidates[0]
	if c.Account != account || c.Source != source || s.Confident != confident || s.Unavailable != "" {
		t.Errorf("%s: got %v, want %s from %v, confident %v", s.Fid, s, account, source, confident)
	}
	return c
}

func wantUnavailable(t *testing.T, s *floatv1.CategorySuggestions, reason string) {
	t.Helper()
	if len(s.Candidates) != 0 || s.Confident || !strings.Contains(s.Unavailable, reason) {
		t.Errorf("%s: got %v, want no candidates and %q", s.Fid, s, reason)
	}
}

const (
	fromRule    = floatv1.SuggestionSource_SUGGESTION_SOURCE_RULE
	fromHistory = floatv1.SuggestionSource_SUGGESTION_SOURCE_HISTORY
	fromModel   = floatv1.SuggestionSource_SUGGESTION_SOURCE_MODEL
)

func TestSuggestCategories(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	got := suggest(t, h, "cc000002", "ffffffff", "bb000003", "bb000001", "bb000004", "bb000002", "cc000002")

	if c := wantFirst(t, got[0], "expenses:dining", fromModel, true); c.Probability != 0.95 || c.HistoryCount != 0 || c.RuleId != "" {
		t.Errorf("model candidate = %v", c)
	}
	wantUnavailable(t, got[1], "transaction not found")
	wantUnavailable(t, got[2], "split")
	if c := wantFirst(t, got[3], "expenses:groceries", fromHistory, true); c.HistoryCount != 2 || c.Probability != 0 {
		t.Errorf("history candidate = %v", c)
	}
	wantUnavailable(t, got[4], "transfer")
	if c := wantFirst(t, got[5], "expenses:dining", fromRule, true); c.RuleId != "rule0001" {
		t.Errorf("rule candidate = %v", c)
	}
	wantFirst(t, got[6], "expenses:dining", fromModel, true)

	if n := len(srv.requests()); n != 1 {
		t.Errorf("%d model requests, want 1: only cc000002 needs the model, and a repeated fid is asked once", n)
	}
}

func TestSuggestCategoriesRejectsBadFIDs(t *testing.T) {
	h := mustHandler(t, nil)
	for name, fids := range map[string][]string{
		"none":     nil,
		"too many": slices.Repeat([]string{"aa000001"}, 26),
		"blank":    {"aa000001", ""},
	} {
		_, err := h.SuggestCategories(t.Context(), connect.NewRequest(&floatv1.SuggestCategoriesRequest{Fids: fids}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
	}
}

func TestSuggestCategoriesWithoutModel(t *testing.T) {
	tests := []struct{ name, key, model string }{
		{"no API key", "", ai.DefaultDecisionModel},
		{"no decision model", "test-key", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, srv := suggestHandler(t, tt.key, tt.model)
			got := suggest(t, h, "bb000001", "bb000002", "cc000002")
			wantFirst(t, got[0], "expenses:groceries", fromHistory, true)
			wantFirst(t, got[1], "expenses:dining", fromRule, true)
			wantUnavailable(t, got[2], "no reviewed transactions")
			if reqs := srv.requests(); len(reqs) != 0 {
				t.Errorf("sent %d requests, want none", len(reqs))
			}
		})
	}
}

func TestSuggestCategoriesRequestBody(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	suggest(t, h, "cc000001") // currently in expenses:dining
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	var raw map[string]json.RawMessage
	var body decisionBody
	for _, v := range []any{&raw, &body} {
		if err := json.Unmarshal([]byte(reqs[0]), v); err != nil {
			t.Fatal(err)
		}
	}
	if got := string(raw["provider"]); got != `{"data_collection":"deny"}` {
		t.Errorf("provider = %s, want data collection denied", got)
	}
	if state := string(raw["state"]); !strings.Contains(state, "NEWCO ALPHA") || strings.Contains(state, "expenses:dining") {
		t.Errorf("state = %s, want the description but not the current category", state)
	}
	options := slices.Sorted(maps.Keys(body.Questions.Category.Criteria))
	if want := []string{"expenses:dining", "expenses:groceries", "income:salary", "none"}; !slices.Equal(options, want) {
		t.Errorf("options = %v, want the open categories %v", options, want)
	}
}

func TestSuggestCategoriesSkipsClosedAccounts(t *testing.T) {
	h, _ := suggestHandler(t, "", "")
	got := suggest(t, h, "bb000005") // its merchant was only ever filed under a closed account
	for _, c := range got[0].Candidates {
		if c.Account == "expenses:closed" {
			t.Errorf("suggested a closed account: %v", got[0])
		}
	}
	if got[0].Confident {
		t.Errorf("confident without an open account to suggest: %v", got[0])
	}
}

func TestSuggestCategoriesModelFailure(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	srv.intercept = func(w http.ResponseWriter, r *http.Request, description string) bool {
		switch description {
		case "NEWCO BRAVO":
			http.Error(w, `{"error":{"message":"bad request"}}`, http.StatusBadRequest)
			return true
		case "NEWCO CHARLIE":
			<-r.Context().Done() // hangs until the handler gives up
			return true
		}
		return false
	}
	serverledger.ExportedSetSuggestTimeout(h, time.Second)
	got := suggest(t, h, "cc000001", "cc000002", "cc000003", "cc000004")
	wantFirst(t, got[0], "expenses:dining", fromModel, true)
	wantUnavailable(t, got[1], "decision model failed")
	wantUnavailable(t, got[2], "decision model failed")
	wantFirst(t, got[3], "expenses:dining", fromModel, true)
}

func TestSuggestCategoriesCancelled(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv.intercept = func(w http.ResponseWriter, r *http.Request, description string) bool {
		cancel()
		<-r.Context().Done()
		return true
	}
	resp, err := h.SuggestCategories(ctx, connect.NewRequest(&floatv1.SuggestCategoriesRequest{Fids: []string{"cc000002", "bb000001"}}))
	if connect.CodeOf(err) != connect.CodeCanceled {
		t.Errorf("got %v, %v, want Canceled", resp, err)
	}
}

func TestSuggestCategoriesConcurrency(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	var mu sync.Mutex
	inFlight, most := 0, 0
	four := make(chan struct{})
	srv.intercept = func(w http.ResponseWriter, r *http.Request, description string) bool {
		mu.Lock()
		inFlight++
		most = max(most, inFlight)
		if inFlight == 4 {
			select {
			case <-four:
			default:
				close(four)
			}
		}
		mu.Unlock()
		select {
		case <-four:
			time.Sleep(20 * time.Millisecond) // give a fifth request time to arrive
		case <-time.After(5 * time.Second):
			t.Error("never reached 4 requests at once")
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return false
	}
	suggest(t, h, "cc000001", "cc000002", "cc000003", "cc000004", "cc000005", "cc000006", "cc000007", "cc000008")
	if most != 4 {
		t.Errorf("up to %d requests at once, want 4", most)
	}
	if n := len(srv.requests()); n != 8 {
		t.Errorf("%d requests, want 8", n)
	}
}

func TestSuggestCategoriesReusesModelAnswers(t *testing.T) {
	h, srv := suggestHandler(t, "test-key", ai.DefaultDecisionModel)
	suggest(t, h, "cc000002", "cc000009")

	// Approve a transaction of another merchant.
	if _, err := h.UpdateTransactionStatus(t.Context(), connect.NewRequest(&floatv1.UpdateTransactionStatusRequest{Fid: "bb000003", Status: "Cleared"})); err != nil {
		t.Fatal(err)
	}
	got := suggest(t, h, "cc000002", "cc000009")
	wantFirst(t, got[0], "expenses:dining", fromModel, true)
	wantFirst(t, got[1], "expenses:dining", fromModel, true)
	if n := len(srv.requests()); n != 2 {
		t.Fatalf("%d requests after a write, want the first 2 to be reused", n)
	}

	// Approving cc000001 as dining makes cc000009, from the same merchant, one
	// history can answer.
	if _, err := h.UpdateTransactionStatus(t.Context(), connect.NewRequest(&floatv1.UpdateTransactionStatusRequest{Fid: "cc000001", Status: "Cleared"})); err != nil {
		t.Fatal(err)
	}
	got = suggest(t, h, "cc000009")
	if c := wantFirst(t, got[0], "expenses:dining", fromHistory, false); c.HistoryCount != 1 {
		t.Errorf("history candidate = %v", c)
	}
	if n := len(srv.requests()); n != 2 {
		t.Errorf("%d requests, want none for a merchant with history", n)
	}
}

func TestSetAIDecisionModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	hl, err := hledger.NewWithRunner("hledger", "main.journal", versionRunner(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	h := serverledger.NewHandler(hl, txlock.New(filepath.Dir(path), hl), filepath.Dir(path), path, nil, nil, &config.Config{}, nil)
	for _, tt := range []struct{ set, want string }{
		{" " + ai.DefaultDecisionModel + "\n", ai.DefaultDecisionModel},
		{"  ", ""},
	} {
		if _, err := h.SetAIDecisionModel(t.Context(), connect.NewRequest(&floatv1.SetAIDecisionModelRequest{Model: tt.set})); err != nil {
			t.Fatalf("SetAIDecisionModel(%q): %v", tt.set, err)
		}
		got, err := h.GetAIConfig(t.Context(), connect.NewRequest(&floatv1.GetAIConfigRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if got.Msg.DecisionModel != tt.want || got.Msg.DefaultDecisionModel != ai.DefaultDecisionModel {
			t.Errorf("after setting %q: config = %v, want decision model %q", tt.set, got.Msg, tt.want)
		}
		saved, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if saved.AI.DecisionModel != tt.want {
			t.Errorf("saved decision model = %q, want %q", saved.AI.DecisionModel, tt.want)
		}
	}
}
