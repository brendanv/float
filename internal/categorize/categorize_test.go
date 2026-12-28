package categorize

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/rules"
)

// txn builds a reviewed credit card purchase of 6.50 USD.
func txn(date, description, category string) hledger.Transaction {
	t := hledger.Transaction{
		Date:        date,
		Description: description,
		Status:      "Cleared",
		Postings: []hledger.Posting{
			{Account: category, Amounts: []hledger.Amount{usd(650)}},
			{Account: "liabilities:amex", Amounts: []hledger.Amount{usd(-650)}},
		},
	}
	if payee, note, ok := strings.Cut(description, " | "); ok {
		t.Payee, t.Note = &payee, &note
	}
	return t
}

func usd(cents int64) hledger.Amount {
	return hledger.Amount{Commodity: "USD", Quantity: hledger.AmountQuantity{DecimalMantissa: cents, DecimalPlaces: 2}}
}

func unreviewed(t hledger.Transaction) hledger.Transaction {
	t.Status = "Unmarked"
	return t
}

func mustTarget(t *testing.T, txn hledger.Transaction) Target {
	t.Helper()
	target, ok := NewTarget(txn)
	if !ok {
		t.Fatalf("no target for %q", txn.Description)
	}
	return target
}

// fakeDecider records what it was asked and returns a canned answer.
type fakeDecider struct {
	answer   ai.ChoiceAnswer
	err      error
	calls    int
	model    string
	state    any
	question ai.ChoiceQuestion
}

func (f *fakeDecider) DecideChoice(_ context.Context, model string, state any, q ai.ChoiceQuestion) (*ai.ChoiceAnswer, error) {
	f.calls++
	f.model, f.state, f.question = model, state, q
	if f.err != nil {
		return nil, f.err
	}
	return &f.answer, nil
}

// sent returns everything the decider was given as JSON.
func (f *fakeDecider) sent(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal([]any{f.state, f.question})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func accountsOf(guesses []Guess) []string {
	var out []string
	for _, g := range guesses {
		out = append(out, g.Account)
	}
	return out
}

func TestReviewedCategory(t *testing.T) {
	split := txn("2026-01-01", "Split", "expenses:food")
	split.Postings = append(split.Postings, hledger.Posting{Account: "expenses:tips"})
	pending := txn("2026-01-01", "Pending", "expenses:food")
	pending.Status = "Pending"

	tests := []struct {
		name string
		txn  hledger.Transaction
		want string
	}{
		{"reviewed", txn("2026-01-01", "Shop", "expenses:food"), "expenses:food"},
		{"unreviewed", unreviewed(txn("2026-01-01", "Shop", "expenses:food")), ""},
		{"pending", pending, ""},
		{"unknown category", txn("2026-01-01", "Shop", "expenses:Unknown"), ""},
		{"account transfer", txn("2026-01-01", "Payment", "assets:checking"), ""},
		{"split", split, ""},
	}
	for _, tc := range tests {
		got, ok := ReviewedCategory(tc.txn)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: got %q, %v, want %q", tc.name, got, ok, tc.want)
		}
	}
}

