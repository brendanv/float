package categorize

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/rules"
)

// History is decisive for a merchant seen at least decisiveCount times whose
// top category has at least decisiveShare of them.
const (
	decisiveCount = 2
	decisiveShare = 0.8
)

// History indexes reviewed transactions by merchant. Lookups take a before
// date and only see transactions dated strictly earlier ("" = no bound), so one
// History can serve a backtest. Safe for concurrent use.
type History struct {
	entries []entry // by date
	// Each index list below is ascending, so also by date.
	byMerchant map[string][]int // by merchantKey of the raw description
	byPayee    map[string][]int // by payeeKey of the payee
	// byPayeeMerchant is by merchantKey of the payee, to compare payees with
	// raw descriptions: payeeKey keeps punctuation and numbers merchantKey drops.
	byPayeeMerchant map[string][]int
	byAccount       map[string][]int
	byFlow          map[flow][]int
	byToken         map[string][]int
}

// flow is one direction of money through a category account.
type flow struct {
	account string
	moneyIn bool
}

type entry struct {
	date        string
	description string
	name        string // what to call the merchant: its payee, or else its key
	account     string
	tokens      int
}

// ReviewedCategory returns the category of a reviewed transaction the History
// can learn from: Cleared, with a clear category posting (see
// rules.CategoryPostingIndex) that isn't an "unknown" placeholder account.
func ReviewedCategory(txn hledger.Transaction) (account string, ok bool) {
	i := rules.CategoryPostingIndex(txn)
	if txn.Status != "Cleared" || i < 0 || isUnknown(txn.Postings[i].Account) {
		return "", false
	}
	return txn.Postings[i].Account, true
}

func isUnknown(account string) bool {
	return strings.Contains(strings.ToLower(account), "unknown")
}

// NewHistory indexes the reviewed transactions in txns and ignores the rest.
func NewHistory(txns []hledger.Transaction) *History {
	h := &History{
		byMerchant:      make(map[string][]int),
		byPayee:         make(map[string][]int),
		byPayeeMerchant: make(map[string][]int),
		byAccount:       make(map[string][]int),
		byFlow:          make(map[flow][]int),
		byToken:         make(map[string][]int),
	}
	reviewed := slices.DeleteFunc(slices.Clone(txns), func(t hledger.Transaction) bool {
		_, ok := ReviewedCategory(t)
		return !ok
	})
	slices.SortStableFunc(reviewed, func(a, b hledger.Transaction) int { return cmp.Compare(a.Date, b.Date) })

	for i, txn := range reviewed {
		account, _ := ReviewedCategory(txn)
		payee, raw := splitDescription(txn)
		merchant, payeeName := merchantKey(raw), payeeKey(payee)
		tokens := tokenSet(merchant, payeeName)
		h.entries = append(h.entries, entry{
			date:        txn.Date,
			description: txn.Description,
			name:        cmp.Or(payee, merchant),
			account:     account,
			tokens:      len(tokens),
		})
		if merchant != "" {
			h.byMerchant[merchant] = append(h.byMerchant[merchant], i)
		}
		if payeeName != "" {
			h.byPayee[payeeName] = append(h.byPayee[payeeName], i)
		}
		if key := merchantKey(payee); key != "" {
			h.byPayeeMerchant[key] = append(h.byPayeeMerchant[key], i)
		}
		h.byAccount[account] = append(h.byAccount[account], i)
		f := flow{account, moneyIn(txn, rules.CategoryPostingIndex(txn))}
		h.byFlow[f] = append(h.byFlow[f], i)
		for tok := range tokens {
			h.byToken[tok] = append(h.byToken[tok], i)
		}
	}
	return h
}

// until returns the part of an index list dated strictly before the bound.
func (h *History) until(list []int, before string) []int {
	if before == "" {
		return list
	}
	return list[:sort.Search(len(list), func(i int) bool { return h.entries[list[i]].date >= before })]
}

// Lookup ranks the categories of past transactions with t's merchant, or with
// its payee if it has one. Only if there are none does it compare t's raw
// description with past payees (see Result.PayeeOnly): a payee is a name someone
// chose, so it says less about which bank lines it stands for.
func (h *History) Lookup(t Target, before string) Result {
	return h.lookup(t, before, nil)
}

