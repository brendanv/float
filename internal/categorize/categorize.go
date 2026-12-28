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

// confidentProbability is the lowest model probability worth preselecting. In
// backtests, guesses at or above it were nearly always right and those below
// it often weren't.
const confidentProbability = 0.9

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

	// PayeeOnly means Matches are transactions whose payee, not bank
	// description, is this merchant. That is weaker evidence: see Confident.
	PayeeOnly bool

	NoneFits  bool // the model thinks no category fits; Guesses still holds its ranking
	Truncated bool // the model didn't see the whole request
	Usage     ai.DecisionUsage

	// Reason explains missing guesses, or a NoneFits.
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
	Accounts []string        // categories the model may pick: open income and expense accounts
	Closed   map[string]bool // accounts history must not suggest
	Decider  Decider         // nil = rules and history only
	Model    string
	Answers  *AnswerCache // reuses model answers; nil = ask every time
}

// Suggest runs the tiers on txn and stops at the first that has a guess. The
// model is only asked about merchants history has never seen: for the others,
// even an indecisive history is as good and sends nothing.
func (s *Suggester) Suggest(ctx context.Context, txn hledger.Transaction) Result {
	t, ok := NewTarget(txn)
	if !ok {
		return Result{Reason: "the transaction has no single category to set (a split or an account transfer)"}
	}
	if r := rules.Match(s.Rules, t.Description, t.SourceAccount); r != nil && r.Account != "" && !isUnknown(r.Account) {
		return Result{Guesses: []Guess{{Account: r.Account, Source: SourceRule, RuleID: r.ID}}}
	}
	history := s.History.lookup(t, "", s.Closed)
	if history.Matches > 0 || s.Decider == nil {
		return history
	}
	return Combine(history, s.askModel(ctx, txn.FID, t))
}

// Combine picks between the history and model results for one transaction the
// way Suggest does: history if it has any match, else the model.
func Combine(history, model Result) Result {
	if history.Matches > 0 {
		return history
	}
	return model
}

// Confident reports whether the first guess is reliable enough to preselect.
// History that only matched past payees isn't, however consistent: the backtest
// had too few of those to tell how often it is right.
func (r Result) Confident() bool {
	if len(r.Guesses) == 0 {
		return false
	}
	switch g := r.Guesses[0]; g.Source {
	case SourceRule:
		return true
	case SourceHistory:
		return r.Decisive && !r.PayeeOnly
	case SourceModel:
		return g.Probability >= confidentProbability && !r.NoneFits
	}
	return false
}

// CategoryAccounts returns the full names of the income and expense accounts
// that aren't in closed. It takes a flat list or a tree of accounts.
func CategoryAccounts(accounts []*hledger.AccountNode, closed map[string]bool) []string {
	var names []string
	for _, a := range accounts {
		if (a.Type == hledger.AccountTypeRevenue || a.Type == hledger.AccountTypeExpense) && !closed[a.FullName] {
			names = append(names, a.FullName)
		}
		names = append(names, CategoryAccounts(a.Children, closed)...)
	}
	return names
}
