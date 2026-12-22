package ledger_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/journal"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/testgen"
)

const (
	rateLimited = "rate limited"
	noQuote     = "no quote"
)

// priceUpdateFixture is a handler whose Alpha Vantage answers with quotes:
// symbol -> trading day, rateLimited or noQuote. asked records the symbols
// requested, in order.
type priceUpdateFixture struct {
	h      *serverledger.Handler
	dir    string
	quotes map[string]string
	asked  []string
}

func newPriceUpdateFixture(t *testing.T, cfg *config.Config, prices string) *priceUpdateFixture {
	t.Helper()
	f := &priceUpdateFixture{dir: testgen.GenerateDataDir(t, testgen.Options{Seed: 900, NumTxns: 1})}
	if prices != "" {
		if err := os.WriteFile(filepath.Join(f.dir, "prices.journal"), []byte(prices), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.h = mustHandlerWithConfig(t, f.dir, cfg)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		symbol := r.URL.Query().Get("symbol")
		f.asked = append(f.asked, symbol)
		switch q := f.quotes[symbol]; q {
		case rateLimited:
			_, _ = fmt.Fprint(w, `{"Information": "limit reached"}`)
		case noQuote:
			_, _ = fmt.Fprint(w, `{"Global Quote": {}}`)
		default:
			_, _ = fmt.Fprintf(w, `{"Global Quote": {"05. price": "12.50", "07. latest trading day": %q}}`, q)
		}
	}))
	t.Cleanup(srv.Close)
	f.h.AlphaVantageBaseURL = srv.URL
	return f
}

// run runs the update and returns the symbols it asked for.
func (f *priceUpdateFixture) run(t *testing.T, now time.Time) []string {
	t.Helper()
	f.asked = nil
	serverledger.ExportedUpdatePrices(f.h, t.Context(), now)
	return f.asked
}

// prices returns "COMMODITY DATE" for every price on disk.
func (f *priceUpdateFixture) prices(t *testing.T) []string {
	t.Helper()
	ps, err := journal.ListPrices(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, p.Commodity+" "+p.Date)
	}
	return out
}

func assertStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func priceUpdateConfig(updates ...config.PriceUpdate) *config.Config {
	return &config.Config{AlphaVantage: config.AlphaVantageConfig{APIKey: "k", PriceUpdates: updates}}
}

var priceNow = time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)

