package hledger

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/brendanv/float/internal/slogctx"
)

const supportedVersion = "2.0"

// defaultConcurrency bounds how many hledger processes run at once when the
// caller doesn't configure server.hledger_concurrency. Each invocation parses
// the whole journal, so unbounded concurrency thrashes memory/CPU on small
// hardware under a burst of concurrent RPCs.
const defaultConcurrency = 2

// lowPriorityRetryInterval is how often WaitUncontended re-checks for an
// idle semaphore instead of joining its FIFO wait queue.
const lowPriorityRetryInterval = 25 * time.Millisecond

// CommandRunner executes a command and returns its stdout, stderr, and error.
// Inject a stub via NewWithRunner for testing.
type CommandRunner func(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)

// ExecRunner is the default exec-based CommandRunner used by New. Tests can
// wrap it with NewWithRunner to observe real hledger invocations.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err := cmd.Run()
	return stdoutBuf.Bytes(), stderrBuf.Bytes(), err
}

type Client struct {
	bin     string
	journal string
	runner  CommandRunner

	semMu       sync.RWMutex
	sem         *semaphore.Weighted
	invocations atomic.Uint64
}

// New validates the binary exists and the version matches supportedVersion.
// Uses the real exec-based runner.
func New(bin, journal string) (*Client, error) {
	resolvedBin, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("hledger binary not found at %q: %w", bin, err)
	}
	return newClient(resolvedBin, journal, ExecRunner)
}

// NewWithRunner creates a Client using a custom CommandRunner instead of exec.
// bin is passed as-is to the runner (no LookPath). Useful for testing.
func NewWithRunner(bin, journal string, runner CommandRunner) (*Client, error) {
	return newClient(bin, journal, runner)
}

func newClient(bin, journal string, runner CommandRunner) (*Client, error) {
	c := &Client{bin: bin, journal: journal, runner: runner}
	c.sem = semaphore.NewWeighted(defaultConcurrency)

	stdout, _, err := c.run(context.Background(), "--version")
	if err != nil {
		return nil, fmt.Errorf("hledger --version failed: %w", err)
	}

	got, err := parseVersion(string(stdout))
	if err != nil {
		return nil, err
	}

	if got != supportedVersion {
		return nil, fmt.Errorf("unsupported hledger version %q, need %q", got, supportedVersion)
	}

	return c, nil
}

// parseVersion extracts the release version from `hledger --version` output,
// e.g. "2.0" from "hledger 2.0, linux-x86_64\n". Builds made from a git
// checkout (such as upstream's macOS release binaries) append a build suffix,
// "hledger 2.0-g30d558d27-20261201, mac-aarch64"; everything from the first
// "-" is dropped so those count as the same release.
func parseVersion(output string) (string, error) {
	output = strings.TrimSpace(output)
	parts := strings.Fields(output)
	if len(parts) < 2 || parts[0] != "hledger" {
		return "", fmt.Errorf("parseVersion: unexpected output %q", output)
	}
	version := strings.TrimSuffix(parts[1], ",")
	version, _, _ = strings.Cut(version, "-")
	if version == "" {
		return "", fmt.Errorf("parseVersion: unexpected output %q", output)
	}
	return version, nil
}

// SetConcurrency changes the number of hledger processes allowed to run at
// once. Intended to be called once at startup from server.hledger_concurrency;
// n <= 0 is ignored (keeps the current limit).
func (c *Client) SetConcurrency(n int) {
	if n <= 0 {
		return
	}
	c.semMu.Lock()
	defer c.semMu.Unlock()
	c.sem = semaphore.NewWeighted(int64(n))
}

// Invocations returns the cumulative count of hledger processes run by this
// client since construction.
func (c *Client) Invocations() uint64 {
	return c.invocations.Load()
}

