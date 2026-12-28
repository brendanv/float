package ledger_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
)

// setCategoryJournal is in the format hledger print writes, so a rewritten
// transaction can be compared with it byte for byte.
const setCategoryJournal = `2026-01-02 * (cccc0001) Opening
    assets:checking          100.00 USD
    equity:opening          -100.00 USD

2026-01-05 (cccc0002) Corner Cafe | CARD 1234 CORNER CAFE
    ; ask about the tip
    ; trip:lisbon
    ; float-docs:11111111 22222222
    ; float-import:csv/2026-01-05-abcd1234
    ; float-stripe-txn:fctxn_123
    expenses:unknown        12.50 USD  ; two coffees, seat:window
    assets:checking        -12.50 USD = 87.50 USD  ; posted late

2026-01-06 (cccc0003) Employer payroll
    assets:checking         900.00 USD
    income:unknown         -900.00 USD

2026-01-07 (cccc0004) Split shop
    expenses:unknown         5.00 USD
    expenses:home            6.00 USD
    assets:checking        -11.00 USD

2026-01-08 (cccc0005) Card payment
    liabilities:card        50.00 USD
    assets:checking        -50.00 USD

2026-01-09 (cccc0006) Imported books
    expenses:books           10.00 EUR @ 1.10 USD
    assets:checking         -11.00 USD

2026-01-10 (cccc0007) Placeholder source
    assets:unknown          -7.00 USD
    expenses:unknown         7.00 USD
`

func writeSetCategoryFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"main.journal":    "include 2026/01.journal\n",
		"2026/01.journal": setCategoryJournal,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func setCategoryOp(account string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_SetCategoryAccount{
		SetCategoryAccount: &floatv1.SetCategoryAccountOperation{Account: account},
	}}
}

func markReviewedOp(reviewed bool) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_MarkReviewed{
		MarkReviewed: &floatv1.MarkReviewedOperation{Reviewed: reviewed},
	}}
}

func updateUnknownOp(account string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_UpdateUnknownAccount{
		UpdateUnknownAccount: &floatv1.UpdateUnknownAccountOperation{Account: account},
	}}
}

var (
	updatedAtLineRe = regexp.MustCompile(`(?m)^ +; float-updated-at:.*\n`)
	blanksRe        = regexp.MustCompile(` {2,}`)
)

// normalizedMonth is the month file without float-updated-at stamps and
// column alignment, which any rewrite may change.
func normalizedMonth(t *testing.T, dir string) string {
	t.Helper()
	return normalizeJournal(readMonth(t, dir))
}

func normalizeJournal(s string) string {
	s = blanksRe.ReplaceAllString(updatedAtLineRe.ReplaceAllString(s, ""), "  ")
	return strings.TrimRight(s, "\n")
}

func TestBulkEditSetCategory_ApproveAndTakeBack(t *testing.T) {
	dir := writeSetCategoryFixture(t)
	h, snap := mustRealHandlerWithSnap(t, dir)
	if err := snap.Commit(t.Context(), "seed"); err != nil {
		t.Fatal(err)
	}
	approved := normalizeJournal(strings.NewReplacer(
		"2026-01-05 (cccc0002)", "2026-01-05 * (cccc0002)",
		"expenses:unknown        12.50", "expenses:dining out  12.50",
	).Replace(setCategoryJournal))

	// Approving twice is the same as approving once.
	for range 2 {
		got, err := bulkEdit(t, h, []string{"cccc0002"}, setCategoryOp("expenses:dining out"), markReviewedOp(true))
		if err != nil {
			t.Fatalf("approve: %v", err)
		}
		tx := got["cccc0002"]
		if tx.Status != "Cleared" || tx.Postings[0].Account != "expenses:dining out" || tx.Postings[1].Account != "assets:checking" {
			t.Errorf("approved = status %q postings %v", tx.Status, tx.Postings)
		}
		// Nothing else in the file changed: the other posting, amounts,
		// assertion, comments, tags and hidden meta are all still there.
		if j := normalizedMonth(t, dir); j != approved {
			t.Errorf("journal after approve:\n%s\nwant:\n%s", j, approved)
		}
	}

	if _, err := bulkEdit(t, h, []string{"cccc0002"}, setCategoryOp("expenses:unknown"), markReviewedOp(false)); err != nil {
		t.Fatalf("take back: %v", err)
	}
	if j, want := normalizedMonth(t, dir), normalizeJournal(setCategoryJournal); j != want {
		t.Errorf("journal after taking the approval back:\n%s\nwant the original:\n%s", j, want)
	}

	// Approving again within the same second writes an identical file, which
	// makes no snapshot, so collapse the repeat.
	want := []string{
		`return transaction cccc0002 to review as "expenses:unknown"`,
		`approve transaction cccc0002 as "expenses:dining out"`,
		"seed",
		"float: init",
	}
	if msgs := slices.Compact(snapMessages(t, snap)); !slices.Equal(msgs, want) {
		t.Errorf("snapshots = %q, want one per call: %q", msgs, want)
	}
}

