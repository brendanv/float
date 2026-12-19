package ledger_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	serverledger "github.com/brendanv/float/internal/server/ledger"
)

func attachOp(id string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_AttachDocument{
		AttachDocument: &floatv1.AttachDocumentOperation{DocumentId: id},
	}}
}

func detachOp(id string) *floatv1.BulkEditOperation {
	return &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_DetachDocument{
		DetachDocument: &floatv1.DetachDocumentOperation{DocumentId: id},
	}}
}

func bulkEdit(t *testing.T, h *serverledger.Handler, fids []string, ops ...*floatv1.BulkEditOperation) (map[string]*floatv1.Transaction, error) {
	t.Helper()
	resp, err := h.BulkEditTransactions(t.Context(), connect.NewRequest(&floatv1.BulkEditTransactionsRequest{Fids: fids, Operations: ops}))
	if err != nil {
		return nil, err
	}
	out := make(map[string]*floatv1.Transaction, len(resp.Msg.Transactions))
	for _, tx := range resp.Msg.Transactions {
		out[tx.Fid] = tx
	}
	return out, nil
}

// linkedFIDs lists the fids matching tag:float-docs=<id> through ListTransactions.
func linkedFIDs(t *testing.T, h *serverledger.Handler, id string) []string {
	t.Helper()
	resp, err := h.ListTransactions(t.Context(), connect.NewRequest(&floatv1.ListTransactionsRequest{Query: []string{"tag:float-docs=" + id}}))
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	var fids []string
	for _, tx := range resp.Msg.Transactions {
		fids = append(fids, tx.Fid)
	}
	slices.Sort(fids)
	return fids
}