// acquire reserves a concurrency slot on the semaphore instance current at
// call time, and returns that instance so the caller releases the same one
// it acquired — SetConcurrency can swap c.sem mid-flight, and releasing on
// whatever c.sem happens to be at release time panics ("released more than
// held") if it has since changed.
func (c *Client) acquire(ctx context.Context) (*semaphore.Weighted, error) {
	c.semMu.RLock()
	sem := c.sem
	c.semMu.RUnlock()

	if err := sem.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	return sem, nil
}

// WaitUncontended blocks until it observes the concurrency semaphore momentarily
// idle, without taking a slot or joining its FIFO wait queue. internal/warm
// uses this to wait politely for a lull before starting a warm load: once
// started, the load itself competes for its own slot at normal priority (via
// acquire), so an interactive request that joins it via singleflight is never
// stuck behind other queued low-priority work.
func (c *Client) WaitUncontended(ctx context.Context) error {
	c.semMu.RLock()
	sem := c.sem
	c.semMu.RUnlock()

	for {
		if sem.TryAcquire(1) {
			sem.Release(1)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lowPriorityRetryInterval):
		}
	}
}

// run executes hledger with args via the configured runner, bounded by the
// client's concurrency semaphore. At slog.LevelDebug it logs the command and
// duration on completion.
func (c *Client) run(ctx context.Context, args ...string) (stdout []byte, stderr []byte, err error) {
	sem, err := c.acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer sem.Release(1)

	c.invocations.Add(1)
	start := time.Now()
	stdout, stderr, err = c.runner(ctx, c.bin, args...)
	slogctx.FromContext(ctx).Debug("hledger",
		"args", args,
		"duration_ms", time.Since(start).Milliseconds(),
		slog.Bool("ok", err == nil),
	)
	return
}

// cmdError wraps a runner error with the full command line and any stderr output,
// so callers can see exactly what hledger invocation failed and why.
func cmdError(bin string, args []string, stderr []byte, err error) error {
	cmd := bin
	if len(args) > 0 {
		cmd += " " + strings.Join(args, " ")
	}
	se := strings.TrimSpace(string(stderr))
	if se != "" {
		return fmt.Errorf("%w\ncommand: %s\nstderr: %s", err, cmd, se)
	}
	return fmt.Errorf("%w\ncommand: %s", err, cmd)
}

// ErrUnsafeQuery is returned when user-supplied query terms or raw query
// arguments could redirect hledger's input/output files or invoke a command
// that writes, which would bypass the txlock snapshot/check/revert protocol.
var ErrUnsafeQuery = errors.New("hledger: unsafe query argument")

// validateQueryTerms rejects tokens that hledger would parse as command-line
// flags rather than query terms. hledger accepts flags anywhere in argv, so a
// user-supplied query token like --output-file=FILE would otherwise overwrite
// arbitrary files outside the write protocol. No valid hledger query term
// starts with '-' (negation is expressed as not:).
func validateQueryTerms(query []string) error {
	for _, q := range query {
		if strings.HasPrefix(q, "-") {
			return fmt.Errorf("%w: query term %q must not start with '-'", ErrUnsafeQuery, q)
		}
	}
	return nil
}

// runQueryAllowedCommands lists the read-only hledger subcommands permitted
// through RunQuery, which executes client-supplied arguments. Commands that
// write to journal files (add, import, rewrite, ...) must go through the
// typed mutation paths so txlock can snapshot/check/revert.
var runQueryAllowedCommands = map[string]bool{
	"accounts": true, "activity": true,
	"areg": true, "aregister": true,
	"b": true, "bal": true, "balance": true,
	"bs": true, "balancesheet": true,
	"bse": true, "balancesheetequity": true,
	"cf": true, "cashflow": true,
	"check": true, "codes": true, "commodities": true,
	"descriptions": true, "files": true, "holdings": true,
	"is": true, "incomestatement": true,
	"notes": true, "payees": true, "prices": true, "print": true,
	"r": true, "reg": true, "register": true,
	"roi": true, "stats": true, "tags": true,
}

