package main

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/categorize"
)

func TestScoreEval(t *testing.T) {
	past := func(accounts ...string) []categorize.Guess {
		var out []categorize.Guess
		for _, a := range accounts {
			out = append(out, categorize.Guess{Account: a, Source: categorize.SourceHistory})
		}
		return out
	}
	guesses := func(p float64, accounts ...string) []categorize.Guess {
		var out []categorize.Guess
		for _, a := range accounts {
			out = append(out, categorize.Guess{Account: a, Source: categorize.SourceModel, Probability: p})
			p /= 10
		}
		return out
	}
	usage := ai.DecisionUsage{InputTokens: 100, OutputTokens: 2, Cost: 0.5}
	items := []evalItem{
		// Seen, history decisive and right; the model is wrong but tiered ignores it.
		{
			truth:    "a",
			mostUsed: []string{"b", "a"},
			history:  categorize.Result{Matches: 3, Decisive: true, Guesses: past("a")},
			model:    categorize.Result{Guesses: guesses(0.95, "b", "c", "d", "a"), Usage: usage},
			latency:  10 * time.Millisecond,
		},
		// Seen, history mixed with the truth second; the model gets it, but
		// tiered doesn't ask it about seen merchants.
		{
			truth:   "a",
			history: categorize.Result{Matches: 2, Guesses: past("b", "a")},
			model:   categorize.Result{Guesses: guesses(0.7, "a"), Usage: usage, Truncated: true},
			latency: 20 * time.Millisecond,
		},
		// Seen, model failed: a model miss, which tiered doesn't notice.
		{
			truth:   "a",
			history: categorize.Result{Matches: 1, Guesses: past("a")},
			model:   categorize.Result{Err: errors.New("boom")},
			latency: time.Hour,
		},
		// Seen only as a payee: consistent but wrong, then right but seen once.
		{
			truth:   "a",
			history: categorize.Result{Matches: 2, Decisive: true, PayeeOnly: true, Guesses: past("b")},
			model:   categorize.Result{Guesses: guesses(0.95, "a"), Usage: usage},
			latency: 25 * time.Millisecond,
		},
		{
			truth:   "a",
			history: categorize.Result{Matches: 1, PayeeOnly: true, Guesses: past("a")},
			model:   categorize.Result{Guesses: guesses(0.95, "a"), Usage: usage},
			latency: 25 * time.Millisecond,
		},
		// New, truth third.
		{truth: "a", mostUsed: []string{"a"}, model: categorize.Result{Guesses: guesses(0.4, "b", "c", "a"), Usage: usage}, latency: 30 * time.Millisecond},
		// New, "none" won with the truth still ranked first.
		{truth: "a", mostUsed: []string{"b", "c", "d", "a"}, model: categorize.Result{NoneFits: true, Guesses: guesses(0.1, "a"), Usage: usage}, latency: 40 * time.Millisecond},
		// New, confident: one right, one wrong.
		{truth: "a", model: categorize.Result{Guesses: guesses(0.95, "a"), Usage: usage}, latency: 25 * time.Millisecond},
		{truth: "a", model: categorize.Result{Guesses: guesses(0.9, "b"), Usage: usage}, latency: 25 * time.Millisecond},
		// New, refused.
		{truth: "a", model: categorize.Result{Reason: "refused", Usage: usage}, latency: 50 * time.Millisecond},
	}

	got := scoreEval(items, true)
	want := evalReport{
		segments: []evalSegment{
			{"All", 10, []strategyScore{{"most used", 1, 2, 3}, {"history only", 3, 4, 5}, {"model only", 5, 6, 8}, {"tiered", 5, 7, 9}}},
			{"Seen merchants", 3, []strategyScore{{"most used", 0, 1, 1}, {"history only", 2, 3, 3}, {"model only", 1, 1, 2}, {"tiered", 2, 3, 3}}},
			{"Seen only as a payee", 2, []strategyScore{{"most used", 0, 0, 0}, {"history only", 1, 1, 2}, {"model only", 2, 2, 2}, {"tiered", 1, 1, 2}}},
			{"New merchants", 5, []strategyScore{{"most used", 1, 1, 2}, {"history only", 0, 0, 0}, {"model only", 2, 3, 4}, {"tiered", 2, 3, 4}}},
		},
		decisive:         1,
		decisiveRight:    1,
		payeeDecisive:    1,
		preselected:      3,
		preselectedRight: 2,
		bands: []confidenceBand{
			{"< 0.5", 0, 2, 1}, {"0.5 - 0.7", 0.5, 0, 0}, {"0.7 - 0.9", 0.7, 1, 1}, {">= 0.9", 0.9, 5, 3},
		},
		noneFits:        1,
		failed:          1,
		failedExample:   "boom",
		noAnswer:        1,
		noAnswerExample: "refused",
		truncated:       1,
		latencyP50:      25 * time.Millisecond,
		latencyP95:      50 * time.Millisecond,
		inputTokens:     900,
		outputTokens:    18,
		cost:            4.5,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	historyOnly := scoreEval(items, false)
	if historyOnly.bands != nil || len(historyOnly.segments[0].strategies) != 2 {
		t.Errorf("history only: %+v", historyOnly)
	}
}

func TestPercentile(t *testing.T) {
	var hundred []time.Duration
	for i := 1; i <= 100; i++ {
		hundred = append(hundred, time.Duration(i))
	}
	for _, tc := range []struct {
		in   []time.Duration
		p    float64
		want time.Duration
	}{{nil, 0.5, 0}, {hundred[:1], 0.95, 1}, {hundred, 0.5, 50}, {hundred, 0.95, 95}} {
		if got := percentile(tc.in, tc.p); got != tc.want {
			t.Errorf("percentile(%d values, %v) = %d, want %d", len(tc.in), tc.p, got, tc.want)
		}
	}
}