func readMonth(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBulkEditAttachDetachDocument(t *testing.T) {
	dir := serverledger.WriteDocsFixture(t)
	h := mustRealHandler(t, dir)
	serverledger.SeedTestDocument(t, dir, "dddd4444")
	all := []string{"aaaa0001", "aaaa0002", "aaaa0003"}

	// Attach to two transactions; aaaa0002 already links 11111111 and 22222222.
	got, err := bulkEdit(t, h, []string{"aaaa0001", "aaaa0002"}, attachOp("dddd4444"))
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if ids := got["aaaa0001"].DocumentIds; !slices.Equal(ids, []string{"dddd4444"}) {
		t.Errorf("aaaa0001 document_ids = %v, want [dddd4444]", ids)
	}
	if ids := got["aaaa0002"].DocumentIds; !slices.Equal(ids, []string{"11111111", "22222222", "dddd4444"}) {
		t.Errorf("aaaa0002 document_ids = %v, want [11111111 22222222 dddd4444]", ids)
	}
	if got["aaaa0001"].GetImportBatchId() != "csv/2026-01-05-abcd1234" || got["aaaa0001"].GetStripeTransactionId() != "fctxn_123" {
		t.Errorf("aaaa0001 lost hidden meta: import %q stripe %q", got["aaaa0001"].GetImportBatchId(), got["aaaa0001"].GetStripeTransactionId())
	}
	for fid, tx := range got {
		for k := range tx.Tags {
			if strings.HasPrefix(k, "float-") {
				t.Errorf("%s: hidden tag %q leaked into tags", fid, k)
			}
		}
	}
	j := readMonth(t, dir)
	if !strings.Contains(j, "float-docs:11111111 22222222 dddd4444") || !strings.Contains(j, "float-docs:dddd4444") {
		t.Errorf("journal missing float-docs tags:\n%s", j)
	}
	// Bulk edit stamps the transactions it rewrites, like every other write.
	if n := strings.Count(j, "float-updated-at:"); n != 2 {
		t.Errorf("journal has %d float-updated-at stamps, want 2:\n%s", n, j)
	}
	if fids := linkedFIDs(t, h, "dddd4444"); !slices.Equal(fids, []string{"aaaa0001", "aaaa0002"}) {
		t.Errorf("tag:float-docs=dddd4444 = %v, want [aaaa0001 aaaa0002]", fids)
	}

	// Idempotent: attaching again changes nothing.
	before := readMonth(t, dir)
	if _, err := bulkEdit(t, h, []string{"aaaa0001", "aaaa0002"}, attachOp("dddd4444")); err != nil {
		t.Fatalf("re-attach: %v", err)
	}
	if after := readMonth(t, dir); strings.Count(after, "dddd4444") != strings.Count(before, "dddd4444") {
		t.Errorf("re-attach changed the link count:\n%s", after)
	}

	// Combined with another op in one request.
	got, err = bulkEdit(t, h, []string{"aaaa0003"}, attachOp("dddd4444"), &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_AddTag{AddTag: &floatv1.AddTagOperation{Key: "receipt", Value: "yes"}}})
	if err != nil {
		t.Fatalf("attach + add_tag: %v", err)
	}
	if tx := got["aaaa0003"]; !slices.Equal(tx.DocumentIds, []string{"dddd4444"}) || tx.Tags["receipt"] != "yes" || tx.Tags["trip"] != "yes" {
		t.Errorf("aaaa0003 = document_ids %v tags %v, want [dddd4444] and receipt:yes, trip:yes", tx.DocumentIds, tx.Tags)
	}

	// Detach from all three; aaaa0002 keeps its other links.
	got, err = bulkEdit(t, h, all, detachOp("dddd4444"))
	if err != nil {
		t.Fatalf("detach: %v", err)
	}
	for _, fid := range all {
		want := []string(nil)
		if fid == "aaaa0002" {
			want = []string{"11111111", "22222222"}
		}
		if ids := got[fid].DocumentIds; !slices.Equal(ids, want) {
			t.Errorf("%s document_ids after detach = %v, want %v", fid, ids, want)
		}
	}
	if j := readMonth(t, dir); strings.Contains(j, "dddd4444") || !strings.Contains(j, "float-docs:11111111 22222222") {
		t.Errorf("journal after detach:\n%s", j)
	}
	if got["aaaa0001"].GetImportBatchId() != "csv/2026-01-05-abcd1234" {
		t.Errorf("aaaa0001 lost float-import on detach")
	}

	// Detaching again (not linked) is a no-op, not an error.
	if _, err := bulkEdit(t, h, []string{"aaaa0001"}, detachOp("dddd4444")); err != nil {
		t.Errorf("re-detach: %v", err)
	}
}

func TestBulkEditDocumentErrors(t *testing.T) {
	dir := serverledger.WriteDocsFixture(t)
	h := mustRealHandler(t, dir)
	serverledger.SeedTestDocument(t, dir, "dddd4444")
	before := readMonth(t, dir)

	tests := []struct {
		name string
		fids []string
		ops  []*floatv1.BulkEditOperation
		want connect.Code
	}{
		{"unknown document", []string{"aaaa0001"}, []*floatv1.BulkEditOperation{attachOp("eeee5555")}, connect.CodeNotFound},
		{"unknown document after valid op", []string{"aaaa0001"}, []*floatv1.BulkEditOperation{attachOp("dddd4444"), attachOp("eeee5555")}, connect.CodeNotFound},
		{"invalid attach id", []string{"aaaa0001"}, []*floatv1.BulkEditOperation{attachOp("../x")}, connect.CodeInvalidArgument},
		{"empty attach id", []string{"aaaa0001"}, []*floatv1.BulkEditOperation{attachOp("")}, connect.CodeInvalidArgument},
		{"invalid detach id", []string{"aaaa0001"}, []*floatv1.BulkEditOperation{detachOp("DDDD4444")}, connect.CodeInvalidArgument},
		{"unknown fid", []string{"aaaa0001", "ffffffff"}, []*floatv1.BulkEditOperation{attachOp("dddd4444")}, connect.CodeNotFound},
		{"empty fid", []string{"aaaa0001", ""}, []*floatv1.BulkEditOperation{attachOp("dddd4444")}, connect.CodeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bulkEdit(t, h, tt.fids, tt.ops...)
			if code := connect.CodeOf(err); code != tt.want {
				t.Fatalf("err = %v (code %v), want %v", err, code, tt.want)
			}
			if after := readMonth(t, dir); after != before {
				t.Errorf("journal changed after failed bulk edit:\n%s", after)
			}
		})
	}

	// Detaching a document that no longer exists is allowed, so dangling
	// links can be cleaned up.
	got, err := bulkEdit(t, h, []string{"aaaa0002"}, detachOp("11111111"))
	if err != nil {
		t.Fatalf("detach missing document: %v", err)
	}
	if ids := got["aaaa0002"].DocumentIds; !slices.Equal(ids, []string{"22222222"}) {
		t.Errorf("aaaa0002 document_ids = %v, want [22222222]", ids)
	}
}

