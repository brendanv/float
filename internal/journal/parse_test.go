package journal_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/brendanv/float/internal/journal"
)

func TestParseInputs(t *testing.T) {
	c := mustHledger(t)
	date := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	good := journal.TransactionInput{
		Date:        date,
		Description: "Cafe | latte",
		Tags:        map[string]string{"trip": "nyc"},
		Postings: []journal.PostingInput{
			{Account: "expenses:food", Commodity: "USD", Quantity: "4.50"},
			{Account: "assets:checking"},
		},
	}
	bad := journal.TransactionInput{
		Date:        date,
		Description: "unbalanced",
		Postings: []journal.PostingInput{
			{Account: "expenses:food", Commodity: "USD", Quantity: "4.50"},
			{Account: "assets:checking", Commodity: "USD", Quantity: "-4.00"},
		},
	}

	tests := []struct {
		name      string
		inputs    []journal.TransactionInput
		wantCount int
		wantIndex int // -1 = no error expected
	}{
		{name: "empty", inputs: nil, wantCount: 0, wantIndex: -1},
		{name: "valid batch", inputs: []journal.TransactionInput{good, good}, wantCount: 2, wantIndex: -1},
		{name: "invalid in middle", inputs: []journal.TransactionInput{good, bad, good}, wantIndex: 1},
		{name: "single invalid", inputs: []journal.TransactionInput{bad}, wantIndex: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			txns, err := journal.ParseInputs(t.Context(), c, tt.inputs)
			if tt.wantIndex >= 0 {
				var ie *journal.InputError
				if !errors.As(err, &ie) {
					t.Fatalf("expected *InputError, got %v", err)
				}
				if ie.Index != tt.wantIndex {
					t.Errorf("Index = %d, want %d", ie.Index, tt.wantIndex)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(txns) != tt.wantCount {
				t.Fatalf("got %d transactions, want %d", len(txns), tt.wantCount)
			}
			for _, tx := range txns {
				if tx.Date != "2026-03-04" || tx.Description != "Cafe | latte" {
					t.Errorf("unexpected transaction %s %q", tx.Date, tx.Description)
				}
				if got := tx.Postings[1].Amounts[0].Quantity.FloatingPoint; got != -4.5 {
					t.Errorf("auto-balanced amount = %v, want -4.5", got)
				}
			}
		})
	}
}

func TestParseInputsKeepsInputOrder(t *testing.T) {
	c := mustHledger(t)
	var inputs []journal.TransactionInput
	for _, day := range []int{20, 3, 11, 3, 1} {
		inputs = append(inputs, journal.TransactionInput{
			Date:        time.Date(2026, 3, day, 0, 0, 0, 0, time.UTC),
			Description: fmt.Sprintf("day %d #%d", day, len(inputs)),
			Postings: []journal.PostingInput{
				{Account: "expenses:food", Commodity: "USD", Quantity: "1.00"},
				{Account: "assets:checking"},
			},
		})
	}
	got, err := journal.ParseInputs(t.Context(), c, inputs)
	if err != nil {
		t.Fatal(err)
	}
	for i, tx := range got {
		if tx.Description != inputs[i].Description {
			t.Errorf("result %d = %q, want %q", i, tx.Description, inputs[i].Description)
		}
	}
}

// TestTxnFingerprintIgnoresHiddenMeta pins that duplicate detection looks at
// date, description and postings only: hidden float-* meta (import batch,
// document links, ...) and user tags don't change the fingerprint, so
// re-sending an import with document_id set still dedupes.
func TestTxnFingerprintIgnoresHiddenMeta(t *testing.T) {
	c := mustHledger(t)
	base := journal.TransactionInput{
		Date:        time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC),
		Description: "Cafe | latte",
		Postings: []journal.PostingInput{
			{Account: "expenses:food", Commodity: "USD", Quantity: "4.50"},
			{Account: "assets:checking"},
		},
	}
	withMeta := base
	withMeta.Tags = map[string]string{"trip": "nyc"}
	withMeta.FloatMeta = map[string]string{
		"float-import": "api/2026-03-04-deadbeef",
		"float-docs":   "aaaa1111 bbbb2222",
	}
	otherAmount := base
	otherAmount.Postings = []journal.PostingInput{
		{Account: "expenses:food", Commodity: "USD", Quantity: "5.00"},
		{Account: "assets:checking"},
	}

	txns, err := journal.ParseInputs(t.Context(), c, []journal.TransactionInput{base, withMeta, otherAmount})
	if err != nil {
		t.Fatal(err)
	}
	if got := txns[1].FloatMeta["float-docs"]; got != "aaaa1111 bbbb2222" {
		t.Fatalf("parsed float-docs = %q, want the meta to round-trip", got)
	}
	if a, b := journal.TxnFingerprint(txns[0]), journal.TxnFingerprint(txns[1]); a != b {
		t.Errorf("fingerprint changed with hidden meta/tags:\n%s\n%s", a, b)
	}
	if a, c := journal.TxnFingerprint(txns[0]), journal.TxnFingerprint(txns[2]); a == c {
		t.Errorf("fingerprint ignored a different amount: %s", a)
	}
}
