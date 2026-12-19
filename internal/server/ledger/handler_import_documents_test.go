package ledger_test

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	floatv1connect "github.com/brendanv/float/gen/float/v1/floatv1connect"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/gitsnap"
	"github.com/brendanv/float/internal/hledger"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/testgen"
	"github.com/brendanv/float/internal/txlock"
)

func importDocsHandler(t *testing.T) (*serverledger.Handler, string) {
	t.Helper()
	dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 310, NumTxns: 0, WithFIDs: true})
	rulesText := "skip 1\nfields date, description, amount\naccount1 assets:checking\naccount2 expenses:misc\n"
	if err := os.WriteFile(filepath.Join(dir, "bank.rules"), []byte(rulesText), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := hledger.New("hledger", dir+"/main.journal")
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	cfg := &config.Config{BankProfiles: []config.BankProfile{{Name: "Test Bank", RulesFile: "bank.rules"}}}
	return serverledger.NewHandler(c, txlock.New(dir, c), dir, "", nil, nil, cfg, nil), dir
}

func importedDocIDs(t *testing.T, h *serverledger.Handler, batchID string) map[string][]string {
	t.Helper()
	resp, err := h.GetImportedTransactions(t.Context(), connect.NewRequest(&floatv1.GetImportedTransactionsRequest{ImportBatchId: batchID}))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, tx := range resp.Msg.Transactions {
		out[tx.Fid] = tx.DocumentIds
	}
	return out
}

