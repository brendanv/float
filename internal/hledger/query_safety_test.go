package hledger_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/hledger"
)

// TestQueryTermValidation guards against hledger flag injection: hledger
// accepts flags anywhere in argv, so a query token like --output-file=FILE
// would overwrite files outside the txlock write protocol.
func TestQueryTermValidation(t *testing.T) {
	c := mustClient(t, "simple.journal")
	ctx := t.Context()

	calls := []struct {
		name string
		call func(query ...string) error
	}{
		{"Transactions", func(q ...string) error { _, err := c.Transactions(ctx, q...); return err }},
		{"Balances", func(q ...string) error { _, err := c.Balances(ctx, hledger.BalanceOpts{}, q...); return err }},
		{"BalancesValued", func(q ...string) error {
			_, err := c.BalancesValued(ctx, "now,USD", hledger.BalanceOpts{}, q...)
			return err
		}},
		{"BalancesCost", func(q ...string) error { _, err := c.BalancesCost(ctx, 0, q...); return err }},
		{"Register", func(q ...string) error { _, err := c.Register(ctx, q...); return err }},
		{"Aregister", func(q ...string) error { _, err := c.Aregister(ctx, "assets:checking", q...); return err }},
	}
	unsafeQueries := [][]string{
		{"--output-file=/tmp/clobbered.journal"},
		{"-f", "/etc/hostname"},
		{"expenses", "--rules-file", "x"},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call("expenses"); err != nil {
				t.Errorf("plain query term rejected: %v", err)
			}
			for _, q := range unsafeQueries {
				err := tc.call(q...)
				if !errors.Is(err, hledger.ErrUnsafeQuery) {
					t.Errorf("query %v: error = %v, want ErrUnsafeQuery", q, err)
				}
			}
		})
	}

	t.Run("Aregister_account_positional", func(t *testing.T) {
		_, err := c.Aregister(ctx, "--output-file=/tmp/x")
		if !errors.Is(err, hledger.ErrUnsafeQuery) {
			t.Errorf("error = %v, want ErrUnsafeQuery", err)
		}
	})
}

func TestRunQueryRestrictions(t *testing.T) {
	c := mustClient(t, "simple.journal")
	ctx := t.Context()

	t.Run("allows", func(t *testing.T) {
		// Everything the run_hledger_query tool advertises must keep working.
		// Each produces output on simple.journal; the empty-output commands
		// (accounts/payees/stats on a tiny fixture) are checked separately.
		withOutput := []string{
			"bal",
			"bal expenses -M date:2026 --depth 2",
			"bal assets -V",
			"is -M",
			"bs --pretty",
			"print -O json",
			"print expenses",
			"reg --depth 2",
		}
		for _, args := range withOutput {
			stdout, stderr, _, err := c.RunQuery(ctx, args)
			if err != nil {
				t.Errorf("RunQuery(%q): %v\nstderr: %s", args, err, stderr)
				continue
			}
			if len(stdout) == 0 {
				t.Errorf("RunQuery(%q): empty stdout", args)
			}
		}
		// These are valid read-only commands but may legitimately produce no
		// rows on the fixture (e.g. date:lastmonth is outside its date range);
		// assert only that they are accepted, not rejected.
		for _, args := range []string{
			"accounts",
			"payees",
			"stats",
			"reg acct:checking date:lastmonth",
		} {
			if _, _, _, err := c.RunQuery(ctx, args); err != nil {
				t.Errorf("RunQuery(%q): %v", args, err)
			}
		}
	})

	t.Run("rejects", func(t *testing.T) {
		// Every confirmed blocklist bypass, plus the writing commands and the
		// plain redirect flags the old blocklist already caught. The allowlist
		// rejects abbreviated long flags (hledger accepts --fil for --file),
		// bundled short flags (-MV), and short flags with an attached value
		// (-pthismonth); the separate forms -M -V and -p thismonth are allowed.
		for _, args := range []string{
			// abbreviated --file: loads an arbitrary file, leaking its contents
			// via hledger's error output.
			"print --fil=x",
			"print --fil /etc/passwd",
			"bal --fil=/proc/self/environ",
			// abbreviated / bundled --output-file: arbitrary file WRITE outside txlock.
			"print --output-fil=/tmp/x",
			"print -Eoout",
			"print -xo out",
			// abbreviated --rules-file: CSV rules file → shell command execution.
			"bal --rules=x",
			// fully attacker-controlled output content.
			"print --format '%(account)'",
			// bundled short flags must be passed separately (-M -V).
			"bal -MV",
			// short flag with attached value must be passed separately (-p thismonth).
			"bal -pthismonth",
			// writing subcommands.
			"import statement.csv",
			"rewrite expenses --add-posting 'x  $1'",
			"add",
			// plain redirect flags (the old blocklist caught these too).
			"print --output-file /tmp/x.journal",
			"print -o /tmp/x.journal",
			"bal -f /etc/hostname",
			"print --rules-file evil.rules",
			"",
		} {
			_, _, _, err := c.RunQuery(ctx, args)
			if !errors.Is(err, hledger.ErrUnsafeQuery) {
				t.Errorf("RunQuery(%q): error = %v, want ErrUnsafeQuery", args, err)
			}
		}
	})

	t.Run("error_names_offending_argument", func(t *testing.T) {
		_, _, _, err := c.RunQuery(ctx, "import statement.csv")
		if err == nil || !strings.Contains(err.Error(), "import") {
			t.Errorf("error should name the rejected command, got: %v", err)
		}
	})
}
