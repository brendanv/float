package main

import (
	"math/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/brendanv/float/internal/hledger"
)

func TestGeneratedLedger(t *testing.T) {
	for _, today := range []string{"2026-03-01", "2026-02-14", "2025-12-31"} {
		t.Run(today, func(t *testing.T) {
			now, err := time.Parse(time.DateOnly, today)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := run(dir, 15, rand.New(rand.NewSource(1)), now); err != nil {
				t.Fatal(err)
			}
			hl, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
			if err != nil {
				t.Fatal(err)
			}
			if err := hl.Check(t.Context()); err != nil {
				t.Fatal(err)
			}

			txns, err := hl.Transactions(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(txns) == 0 {
				t.Fatal("no transactions")
			}
			for _, txn := range txns {
				if txn.Date > today {
					t.Errorf("%s %s is in the future", txn.Date, txn.Description)
				}
			}

			// Every asset and liability has a type and a USD value.
			b, err := hl.NetWorthBreakdown(t.Context(), "", "", hledger.IntervalMonth)
			if err != nil {
				t.Fatal(err)
			}
			for _, sub := range b.Subreports {
				for _, row := range sub.Rows {
					if row.Name == "" {
						t.Errorf("%s has accounts without a type", sub.Name)
					}
					for i, amounts := range row.Amounts {
						for _, a := range amounts {
							if a.Commodity != "USD" {
								t.Errorf("%s in %s is not valued: %+v", row.Name, b.Periods[i], a)
							}
						}
					}
				}
			}
		})
	}
}