// safeRunQueryFlags is the allowlist of flags RunQuery accepts after the
// subcommand, enumerated by CANONICAL spelling: each long form plus its common
// short alias. Every entry is a read-only, report-shaping flag; NONE can select
// hledger's input, output, rules, or format files.
//
// This is deliberately an allowlist rather than a blocklist of dangerous flags.
// hledger accepts any unambiguous abbreviation of a long flag (--fil for --file,
// --output-fil for --output-file, --rules for --rules-file) and bundles short
// flags (-Eo FILE), so there is no finite set of dangerous spellings to block.
// Validating against known-good flags instead means any unrecognized '-'-token
// is rejected before it ever reaches hledger.
//
// Keep this set in sync with the pinned hledger version (supportedVersion); it
// was built from `hledger --help` and the per-command help of the allowed
// commands for hledger 2.0.
var safeRunQueryFlags = map[string]bool{
	// Reporting period / interval.
	"--begin": true, "-b": true,
	"--end": true, "-e": true,
	"--period": true, "-p": true,
	"--daily": true, "-D": true,
	"--weekly": true, "-W": true,
	"--monthly": true, "-M": true,
	"--quarterly": true, "-Q": true,
	"--yearly": true, "-Y": true,
	"--date2": true,
	// Valuation / cost.
	"--value": true,
	"--cost":  true, "-B": true,
	"--market": true, "-V": true,
	"--exchange": true, "-X": true,
	"--infer-market-prices": true,
	"--historical":          true, "-H": true,
	// Posting status / kind filters.
	"--real": true, "-R": true,
	"--cleared": true, "-C": true,
	"--pending": true, "-P": true,
	"--unmarked": true, "-U": true,
	"--empty": true, "-E": true,
	"--related": true, "-r": true,
	// Account depth / grouping / layout.
	"--depth": true,
	"--pivot": true,
	"--tree":  true, "-t": true,
	"--flat": true, "-l": true,
	"--no-elide": true,
	"--layout":   true,
	// Report columns / amount shaping.
	"--no-total": true, "-N": true,
	"--average": true, "-A": true,
	"--row-total": true, "-T": true,
	"--sort-amount": true, "-S": true,
	"--percent": true, "-%": true,
	"--invert":        true,
	"--transpose":     true,
	"--pretty":        true,
	"--output-format": true, "-O": true,
}

// isUnsafeRunQueryArg reports whether a RunQuery token that starts with '-' is
// NOT on the report-shaping allowlist and must be rejected. A token that does
// not start with '-' is a query term / positional and is always allowed here.
//
// For a '-'-token, any "=value" suffix is stripped and the remaining flag name
// must match an allowlisted spelling EXACTLY. This rejects bundled short flags
// (-MV — pass -M -V separately) and short flags with an attached value
// (-pthismonth — pass -p thismonth separately), because neither matches a single
// allowlisted entry. It also rejects every abbreviated long flag (--fil, --rules,
// --output-fil) and every input/output/rules/format flag.
func isUnsafeRunQueryArg(a string) bool {
	if !strings.HasPrefix(a, "-") {
		return false
	}
	name, _, _ := strings.Cut(a, "=")
	return !safeRunQueryFlags[name]
}

// RunRaw executes hledger with arbitrary args and returns stdout, stderr, and
// any error. The full command line is included in the returned cmdLine string
// for display purposes. This is an escape hatch for debugging — prefer the
// typed methods (Balances, Register, etc.) for production code.
func (c *Client) RunRaw(ctx context.Context, args ...string) (stdout, stderr []byte, cmdLine string, err error) {
	cmdLine = c.bin
	if len(args) > 0 {
		cmdLine += " " + strings.Join(args, " ")
	}
	stdout, stderr, err = c.run(ctx, args...)
	return
}

