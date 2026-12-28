package main

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/brendanv/float/internal/categorize"
)

// evalItem is one backtested transaction: the category the user gave it and
// what each approach guessed without seeing that.
type evalItem struct {
	truth    string
	mostUsed []string // baseline: the user's most-used accounts, whatever the merchant
	history  categorize.Result
	model    categorize.Result // zero with --history-only
	latency  time.Duration
}

// strategyScore counts items; a miss is any item not counted. top1 and top3
// are how often the right category was first, or among the first three.
type strategyScore struct {
	name                string
	top1, top3, covered int
}

type evalSegment struct {
	name       string
	n          int
	strategies []strategyScore
}

// confidenceBand holds the model's answers whose top probability is at least
// min and below the next band's.
type confidenceBand struct {
	label   string
	min     float64
	n, top1 int
}

type evalReport struct {
	segments []evalSegment // all, seen merchants, seen only as a payee, new merchants

	decisive, decisiveRight           int // without those seen only as a payee
	payeeDecisive, payeeDecisiveRight int // seen only as a payee; never preselected

	// Model only.
	preselected      int // confident tiered guesses
	preselectedRight int
	bands            []confidenceBand
	noneFits         int
	failed, noAnswer int
	failedExample    string
	noAnswerExample  string
	truncated        int
	latencyP50       time.Duration
	latencyP95       time.Duration
	inputTokens      int
	outputTokens     int
	cost             float64
}

// scoreEval computes the backtest metrics. Every item counts in every
// strategy's denominator, whether or not it got a guess.
func scoreEval(items []evalItem, withModel bool) evalReport {
	var seen, seenAsPayee, unseen []evalItem
	for _, it := range items {
		switch {
		case it.history.PayeeOnly:
			seenAsPayee = append(seenAsPayee, it)
		case it.history.Matches > 0:
			seen = append(seen, it)
		default:
			unseen = append(unseen, it)
		}
	}
	r := evalReport{segments: []evalSegment{
		scoreSegment("All", items, withModel),
		scoreSegment("Seen merchants", seen, withModel),
		scoreSegment("Seen only as a payee", seenAsPayee, withModel),
		scoreSegment("New merchants", unseen, withModel),
	}}
	for _, it := range items {
		if !it.history.Decisive {
			continue
		}
		n, right := &r.decisive, &r.decisiveRight
		if it.history.PayeeOnly {
			n, right = &r.payeeDecisive, &r.payeeDecisiveRight
		}
		*n++
		if guessRank(guessed(it.history), it.truth) == 1 {
			*right++
		}
	}
	if withModel {
		r.scoreModel(items)
	}
	return r
}

func scoreSegment(name string, items []evalItem, withModel bool) evalSegment {
	seg := evalSegment{name: name, n: len(items)}
	add := func(strategy string, guesses func(evalItem) []string) {
		s := strategyScore{name: strategy}
		for _, it := range items {
			accounts := guesses(it)
			if len(accounts) > 0 {
				s.covered++
			}
			if rank := guessRank(accounts, it.truth); rank > 0 {
				if rank == 1 {
					s.top1++
				}
				if rank <= 3 {
					s.top3++
				}
			}
		}
		seg.strategies = append(seg.strategies, s)
	}
	add("most used", func(it evalItem) []string { return it.mostUsed })
	add("history only", func(it evalItem) []string { return guessed(it.history) })
	if withModel {
		add("model only", func(it evalItem) []string { return guessed(it.model) })
		add("tiered", func(it evalItem) []string { return guessed(categorize.Combine(it.history, it.model)) })
	}
	return seg
}

func (r *evalReport) scoreModel(items []evalItem) {
	r.bands = []confidenceBand{
		{label: "< 0.5"},
		{label: "0.5 - 0.7", min: 0.5},
		{label: "0.7 - 0.9", min: 0.7},
		{label: ">= 0.9", min: 0.9},
	}
	var latencies []time.Duration
	for _, it := range items {
		if tiered := categorize.Combine(it.history, it.model); tiered.Confident() {
			r.preselected++
			if tiered.Guesses[0].Account == it.truth {
				r.preselectedRight++
			}
		}
		m := it.model
		r.inputTokens += m.Usage.InputTokens
		r.outputTokens += m.Usage.OutputTokens
		r.cost += m.Usage.Cost
		if m.Truncated {
			r.truncated++
		}
		if m.Err != nil {
			r.failed++
			r.failedExample = cmp.Or(r.failedExample, m.Err.Error())
			continue
		}
		latencies = append(latencies, it.latency)
		if m.NoneFits {
			r.noneFits++
		} else if len(m.Guesses) == 0 {
			r.noAnswer++
			r.noAnswerExample = cmp.Or(r.noAnswerExample, m.Reason)
		}
		if len(m.Guesses) == 0 {
			continue
		}
		for i := range slices.Backward(r.bands) {
			if m.Guesses[0].Probability >= r.bands[i].min {
				r.bands[i].n++
				if m.Guesses[0].Account == it.truth {
					r.bands[i].top1++
				}
				break
			}
		}
	}
	slices.Sort(latencies)
	r.latencyP50 = percentile(latencies, 0.50)
	r.latencyP95 = percentile(latencies, 0.95)
}

func guessed(res categorize.Result) []string {
	accounts := make([]string, len(res.Guesses))
	for i, g := range res.Guesses {
		accounts[i] = g.Account
	}
	return accounts
}

// guessRank returns the 1-based position of account in ranked, or 0.
func guessRank(ranked []string, account string) int {
	return 1 + slices.Index(ranked, account)
}

// percentile returns the nearest-rank percentile of sorted values.
func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[max(0, int(math.Ceil(p*float64(len(sorted))))-1)]
}