// lookup is Lookup as if transactions in the closed accounts didn't exist.
func (h *History) lookup(t Target, before string, closed map[string]bool) Result {
	var past []int
	if key := merchantKey(t.Raw); key != "" {
		past = slices.Clone(h.until(h.byMerchant[key], before))
	}
	if key := payeeKey(t.Payee); key != "" {
		past = append(past, h.until(h.byPayee[key], before)...)
		slices.Sort(past)
		past = slices.Compact(past)
	}
	isClosed := func(i int) bool { return closed[h.entries[i].account] }
	found := len(past) > 0
	past = slices.DeleteFunc(past, isClosed)
	payeeOnly := false
	if len(past) == 0 {
		past = slices.Clone(h.until(h.byPayeeMerchant[merchantKey(t.Raw)], before))
		found = found || len(past) > 0
		past = slices.DeleteFunc(past, isClosed)
		payeeOnly = true
	}
	switch {
	case !found:
		return Result{Reason: "no reviewed transactions from this merchant"}
	case len(past) == 0:
		return Result{Reason: "this merchant was only ever filed under accounts that are now closed"}
	}

	res := Result{Matches: len(past), PayeeOnly: payeeOnly}
	for _, c := range tally(past, func(i int) string { return h.entries[i].account }) {
		res.Guesses = append(res.Guesses, Guess{Account: c.value, Source: SourceHistory, HistoryCount: c.count})
	}
	res.Decisive = len(past) >= decisiveCount &&
		float64(res.Guesses[0].HistoryCount) >= decisiveShare*float64(len(past))
	return res
}

// MostUsed ranks accounts by how many past transactions moved money the same
// way as t, then by most recent use, leaving out unused ones. It ignores the
// merchant: it is the baseline a backtest holds real guesses against, not a tier
// of Suggester.
func (h *History) MostUsed(t Target, accounts []string, before string) []string {
	var used []valueCount
	for _, a := range accounts {
		if past := h.until(h.byFlow[flow{a, t.MoneyIn}], before); len(past) > 0 {
			used = append(used, valueCount{value: a, count: len(past), last: past[len(past)-1]})
		}
	}
	slices.SortFunc(used, compareCounts)
	ranked := make([]string, len(used))
	for i, u := range used {
		ranked[i] = u.value
	}
	return ranked
}

type valueCount struct {
	value string
	count int
	last  int
}

// compareCounts puts the most common first, then the most recent.
func compareCounts(a, b valueCount) int {
	return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(b.last, a.last))
}

// tally counts the values of ascending indexes, most common first, then most
// recent.
func tally(indexes []int, value func(int) string) []valueCount {
	at := make(map[string]int)
	var counts []valueCount
	for _, i := range indexes {
		v := value(i)
		n, ok := at[v]
		if !ok {
			n = len(counts)
			at[v] = n
			counts = append(counts, valueCount{value: v})
		}
		counts[n].count++
		counts[n].last = i
	}
	slices.SortFunc(counts, compareCounts)
	return counts
}

// similarTransaction is a past transaction shown to the model as an example.
type similarTransaction struct {
	Description string `json:"description"`
	Category    string `json:"category"`
	Times       int    `json:"times"` // how often this merchant got this category
}

// similar returns up to limit past transactions that share the most words with
// t, best first, one per merchant and category.
func (h *History) similar(t Target, before string, limit int) []similarTransaction {
	tokens := tokenSet(merchantKey(t.Raw), payeeKey(t.Payee))
	shared := make(map[int]int)
	for tok := range tokens {
		for _, i := range h.until(h.byToken[tok], before) {
			shared[i]++
		}
	}
	type group struct{ name, account string }
	type match struct {
		score float64
		last  int
		times int
	}
	groups := make(map[group]*match)
	for i, n := range shared {
		e := h.entries[i]
		score := float64(n) / float64(len(tokens)+e.tokens-n)
		g := groups[group{e.name, e.account}]
		if g == nil {
			g = &match{last: i}
			groups[group{e.name, e.account}] = g
		}
		g.score = max(g.score, score)
		g.last = max(g.last, i)
		g.times++
	}
	matches := make([]*match, 0, len(groups))
	for _, g := range groups {
		matches = append(matches, g)
	}
	slices.SortFunc(matches, func(a, b *match) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.last, a.last))
	})

	var out []similarTransaction
	for _, m := range matches[:min(limit, len(matches))] {
		e := h.entries[m.last]
		out = append(out, similarTransaction{
			Description: truncate(e.description, maxDescriptionBytes),
			Category:    e.account,
			Times:       m.times,
		})
	}
	return out
}