// RunQuery runs hledger with the given shell-like argument string, automatically
// prepending -f <journal>. The argsStr should look like "bal --depth 2 assets"
// without the hledger binary name or the journal flag. Both single- and double-
// quoted tokens are supported. Returns raw stdout, stderr, the full command line
// for display, and the exit error (nil on success).
func (c *Client) RunQuery(ctx context.Context, argsStr string) (stdout, stderr []byte, cmdLine string, err error) {
	userArgs, splitErr := shellSplit(strings.TrimSpace(argsStr))
	if splitErr != nil {
		return nil, nil, "", splitErr
	}
	if len(userArgs) == 0 {
		return nil, nil, "", fmt.Errorf("%w: empty command", ErrUnsafeQuery)
	}
	if !runQueryAllowedCommands[userArgs[0]] {
		return nil, nil, "", fmt.Errorf("%w: %q is not an allowed read-only command", ErrUnsafeQuery, userArgs[0])
	}
	for _, a := range userArgs[1:] {
		if isUnsafeRunQueryArg(a) {
			return nil, nil, "", fmt.Errorf("%w: argument %q is not an allowed read-only report flag", ErrUnsafeQuery, a)
		}
	}
	args := append([]string{"-f", c.journal}, userArgs...)
	cmdLine = c.bin + " " + strings.Join(args, " ")
	stdout, stderr, err = c.run(ctx, args...)
	return
}

// shellSplit splits a string into tokens using shell-like quoting rules.
// Single- and double-quoted regions are treated as single tokens; whitespace
// outside quotes acts as a delimiter. Escape sequences are not supported.
func shellSplit(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t' || c == '\n') && !inSingle && !inDouble:
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unclosed quote in args")
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args, nil
}

// Version returns the hledger version string.
func (c *Client) Version(ctx context.Context) (string, error) {
	stdout, _, err := c.run(ctx, "--version")
	if err != nil {
		return "", err
	}
	return parseVersion(string(stdout))
}

// Check runs `hledger check -f <journal>`.
// Returns nil on exit 0. Returns *CheckError (with full stderr) on exit non-0.
func (c *Client) Check(ctx context.Context) error {
	_, stderr, err := c.run(ctx, "check", "--infer-costs", "-f", c.journal)
	if err != nil {
		return &CheckError{Output: string(stderr)}
	}
	return nil
}

// BalanceOpts shapes a `hledger bal` report.
type BalanceOpts struct {
	// Depth adds --depth N; 0 omits the flag.
	Depth int
	// Tree adds --tree: parent accounts are included with inclusive totals,
	// DisplayName is the leaf segment and Indent the tree depth.
	Tree bool
}

func (o BalanceOpts) args() []string {
	var args []string
	if o.Depth > 0 {
		args = append(args, "--depth", fmt.Sprintf("%d", o.Depth))
	}
	if o.Tree {
		args = append(args, "--tree")
	}
	return args
}

// Balances runs `hledger bal -O json -f <journal> [--depth N] [--tree] [query...]`.
func (c *Client) Balances(ctx context.Context, opts BalanceOpts, query ...string) (*BalanceReport, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}
	args := []string{"bal", "-O", "json", "-f", c.journal}
	args = append(args, opts.args()...)
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bal: %w", err))
	}

	return parseBalanceReport(stdout)
}

// BalancesValued runs `hledger bal -O json --infer-market-prices --value=<valueSpec>
// -f <journal> [--depth N] [--tree] [query...]`. valueSpec is the argument to --value,
// e.g. "now,USD" or "end,USD". hledger converts each commodity to the target currency
// using P directives from the journal; amounts without a matching price are left unconverted.
func (c *Client) BalancesValued(ctx context.Context, valueSpec string, opts BalanceOpts, query ...string) (*BalanceReport, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}
	args := []string{"bal", "-O", "json", "-f", c.journal, "--infer-market-prices", "--value=" + valueSpec}
	args = append(args, opts.args()...)
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bal --value: %w", err))
	}

	return parseBalanceReport(stdout)
}