func TestNewTarget(t *testing.T) {
	got := mustTarget(t, txn("2026-01-05", "Blue Bottle | SQ *BLUE BOTTLE 0412", "expenses:coffee"))
	want := Target{
		Description:   "Blue Bottle | SQ *BLUE BOTTLE 0412",
		Raw:           "SQ *BLUE BOTTLE 0412",
		Payee:         "Blue Bottle",
		Amount:        "-6.50 USD",
		Date:          "2026-01-05",
		SourceAccount: "liabilities:amex",
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	want.Description, want.Payee = want.Raw, ""
	if got := got.WithoutPayee(); got != want {
		t.Errorf("WithoutPayee: got %+v\nwant %+v", got, want)
	}
}

func TestLookup(t *testing.T) {
	h := NewHistory([]hledger.Transaction{
		// Deliberately out of order.
		txn("2026-01-20", "SQ *BLUE BOTTLE 0003", "expenses:coffee"),
		txn("2026-01-01", "SQ *BLUE BOTTLE 0001", "expenses:dining"),
		txn("2026-01-10", "Blue Bottle | SQ *BLUE BOTTLE 0002", "expenses:coffee"),
		txn("2026-01-25", "Blue Bottle | BB ROASTERY OAKLAND", "expenses:coffee"),
		txn("2026-01-05", "COSTCO GAS", "expenses:gas"),
		txn("2026-01-06", "COSTCO GAS", "expenses:gas"),
		unreviewed(txn("2026-01-07", "COSTCO GAS", "expenses:groceries")),
		txn("2026-01-08", "PAYPAL *1111", "expenses:gifts"),
	})
	const none = "" // no date bound

	tests := []struct {
		name         string
		target       string
		before       string
		wantAccounts []string
		wantMatches  int
		wantDecisive bool
	}{
		{"consistent", "COSTCO GAS #12", none, []string{"expenses:gas"}, 2, true},
		{"once is not decisive", "COSTCO GAS", "2026-01-06", []string{"expenses:gas"}, 1, false},
		{"mixed", "BLUE BOTTLE", none, []string{"expenses:coffee", "expenses:dining"}, 3, false},
		{"payee adds matches, each counted once", "Blue Bottle | BLUE BOTTLE", none, []string{"expenses:coffee", "expenses:dining"}, 4, false},
		{"payee alone", "blue bottle | something else", none, []string{"expenses:coffee"}, 2, true},
		{"tie goes to the most recent", "BLUE BOTTLE", "2026-01-20", []string{"expenses:coffee", "expenses:dining"}, 2, false},
		{"same day is excluded", "BLUE BOTTLE", "2026-01-10", []string{"expenses:dining"}, 1, false},
		{"nothing before", "BLUE BOTTLE", "2026-01-01", nil, 0, false},
		{"new merchant", "PHILZ", none, nil, 0, false},
		{"numbers alone don't match each other", "PAYPAL *2222", none, nil, 0, false},
		{"blank description matches nothing", "", none, nil, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := h.Lookup(mustTarget(t, txn("2026-02-01", tc.target, "expenses:unknown")), tc.before)
			if !slices.Equal(accountsOf(got.Guesses), tc.wantAccounts) || got.Matches != tc.wantMatches || got.Decisive != tc.wantDecisive {
				t.Errorf("got %+v", got)
			}
			if (got.Reason != "") != (len(tc.wantAccounts) == 0) {
				t.Errorf("Reason = %q with guesses %v", got.Reason, got.Guesses)
			}
		})
	}
}

