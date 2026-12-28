package ledger_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	floatv1connect "github.com/brendanv/float/gen/float/v1/floatv1connect"
	"google.golang.org/protobuf/proto"
)

// accountsDataDir writes a data directory from the text of its two journals.
func accountsDataDir(t *testing.T, accounts, txns string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"accounts.journal": accounts, "main.journal": "include accounts.journal\n" + txns} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func amountText(amounts []*floatv1.Amount) string {
	var parts []string
	for _, a := range amounts {
		parts = append(parts, a.Quantity+" "+a.Commodity)
	}
	return strings.Join(parts, ", ")
}

func breakdown(t *testing.T, h floatv1connect.LedgerServiceHandler, begin, end string, interval floatv1.ReportInterval) *floatv1.GetNetWorthBreakdownResponse {
	t.Helper()
	resp, err := h.GetNetWorthBreakdown(t.Context(), connect.NewRequest(&floatv1.GetNetWorthBreakdownRequest{Begin: begin, End: end, Interval: interval}))
	if err != nil {
		t.Fatalf("GetNetWorthBreakdown(%q, %q, %v): %v", begin, end, interval, err)
	}
	return resp.Msg
}

const breakdownAccounts = `account assets:broker  ; float-kind: investments, float-liquid: yes
account assets:bank  ; float-kind: cash, float-liquid: yes
account assets:bank:cd  ; float-liquid: no
account assets:yacht  ; float-kind: yacht
account liabilities:card  ; float-kind: credit-card, float-liquid: yes
`

const breakdownTxns = `
2026-01-05 (aa000001) Opening
    assets:bank:checking    500 USD
    assets:bank:cd          300 USD
    assets:broker           100 USD
    assets:yacht             40 USD
    assets:misc               7 USD
    liabilities:card        -50 USD
    liabilities:loan       -200 USD
    equity:opening

2026-02-05 (aa000002) Overpay the card
    liabilities:card         60 USD
    assets:bank:checking
`