// BalancesCost runs `hledger bal -B -O json -f <journal> [query...]`.
// -B converts commodity amounts to their recorded purchase cost in base currency.
// Accounts that lack cost annotations are returned in the original commodity.
// depth 0 = no --depth flag.
func (c *Client) BalancesCost(ctx context.Context, depth int, query ...string) (*BalanceReport, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}
	args := []string{"bal", "-B", "-O", "json", "-f", c.journal}
	if depth > 0 {
		args = append(args, "--depth", fmt.Sprintf("%d", depth))
	}
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bal -B: %w", err))
	}

	return parseBalanceReport(stdout)
}

// PortfolioTimeseries runs `hledger bs --monthly --historical --layout=bare
// --infer-market-prices --value=end,USD -O json -f <journal> [accounts...] [date:begin..]`
// for the given investment account names (not prefixes — pass leaf account names that hold
// non-currency commodities so that pure-cash accounts are excluded from the total).
// accounts must be non-empty; begin is an optional "YYYY-MM-DD" string.
func (c *Client) PortfolioTimeseries(ctx context.Context, accounts []string, begin string) (*BalanceSheetTimeseries, error) {
	args := []string{
		"bs", "-O", "json", "-f", c.journal,
		"--monthly", "--historical", "--layout=bare",
		"--infer-market-prices", "--value=end,USD",
	}
	args = append(args, accounts...)
	if begin != "" {
		args = append(args, "date:"+begin+"..")
	}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bs (portfolio): %w", err))
	}

	return parseBalanceSheetTimeseries(stdout, false)
}

// PortfolioCostBasisTimeseries runs `hledger bs --monthly --historical --layout=bare
// --cost -O json -f <journal> [accounts...] [date:begin..]`
// using --cost to convert each posting at its transaction cost annotation (@@),
// giving the historical cost basis of the portfolio.
// accounts must be non-empty; begin is an optional "YYYY-MM-DD" string.
func (c *Client) PortfolioCostBasisTimeseries(ctx context.Context, accounts []string, begin string) (*BalanceSheetTimeseries, error) {
	args := []string{
		"bs", "-O", "json", "-f", c.journal,
		"--monthly", "--historical", "--layout=bare",
		"--cost",
	}
	args = append(args, accounts...)
	if begin != "" {
		args = append(args, "date:"+begin+"..")
	}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bs (cost basis): %w", err))
	}

	return parseBalanceSheetTimeseries(stdout, false)
}

// BalanceSheetTimeseries runs `hledger bs --monthly --historical --layout=bare
// --infer-market-prices --value=end,USD -O json -f <journal> [date:begin..end]`
// and returns per-period asset and liability totals.
// begin and end are optional "YYYY-MM-DD" strings; pass "" to omit.
func (c *Client) BalanceSheetTimeseries(ctx context.Context, begin, end string) (*BalanceSheetTimeseries, error) {
	args := []string{
		"bs", "-O", "json", "-f", c.journal,
		"--monthly", "--historical", "--layout=bare",
		"--infer-market-prices", "--value=end,USD",
	}
	if begin != "" || end != "" {
		args = append(args, "date:"+begin+".."+end)
	}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bs: %w", err))
	}

	return parseBalanceSheetTimeseries(stdout, false)
}

// ErrInvalidRange is returned for a report range that isn't a pair of optional
// "YYYY-MM-DD" dates with begin before end.
var ErrInvalidRange = errors.New("hledger: invalid report range")

// ValidateRange checks the begin and end dates of a report. Either may be "".
func ValidateRange(begin, end string) error {
	for _, d := range []string{begin, end} {
		if d == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			return fmt.Errorf("%w: %q is not a YYYY-MM-DD date", ErrInvalidRange, d)
		}
	}
	if begin != "" && end != "" && begin >= end {
		return fmt.Errorf("%w: begin %s must be before end %s", ErrInvalidRange, begin, end)
	}
	return nil
}

var intervalFlags = map[Interval]string{
	IntervalDay:   "--daily",
	IntervalWeek:  "--weekly",
	IntervalMonth: "--monthly",
}

