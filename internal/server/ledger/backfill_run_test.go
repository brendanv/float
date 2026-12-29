package ledger_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/gitsnap"
	"github.com/brendanv/float/internal/hledger"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/testgen"
	"github.com/brendanv/float/internal/txlock"
)

func TestBackfillRunSharesSnapshot(t *testing.T) {
	av := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"Weekly Time Series": {"2025-01-03": {"4. close": "12.50"}}}`)
	}))
	t.Cleanup(av.Close)

	dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 806, NumTxns: 1})
	c, err := hledger.New("hledger", dir+"/main.journal")
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	snap, err := gitsnap.New(dir)
	if err != nil {
		t.Fatalf("gitsnap.New: %v", err)
	}
	lock := txlock.New(dir, c)
	lock.SetSnap(snap)
	cfg := &config.Config{AlphaVantage: config.AlphaVantageConfig{APIKey: "test-key"}}
	h := serverledger.NewHandler(c, lock, dir, "", nil, snap, cfg, nil)
	h.AlphaVantageBaseURL = av.URL
	if err := snap.Commit(t.Context(), "seed"); err != nil {
		t.Fatal(err)
	}

	backfill := func(run, commodity string) {
		t.Helper()
		req := connect.NewRequest(&floatv1.BackfillPricesRequest{
			Commodity: commodity, StartDate: "2025-01-01", EndDate: "2025-01-31",
		})
		if run != "" {
			req.Header().Set("Float-Backfill-Run", run)
		}
		if _, err := h.BackfillPrices(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	backfill("r1", "AAA")
	backfill("r1", "BBB")
	backfill("r1", "BBB") // every date present: no write
	backfill("r1", "CCC")
	backfill("r2", "DDD")
	backfill("", "EEE")

	resp, err := h.ListSnapshots(t.Context(), connect.NewRequest(&floatv1.ListSnapshotsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range resp.Msg.Snapshots {
		if s.Message == "seed" {
			break
		}
		got = append(got, strings.TrimSpace(s.Message))
	}
	want := []string{
		"backfill prices: EEE 2025-01-01 to 2025-01-31",
		"backfill prices: DDD 2025-01-01 to 2025-01-31",
		"backfill prices: 3 commodities 2025-01-01 to 2025-01-31",
	}
	if !slices.Equal(got, want) {
		t.Errorf("snapshots = %q, want %q", got, want)
	}
}