func getImportFile(t *testing.T, h *serverledger.Handler, batchID string) (*floatv1.GetImportFileResponse, error) {
	t.Helper()
	resp, err := h.GetImportFile(t.Context(), connect.NewRequest(&floatv1.GetImportFileRequest{ImportBatchId: batchID}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func TestImportTransactionsStoresCSVDocument(t *testing.T) {
	h, dir := importDocsHandler(t)
	csv := []byte("date,description,amount\n2026-01-15,COFFEE,-4.50\n2026-01-16,LUNCH,-12.00\n")

	first, err := importTransactions(t, h, &floatv1.ImportTransactionsRequest{CsvData: csv, ProfileName: "Test Bank", CandidateIndices: []int32{0}})
	if err != nil {
		t.Fatal(err)
	}
	if first.ImportedCount != 1 {
		t.Fatalf("imported %d, want 1", first.ImportedCount)
	}
	docs, err := documents.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 {
		t.Fatalf("documents = %+v, want 1", docs)
	}
	doc := docs[0]
	if doc.ContentType != documents.ContentTypeCSV || doc.ImportBatchID != first.ImportBatchId ||
		doc.Filename != documents.ImportCSVFilename(first.ImportBatchId) || !slices.Equal(doc.Labels, []string{"csv", "import"}) {
		t.Errorf("document = %+v", doc)
	}
	if data, err := os.ReadFile(documents.BlobPath(dir, doc)); err != nil || string(data) != string(csv) {
		t.Errorf("blob = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "uploads")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("uploads dir exists (%v)", err)
	}
	for fid, ids := range importedDocIDs(t, h, first.ImportBatchId) {
		if !slices.Equal(ids, []string{doc.ID}) {
			t.Errorf("transaction %s document_ids = %v, want [%s]", fid, ids, doc.ID)
		}
	}

	got, err := getImportFile(t, h, first.ImportBatchId)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.CsvContent) != string(csv) || got.DocumentId != doc.ID || got.Filename != doc.Filename {
		t.Errorf("GetImportFile = %q %q %q", got.CsvContent, got.Filename, got.DocumentId)
	}

	// The same file again, importing the other row: the document is reused
	// (keeping the first batch) and the new batch resolves to it by link.
	second, err := importTransactions(t, h, &floatv1.ImportTransactionsRequest{CsvData: csv, ProfileName: "Test Bank", CandidateIndices: []int32{1}})
	if err != nil {
		t.Fatal(err)
	}
	if second.ImportedCount != 1 {
		t.Fatalf("second import: imported %d, want 1", second.ImportedCount)
	}
	if docs, _ := documents.Load(dir); len(docs) != 1 || docs[0].ImportBatchID != first.ImportBatchId {
		t.Errorf("after re-import documents = %+v", docs)
	}
	got2, err := getImportFile(t, h, second.ImportBatchId)
	if err != nil {
		t.Fatal(err)
	}
	if got2.DocumentId != doc.ID || string(got2.CsvContent) != string(csv) {
		t.Errorf("second GetImportFile = %+v", got2)
	}

	// All duplicates: nothing imported, no document change.
	third, err := importTransactions(t, h, &floatv1.ImportTransactionsRequest{CsvData: []byte(string(csv) + "\n"), ProfileName: "Test Bank", CandidateIndices: []int32{0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	if third.ImportedCount != 0 {
		t.Fatalf("third import: imported %d, want 0", third.ImportedCount)
	}
	if docs, _ := documents.Load(dir); len(docs) != 1 {
		t.Errorf("all-duplicate import stored a document: %+v", docs)
	}

	list, err := h.ListImports(t.Context(), connect.NewRequest(&floatv1.ListImportsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Msg.Imports) != 2 {
		t.Fatalf("ListImports = %+v", list.Msg.Imports)
	}
	for _, s := range list.Msg.Imports {
		if s.DocumentId != doc.ID {
			t.Errorf("ListImports %s document_id = %q, want %s", s.ImportBatchId, s.DocumentId, doc.ID)
		}
	}

	// GetDocument exposes the batch.
	gd, err := h.GetDocument(t.Context(), connect.NewRequest(&floatv1.GetDocumentRequest{Id: doc.ID}))
	if err != nil {
		t.Fatal(err)
	}
	if gd.Msg.Document.ImportBatchId != first.ImportBatchId || len(gd.Msg.Document.LinkedFids) != 2 {
		t.Errorf("GetDocument = %+v", gd.Msg.Document)
	}

	// UpdateDocument keeps the batch and content type.
	title := "January"
	up, err := h.UpdateDocument(t.Context(), connect.NewRequest(&floatv1.UpdateDocumentRequest{Id: doc.ID, Title: &title}))
	if err != nil {
		t.Fatal(err)
	}
	if up.Msg.Document.ImportBatchId != first.ImportBatchId || up.Msg.Document.ContentType != documents.ContentTypeCSV {
		t.Errorf("UpdateDocument = %+v", up.Msg.Document)
	}

	// Deleting the document leaves the batch without a file.
	if _, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: doc.ID, Unlink: true})); err != nil {
		t.Fatal(err)
	}
	if _, err := getImportFile(t, h, first.ImportBatchId); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetImportFile after delete: %v, want NotFound", err)
	}
}

func TestGetImportFileLegacyFallback(t *testing.T) {
	h, dir := importDocsHandler(t)
	legacy := filepath.Join(dir, "uploads", "bank", "2026-01-01-aaaaaaaa.csv")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("a,b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := getImportFile(t, h, "bank/2026-01-01-aaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.CsvContent) != "a,b\n" || got.Filename != "bank/2026-01-01-aaaaaaaa.csv" || got.DocumentId != "" {
		t.Errorf("legacy GetImportFile = %+v", got)
	}

	tests := []struct {
		batch string
		code  connect.Code
	}{
		{"", connect.CodeInvalidArgument},
		{"../../etc/passwd", connect.CodeInvalidArgument},
		{"bank/2026-01-02-bbbbbbbb", connect.CodeNotFound},
	}
	for _, tt := range tests {
		if _, err := getImportFile(t, h, tt.batch); connect.CodeOf(err) != tt.code {
			t.Errorf("GetImportFile(%q) = %v, want %v", tt.batch, err, tt.code)
		}
	}
}

// Undoing a CSV import removes the document it stored along with the
// transactions.
func TestUndoImportRemovesCSVDocument(t *testing.T) {
	dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 311, NumTxns: 1, WithFIDs: true})
	if err := os.WriteFile(filepath.Join(dir, "bank.rules"), []byte("skip 1\nfields date, description, amount\naccount1 assets:checking\naccount2 expenses:misc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := hledger.New("hledger", dir+"/main.journal")
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	snap, err := gitsnap.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.Commit(t.Context(), "seed"); err != nil {
		t.Fatal(err)
	}
	lock := txlock.New(dir, c)
	lock.SetSnap(snap)
	cfg := &config.Config{BankProfiles: []config.BankProfile{{Name: "Test Bank", RulesFile: "bank.rules"}}}
	h := serverledger.NewHandler(c, lock, dir, "", nil, snap, cfg, nil)
	mux := http.NewServeMux()
	path, handler := floatv1connect.NewLedgerServiceHandler(h, connect.WithInterceptors(serverledger.NewUndoInterceptor()))
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := floatv1connect.NewLedgerServiceClient(srv.Client(), srv.URL)

	stream, err := client.ImportTransactions(t.Context(), connect.NewRequest(&floatv1.ImportTransactionsRequest{
		CsvData: []byte("date,description,amount\n2026-01-15,COFFEE,-4.50\n"), ProfileName: "Test Bank", CandidateIndices: []int32{0},
	}))
	if err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	hash := stream.ResponseTrailer().Get(serverledger.SnapshotTrailer)
	if len(hash) != 40 {
		t.Fatalf("import trailer = %q, want a snapshot hash", hash)
	}
	docs, err := documents.Load(dir)
	if err != nil || len(docs) != 1 {
		t.Fatalf("after import documents = %+v, %v", docs, err)
	}
	blob := documents.BlobPath(dir, docs[0])

	if _, err := client.UndoSnapshot(t.Context(), connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: hash})); err != nil {
		t.Fatal(err)
	}
	if docs, err := documents.Load(dir); err != nil || len(docs) != 0 {
		t.Errorf("after undo documents = %+v, %v", docs, err)
	}
	if _, err := os.Stat(blob); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("blob still exists after undo (%v)", err)
	}
}