// NetWorthBreakdown returns net worth per period, broken down by account kind,
// and liquid net worth. It runs two reports:
//
//	hledger bs  --pivot float-kind             <flags>
//	hledger bal --pivot float-liquid -E type:AL <flags>
//
// where flags are --daily, --weekly or --monthly, --historical --layout=bare
// --infer-market-prices --value=end,USD -O json and date:begin..end. Pivoting
// only regroups the rows: section totals and net worth are the same as
// BalanceSheetTimeseries'. -E keeps the liquid row when it is zero throughout.
//
// begin and end are optional "YYYY-MM-DD" strings; without them the report
// covers the journal's transactions and prices. end is exclusive, but a period
// that contains it is reported in full. Weekly periods start on begin's
// weekday.
func (c *Client) NetWorthBreakdown(ctx context.Context, begin, end string, interval Interval) (*NetWorthBreakdown, error) {
	if err := ValidateRange(begin, end); err != nil {
		return nil, err
	}
	intervalFlag, ok := intervalFlags[interval]
	if !ok {
		return nil, fmt.Errorf("hledger: unknown report interval %q", interval)
	}
	run := func(ctx context.Context, args ...string) ([]byte, error) {
		args = append(args, "-O", "json", "-f", c.journal,
			intervalFlag, "--historical", "--layout=bare",
			"--infer-market-prices", "--value=end,USD",
		)
		if begin != "" || end != "" {
			args = append(args, "date:"+begin+".."+end)
		}
		stdout, stderr, err := c.run(ctx, args...)
		if err != nil {
			return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger %s --pivot: %w", args[0], err))
		}
		return stdout, nil
	}

	var sheet *BalanceSheetTimeseries
	var liquid map[string][]Amount
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		out, err := run(gctx, "bs", "--pivot", KindAccountTag)
		if err != nil {
			return err
		}
		sheet, err = parseBalanceSheetTimeseries(out, true)
		return err
	})
	g.Go(func() error {
		out, err := run(gctx, "bal", "--pivot", LiquidAccountTag, "-E", "type:AL")
		if err != nil {
			return err
		}
		liquid, err = parsePeriodicRow(out, LiquidYes)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	b := &NetWorthBreakdown{BalanceSheetTimeseries: *sheet}
	if liquid != nil {
		b.Liquid = make([][]Amount, len(b.Periods))
		for i, start := range b.Periods {
			b.Liquid[i] = liquid[start]
		}
	}
	return b, nil
}

// IncomeStatementTimeseries runs `hledger is --monthly --tree -O json -f <journal>
// [date:begin..end]` and returns per-account revenue and expense amounts
// grouped by monthly period. --tree includes parent account rows with
// aggregated amounts.
// begin and end are optional "YYYY-MM-DD" strings; pass "" to omit.
func (c *Client) IncomeStatementTimeseries(ctx context.Context, begin, end string) (*IncomeStatementTimeseries, error) {
	args := []string{"is", "-O", "json", "-f", c.journal, "--monthly", "--tree"}
	if begin != "" || end != "" {
		args = append(args, "date:"+begin+".."+end)
	}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger is: %w", err))
	}

	return parseIncomeStatementTimeseries(stdout)
}

// Register runs `hledger reg -O json -f <journal> [query...]`.
// Returns flat RegisterRows (one per posting).
func (c *Client) Register(ctx context.Context, query ...string) ([]RegisterRow, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}
	args := []string{"reg", "-O", "json", "-f", c.journal}
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger reg: %w", err))
	}

	return parseRegisterRows(stdout)
}

// Aregister runs `hledger areg -O json -f <journal> <account> [query...]`.
// Returns one row per transaction touching the focused account, with a signed
// change amount and running balance pre-computed by hledger.
func (c *Client) Aregister(ctx context.Context, account string, query ...string) ([]AregisterRow, error) {
	// account is a positional query term too — validate it alongside query.
	if err := validateQueryTerms(append([]string{account}, query...)); err != nil {
		return nil, err
	}
	args := []string{"areg", "-O", "json", "-f", c.journal, account}
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger areg: %w", err))
	}

	return parseAregisterRows(stdout)
}

