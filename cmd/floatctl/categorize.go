package main

import (
	"bufio"
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/brendanv/float/internal/ai"
	"github.com/brendanv/float/internal/categorize"
	"github.com/brendanv/float/internal/hledger"
)

const (
	// abortAfterFailures stops an eval whose first requests all fail: it is
	// almost always a bad key, no credit or a wrong model ID.
	abortAfterFailures = 5
	// smallSegment is when a segment's percentages are too rough to act on.
	smallSegment = 30
)

// decisionOptions lets tests point the eval at a fake Decisions API.
var decisionOptions []ai.Option

func init() {
	register(&Command{
		Group:    "categorize",
		Name:     "eval",
		Synopsis: "Backtest category guesses against reviewed transactions (read-only)",
		Run:      runCategorizeEval,
	})
}

func runCategorizeEval(args []string) error {
	fset := flag.NewFlagSet("categorize eval", flag.ExitOnError)
	n := fset.Int("n", 200, "how many of the newest reviewed transactions to test")
	model := fset.String("model", ai.DefaultDecisionModel, "OpenRouter decision model ID")
	historyOnly := fset.Bool("history-only", false, "test history alone; sends nothing and needs no API key")
	yes := fset.Bool("yes", false, "send requests without asking")
	concurrency := fset.Int("concurrency", 4, "model requests in flight at once")
	fset.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: floatctl categorize eval <data-dir> [--n 200] [--model ID] [--history-only] [--yes] [--concurrency 4]")
		fset.PrintDefaults()
	}
	if len(args) < 1 {
		fset.Usage()
		return fmt.Errorf("missing <data-dir> argument")
	}
	dataDir := args[0]
	if err := fset.Parse(args[1:]); err != nil {
		return err
	}
	if *n < 1 || *concurrency < 1 {
		return fmt.Errorf("--n and --concurrency must be at least 1")
	}
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if !*historyOnly && apiKey == "" {
		return fmt.Errorf("OPENROUTER_API_KEY is not set; set it to test the decision model, or pass --history-only")
	}
	if !*historyOnly && *model == "" {
		return fmt.Errorf("--model must not be empty")
	}

	client, err := newHledgerClient(dataDir)
	if err != nil {
		return err
	}
	set, err := loadEvalSet(context.Background(), client, *n)
	if err != nil {
		return err
	}
	if len(set.targets) == 0 {
		return fmt.Errorf("no reviewed two-posting income or expense transactions to test")
	}
	fmt.Printf("Testing the %d newest reviewed transactions, %s to %s.\n",
		len(set.targets), set.targets[len(set.targets)-1].Date, set.targets[0].Date)

	suggester := &categorize.Suggester{History: set.history, Accounts: set.accounts, Model: *model}
	if !*historyOnly {
		if len(set.accounts) == 0 {
			return fmt.Errorf("no open income or expense accounts for the model to choose from")
		}
		suggester.Decider = ai.NewClient(apiKey, "", decisionOptions...)
		fmt.Printf(`
This sends %d requests to %s through OpenRouter, one per transaction
(sent again once if rate limited or the server fails). Each has:
  - its bank description, amount, date and source account
  - the names of your open income and expense accounts, with example merchants
  - up to %d similar past transactions: description (with payee) and category
Requests ask OpenRouter for providers that don't collect data.

`, len(set.targets), *model, categorize.MaxSimilar)
		if !*yes {
			fmt.Printf("Send %d requests? [y/N]: ", len(set.targets))
			scanner := bufio.NewScanner(os.Stdin)
			scanner.Scan()
			answer := strings.TrimSpace(scanner.Text())
			if answer != "y" && answer != "Y" {
				fmt.Println("aborted")
				return nil
			}
		}
	}

	// Only now, so that Ctrl-C at the prompt just exits.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	items, err := runEval(ctx, suggester, set, *concurrency)
	if err != nil {
		return err
	}
	printEval(os.Stdout, scoreEval(items, !*historyOnly), set)
	return nil
}

// evalSet is what a backtest needs from the journal.
type evalSet struct {
	history  *categorize.History
	accounts []string            // open income and expense accounts
	targets  []categorize.Target // newest first, payees removed
	truths   []string            // the category of each target
	closed   int                 // targets whose category is no longer in accounts
}

func loadEvalSet(ctx context.Context, client *hledger.Client, n int) (*evalSet, error) {
	txns, err := client.Transactions(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch transactions: %w", err)
	}
	nodes, err := client.Accounts(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("fetch accounts: %w", err)
	}
	closedNames, err := client.ClosedAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch closed accounts: %w", err)
	}
	closed := make(map[string]bool)
	for _, name := range closedNames {
		closed[name] = true
	}

	set := &evalSet{
		history:  categorize.NewHistory(txns),
		accounts: categorize.CategoryAccounts(nodes, closed),
	}
	openOrClosed := categorize.CategoryAccounts(nodes, nil)

	slices.SortStableFunc(txns, func(a, b hledger.Transaction) int { return cmp.Compare(b.Date, a.Date) })
	for _, txn := range txns {
		truth, ok := categorize.ReviewedCategory(txn)
		if !ok || !slices.Contains(openOrClosed, truth) {
			continue
		}
		target, ok := categorize.NewTarget(txn)
		// The payee was probably added during or after review, so it would
		// give the answer away.
		target = target.WithoutPayee()
		if !ok || target.Raw == "" {
			continue
		}
		set.targets = append(set.targets, target)
		set.truths = append(set.truths, truth)
		if !slices.Contains(set.accounts, truth) {
			set.closed++
		}
		if len(set.targets) == n {
			break
		}
	}
	return set, nil
}

