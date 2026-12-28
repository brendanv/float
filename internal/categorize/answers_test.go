package categorize

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/hledger"
)

// newShop is an unreviewed purchase from a merchant without history.
func newShop(fid, description string) hledger.Transaction {
	t := unreviewed(txn("2026-02-01", description, "expenses:unknown"))
	t.FID = fid
	return t
}

func coffeeOrGas() ai.ChoiceAnswer {
	return ai.ChoiceAnswer{
		Choice:        "expenses:coffee",
		Probabilities: map[string]float64{"expenses:coffee": 0.75, "expenses:gas": 0.25},
		Usage:         ai.DecisionUsage{InputTokens: 100, OutputTokens: 1, Cost: 0.001},
	}
}

func cachingSuggester(d Decider, limit int) *Suggester {
	return &Suggester{
		History:  NewHistory(nil),
		Accounts: []string{"expenses:coffee", "expenses:gas"},
		Decider:  d,
		Model:    "some/model",
		Answers:  NewAnswerCache(limit),
	}
}

func TestAnswersAreReused(t *testing.T) {
	base := newShop("aa000001", "BLUE BOTTLE")
	pricier := newShop("aa000001", "BLUE BOTTLE")
	pricier.Postings[1].Amounts = []hledger.Amount{usd(-900)}
	filed := newShop("aa000001", "BLUE BOTTLE")
	filed.Postings[0].Account = "expenses:gas"

	tests := []struct {
		name      string
		second    hledger.Transaction
		model     string
		wantCalls int
	}{
		{"same transaction", base, "some/model", 1},
		{"its category doesn't matter", filed, "some/model", 1},
		{"other FID", newShop("aa000002", "BLUE BOTTLE"), "some/model", 2},
		{"other description", newShop("aa000001", "PHILZ"), "some/model", 2},
		{"other amount", pricier, "some/model", 2},
		{"other model", base, "other/model", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDecider{answer: coffeeOrGas()}
			s := cachingSuggester(d, 10)
			first := s.Suggest(t.Context(), base)

			// The cache outlives the Suggester.
			next := *s
			next.Model = tc.model
			second := next.Suggest(t.Context(), tc.second)
			if d.calls != tc.wantCalls {
				t.Errorf("model called %d times, want %d", d.calls, tc.wantCalls)
			}
			if len(first.Guesses) != 2 || !reflect.DeepEqual(first.Guesses, second.Guesses) {
				t.Errorf("got %+v, then %+v", first, second)
			}
			if cached := second.Usage == (ai.DecisionUsage{}); cached != (tc.wantCalls == 1) {
				t.Errorf("Usage = %+v", second.Usage)
			}
		})
	}
}

func TestOnlyAnswersAreCached(t *testing.T) {
	tests := []struct {
		name      string
		decider   *fakeDecider
		wantCalls int
	}{
		{"guesses", &fakeDecider{answer: coffeeOrGas()}, 1},
		{"none fits", &fakeDecider{answer: ai.ChoiceAnswer{Choice: "none"}}, 1},
		{"error", &fakeDecider{err: errors.New("boom")}, 2},
		{"refusal", &fakeDecider{answer: ai.ChoiceAnswer{NoAnswer: "refused"}}, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := cachingSuggester(tc.decider, 10)
			first := s.Suggest(t.Context(), newShop("aa000001", "BLUE BOTTLE"))
			second := s.Suggest(t.Context(), newShop("aa000001", "BLUE BOTTLE"))
			if tc.decider.calls != tc.wantCalls {
				t.Errorf("model called %d times, want %d", tc.decider.calls, tc.wantCalls)
			}
			if first.NoneFits != second.NoneFits || first.Reason != second.Reason {
				t.Errorf("got %+v, then %+v", first, second)
			}
		})
	}
}

func TestAnswerCacheDropsLeastRecentlyUsed(t *testing.T) {
	d := &fakeDecider{answer: coffeeOrGas()}
	s := cachingSuggester(d, 2)
	for i, step := range []struct {
		fid       string
		wantCalls int
	}{
		{"a", 1},
		{"b", 2},
		{"a", 2}, // now b is the oldest
		{"c", 3},
		{"a", 3},
		{"b", 4},
	} {
		s.Suggest(t.Context(), newShop(step.fid, "BLUE BOTTLE"))
		if d.calls != step.wantCalls {
			t.Fatalf("step %d (%s): model called %d times, want %d", i, step.fid, d.calls, step.wantCalls)
		}
	}
	if n := len(s.Answers.entries); n != 2 {
		t.Errorf("cache holds %d answers", n)
	}
}