// Accounts runs `hledger accounts --types [--tree] -f <journal>`.
// tree=true: returns populated tree. tree=false: flat list with no children.
func (c *Client) Accounts(ctx context.Context, tree bool) ([]*AccountNode, error) {
	args := []string{"accounts", "--types", "-f", c.journal}
	if tree {
		args = append(args, "--tree")
	}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger accounts: %w", err))
	}

	if tree {
		return parseAccountsTree(string(stdout))
	}
	return parseAccountsFlat(string(stdout))
}

// accountNames runs `hledger accounts -f <journal> <extra...>` and returns
// one account name per non-empty output line.
func (c *Client) accountNames(ctx context.Context, extra ...string) ([]string, error) {
	args := append([]string{"accounts", "-f", c.journal}, extra...)
	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger accounts %s: %w", strings.Join(extra, " "), err))
	}
	var names []string
	for _, line := range strings.Split(string(stdout), "\n") {
		if n := strings.TrimSpace(line); n != "" {
			names = append(names, n)
		}
	}
	return names, nil
}

// UnusedAccounts runs `hledger accounts --unused`.
// Returns declared account names that have no postings referencing them.
func (c *Client) UnusedAccounts(ctx context.Context) ([]string, error) {
	return c.accountNames(ctx, "--unused")
}

// ClosedAccounts runs `hledger accounts tag:float-closed`.
// Returns every account marked closed, including sub-accounts that inherit the
// tag from a closed parent.
func (c *Client) ClosedAccounts(ctx context.Context) ([]string, error) {
	return c.accountNames(ctx, "tag:"+ClosedAccountTag)
}

// UndeclaredAccounts runs `hledger accounts --undeclared`.
// Returns account names used in transactions but not declared with an `account` directive.
// Returns an empty slice if all accounts are declared.
func (c *Client) UndeclaredAccounts(ctx context.Context) ([]string, error) {
	return c.accountNames(ctx, "--undeclared")
}

// Tags runs `hledger tags -f <journal>` and returns the list of tag names in use,
// excluding hledger's internal `_`-prefixed tags.
func (c *Client) Tags(ctx context.Context) ([]string, error) {
	args := []string{"tags", "-f", c.journal}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger tags: %w", err))
	}

	return parseTags(stdout), nil
}

// Payees runs `hledger payees -f <journal> desc:.*[|].*` and returns the list
// of unique payees. The desc:.*[|].* filter restricts output to transactions
// whose description contains a "|" separator, so bare descriptions without an
// explicit payee don't appear in the payees list.
func (c *Client) Payees(ctx context.Context) ([]string, error) {
	args := []string{"payees", "-f", c.journal, `desc:.*[|].*`}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger payees: %w", err))
	}

	return parsePayees(stdout), nil
}

// PrintText runs `hledger print --infer-costs --ignore-assertions --ignore-lots
// -f <journalFile>` and returns the plain-text output. Used to
// normalize/canonicalize transaction text before appending to real journal
// files. Balance assertions and lot tracking are skipped because the temp file
// contains only the draft transaction, not the full journal history (a lot
// sale has no acquisition to draw from, and lot tracking would add inferred
// cost bases and gain postings); the full journal check happens at txlock
// commit time.
func (c *Client) PrintText(ctx context.Context, journalFile string) (string, error) {
	printArgs := []string{"print", "--infer-costs", "--ignore-assertions", "--ignore-lots", "-f", journalFile}
	stdout, stderr, err := c.run(ctx, printArgs...)
	if err != nil {
		return "", cmdError(c.bin, printArgs, stderr, fmt.Errorf("hledger print: %w", err))
	}
	return string(stdout), nil
}

