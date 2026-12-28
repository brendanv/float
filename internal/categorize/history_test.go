package categorize

import (
	"reflect"
	"slices"
	"testing"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/hledger"
)

func TestLookupPastPayees(t *testing.T) {
	h := NewHistory([]hledger.Transaction{
		txn("2026-01-01", "Corner Grocer | Weekly groceries", "expenses:groceries"),
		txn("2026-01-02", "Corner Grocer | Party snacks", "expenses:groceries"),
		txn("2026-01-03", "corner  grocer | CORNER GROCER #7", "expenses:household"),
		unreviewed(txn("2026-01-04", "Corner Grocer | Milk", "expenses:gifts")),
		txn("2026-01-05", "Tom's Tacos | Lunch", "expenses:dining"),
		txn("2026-01-06", "Tom's Tacos | Lunch", "expenses:dining"),
		txn("2026-01-07", "PayPal | Birthday present", "expenses:gifts"),
		txn("2026-01-08", "Market | Stall by the pier", "expenses:groceries"),
		txn("2026-01-09", "ACME TOOLS", "expenses:hardware"),
		txn("2026-01-10", " | NO PAYEE", "expenses:hardware"),
	})

	tests := []struct {
		name          string
		target        string
		before        string
		wantAccounts  []string
		wantMatches   int
		wantPayeeOnly bool
	}{
		{"raw line against a payee", "CORNER GROCER #0042", "2026-01-03", []string{"expenses:groceries"}, 2, true},
		{"date bound is strict", "CORNER GROCER #0042", "2026-01-02", []string{"expenses:groceries"}, 1, true},
		{"nothing before", "CORNER GROCER #0042", "2026-01-01", nil, 0, false},
		{"the same raw line wins over the payee", "CORNER GROCER #0042", "", []string{"expenses:household"}, 1, false},
		{"both sides are normalized alike", "SQ *TOMS TACOS 0412", "", []string{"expenses:dining"}, 2, true},
		{"a payee that matches nothing doesn't get in the way", "Taco Place | TOMS TACOS", "", []string{"expenses:dining"}, 2, true},
		{"part of a name isn't a match", "CORNER GROCER DELI", "", nil, 0, false},
		{"nor is a payee inside the raw line", "FISH MARKET", "", nil, 0, false},
		{"a processor isn't the merchant behind it", "PAYPAL *SOMESHOP", "", nil, 0, false},
		{"nor with only a number behind it", "PAYPAL *1234", "", nil, 0, false},
		{"a payee isn't compared with past raw lines", "Acme Tools | AT 99 ONLINE", "", nil, 0, false},
		{"blank matches nothing", "", "", nil, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := h.Lookup(mustTarget(t, txn("2026-02-01", tc.target, "expenses:unknown")), tc.before)
			if !slices.Equal(accountsOf(got.Guesses), tc.wantAccounts) || got.Matches != tc.wantMatches || got.PayeeOnly != tc.wantPayeeOnly {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestSuggestPastPayees(t *testing.T) {
	history := NewHistory([]hledger.Transaction{
		txn("2026-01-01", "Corner Grocer | Weekly groceries", "expenses:groceries"),
		txn("2026-01-02", "Corner Grocer | Party snacks", "expenses:groceries"),
		txn("2026-01-03", "Corner Grocer | CORNER GROCER #7", "expenses:old"),
	})
	tests := []struct {
		name          string
		closed        []string
		want          []Guess
		wantConfident bool
		wantCalls     int
	}{
		{
			name:          "the same raw line is enough",
			want:          []Guess{{Account: "expenses:old", Source: SourceHistory, HistoryCount: 1}},
			wantConfident: false, // seen once
		},
		{
			name:   "payee matches when the raw line's are all closed, but never preselected",
			closed: []string{"expenses:old"},
			want:   []Guess{{Account: "expenses:groceries", Source: SourceHistory, HistoryCount: 2}},
		},
		{
			name:          "the model when everything is closed",
			closed:        []string{"expenses:old", "expenses:groceries"},
			want:          []Guess{{Account: "expenses:dining", Source: SourceModel, Probability: 0.95}},
			wantConfident: true,
			wantCalls:     1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			closed := make(map[string]bool)
			for _, a := range tc.closed {
				closed[a] = true
			}
			d := &fakeDecider{answer: ai.ChoiceAnswer{Choice: "expenses:dining", Confidence: 0.95}}
			s := &Suggester{History: history, Accounts: []string{"expenses:dining"}, Closed: closed, Decider: d}
			got := s.Suggest(t.Context(), unreviewed(txn("2026-02-01", "CORNER GROCER #0042", "expenses:unknown")))
			if !reflect.DeepEqual(got.Guesses, tc.want) || got.Confident() != tc.wantConfident || d.calls != tc.wantCalls {
				t.Errorf("got %+v, confident %v, %d model calls", got, got.Confident(), d.calls)
			}
		})
	}
}