func TestMostUsed(t *testing.T) {
	in := func(date, description, category string) hledger.Transaction {
		t := txn(date, description, category)
		t.Postings[0].Amounts, t.Postings[1].Amounts = t.Postings[1].Amounts, t.Postings[0].Amounts
		return t
	}
	zero := txn("2026-01-09", "ZERO", "expenses:fees")
	zero.Postings[1].Amounts = []hledger.Amount{usd(0)}

	h := NewHistory([]hledger.Transaction{
		txn("2026-01-01", "A", "expenses:gas"),
		txn("2026-01-02", "B", "expenses:gas"),
		txn("2026-01-03", "C", "expenses:coffee"),
		in("2026-01-03", "REFUND", "expenses:coffee"),
		in("2026-01-04", "PAY", "income:salary"),
		in("2026-01-05", "PAY", "income:salary"),
		txn("2026-01-06", "CLOSED", "expenses:closed"),
		txn("2026-01-07", "D", "expenses:coffee"),
		txn("2026-01-08", "E", "expenses:coffee"),
		zero,
	})
	accounts := []string{"expenses:coffee", "expenses:fees", "expenses:gas", "expenses:unused", "income:salary"}

	tests := []struct {
		name   string
		target hledger.Transaction
		before string
		want   []string
	}{
		{"money out, zero counting as out", txn("2026-02-01", "X", "expenses:unknown"), "", []string{"expenses:coffee", "expenses:gas", "expenses:fees"}},
		{"money in", in("2026-02-01", "X", "expenses:unknown"), "", []string{"income:salary", "expenses:coffee"}},
		{"tie goes to the most recent", txn("2026-02-01", "X", "expenses:unknown"), "2026-01-08", []string{"expenses:coffee", "expenses:gas"}},
		{"same day is excluded", txn("2026-02-01", "X", "expenses:unknown"), "2026-01-03", []string{"expenses:gas"}},
		{"nothing before", txn("2026-02-01", "X", "expenses:unknown"), "2026-01-01", []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := h.MostUsed(mustTarget(t, tc.target), accounts, tc.before); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLookupDecisiveShare(t *testing.T) {
	for _, tc := range []struct {
		top, other int
		want       bool
	}{{4, 1, true}, {3, 1, false}, {2, 0, true}, {1, 0, false}} {
		var txns []hledger.Transaction
		for range tc.top {
			txns = append(txns, txn("2026-01-01", "TARGET", "expenses:household"))
		}
		for range tc.other {
			txns = append(txns, txn("2026-01-01", "TARGET", "expenses:groceries"))
		}
		got := NewHistory(txns).Lookup(Target{Raw: "TARGET"}, "")
		if got.Decisive != tc.want || got.Guesses[0].HistoryCount != tc.top {
			t.Errorf("%d vs %d: got %+v, want decisive %v", tc.top, tc.other, got, tc.want)
		}
	}
}

func TestSimilar(t *testing.T) {
	txns := []hledger.Transaction{
		txn("2026-01-01", "BLUE BOTTLE OAKLAND", "expenses:coffee"),
		txn("2026-01-02", "BLUE BOTTLE OAKLAND 02", "expenses:coffee"),
		txn("2026-01-03", "BLUE PLATE DINER OAKLAND", "expenses:dining"),
		txn("2026-01-04", "SAFEWAY", "expenses:groceries"),
		txn("2026-01-05", "BLUE BOTTLE OAKLAND", "expenses:gifts"),
	}
	for i := range 20 {
		txns = append(txns, txn("2026-01-06", fmt.Sprintf("OAKLAND SHOP%c", 'A'+i), "expenses:shopping"))
	}
	h := NewHistory(txns)

	got := h.similar(Target{Raw: "BLUE BOTTLE SF 9"}, "2026-01-05", MaxSimilar)
	want := []similarTransaction{
		{"BLUE BOTTLE OAKLAND 02", "expenses:coffee", 2},
		{"BLUE PLATE DINER OAKLAND", "expenses:dining", 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := h.similar(Target{Raw: "OAKLAND"}, "", MaxSimilar); len(got) != MaxSimilar {
		t.Errorf("got %d examples, want %d", len(got), MaxSimilar)
	}
}

func TestCandidates(t *testing.T) {
	h := NewHistory([]hledger.Transaction{
		txn("2026-01-01", "SAFEWAY 12", "expenses:groceries"),
		txn("2026-01-02", "TRADER JOES", "expenses:groceries"),
		txn("2026-01-03", "TRADER JOES", "expenses:groceries"),
		txn("2026-01-04", "Philz | SQ *PHILZ", "expenses:coffee"),
		txn("2026-01-05", "LATER SHOP", "expenses:groceries"),
	})
	options, noneKey := h.Candidates([]string{
		"none", "income:salary", "expenses:groceries", "expenses:unknown", "expenses:coffee", "expenses:coffee",
	}, "2026-01-05")
	want := []ai.ChoiceOption{
		{Key: "expenses:coffee", Description: "e.g. Philz"},
		{Key: "expenses:groceries", Description: "e.g. trader joes, safeway"},
		{Key: "income:salary"},
		{Key: "none"},
		{Key: "none_", Description: noneDescription},
	}
	if !reflect.DeepEqual(options, want) || noneKey != "none_" {
		t.Errorf("got %+v, %q\nwant %+v", options, noneKey, want)
	}
}

func TestCandidatesDropsLeastUsedFirst(t *testing.T) {
	var txns []hledger.Transaction
	var accounts []string
	for i := range 300 {
		account := fmt.Sprintf("expenses:c%03d", i)
		accounts = append(accounts, account)
		if i >= 200 {
			txns = append(txns, txn("2026-01-01", "SHOP", account))
		}
	}
	options, noneKey := NewHistory(txns).Candidates(accounts, "")
	if len(options) != ai.MaxChoiceOptions || options[len(options)-1].Key != noneKey {
		t.Fatalf("got %d options ending in %+v", len(options), options[len(options)-1])
	}
	keys := make(map[string]bool)
	for _, o := range options {
		keys[o.Key] = true
	}
	for i, a := range accounts {
		// The 100 used ones stay, then the unused ones by name.
		if want := i >= 200 || i < 154; keys[a] != want {
			t.Errorf("%s offered = %v, want %v", a, keys[a], want)
		}
	}
}

func TestRequestStaysSmall(t *testing.T) {
	var txns []hledger.Transaction
	var accounts []string
	for i := range 400 {
		account := fmt.Sprintf("expenses:%s:%03d", strings.Repeat("category", 12), i)
		accounts = append(accounts, account)
		for j := range 10 {
			txns = append(txns, txn("2026-01-01", fmt.Sprintf("Shop %c%c | SHOP %s", 'A'+i%26, 'A'+j, strings.Repeat("é", 2000)), account))
		}
	}
	d := &fakeDecider{}
	s := &Suggester{History: NewHistory(txns), Accounts: accounts, Decider: d}
	s.FromModel(t.Context(), Target{Raw: "SHOP " + strings.Repeat("é", 5000)}, "")
	if n := len(d.sent(t)); n > 28<<10 {
		t.Errorf("request is %d bytes", n)
	}
	if n := len(d.question.Options); n < 100 {
		t.Errorf("only %d options fit", n)
	}
}

func TestFromModel(t *testing.T) {
	usage := ai.DecisionUsage{InputTokens: 100, OutputTokens: 1, Cost: 0.001}
	tests := []struct {
		name       string
		answer     ai.ChoiceAnswer
		err        error
		want       []Guess
		wantNone   bool
		wantReason string
	}{
		{
			name: "ranked by probability",
			answer: ai.ChoiceAnswer{Choice: "expenses:coffee", Confidence: 0.7, Probabilities: map[string]float64{
				"expenses:gas": 0, "expenses:groceries": 0.2, "expenses:coffee": 0.7, "none": 0.1,
			}},
			want: []Guess{
				{Account: "expenses:coffee", Source: SourceModel, Probability: 0.7},
				{Account: "expenses:groceries", Source: SourceModel, Probability: 0.2},
			},
		},
		{
			name:   "no probabilities",
			answer: ai.ChoiceAnswer{Choice: "expenses:coffee", Confidence: 0.6},
			want:   []Guess{{Account: "expenses:coffee", Source: SourceModel, Probability: 0.6}},
		},
		{
			name: "none wins",
			answer: ai.ChoiceAnswer{Choice: "none", Confidence: 0.8, Probabilities: map[string]float64{
				"none": 0.8, "expenses:gas": 0.2,
			}},
			want:       []Guess{{Account: "expenses:gas", Source: SourceModel, Probability: 0.2}},
			wantNone:   true,
			wantReason: "no category clearly fits",
		},
		{name: "no answer", answer: ai.ChoiceAnswer{NoAnswer: "refused"}, wantReason: "refused"},
		{name: "error", err: errors.New("boom"), wantReason: "boom"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.answer.Usage = usage
			d := &fakeDecider{answer: tc.answer, err: tc.err}
			s := &Suggester{
				History:  NewHistory(nil),
				Accounts: []string{"expenses:coffee", "expenses:gas", "expenses:groceries"},
				Decider:  d,
				Model:    "some/model",
			}
			got := s.FromModel(t.Context(), Target{Raw: "BLUE BOTTLE"}, "")
			if !reflect.DeepEqual(got.Guesses, tc.want) || got.NoneFits != tc.wantNone || !errors.Is(got.Err, tc.err) {
				t.Errorf("got %+v", got)
			}
			if !strings.Contains(got.Reason, tc.wantReason) || (got.Reason == "") != (tc.wantReason == "") {
				t.Errorf("Reason = %q, want %q", got.Reason, tc.wantReason)
			}
			if tc.err == nil && got.Usage != usage {
				t.Errorf("Usage = %+v", got.Usage)
			}
			if d.model != "some/model" {
				t.Errorf("model = %q", d.model)
			}
		})
	}

	d := &fakeDecider{}
	s := &Suggester{History: NewHistory(nil), Accounts: []string{"expenses:unknown"}, Decider: d}
	if got := s.FromModel(t.Context(), Target{Raw: "X"}, ""); got.Reason == "" || d.calls != 0 {
		t.Errorf("without accounts: got %+v after %d calls", got, d.calls)
	}
}

// A backtest is only meaningful if the model can't see the answer or the future.
func TestFromModelDoesNotLeak(t *testing.T) {
	target := txn("2026-01-10", "HiddenPayee | SQ *BLUE BOTTLE 0412", "expenses:hidden-category")
	s := &Suggester{
		History: NewHistory([]hledger.Transaction{
			txn("2026-01-09", "Earlier | SQ *BLUE BOTTLE 0001", "expenses:earlier"),
			target,
			txn("2026-01-10", "SameDay | SQ *BLUE BOTTLE 0002", "expenses:same-day"),
			txn("2026-01-11", "Later | SQ *BLUE BOTTLE 0003", "expenses:later"),
		}),
		Accounts: []string{"expenses:earlier", "expenses:hidden-category", "expenses:same-day", "expenses:later"},
	}
	d := &fakeDecider{}
	s.Decider = d
	tgt := mustTarget(t, target).WithoutPayee()
	s.FromModel(t.Context(), tgt, tgt.Date)

	sent := d.sent(t)
	for _, want := range []string{"SQ *BLUE BOTTLE 0412", "-6.50 USD", "2026-01-10", "liabilities:amex", "Earlier"} {
		if !strings.Contains(sent, want) {
			t.Errorf("request is missing %q: %s", want, sent)
		}
	}
	for _, leak := range []string{"HiddenPayee", "SameDay", "Later"} {
		if strings.Contains(sent, leak) {
			t.Errorf("request leaks %q: %s", leak, sent)
		}
	}
	// The category is one of the options, with nothing to set it apart.
	state, err := json.Marshal(d.state)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), "hidden-category") {
		t.Errorf("state leaks the category: %s", state)
	}
	for _, o := range d.question.Options {
		if o.Key == "expenses:hidden-category" && o.Description != "" {
			t.Errorf("option is described by the target itself: %+v", o)
		}
	}
	if got := s.History.Lookup(tgt, tgt.Date); !slices.Equal(accountsOf(got.Guesses), []string{"expenses:earlier"}) {
		t.Errorf("history guesses = %+v", got.Guesses)
	}
}

func TestSuggest(t *testing.T) {
	split := txn("2026-02-01", "SAFEWAY", "expenses:unknown")
	split.Postings = append(split.Postings, hledger.Posting{Account: "expenses:unknown"})
	history := NewHistory([]hledger.Transaction{
		txn("2026-01-01", "SAFEWAY", "expenses:groceries"),
		txn("2026-01-02", "SAFEWAY", "expenses:groceries"),
		txn("2026-01-03", "TARGET", "expenses:household"),
		txn("2026-01-04", "COSTCO", "expenses:groceries"),
		txn("2026-01-05", "COSTCO", "expenses:household"),
	})
	ruleList := []rules.Rule{
		{ID: "r1", Pattern: "^sq .*philz", Account: "expenses:coffee"},
		{ID: "r2", Pattern: "safeway", Payee: "Safeway"},
	}
	coffee := ai.ChoiceAnswer{Choice: "expenses:coffee", Confidence: 0.9}

	tests := []struct {
		name       string
		txn        hledger.Transaction
		decider    *fakeDecider // nil = none
		want       []Guess
		wantCalls  int
		wantReason bool
	}{
		{
			name:    "rule",
			txn:     txn("2026-02-01", "SQ *PHILZ", "expenses:unknown"),
			decider: &fakeDecider{},
			want:    []Guess{{Account: "expenses:coffee", Source: SourceRule, RuleID: "r1"}},
		},
		{
			name:    "history, past a rule that sets no account",
			txn:     txn("2026-02-01", "SAFEWAY", "expenses:unknown"),
			decider: &fakeDecider{},
			want:    []Guess{{Account: "expenses:groceries", Source: SourceHistory, HistoryCount: 2}},
		},
		{
			name:      "model for a new merchant",
			txn:       txn("2026-02-01", "BLUE BOTTLE", "expenses:unknown"),
			decider:   &fakeDecider{answer: coffee},
			want:      []Guess{{Account: "expenses:coffee", Source: SourceModel, Probability: 0.9}},
			wantCalls: 1,
		},
		{
			name:    "a merchant seen once doesn't need the model",
			txn:     txn("2026-02-01", "TARGET", "expenses:unknown"),
			decider: &fakeDecider{answer: coffee},
			want:    []Guess{{Account: "expenses:household", Source: SourceHistory, HistoryCount: 1}},
		},
		{
			name:    "nor does one with a mixed history",
			txn:     txn("2026-02-01", "COSTCO", "expenses:unknown"),
			decider: &fakeDecider{answer: coffee},
			want: []Guess{
				{Account: "expenses:household", Source: SourceHistory, HistoryCount: 1},
				{Account: "expenses:groceries", Source: SourceHistory, HistoryCount: 1},
			},
		},
		{
			name:       "failed model",
			txn:        txn("2026-02-01", "BLUE BOTTLE", "expenses:unknown"),
			decider:    &fakeDecider{err: errors.New("boom")},
			wantCalls:  1,
			wantReason: true,
		},
		{
			name: "inconclusive history without a model",
			txn:  txn("2026-02-01", "TARGET", "expenses:unknown"),
			want: []Guess{{Account: "expenses:household", Source: SourceHistory, HistoryCount: 1}},
		},
		{name: "new merchant without a model", txn: txn("2026-02-01", "BLUE BOTTLE", "expenses:unknown"), wantReason: true},
		{name: "split", txn: split, decider: &fakeDecider{}, wantReason: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Suggester{Rules: ruleList, History: history, Accounts: []string{"expenses:coffee", "expenses:groceries", "expenses:household"}}
			if tc.decider != nil {
				s.Decider = tc.decider
			}
			got := s.Suggest(t.Context(), unreviewed(tc.txn))
			if !reflect.DeepEqual(got.Guesses, tc.want) || (got.Reason != "") != tc.wantReason {
				t.Errorf("got %+v", got)
			}
			if tc.decider != nil && tc.decider.calls != tc.wantCalls {
				t.Errorf("model called %d times, want %d", tc.decider.calls, tc.wantCalls)
			}
		})
	}
}

func TestSuggestClosedAccounts(t *testing.T) {
	var txns []hledger.Transaction
	add := func(n int, description, category string) {
		for range n {
			txns = append(txns, txn("2026-01-01", description, category))
		}
	}
	add(8, "MOVED", "expenses:old")
	add(2, "MOVED", "expenses:household")
	add(3, "GONE", "expenses:old")
	add(2, "CLEARING", "equity:transfers")
	closed := map[string]bool{"expenses:old": true}

	tests := []struct {
		name         string
		description  string
		closed       map[string]bool
		want         []Guess
		wantMatches  int
		wantDecisive bool
	}{
		{
			name: "ignored", description: "MOVED", closed: closed,
			want:        []Guess{{Account: "expenses:household", Source: SourceHistory, HistoryCount: 2}},
			wantMatches: 2, wantDecisive: true,
		},
		{
			name: "none closed", description: "MOVED",
			want: []Guess{
				{Account: "expenses:old", Source: SourceHistory, HistoryCount: 8},
				{Account: "expenses:household", Source: SourceHistory, HistoryCount: 2},
			},
			wantMatches: 10, wantDecisive: true,
		},
		{
			name: "nothing else goes to the model", description: "GONE", closed: closed,
			want: []Guess{{Account: "expenses:household", Source: SourceModel, Probability: 0.6}},
		},
		{
			name: "open account the model isn't offered", description: "CLEARING", closed: closed,
			want:        []Guess{{Account: "equity:transfers", Source: SourceHistory, HistoryCount: 2}},
			wantMatches: 2, wantDecisive: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDecider{answer: ai.ChoiceAnswer{Choice: "expenses:household", Confidence: 0.6}}
			s := &Suggester{History: NewHistory(txns), Accounts: []string{"expenses:household"}, Closed: tc.closed, Decider: d}
			target := unreviewed(txn("2026-02-01", tc.description, "expenses:unknown"))
			got := s.Suggest(t.Context(), target)
			if !reflect.DeepEqual(got.Guesses, tc.want) || got.Matches != tc.wantMatches || got.Decisive != tc.wantDecisive {
				t.Errorf("got %+v", got)
			}
			if asked := d.calls > 0; asked != (tc.wantMatches == 0) {
				t.Errorf("model called %d times", d.calls)
			}
		})
	}

	s := &Suggester{History: NewHistory(txns), Closed: closed}
	got := s.Suggest(t.Context(), unreviewed(txn("2026-02-01", "GONE", "expenses:unknown")))
	if len(got.Guesses) != 0 || !strings.Contains(got.Reason, "closed") {
		t.Errorf("without a model: got %+v", got)
	}
	// Filtering must not have changed the index.
	if got := s.History.Lookup(Target{Raw: "MOVED"}, ""); got.Matches != 10 {
		t.Errorf("Lookup after Suggest: got %+v", got)
	}
}