func TestGetNetWorthBreakdown(t *testing.T) {
	h := mustRealHandler(t, accountsDataDir(t, breakdownAccounts, breakdownTxns))
	got := breakdown(t, h, "2026-01-01", "2026-03-01", floatv1.ReportInterval_REPORT_INTERVAL_UNSPECIFIED)

	assets, liabilities := floatv1.AccountSection_ACCOUNT_SECTION_ASSETS, floatv1.AccountSection_ACCOUNT_SECTION_LIABILITIES
	usd := func(quantities ...string) []*floatv1.AmountList {
		var out []*floatv1.AmountList
		for _, q := range quantities {
			out = append(out, &floatv1.AmountList{Amounts: []*floatv1.Amount{{Commodity: "USD", Quantity: q}}})
		}
		return out
	}
	want := &floatv1.GetNetWorthBreakdownResponse{
		Periods: []*floatv1.NetWorthPeriod{
			{StartDate: "2026-01-01", AsOfDate: "2026-01-31"},
			{StartDate: "2026-02-01", AsOfDate: "2026-02-28"},
		},
		// Catalog order, then values float doesn't know, then no kind.
		Rows: []*floatv1.NetWorthBreakdownRow{
			{Section: assets, Kind: "cash", PerPeriodAmounts: usd("800", "740")},
			{Section: assets, Kind: "investments", PerPeriodAmounts: usd("100", "100")},
			{Section: assets, Kind: "yacht", PerPeriodAmounts: usd("40", "40")},
			{Section: assets, Kind: "", PerPeriodAmounts: usd("7", "7")},
			{Section: liabilities, Kind: "credit-card", PerPeriodAmounts: usd("50", "-10")},
			{Section: liabilities, Kind: "", PerPeriodAmounts: usd("200", "200")},
		},
		Assets:            usd("947", "887"),
		Liabilities:       usd("250", "190"),
		NetWorth:          usd("697", "697"),
		LiquidNetWorth:    usd("550", "550"),
		HasLiquidAccounts: true,
	}
	if !proto.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// TestNetWorthTimeseriesLiabilitiesArePositive pins the sign documented in the
// proto: liabilities are amounts owed.
func TestNetWorthTimeseriesLiabilitiesArePositive(t *testing.T) {
	h := mustRealHandler(t, accountsDataDir(t, breakdownAccounts, breakdownTxns))
	resp, err := h.GetNetWorthTimeseries(t.Context(), connect.NewRequest(&floatv1.GetNetWorthTimeseriesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	s := resp.Msg.Snapshots[0]
	if a, l, n := amountText(s.Assets), amountText(s.Liabilities), amountText(s.NetWorth); a != "947 USD" || l != "250 USD" || n != "697 USD" {
		t.Errorf("assets %q, liabilities %q, net worth %q; want 947, 250 and 697 USD", a, l, n)
	}
}

func TestGetNetWorthBreakdown_NoData(t *testing.T) {
	const untagged = `
2026-01-05 (aa000001) In
    assets:bank    5 USD
    equity
`
	month := floatv1.ReportInterval_REPORT_INTERVAL_MONTH
	tests := []struct {
		name, accounts, txns, begin, end string
		interval                         floatv1.ReportInterval
		periods                          int
		netWorth                         string // of the last period
		hasLiquid                        bool
	}{
		{name: "empty journal", interval: month},
		{name: "empty journal with a range", begin: "2026-01-01", end: "2026-04-01", interval: month, periods: 3},
		{name: "empty journal by day", begin: "2026-01-01", end: "2026-01-04", interval: floatv1.ReportInterval_REPORT_INTERVAL_DAY, periods: 3},
		{name: "no liquid accounts", txns: untagged, interval: month, periods: 1, netWorth: "5 USD"},
		{name: "liquid zero", accounts: "account assets:bank  ; float-liquid: yes\n", txns: untagged + strings.NewReplacer("01-05", "02-05", "5 USD", "-5 USD").Replace(untagged),
			begin: "2026-02-01", end: "2026-04-01", interval: month, periods: 2, netWorth: "0 USD", hasLiquid: true},
		{name: "only expenses", txns: strings.Replace(untagged, "assets:bank", "expenses:x ", 1), interval: month, periods: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := breakdown(t, mustRealHandler(t, accountsDataDir(t, tt.accounts, tt.txns)), tt.begin, tt.end, tt.interval)
			if len(got.Periods) != tt.periods {
				t.Fatalf("periods = %v, want %d", got.Periods, tt.periods)
			}
			for name, list := range map[string][]*floatv1.AmountList{"assets": got.Assets, "liabilities": got.Liabilities, "net worth": got.NetWorth, "liquid": got.LiquidNetWorth} {
				if len(list) != tt.periods {
					t.Errorf("%s has %d entries, want %d", name, len(list), tt.periods)
				}
			}
			if tt.periods > 0 && amountText(got.NetWorth[tt.periods-1].Amounts) != tt.netWorth {
				t.Errorf("net worth = %v, want last %q", got.NetWorth, tt.netWorth)
			}
			if got.HasLiquidAccounts != tt.hasLiquid {
				t.Errorf("has_liquid_accounts = %v, want %v", got.HasLiquidAccounts, tt.hasLiquid)
			}
		})
	}
}

func TestGetNetWorthBreakdown_Bounds(t *testing.T) {
	h := mustRealHandler(t, accountsDataDir(t, "", ""))
	day, week, month := floatv1.ReportInterval_REPORT_INTERVAL_DAY, floatv1.ReportInterval_REPORT_INTERVAL_WEEK, floatv1.ReportInterval_REPORT_INTERVAL_MONTH
	tests := []struct {
		name, begin, end string
		interval         floatv1.ReportInterval
		periods          int // 0 = rejected
	}{
		{"400 days", "2026-01-01", "2027-02-05", day, 400},
		{"401 days", "2026-01-01", "2027-02-06", day, 0},
		{"400 weeks", "2020-01-01", "2027-09-01", week, 400},
		{"400 weeks and a day", "2020-01-01", "2027-09-02", week, 0},
		{"1200 months", "1950-01-01", "2050-01-01", month, 1200},
		{"1201 months", "1950-01-01", "2050-02-01", month, 0},
		{"months far back, open end", "0001-01-01", "", month, 0},
		{"months far ahead, open begin", "", "9999-01-01", month, 0},
		{"days, open begin", "", "2026-01-01", day, 0},
		{"days, open end", "2026-01-01", "", day, 0},
		{"weeks, open", "", "", week, 0},
		{"inverted", "2026-02-01", "2026-01-01", month, 0},
		{"no days", "2026-02-01", "2026-02-01", day, 0},
		{"not a date", "2026-02-31", "2026-04-01", month, 0},
		{"partial date", "2026", "", month, 0},
		{"unknown interval", "2026-01-01", "2026-02-01", 9, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := h.GetNetWorthBreakdown(t.Context(), connect.NewRequest(&floatv1.GetNetWorthBreakdownRequest{Begin: tt.begin, End: tt.end, Interval: tt.interval}))
			if tt.periods == 0 {
				if connect.CodeOf(err) != connect.CodeInvalidArgument {
					t.Errorf("err = %v, want InvalidArgument", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := len(resp.Msg.Periods); got != tt.periods {
				t.Errorf("%d periods, want %d", got, tt.periods)
			}
		})
	}
}

// TestGetNetWorthBreakdown_Cache checks what is loaded once: monthly ranges on
// month boundaries share the full history that is warmed, others have an entry
// each.
func TestGetNetWorthBreakdown_Cache(t *testing.T) {
	var reports atomic.Int64
	h, _ := mustHandlerWithCache(t, func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		if args[0] == "--version" {
			return []byte("hledger 2.0, linux-x86_64\n"), nil, nil
		}
		if !slices.Contains(args, "--pivot") {
			t.Errorf("unexpected hledger call %v", args)
		}
		reports.Add(1)
		if args[0] == "bs" {
			return []byte(bsTimeseriesJSON), nil, nil
		}
		return []byte(`{"prDates":[],"prRows":[]}`), nil, nil
	})
	for _, e := range h.WarmEntries() {
		if e.Name == "networthbreakdown" {
			if err := e.Load(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	day, week, month := floatv1.ReportInterval_REPORT_INTERVAL_DAY, floatv1.ReportInterval_REPORT_INTERVAL_WEEK, floatv1.ReportInterval_REPORT_INTERVAL_MONTH
	for _, step := range []struct {
		begin, end string
		interval   floatv1.ReportInterval
		want       int64 // hledger reports run so far
	}{
		{"", "", month, 2},
		{"2025-06-01", "", month, 2},
		{"2025-06-01", "2026-06-01", month, 2},
		{"2026-01-15", "2026-06-01", month, 4},
		{"2026-01-15", "2026-06-01", week, 6},
		{"2026-01-15", "2026-06-01", day, 8},
		{"2026-01-15", "2026-06-02", day, 10},
		{"2026-01-15", "2026-06-01", month, 10},
		{"2026-01-15", "2026-06-01", week, 10},
		{"2026-01-15", "2026-06-01", day, 10},
	} {
		breakdown(t, h, step.begin, step.end, step.interval)
		if got := reports.Load(); got != step.want {
			t.Fatalf("after %s..%s %v: %d reports, want %d", step.begin, step.end, step.interval, got, step.want)
		}
	}
}

func TestGetNetWorthBreakdown_HledgerError(t *testing.T) {
	h, _ := mustHandlerWithCache(t, errorRunner(t))
	_, err := h.GetNetWorthBreakdown(t.Context(), connect.NewRequest(&floatv1.GetNetWorthBreakdownRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Errorf("err = %v, want Internal", err)
	}
}