func TestHistoryBeatsCachedAnswer(t *testing.T) {
	d := &fakeDecider{answer: coffeeOrGas()}
	s := cachingSuggester(d, 10)
	s.Suggest(t.Context(), newShop("aa000001", "BLUE BOTTLE"))

	s.History = NewHistory([]hledger.Transaction{txn("2026-01-15", "BLUE BOTTLE", "expenses:gifts")})
	got := s.Suggest(t.Context(), newShop("aa000001", "BLUE BOTTLE"))
	want := []Guess{{Account: "expenses:gifts", Source: SourceHistory, HistoryCount: 1}}
	if !reflect.DeepEqual(got.Guesses, want) || d.calls != 1 {
		t.Errorf("got %+v after %d calls", got, d.calls)
	}
}

func TestChangedAccountsAskAgain(t *testing.T) {
	for name, accounts := range map[string][]string{
		"renamed": {"expenses:cafes", "expenses:gas"},
		"closed":  {"expenses:gas", "expenses:gifts"},
		"added":   {"expenses:coffee", "expenses:gas", "expenses:gifts"},
	} {
		t.Run(name, func(t *testing.T) {
			d := &fakeDecider{answer: coffeeOrGas()}
			s := cachingSuggester(d, 10)
			target := newShop("aa000001", "BLUE BOTTLE")
			s.Suggest(t.Context(), target)

			s.Accounts = accounts
			d.answer = ai.ChoiceAnswer{Choice: "expenses:gas", Confidence: 0.95}
			for range 2 {
				got := s.Suggest(t.Context(), target)
				if !slices.Equal(accountsOf(got.Guesses), []string{"expenses:gas"}) || d.calls != 2 {
					t.Errorf("got %+v after %d calls", got, d.calls)
				}
			}
		})
	}
}

func TestCachedAnswerCannotBeChanged(t *testing.T) {
	s := cachingSuggester(&fakeDecider{answer: coffeeOrGas()}, 10)
	// The first result went into the cache, the second came out of it.
	for i := range 3 {
		got := s.Suggest(t.Context(), newShop("aa000001", "BLUE BOTTLE"))
		if !slices.Equal(accountsOf(got.Guesses), []string{"expenses:coffee", "expenses:gas"}) {
			t.Fatalf("call %d: got %+v", i+1, got)
		}
		got.Guesses[0].Account = "expenses:changed"
	}
}

type constantDecider ai.ChoiceAnswer

func (d constantDecider) DecideChoice(context.Context, string, any, ai.ChoiceQuestion) (*ai.ChoiceAnswer, error) {
	ans := ai.ChoiceAnswer(d)
	return &ans, nil
}

func TestAnswerCacheConcurrentUse(t *testing.T) {
	s := cachingSuggester(constantDecider(coffeeOrGas()), 3)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			got := s.Suggest(t.Context(), newShop(fmt.Sprint(i%5), "BLUE BOTTLE"))
			if !slices.Equal(accountsOf(got.Guesses), []string{"expenses:coffee", "expenses:gas"}) {
				t.Errorf("got %+v", got)
				return
			}
			got.Guesses[0].Account = "expenses:changed"
		})
	}
	wg.Wait()
	if n := len(s.Answers.entries); n > 3 || n != s.Answers.recent.Len() {
		t.Errorf("cache holds %d answers, %d in order", n, s.Answers.recent.Len())
	}
}

func TestSuggestDoesNotLeak(t *testing.T) {
	d := &fakeDecider{answer: coffeeOrGas()}
	target := newShop("aa000001", "BLUE BOTTLE")
	target.Postings[0].Account = "expenses:hidden-category"
	cachingSuggester(d, 10).Suggest(t.Context(), target)

	sent := d.sent(t)
	if !strings.Contains(sent, "BLUE BOTTLE") {
		t.Errorf("request is missing the description: %s", sent)
	}
	for _, leak := range []string{"hidden-category", "aa000001"} {
		if strings.Contains(sent, leak) {
			t.Errorf("request leaks %q: %s", leak, sent)
		}
	}
}
