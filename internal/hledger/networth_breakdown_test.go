package hledger_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/hledger"
)

// periodAmounts renders amounts per period as "QTY COMMODITY, ...".
func periodAmounts(perPeriod [][]hledger.Amount) []string {
	out := make([]string, len(perPeriod))
	for i, amts := range perPeriod {
		var parts []string
		for _, a := range amts {
			parts = append(parts, a.Quantity.Format()+" "+a.Commodity)
		}
		out[i] = strings.Join(parts, ", ")
	}
	return out
}

func journalClient(t *testing.T, text string) *hledger.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.journal")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := hledger.New("hledger", path)
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	return c
}

func TestNetWorthBreakdown(t *testing.T) {
	c := mustClient(t, "kinds.journal")
	b, err := c.NetWorthBreakdown(t.Context(), "", "", hledger.IntervalMonth)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2026-01-01", "2026-02-01", "2026-03-01", "2026-04-01"}; !reflect.DeepEqual(b.Periods, want) {
		t.Fatalf("Periods = %v, want %v", b.Periods, want)
	}
	if want := []string{"2026-02-01", "2026-03-01", "2026-04-01", "2026-05-01"}; !reflect.DeepEqual(b.PeriodEnds, want) {
		t.Errorf("PeriodEnds = %v, want %v", b.PeriodEnds, want)
	}

	got := map[string][]string{"net": periodAmounts(b.NetWorth), "liquid": periodAmounts(b.Liquid)}
	for _, sub := range b.Subreports {
		got[sub.Name] = periodAmounts(sub.Totals)
		for _, r := range sub.Rows {
			got[sub.Name+"/"+r.Name] = periodAmounts(r.Amounts)
		}
	}
	want := map[string][]string{
		// The CD is cash, and overrides the liquidity it would inherit.
		"Assets/cash":        {"800 USD", "690 USD", "690 USD", "690 USD"},
		"Assets/real-estate": {"9000 USD", "9000 USD", "9000 USD", "9000 USD"},
		// A colon in a value nests pivoted accounts; each still has its own row.
		"Assets/toys:boat":  {"40 USD", "40 USD", "40 USD", "40 USD"},
		"Assets/toys:kayak": {"5 USD", "5 USD", "5 USD", "5 USD"},
		// XYZ has no price.
		"Assets/": {"200 USD, 3 XYZ", "220 USD, 3 XYZ", "220 USD, 3 XYZ", "220 USD, 3 XYZ"},
		"Assets":  {"10045 USD, 3 XYZ", "9955 USD, 3 XYZ", "9955 USD, 3 XYZ", "9955 USD, 3 XYZ"},
		// Positive when owed, negative when overpaid.
		"Liabilities/credit-card": {"50 USD", "-60 USD", "-60 USD", "-60 USD"},
		"Liabilities/cash":        {"1 USD", "1 USD", "1 USD", "1 USD"},
		"Liabilities/":            {"7000 USD", "7000 USD", "7000 USD", "7000 USD"},
		"Liabilities":             {"7051 USD", "6941 USD", "6941 USD", "6941 USD"},
		"net":                     {"2994 USD, 3 XYZ", "3014 USD, 3 XYZ", "3014 USD, 3 XYZ", "3014 USD, 3 XYZ"},
		// Checking less the card. Not the CD, nor the boat's "yes:really".
		"liquid": {"450 USD", "450 USD", "450 USD", "60 USD"},
	}
	for k, w := range want {
		if !reflect.DeepEqual(got[k], w) {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
		delete(got, k)
	}
	if len(got) > 0 {
		t.Errorf("unexpected rows: %v", got)
	}
}

// TestNetWorthBreakdownTotalsMatchBalanceSheet checks that pivoting doesn't
// change the totals.
func TestNetWorthBreakdownTotalsMatchBalanceSheet(t *testing.T) {
	for _, journal := range []string{"kinds.journal", "investments.journal", "closed.journal", "lots.journal", "includes/main.journal", "empty.journal"} {
		for _, r := range [][2]string{{"", ""}, {"2026-02-01", ""}, {"2026-01-10", "2026-04-15"}} {
			t.Run(journal+" "+r[0]+".."+r[1], func(t *testing.T) {
				t.Parallel()
				c := mustClient(t, journal)
				b, err := c.NetWorthBreakdown(t.Context(), r[0], r[1], hledger.IntervalMonth)
				if err != nil {
					t.Fatal(err)
				}
				plain, err := c.BalanceSheetTimeseries(t.Context(), r[0], r[1])
				if err != nil {
					t.Fatal(err)
				}
				for i := range b.Subreports {
					b.Subreports[i].Rows = nil
				}
				if !reflect.DeepEqual(b.BalanceSheetTimeseries, *plain) {
					t.Errorf("pivoted = %+v\nplain   = %+v", b.BalanceSheetTimeseries, *plain)
				}
			})
		}
	}
}