// runEval guesses every target, showing the suggester only history dated
// strictly before it. The model is asked once per target.
func runEval(ctx context.Context, s *categorize.Suggester, set *evalSet, concurrency int) ([]evalItem, error) {
	items := make([]evalItem, len(set.targets))
	for i, t := range set.targets {
		items[i] = evalItem{
			truth:    set.truths[i],
			mostUsed: s.History.MostUsed(t, set.accounts, t.Date),
			// Includes closed accounts, which Suggest leaves out: they were
			// open at the time.
			history: s.History.Lookup(t, t.Date),
		}
	}
	if s.Decider == nil {
		return items, nil
	}

	var mu sync.Mutex
	done, failed := 0, 0
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)
	for i, t := range set.targets {
		if gctx.Err() != nil {
			break
		}
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			start := time.Now()
			res := s.FromModel(gctx, t, t.Date)
			items[i].latency = time.Since(start)
			items[i].model = res
			if err := gctx.Err(); err != nil {
				return err
			}

			mu.Lock()
			defer mu.Unlock()
			done++
			if res.Err != nil {
				failed++
			}
			if failed == done && failed == min(abortAfterFailures, len(items)) {
				return fmt.Errorf("stopped: the first %d requests all failed, e.g. %w", failed, res.Err)
			}
			if done%50 == 0 {
				fmt.Fprintf(os.Stderr, "%d/%d\n", done, len(items))
			}
			return nil
		})
	}
	err := g.Wait()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("interrupted after %d of %d requests", done, len(items))
	}
	return items, err
}

func printEval(w io.Writer, r evalReport, set *evalSet) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

	p(`
Each transaction was guessed without its category or payee, using only history
dated before it. Rules were not used: they have no creation date, so they could
give the answer away. No guess or a failed request counts as a miss.
`)
	for _, seg := range r.segments {
		p("\n%s (%d)\n", seg.name, seg.n)
		if seg.n == 0 {
			continue
		}
		tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		_, _ = fmt.Fprintln(tw, "  \ttop-1\ttop-3\tcoverage")
		for _, s := range seg.strategies {
			_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", s.name, percent(s.top1, seg.n), percent(s.top3, seg.n), percent(s.covered, seg.n))
		}
		_ = tw.Flush()
	}
	newMerchants := r.segments[len(r.segments)-1]
	p(`
"Most used" ignores the merchant and lists the accounts used most for money
moving the same way. Judge the model by how far its top-3 beats that on new
merchants; history has nothing to go on there, so it always scores 0.
`)
	if newMerchants.n < smallSegment {
		p("CAUTION: only %d new-merchant transactions, too few to judge the model by. Try a larger --n.\n", newMerchants.n)
	}
	p("History was decisive for %d seen merchants, and right for %s of those.\n", r.decisive, percent(r.decisiveRight, r.decisive))
	p("Seen only as a payee, it was as consistent for %d (never preselected), and right for %s of those.\n",
		r.payeeDecisive, percent(r.payeeDecisiveRight, r.payeeDecisive))
	if set.closed > 0 {
		p("%d transactions use a category account that is now closed; the model isn't offered it, so it misses those.\n", set.closed)
	}
	if r.bands == nil {
		return
	}
	p("Preselected by tiered: %d, right for %s of those.\n", r.preselected, percent(r.preselectedRight, r.preselected))

	p("\nModel accuracy by confidence (its top guess, where it made one)\n")
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "  confidence\tguesses\tright")
	for _, b := range r.bands {
		_, _ = fmt.Fprintf(tw, "  %s\t%d\t%s\n", b.label, b.n, percent(b.top1, b.n))
	}
	_ = tw.Flush()

	n := r.segments[0].n
	p("\nChose \"none\":  %s; its other guesses still count above\n", percent(r.noneFits, n))
	p("No answer:     %d%s\n", r.noAnswer, example(r.noAnswerExample))
	p("Failed:        %d%s\n", r.failed, example(r.failedExample))
	if r.truncated > 0 {
		p("Truncated:     %d requests were cut to fit the model\n", r.truncated)
	}
	p("Latency:       p50 %s, p95 %s (failed requests excluded)\n",
		r.latencyP50.Round(time.Millisecond), r.latencyP95.Round(time.Millisecond))
	p("Tokens:        %d in, %d out\n", r.inputTokens, r.outputTokens)
	p("Cost:          $%.4f\n", r.cost)
}

func percent(count, total int) string {
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%% (%d)", 100*float64(count)/float64(total), count)
}

func example(s string) string {
	if s == "" {
		return ""
	}
	return ", e.g. " + s
}