func TestImportStructuredTransactions_DocumentID(t *testing.T) {
	dir := serverledger.WriteDocsFixture(t)
	h := mustRealHandler(t, dir)
	serverledger.SeedTestDocument(t, dir, "dddd4444")
	serverledger.SeedTestDocument(t, dir, "eeee5555")
	ctx := t.Context()
	coffee := structuredTxn("2026-03-01", "Coffee", "expenses:food", "4.50")
	lunch := structuredTxn("2026-03-02", "Lunch", "expenses:food", "15.00")
	dinner := structuredTxn("2026-03-03", "Dinner", "expenses:food", "40.00")

	// Bad IDs fail on dry runs too, before anything is written.
	before := countTransactions(t, h)
	for _, tt := range []struct {
		id   string
		want connect.Code
	}{
		{"nope", connect.CodeInvalidArgument},
		{"ffff0000", connect.CodeNotFound},
	} {
		for _, dry := range []bool{true, false} {
			_, err := h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
				Transactions: []*floatv1.StructuredTransaction{coffee}, DryRun: dry, DocumentId: tt.id,
			}))
			if code := connect.CodeOf(err); code != tt.want {
				t.Errorf("document_id %q dry_run=%v: err = %v, want %v", tt.id, dry, err, tt.want)
			}
		}
	}
	if after := countTransactions(t, h); after != before {
		t.Fatalf("transaction count %d after rejected imports, want %d", after, before)
	}

	// Dry run previews the link.
	resp, err := h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee}, DryRun: true, DocumentId: "dddd4444",
	}))
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if ids := resp.Msg.Candidates[0].Transaction.DocumentIds; !slices.Equal(ids, []string{"dddd4444"}) {
		t.Errorf("dry-run candidate document_ids = %v, want [dddd4444]", ids)
	}

	// Import coffee without a document, then re-send it with lunch and a
	// document_id: coffee still dedupes (fingerprints ignore hidden meta) and
	// is not linked; lunch is written and linked.
	if _, err := h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee},
	})); err != nil {
		t.Fatalf("first import: %v", err)
	}
	resp, err = h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee, lunch}, DocumentId: "dddd4444",
	}))
	if err != nil {
		t.Fatalf("import with document: %v", err)
	}
	m := resp.Msg
	if m.ImportedCount != 1 || m.SkippedDuplicateCount != 1 || !m.Candidates[0].IsDuplicate {
		t.Fatalf("imported=%d skipped=%d dup0=%v, want 1/1/true", m.ImportedCount, m.SkippedDuplicateCount, m.Candidates[0].IsDuplicate)
	}
	if ids := m.Candidates[0].Transaction.DocumentIds; len(ids) != 0 {
		t.Errorf("skipped duplicate candidate document_ids = %v, want none", ids)
	}
	if ids := m.Candidates[1].Transaction.DocumentIds; !slices.Equal(ids, []string{"dddd4444"}) {
		t.Errorf("written candidate document_ids = %v, want [dddd4444]", ids)
	}
	tx := m.Transactions[0]
	if !slices.Equal(tx.DocumentIds, []string{"dddd4444"}) || tx.GetImportBatchId() != m.ImportBatchId {
		t.Errorf("written lunch = document_ids %v batch %q, want [dddd4444] and %q", tx.DocumentIds, tx.GetImportBatchId(), m.ImportBatchId)
	}
	if fids := linkedFIDs(t, h, "dddd4444"); !slices.Equal(fids, []string{tx.Fid}) {
		t.Errorf("tag:float-docs=dddd4444 = %v, want only lunch %s (skipped duplicate must not be linked)", fids, tx.Fid)
	}
	b, err := os.ReadFile(filepath.Join(dir, "2026", "03.journal"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "float-docs:dddd4444") != 1 {
		t.Errorf("2026/03.journal should hold exactly one float-docs:dddd4444 link:\n%s", b)
	}

	// A dry run shows the link only on candidates that would be written.
	resp, err = h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee, dinner}, DocumentId: "eeee5555", DryRun: true,
	}))
	if err != nil {
		t.Fatalf("dry run with duplicate: %v", err)
	}
	if c := resp.Msg.Candidates[0]; !c.IsDuplicate || len(c.Transaction.DocumentIds) != 0 {
		t.Errorf("dry-run duplicate candidate: dup=%v document_ids=%v, want true and none", c.IsDuplicate, c.Transaction.DocumentIds)
	}
	if c := resp.Msg.Candidates[1]; c.IsDuplicate || !slices.Equal(c.Transaction.DocumentIds, []string{"eeee5555"}) {
		t.Errorf("dry-run new candidate: dup=%v document_ids=%v, want false and [eeee5555]", c.IsDuplicate, c.Transaction.DocumentIds)
	}
	// With include_duplicates the duplicate would be written, so it shows the link.
	resp, err = h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee}, DocumentId: "eeee5555", DryRun: true, IncludeDuplicates: true,
	}))
	if err != nil {
		t.Fatalf("dry run include_duplicates: %v", err)
	}
	if c := resp.Msg.Candidates[0]; !c.IsDuplicate || !slices.Equal(c.Transaction.DocumentIds, []string{"eeee5555"}) {
		t.Errorf("dry-run include_duplicates candidate: dup=%v document_ids=%v, want true and [eeee5555]", c.IsDuplicate, c.Transaction.DocumentIds)
	}

	// Re-sending with a different document still dedupes everything.
	resp, err = h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{coffee, lunch}, DocumentId: "eeee5555",
	}))
	if err != nil {
		t.Fatalf("re-send: %v", err)
	}
	if resp.Msg.ImportedCount != 0 || resp.Msg.SkippedDuplicateCount != 2 {
		t.Errorf("re-send imported=%d skipped=%d, want 0/2", resp.Msg.ImportedCount, resp.Msg.SkippedDuplicateCount)
	}
	for i, c := range resp.Msg.Candidates {
		if len(c.Transaction.DocumentIds) != 0 {
			t.Errorf("re-send candidate %d document_ids = %v, want none (skipped)", i, c.Transaction.DocumentIds)
		}
	}
	if fids := linkedFIDs(t, h, "eeee5555"); len(fids) != 0 {
		t.Errorf("tag:float-docs=eeee5555 = %v, want none", fids)
	}

	// include_duplicates writes (and links) the duplicate too.
	resp, err = h.ImportStructuredTransactions(ctx, connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{lunch, dinner}, DocumentId: "eeee5555", IncludeDuplicates: true,
	}))
	if err != nil {
		t.Fatalf("include_duplicates: %v", err)
	}
	if resp.Msg.ImportedCount != 2 {
		t.Fatalf("include_duplicates imported=%d, want 2", resp.Msg.ImportedCount)
	}
	if fids := linkedFIDs(t, h, "eeee5555"); len(fids) != 2 {
		t.Errorf("tag:float-docs=eeee5555 = %v, want both written transactions", fids)
	}
}
