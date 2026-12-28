package categorize

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/brendanv/float/internal/ai"
)

// Decision models get slower and less accurate above roughly 32 KB of text.
// These limits keep a request well under that: the options take at most
// maxOptionBytes, and everything else a few KB.
const (
	maxOptionBytes      = 20 << 10
	optionOverhead      = 8 // JSON quotes and separators
	maxDescriptionBytes = 200

	maxExamples       = 5
	maxExampleBytes   = 100
	exampleWindowSize = 200 // most recent transactions of an account to draw examples from
)

// MaxSimilar is the most past transactions included in a request as examples.
const MaxSimilar = 8

const noneDescription = "No listed category clearly fits"

// Decider asks a decision model to pick an option. *ai.Client implements it.
type Decider interface {
	DecideChoice(ctx context.Context, model string, state any, q ai.ChoiceQuestion) (*ai.ChoiceAnswer, error)
}

// Candidates returns the options to offer the model: each account in accounts
// that isn't an "unknown" placeholder, described by its usual merchants before
// the given date, then noneKey for "nothing fits". Over the model's limits,
// the least-used accounts are dropped first, then their descriptions.
func (h *History) Candidates(accounts []string, before string) (options []ai.ChoiceOption, noneKey string) {
	type candidate struct {
		account string
		past    []int
	}
	accounts = slices.Clone(accounts)
	slices.Sort(accounts)
	var candidates []candidate
	noneKey = "none"
	for _, a := range slices.Compact(accounts) {
		if a == "" || isUnknown(a) {
			continue
		}
		if a == noneKey {
			// Sorted order means a longer key can't have been passed already.
			noneKey += "_"
		}
		candidates = append(candidates, candidate{a, h.until(h.byAccount[a], before)})
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return cmp.Compare(len(b.past), len(a.past)) })

	size := len(noneKey) + len(noneDescription) + optionOverhead
	for _, c := range candidates[:min(len(candidates), ai.MaxChoiceOptions-1)] {
		size += len(c.account) + optionOverhead
		if size > maxOptionBytes {
			break
		}
		options = append(options, ai.ChoiceOption{Key: c.account})
	}
	for i := range options {
		examples := h.examples(candidates[i].past)
		if size += len(examples); size > maxOptionBytes {
			break
		}
		options[i].Description = examples
	}
	slices.SortFunc(options, func(a, b ai.ChoiceOption) int { return cmp.Compare(a.Key, b.Key) })
	return append(options, ai.ChoiceOption{Key: noneKey, Description: noneDescription}), noneKey
}

// examples lists the most common recent merchants among past transactions.
func (h *History) examples(past []int) string {
	past = past[max(0, len(past)-exampleWindowSize):]
	var names []string
	size := len("e.g. ")
	for _, m := range tally(past, func(i int) string { return h.entries[i].name }) {
		if m.value == "" || size+len(m.value)+2 > maxExampleBytes {
			continue
		}
		size += len(m.value) + 2
		if names = append(names, m.value); len(names) == maxExamples {
			break
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "e.g. " + strings.Join(names, ", ")
}

// modelState is what the model is told about the transaction. Everything in it
// leaves the machine.
type modelState struct {
	Description     string               `json:"description"`
	Payee           string               `json:"payee,omitempty"`
	Amount          string               `json:"amount"`
	Date            string               `json:"date"`
	SourceAccount   string               `json:"source_account,omitempty"`
	SimilarReviewed []similarTransaction `json:"similar_reviewed,omitempty"`
}

func instructions(noneKey string) string {
	return fmt.Sprintf("Which category account does this bank transaction belong to? "+
		"A negative amount is money leaving source_account; a positive amount is money coming in. "+
		"Each option is one of the user's own accounts, with examples of merchants filed there. "+
		"similar_reviewed lists past transactions with the category the user confirmed. "+
		"Choose %q if no listed category clearly fits.", noneKey)
}

// FromModel asks the decision model alone, showing it only history dated
// strictly before the given date ("" = all of it). s.Decider must be set.
func (s *Suggester) FromModel(ctx context.Context, t Target, before string) Result {
	options, noneKey := s.History.Candidates(s.Accounts, before)
	if len(options) < 2 {
		return Result{Reason: "there are no category accounts to choose from"}
	}
	state := modelState{
		Description:     truncate(t.Raw, maxDescriptionBytes),
		Payee:           truncate(t.Payee, maxDescriptionBytes),
		Amount:          t.Amount,
		Date:            t.Date,
		SourceAccount:   t.SourceAccount,
		SimilarReviewed: s.History.similar(t, before, MaxSimilar),
	}
	ans, err := s.Decider.DecideChoice(ctx, s.Model, state, ai.ChoiceQuestion{
		Instructions: instructions(noneKey),
		Options:      options,
	})
	if err != nil {
		// The review page tells failures from ordinary gaps by the word "failed"
		// (isFailure in web/src/lib/focus-card.js).
		return Result{Err: err, Reason: fmt.Sprintf("the decision model failed: %v", err)}
	}

	res := Result{Usage: ans.Usage, Truncated: ans.Truncated}
	if ans.NoAnswer != "" {
		res.Reason = "no answer from the decision model: " + ans.NoAnswer
		return res
	}
	if ans.Choice == noneKey {
		res.NoneFits = true
		res.Reason = "the decision model thinks no category clearly fits"
	}
	for account, p := range ans.Probabilities {
		if account != noneKey && account != ans.Choice && p > 0 {
			res.Guesses = append(res.Guesses, Guess{Account: account, Source: SourceModel, Probability: p})
		}
	}
	if !res.NoneFits {
		p, ok := ans.Probabilities[ans.Choice]
		if !ok {
			p = ans.Confidence
		}
		res.Guesses = append(res.Guesses, Guess{Account: ans.Choice, Source: SourceModel, Probability: p})
	}
	slices.SortFunc(res.Guesses, func(a, b Guess) int {
		return cmp.Or(cmp.Compare(b.Probability, a.Probability), cmp.Compare(a.Account, b.Account))
	})
	return res
}

// truncate shortens s to at most limit bytes without splitting a character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}