func TestConfident(t *testing.T) {
	model := func(p float64) []Guess { return []Guess{{Account: "expenses:a", Source: SourceModel, Probability: p}} }
	history := []Guess{{Account: "expenses:a", Source: SourceHistory, HistoryCount: 1}}
	tests := []struct {
		name string
		res  Result
		want bool
	}{
		{"no guess", Result{}, false},
		{"rule", Result{Guesses: []Guess{{Account: "expenses:a", Source: SourceRule}}}, true},
		{"decisive history", Result{Guesses: history, Matches: 2, Decisive: true}, true},
		{"one match", Result{Guesses: history, Matches: 1}, false},
		{"decisive, but only by payee", Result{Guesses: history, Matches: 2, Decisive: true, PayeeOnly: true}, false},
		{"model at the threshold", Result{Guesses: model(0.9)}, true},
		{"model below it", Result{Guesses: model(0.8999)}, false},
		{"none fits", Result{Guesses: model(0.95), NoneFits: true}, false},
	}
	for _, tc := range tests {
		if got := tc.res.Confident(); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCategoryAccounts(t *testing.T) {
	coffee := &hledger.AccountNode{FullName: "expenses:coffee", Type: hledger.AccountTypeExpense}
	old := &hledger.AccountNode{FullName: "expenses:old", Type: hledger.AccountTypeExpense}
	salary := &hledger.AccountNode{FullName: "income:salary", Type: hledger.AccountTypeRevenue}
	others := []*hledger.AccountNode{
		{FullName: "assets:checking", Type: hledger.AccountTypeCash},
		{FullName: "equity:transfers", Type: hledger.AccountTypeEquity},
		{FullName: "misc"},
	}
	flat := append([]*hledger.AccountNode{coffee, old, salary}, others...)
	tree := append([]*hledger.AccountNode{
		{FullName: "expenses", Type: hledger.AccountTypeExpense, Children: []*hledger.AccountNode{coffee, old}},
		salary,
	}, others...)
	closed := map[string]bool{"expenses:old": true}

	tests := []struct {
		name   string
		in     []*hledger.AccountNode
		closed map[string]bool
		want   []string
	}{
		{"flat", flat, closed, []string{"expenses:coffee", "income:salary"}},
		{"tree", tree, closed, []string{"expenses", "expenses:coffee", "income:salary"}},
		{"none closed", flat, nil, []string{"expenses:coffee", "expenses:old", "income:salary"}},
		{"empty", nil, nil, nil},
	}
	for _, tc := range tests {
		if got := CategoryAccounts(tc.in, tc.closed); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