func TestNetWorthBreakdownPeriods(t *testing.T) {
	c := mustClient(t, "kinds.journal")
	tests := []struct {
		name               string
		begin, end         string
		interval           hledger.Interval
		n                  int
		lastStart, lastEnd string
	}{
		{"daily is exact", "2026-10-01", "2026-12-29", hledger.IntervalDay, 89, "2026-12-28", "2026-12-29"},
		{"weekly counts from begin", "2026-12-01", "2026-12-29", hledger.IntervalWeek, 4, "2026-12-22", "2026-12-29"},
		{"partial week is extended", "2026-12-02", "2026-12-29", hledger.IntervalWeek, 4, "2026-12-23", "2026-12-30"},
		{"partial month is extended", "2026-11-01", "2026-12-29", hledger.IntervalMonth, 2, "2026-12-01", "2027-01-01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := c.NetWorthBreakdown(t.Context(), tt.begin, tt.end, tt.interval)
			if err != nil {
				t.Fatal(err)
			}
			last := len(b.Periods) - 1
			if len(b.Periods) != tt.n || b.Periods[0] != tt.begin || b.Periods[last] != tt.lastStart || b.PeriodEnds[last] != tt.lastEnd {
				t.Errorf("%d periods, %s to %s..%s; want %d, %s to %s..%s",
					len(b.Periods), b.Periods[0], b.Periods[last], b.PeriodEnds[last], tt.n, tt.begin, tt.lastStart, tt.lastEnd)
			}
			if got := periodAmounts(b.Liquid); len(got) != tt.n || got[0] != "60 USD" || got[last] != "60 USD" {
				t.Errorf("Liquid = %v, want 60 USD in all %d periods", got, tt.n)
			}
		})
	}
}

func TestNetWorthBreakdownLiquidPresence(t *testing.T) {
	const txns = `
2026-01-05 In
    assets:bank    5 USD
    equity

2026-02-05 Out
    assets:bank   -5 USD
    equity
`
	const declared = "account assets:bank  ; float-liquid: yes\n"
	tests := []struct {
		name, journal, begin, end string
		want                      []string // nil = no liquid accounts
	}{
		{"zero in the whole range", declared + txns, "2026-03-01", "2026-05-01", []string{"0 USD", "0 USD"}},
		{"no postings yet", declared + txns, "2025-10-01", "2025-12-01", nil},
		{"none tagged", txns, "", "", nil},
		{"tagged no", strings.Replace(declared, "yes", "no", 1) + txns, "", "", nil},
		{"empty journal", "", "", "", nil},
		{"empty journal with a range", "", "2026-01-01", "2026-03-01", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := journalClient(t, tt.journal).NetWorthBreakdown(t.Context(), tt.begin, tt.end, hledger.IntervalMonth)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == nil {
				if b.Liquid != nil {
					t.Errorf("Liquid = %v, want nil", b.Liquid)
				}
				return
			}
			if got := periodAmounts(b.Liquid); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Liquid = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestNetWorthBreakdownAlignsByDate feeds two reports with different periods.
func TestNetWorthBreakdownAlignsByDate(t *testing.T) {
	const jan, feb, mar = `[{"contents":"2026-01-01"},{"contents":"2026-02-01"}]`, `[{"contents":"2026-02-01"},{"contents":"2026-03-01"}]`, `[{"contents":"2026-03-01"},{"contents":"2026-04-01"}]`
	runner := func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		switch args[0] {
		case "--version":
			return []byte("hledger 2.0, linux-x86_64\n"), nil, nil
		case "bs":
			return []byte(`{"cbrDates":[` + jan + `,` + feb + `],"cbrSubreports":[],"cbrTotals":{"prrAmounts":[[],[]]}}`), nil, nil
		default:
			amount := `[{"acommodity":"USD","aquantity":{"decimalMantissa":7,"decimalPlaces":0,"floatingPoint":7}}]`
			return []byte(`{"prDates":[` + feb + `,` + mar + `],"prRows":[{"prrName":"yes","prrAmounts":[` + amount + `,[]]}]}`), nil, nil
		}
	}
	c, err := hledger.NewWithRunner("hledger", "main.journal", runner)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.NetWorthBreakdown(t.Context(), "", "", hledger.IntervalMonth)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := periodAmounts(b.Liquid), []string{"", "7 USD"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Liquid = %q, want %q", got, want)
	}
}

func TestNetWorthBreakdownRejectsBadInput(t *testing.T) {
	runner := func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		if !slices.Contains(args, "--version") {
			t.Errorf("hledger was run with %v", args)
		}
		return []byte("hledger 2.0, linux-x86_64\n"), nil, nil
	}
	c, err := hledger.NewWithRunner("hledger", "main.journal", runner)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range [][2]string{
		{"2026-02-01", "2026-02-01"}, {"2026-03-01", "2026-02-01"},
		{"2026-02-30", ""}, {"", "2026"}, {"2026-1-1", ""}, {"today", ""}, {"2026-01-01 -o x", ""},
	} {
		if _, err := c.NetWorthBreakdown(t.Context(), r[0], r[1], hledger.IntervalDay); !errors.Is(err, hledger.ErrInvalidRange) {
			t.Errorf("range %q..%q: err = %v, want ErrInvalidRange", r[0], r[1], err)
		}
	}
	if _, err := c.NetWorthBreakdown(t.Context(), "", "", "year"); err == nil {
		t.Error("unknown interval was accepted")
	}
}
