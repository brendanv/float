// Package categorize guesses the category account of a transaction from, in
// order: the user's rules, how they categorized the same merchant before, and a
// decision model. Guesses are only ever suggestions; nothing here writes.
package categorize

import (
	"context"
	"strings"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/rules"
)

// Source is the tier a guess came from.
type Source string

const (
	SourceRule    Source = "rule"
	SourceHistory Source = "history"
	SourceModel   Source = "model"
)

// Guess is one suggested category account.
type Guess struct {
	Account      string
	Source       Source
	RuleID       string  // SourceRule only
	HistoryCount int     // SourceHistory only: past transactions with this merchant and account
	Probability  float64 // SourceModel only
}

// Result is the outcome of one tier or of all of them.
type Result struct {
	Guesses []Guess // best first; may be empty

	Matches  int  // reviewed transactions with the same merchant or payee
	Decisive bool // history alone was consistent enough to answer

	NoneFits  bool // the model thinks no category fits; Guesses still holds its ranking
	Truncated bool // the model didn't see the whole request
	Usage     ai.DecisionUsage

	// Reason explains missing guesses. It is also set when the model gave no
	// answer and Guesses fell back to history.
	Reason string
	Err    error // set when the model call failed
}

// Target is a transaction to categorize. It never holds the current category.
type Target struct {
	Description   string // as in the journal; what rules match
	Raw           string // the bank's description, without the payee
	Payee         string // empty if none is set
	Amount        string // change to the source account, so spending is negative
	MoneyIn       bool   // Amount is positive; decided by the first commodity if there are several
	Date          string
	SourceAccount string
}

// NewTarget describes txn, or returns false if it has no clear category posting.
func NewTarget(txn hledger.Transaction) (Target, bool) {
	category := rules.CategoryPostingIndex(txn)
	if category < 0 {
		return Target{}, false
	}
	payee, raw := splitDescription(txn)
	var amounts []string
	for _, a := range txn.Postings[1-category].Amounts {
		amounts = append(amounts, strings.TrimSpace(a.Quantity.Format()+" "+a.Commodity))
	}
	return Target{
		Description:   txn.Description,
		Raw:           raw,
		Payee:         payee,
		Amount:        strings.Join(amounts, ", "),
		MoneyIn:       moneyIn(txn, category),
		Date:          txn.Date,
		SourceAccount: rules.SourceAccount(txn.Postings),
	}, true
}

func moneyIn(txn hledger.Transaction, category int) bool {
	amounts := txn.Postings[1-category].Amounts
	return len(amounts) > 0 && amounts[0].Quantity.DecimalMantissa > 0
}

// WithoutPayee returns t as it looked before anyone set a payee.
func (t Target) WithoutPayee() Target {
	t.Description, t.Payee = t.Raw, ""
	return t
}

func splitDescription(txn hledger.Transaction) (payee, raw string) {
	if txn.Payee == nil {
		return "", txn.Description
	}
	if txn.Note != nil {
		raw = *txn.Note
	}
	return *txn.Payee, raw
}

// Suggester guesses categories. Safe for concurrent use if Decider is.
type Suggester struct {
	Rules    []rules.Rule
	History  *History
	Accounts []string // categories the model may pick: open income and expense accounts
	Decider  Decider  // nil = rules and history only
	Model    string
}

// Suggest runs the tiers on txn and stops at the first that answers. When
// history is inconclusive and the model has no guess, the result is history's
// ranking plus the reason.
func (s *Suggester) Suggest(ctx context.Context, txn hledger.Transaction) Result {
	t, ok := NewTarget(txn)
	if !ok {
		return Result{Reason: "the transaction has no single category to set (a split or an account transfer)"}
	}
	if r := rules.Match(s.Rules, t.Description, t.SourceAccount); r != nil && r.Account != "" && !isUnknown(r.Account) {
		return Result{Guesses: []Guess{{Account: r.Account, Source: SourceRule, RuleID: r.ID}}}
	}
	history := s.History.Lookup(t, "")
	if history.Decisive || s.Decider == nil {
		return history
	}
	return Combine(history, s.FromModel(ctx, t, ""))
}

// Combine merges the history and model results for one transaction: history if
// decisive, else the model, else whatever history has.
func Combine(history, model Result) Result {
	if history.Decisive {
		return history
	}
	model.Matches = history.Matches
	if len(model.Guesses) == 0 {
		model.Guesses = history.Guesses
	}
	return model
}