func TestBulkEditSetCategory(t *testing.T) {
	tests := []struct {
		name       string
		fid        string
		ops        []*floatv1.BulkEditOperation
		wantStatus string
		// replace turns the fixture into the expected journal.
		replace []string
	}{
		{
			name:    "alone leaves the status",
			fid:     "cccc0002",
			ops:     []*floatv1.BulkEditOperation{setCategoryOp("expenses:food")},
			replace: []string{"expenses:unknown        12.50", "expenses:food  12.50"},
		},
		{
			name:       "keeps a cleared status",
			fid:        "cccc0001",
			ops:        []*floatv1.BulkEditOperation{setCategoryOp("equity:start")},
			replace:    []string{"equity:opening", "equity:start"},
			wantStatus: "Cleared",
		},
		{
			name:    "income, category posting second",
			fid:     "cccc0003",
			ops:     []*floatv1.BulkEditOperation{setCategoryOp("income:salary")},
			replace: []string{"income:unknown", "income:salary"},
		},
		{
			name:    "keeps the cost",
			fid:     "cccc0006",
			ops:     []*floatv1.BulkEditOperation{setCategoryOp("expenses:gifts")},
			replace: []string{"expenses:books", "expenses:gifts"},
		},
		{
			name:    "only the category posting, even if the source is unknown too",
			fid:     "cccc0007",
			ops:     []*floatv1.BulkEditOperation{setCategoryOp("expenses:food")},
			replace: []string{"expenses:unknown         7.00", "expenses:food  7.00"},
		},
		{
			name:       "after update_unknown_account and set_payee",
			fid:        "cccc0003",
			wantStatus: "Cleared",
			ops: []*floatv1.BulkEditOperation{
				updateUnknownOp("income:other"),
				{Operation: &floatv1.BulkEditOperation_SetPayee{SetPayee: &floatv1.SetPayeeOperation{Payee: "Employer"}}},
				setCategoryOp("income:salary"),
			},
			replace: []string{
				"2026-01-06 (cccc0003) Employer payroll", "2026-01-06 * (cccc0003) Employer | Employer payroll",
				"income:unknown", "income:salary",
			},
		},
		{
			// By the time update_unknown_account runs nothing is unknown.
			name:       "before update_unknown_account",
			fid:        "cccc0003",
			wantStatus: "Cleared",
			ops:        []*floatv1.BulkEditOperation{setCategoryOp("income:salary"), updateUnknownOp("income:other")},
			replace: []string{
				"2026-01-06 (cccc0003)", "2026-01-06 * (cccc0003)",
				"income:unknown", "income:salary",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeSetCategoryFixture(t)
			h := mustRealHandler(t, dir)
			got, err := bulkEdit(t, h, []string{tt.fid}, tt.ops...)
			if err != nil {
				t.Fatalf("BulkEditTransactions: %v", err)
			}
			if got[tt.fid].Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", got[tt.fid].Status, tt.wantStatus)
			}
			want := normalizeJournal(strings.NewReplacer(tt.replace...).Replace(setCategoryJournal))
			if j := normalizedMonth(t, dir); j != want {
				t.Errorf("journal:\n%s\nwant:\n%s", j, want)
			}
		})
	}
}