func TestUpdatePrices_Due(t *testing.T) {
	tests := []struct {
		interval, lastPrice, lastChecked string
		want                             bool
	}{
		{"daily", "2026-03-20", "", false},
		{"daily", "2026-03-19", "", true},
		{"daily", "2026-03-19", "2026-03-20T00:00:00Z", false},
		{"daily", "2026-03-19", "2026-03-19T12:30:00Z", true},
		{"weekly", "2026-03-14", "", false},
		{"weekly", "2026-03-13", "", true},
		{"weekly", "2026/03/14", "", false},
		{"biweekly", "2026-03-07", "", false},
		{"biweekly", "2026-03-06", "", true},
		{"monthly", "2026-02-19", "", false},
		{"monthly", "2026-02-18", "", true},
		{"weekly", "", "", true},
		{"hourly", "2026-01-01", "", false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%+v", tt), func(t *testing.T) {
			prices := ""
			if tt.lastPrice != "" {
				prices = "P " + tt.lastPrice + " AAPL 1 USD\n"
			}
			f := newPriceUpdateFixture(t, priceUpdateConfig(config.PriceUpdate{Commodity: "AAPL", Interval: tt.interval, LastCheckedAt: tt.lastChecked}), prices)
			f.quotes = map[string]string{"AAPL": "2026-03-19"}
			if got := len(f.run(t, priceNow)) > 0; got != tt.want {
				t.Errorf("fetched = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdatePrices_WritesPricesAndChecksOnceADay(t *testing.T) {
	f := newPriceUpdateFixture(t, priceUpdateConfig(
		config.PriceUpdate{Commodity: "AAPL", Interval: "daily"},
		config.PriceUpdate{Commodity: "BRK.B", Interval: "weekly"}, // needs quoting in the journal
		config.PriceUpdate{Commodity: "BAD", Interval: "daily"},
	), "P 2026-03-18 AAPL 1 USD\nP 2026-03-01 \"BRK.B\" 1 USD\n")
	f.quotes = map[string]string{"AAPL": "2026-03-19", "BRK.B": "2026-03-19", "BAD": noQuote}

	assertStrings(t, "asked", f.run(t, priceNow), "BAD", "BRK.B", "AAPL")
	want := []string{"AAPL 2026-03-18", "BRK.B 2026-03-01", "AAPL 2026-03-19", "BRK.B 2026-03-19"}
	assertStrings(t, "prices", f.prices(t), want...)

	// An hour later nothing is due, not even the symbol without a quote.
	assertStrings(t, "asked an hour later", f.run(t, priceNow.Add(time.Hour)))

	// A day later the market hasn't traded: nothing is written twice.
	assertStrings(t, "asked a day later", f.run(t, priceNow.Add(24*time.Hour)), "BAD", "AAPL")
	assertStrings(t, "prices a day later", f.prices(t), want...)

	saved, err := config.Load(filepath.Join(f.dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.AlphaVantage.PriceUpdates[0].LastCheckedAt; got != "2026-03-21T12:00:00Z" {
		t.Errorf("saved last_checked_at = %q", got)
	}
}

func TestUpdatePrices_RateLimitEndsRunAndRetries(t *testing.T) {
	f := newPriceUpdateFixture(t, priceUpdateConfig(
		config.PriceUpdate{Commodity: "CCC", Interval: "daily"},
		config.PriceUpdate{Commodity: "BBB", Interval: "daily"},
		config.PriceUpdate{Commodity: "AAA", Interval: "daily"},
	), "P 2026-03-01 AAA 1 USD\nP 2026-03-02 BBB 1 USD\nP 2026-03-03 CCC 1 USD\n")
	f.quotes = map[string]string{"AAA": "2026-03-19", "BBB": rateLimited, "CCC": "2026-03-19"}

	assertStrings(t, "asked", f.run(t, priceNow), "AAA", "BBB")
	assertStrings(t, "prices", f.prices(t), "AAA 2026-03-01", "BBB 2026-03-02", "CCC 2026-03-03", "AAA 2026-03-19")

	f.quotes["BBB"] = "2026-03-19"
	assertStrings(t, "asked next tick", f.run(t, priceNow.Add(time.Hour)), "BBB", "CCC")
}

func TestUpdatePrices_NoAPIKey(t *testing.T) {
	cfg := priceUpdateConfig(config.PriceUpdate{Commodity: "AAPL", Interval: "daily"})
	cfg.AlphaVantage.APIKey = ""
	f := newPriceUpdateFixture(t, cfg, "")
	assertStrings(t, "asked", f.run(t, priceNow))
}

func TestPriceUpdateSchedules(t *testing.T) {
	f := newPriceUpdateFixture(t, priceUpdateConfig(config.PriceUpdate{Commodity: "MSFT", Interval: "daily", LastCheckedAt: "2026-03-20T00:00:00Z"}), "")
	set := func(commodity string, interval floatv1.PriceUpdateInterval) error {
		_, err := f.h.SetPriceUpdateSchedule(t.Context(), connect.NewRequest(&floatv1.SetPriceUpdateScheduleRequest{Commodity: commodity, Interval: interval}))
		return err
	}
	list := func() []string {
		resp, err := f.h.ListPriceUpdateSchedules(t.Context(), connect.NewRequest(&floatv1.ListPriceUpdateSchedulesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range resp.Msg.Schedules {
			out = append(out, fmt.Sprintf("%s %d %s", s.Commodity, s.Interval, s.LastCheckedAt))
		}
		return out
	}

	if err := set("AAPL", floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_BIWEEKLY); err != nil {
		t.Fatal(err)
	}
	if err := set("MSFT", floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_WEEKLY); err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "schedules", list(), "AAPL 3 ", "MSFT 2 2026-03-20T00:00:00Z")

	if err := set("MSFT", floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_UNSPECIFIED); err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "schedules after off", list(), "AAPL 3 ")

	for _, commodity := range []string{"", "A B", "A;B", `"A"`} {
		if err := set(commodity, floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_DAILY); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("set(%q) = %v, want InvalidArgument", commodity, err)
		}
	}
	if err := set("AAPL", 99); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown interval = %v, want InvalidArgument", err)
	}
}