// PrintJournal runs `hledger print -f <journal>` and returns the flattened
// journal in hledger's plain-text journal format, with all `include`d files
// (accounts.journal, prices.journal, monthly transaction files) inlined into
// a single document.
func (c *Client) PrintJournal(ctx context.Context) (string, error) {
	args := []string{"print", "-f", c.journal}
	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return "", cmdError(c.bin, args, stderr, fmt.Errorf("hledger print: %w", err))
	}
	return string(stdout), nil
}

// Transactions runs `hledger print -O json -f <journal> [query...]`.
// Returns parsed transactions.
func (c *Client) Transactions(ctx context.Context, query ...string) ([]Transaction, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}
	args := []string{"print", "-O", "json", "-f", c.journal}
	args = append(args, query...)

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger print: %w", err))
	}

	return parseTransactions(stdout)
}

// PrintCSV runs `hledger print -O json --rules-file <rulesFile> -f <csvFile>`.
// Used for import preview — no journal file is needed/written.
func (c *Client) PrintCSV(ctx context.Context, csvFile, rulesFile string) ([]Transaction, error) {
	args := []string{"print", "--infer-costs", "-O", "json", "--rules-file", rulesFile, "-f", csvFile}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger print csv: %w", err))
	}

	return parseTransactions(stdout)
}

// ParseJournalFile runs `hledger print --infer-costs --ignore-assertions
// --ignore-lots -O json -f <journalFile>` on a standalone journal file (e.g. a
// temp file of draft transactions) and returns the parsed transactions with
// amounts hledger inferred filled in. Balance assertions and lot tracking are
// skipped because the file is not the full journal.
func (c *Client) ParseJournalFile(ctx context.Context, journalFile string) ([]Transaction, error) {
	args := []string{"print", "--infer-costs", "--ignore-assertions", "--ignore-lots", "-O", "json", "-f", journalFile}

	stdout, stderr, err := c.run(ctx, args...)
	if err != nil {
		return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger print: %w", err))
	}

	return parseTransactions(stdout)
}

func (c *Client) Lots(ctx context.Context, query ...string) ([]LotRow, error) {
	if err := validateQueryTerms(query); err != nil {
		return nil, err
	}

	run := func(extra ...string) (*BalanceReport, error) {
		args := append([]string{"bal", "--lots"}, extra...)
		args = append(args, "-N", "-O", "json", "-f", c.journal)
		args = append(args, query...)
		stdout, stderr, err := c.run(ctx, args...)
		if err != nil {
			return nil, cmdError(c.bin, args, stderr, fmt.Errorf("hledger bal --lots: %w", err))
		}
		return parseBalanceReport(stdout)
	}

	units, err := run()
	if err != nil {
		return nil, err
	}
	costs, err := run("-B")
	if err != nil {
		return nil, err
	}

	totalByAccount := make(map[string][]Amount, len(costs.Rows))
	for _, row := range costs.Rows {
		totalByAccount[row.FullName] = sumAmounts(row.Amounts)
	}

	lots := make([]LotRow, 0, len(units.Rows))
	for _, row := range units.Rows {
		base, date, label, ok := parseLotAccount(row.FullName)
		if !ok {
			continue
		}
		net := sumAmounts(row.Amounts)
		if len(net) == 0 {
			continue
		}
		lot := LotRow{
			Account:   base,
			LotName:   row.FullName[len(base)+1:],
			Date:      date,
			Label:     label,
			Units:     net[0],
			TotalCost: totalByAccount[row.FullName],
		}
		if cb := lot.Units.CostBasis; cb != nil {
			lot.UnitCost = cb.Cost
		}
		lots = append(lots, lot)
	}
	return lots, nil
}

func sumAmounts(amounts []Amount) []Amount {
	var out []Amount
	index := map[string]int{}
	for _, a := range amounts {
		i, ok := index[a.Commodity]
		if !ok {
			index[a.Commodity] = len(out)
			out = append(out, a)
			continue
		}
		out[i].Quantity = out[i].Quantity.Add(a.Quantity)
	}
	return out
}