// Document links are asserted through the RPC as well, since the review page
// shows them.
func TestBulkEditSetCategory_KeepsDocumentLinks(t *testing.T) {
	h := mustRealHandler(t, writeSetCategoryFixture(t))
	got, err := bulkEdit(t, h, []string{"cccc0002"}, setCategoryOp("expenses:food"), markReviewedOp(true))
	if err != nil {
		t.Fatal(err)
	}
	tx := got["cccc0002"]
	if strings.Join(tx.DocumentIds, " ") != "11111111 22222222" || tx.GetImportBatchId() != "csv/2026-01-05-abcd1234" || tx.GetStripeTransactionId() != "fctxn_123" {
		t.Errorf("documents %v, import %q, stripe %q", tx.DocumentIds, tx.GetImportBatchId(), tx.GetStripeTransactionId())
	}
}

func TestBulkEditSetCategory_Rejected(t *testing.T) {
	dir := writeSetCategoryFixture(t)
	h, snap := mustRealHandlerWithSnap(t, dir)
	if err := snap.Commit(t.Context(), "seed"); err != nil {
		t.Fatal(err)
	}
	before := snapMessages(t, snap)
	tests := []struct {
		name     string
		fids     []string
		ops      []*floatv1.BulkEditOperation
		wantCode connect.Code
		wantMsg  string
	}{
		{"split", []string{"cccc0004"}, []*floatv1.BulkEditOperation{setCategoryOp("expenses:food"), markReviewedOp(true)}, connect.CodeFailedPrecondition, "cccc0004"},
		{"transfer", []string{"cccc0005"}, []*floatv1.BulkEditOperation{setCategoryOp("expenses:food")}, connect.CodeFailedPrecondition, "cccc0005"},
		{"one split in a batch", []string{"cccc0002", "cccc0003", "cccc0004"}, []*floatv1.BulkEditOperation{setCategoryOp("expenses:food")}, connect.CodeFailedPrecondition, "cccc0004"},
		{"category turned into a transfer first", []string{"cccc0003"}, []*floatv1.BulkEditOperation{updateUnknownOp("assets:savings"), setCategoryOp("income:salary")}, connect.CodeFailedPrecondition, "cccc0003"},
		{"unknown fid", []string{"cccc0002", "00000000"}, []*floatv1.BulkEditOperation{setCategoryOp("expenses:food")}, connect.CodeNotFound, "00000000"},
		{"asset account", []string{"cccc0002"}, []*floatv1.BulkEditOperation{markReviewedOp(true), setCategoryOp("assets:savings")}, connect.CodeInvalidArgument, "operation 1"},
		{"liability account", []string{"cccc0002"}, []*floatv1.BulkEditOperation{setCategoryOp("Liabilities:card")}, connect.CodeInvalidArgument, "operation 0"},
		{"empty account", []string{"cccc0002"}, []*floatv1.BulkEditOperation{setCategoryOp("")}, connect.CodeInvalidArgument, "operation 0"},
		{"blank account", []string{"cccc0002"}, []*floatv1.BulkEditOperation{setCategoryOp("  ")}, connect.CodeInvalidArgument, "operation 0"},
		// Two blanks end an account name, so this would add an amount.
		{"account with an amount", []string{"cccc0002"}, []*floatv1.BulkEditOperation{setCategoryOp("expenses:food  99 USD")}, connect.CodeInvalidArgument, "operation 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bulkEdit(t, h, tt.fids, tt.ops...)
			if connect.CodeOf(err) != tt.wantCode || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("err = %v, want %v naming %q", err, tt.wantCode, tt.wantMsg)
			}
			if j := readMonth(t, dir); j != setCategoryJournal {
				t.Errorf("journal changed:\n%s", j)
			}
			if msgs := snapMessages(t, snap); !slices.Equal(msgs, before) {
				t.Errorf("snapshots = %q, want none added to %q", msgs, before)
			}
		})
	}
}
