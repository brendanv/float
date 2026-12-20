package ledger_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	floatv1connect "github.com/brendanv/float/gen/float/v1/floatv1connect"
	"github.com/brendanv/float/internal/documents"
	serverledger "github.com/brendanv/float/internal/server/ledger"
)

var (
	testPDF = []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\ntrailer << >>\n%%EOF\n")
	testPNG = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte{0}, 32)...)
)

// docsHandler returns a real-hledger handler over the shared documents
// fixture (fids aaaa0001..aaaa0003, see WriteDocsFixture).
func docsHandler(t *testing.T) (*serverledger.Handler, string) {
	t.Helper()
	dir := serverledger.WriteDocsFixture(t)
	return mustRealHandler(t, dir), dir
}

func upload(t *testing.T, h *serverledger.Handler, req *floatv1.UploadDocumentRequest) *floatv1.UploadDocumentResponse {
	t.Helper()
	resp, err := h.UploadDocument(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("UploadDocument(%s): %v", req.Filename, err)
	}
	return resp.Msg
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func monthJournal(t *testing.T, dir string) string {
	t.Helper()
	return readFile(t, filepath.Join(dir, "2026", "01.journal"))
}

func TestUploadDocument(t *testing.T) {
	h, dir := docsHandler(t)

	pdf := upload(t, h, &floatv1.UploadDocumentRequest{
		Filename: "../../statements/chase-2026-01.pdf",
		Content:  testPDF,
		Title:    "Chase January",
		Date:     "2026-01-31",
		Notes:    "checking",
		Labels:   []string{" statement ", "chase", "statement"},
	})
	d := pdf.Document
	if pdf.AlreadyExisted {
		t.Error("first upload reported already_existed")
	}
	if !documents.ValidID(d.Id) || d.Filename != "chase-2026-01.pdf" || d.ContentType != "application/pdf" ||
		d.Size != int64(len(testPDF)) || d.Title != "Chase January" || d.Date != "2026-01-31" || d.Notes != "checking" ||
		!slices.Equal(d.Labels, []string{"chase", "statement"}) || len(d.LinkedFids) != 0 || d.UploadedAt == "" || len(d.Sha256) != 64 {
		t.Errorf("unexpected document: %+v", d)
	}
	blob := filepath.Join(dir, "documents", d.Id+".pdf")
	if readFile(t, blob) != string(testPDF) {
		t.Errorf("blob %s does not hold the uploaded bytes", blob)
	}

	png := upload(t, h, &floatv1.UploadDocumentRequest{Filename: `C:\Users\me\receipt.png`, Content: testPNG})
	if png.Document.ContentType != "image/png" || png.Document.Filename != "receipt.png" {
		t.Errorf("png document = %+v", png.Document)
	}
	if _, err := os.Stat(filepath.Join(dir, "documents", png.Document.Id+".png")); err != nil {
		t.Errorf("png blob: %v", err)
	}

	t.Run("dedupe returns existing document and ignores metadata", func(t *testing.T) {
		before := readFile(t, documents.FilePath(dir))
		again := upload(t, h, &floatv1.UploadDocumentRequest{
			Filename: "other.pdf", Content: testPDF, Title: "ignored", Labels: []string{"ignored"},
		})
		if !again.AlreadyExisted || again.Document.Id != d.Id || again.Document.Title != "Chase January" ||
			again.Document.Filename != "chase-2026-01.pdf" || slices.Contains(again.Document.Labels, "ignored") {
			t.Errorf("dedupe response = %+v", again)
		}
		if after := readFile(t, documents.FilePath(dir)); after != before {
			t.Errorf("documents.json changed on dedupe:\n%s", after)
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "documents"))
		if len(entries) != 2 {
			t.Errorf("documents/ has %d files, want 2", len(entries))
		}
	})

	heic := append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00"), bytes.Repeat([]byte{1}, 16)...)
	tooLarge := make([]byte, documents.MaxSize+1)
	copy(tooLarge, testPDF)
	for _, tc := range []struct {
		name    string
		req     *floatv1.UploadDocumentRequest
		wantMsg string
	}{
		{"empty content", &floatv1.UploadDocumentRequest{Filename: "a.pdf"}, "content is required"},
		{"html", &floatv1.UploadDocumentRequest{Filename: "a.html", Content: []byte("<html><script>x</script></html>")}, "unsupported document type"},
		{"svg", &floatv1.UploadDocumentRequest{Filename: "a.svg", Content: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)}, "unsupported document type"},
		{"heic", &floatv1.UploadDocumentRequest{Filename: "a.heic", Content: heic}, "HEIC"},
		{"text with another name", &floatv1.UploadDocumentRequest{Filename: "export.log", Content: []byte("date,amount\n2026-01-01,10\n")}, "named *.csv, *.txt, *.md or *.json"},
		{"html named csv", &floatv1.UploadDocumentRequest{Filename: "a.csv", Content: []byte("<html><script>x</script></html>")}, "unsupported document type"},
		{"svg named csv", &floatv1.UploadDocumentRequest{Filename: "a.csv", Content: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)}, "unsupported document type"},
		{"too large", &floatv1.UploadDocumentRequest{Filename: "a.pdf", Content: tooLarge}, "maximum"},
		{"bad date", &floatv1.UploadDocumentRequest{Filename: "a.pdf", Content: testPDF, Date: "2026-13-01"}, "YYYY-MM-DD"},
		{"empty filename", &floatv1.UploadDocumentRequest{Filename: " / ", Content: testPDF}, "filename is required"},
		{"empty attach fid", &floatv1.UploadDocumentRequest{Filename: "a.pdf", Content: testPDF, AttachFids: []string{""}}, "attach_fids"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.UploadDocument(t.Context(), connect.NewRequest(tc.req))
			if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("err = %v, want InvalidArgument containing %q", err, tc.wantMsg)
			}
		})
	}
}

// A .csv is stored as a plain attachment (text/csv, no import batch), can be
// attached to transactions in the same call, and is never mistaken for an
// import batch's original file even when a batch's transactions link it.
func TestUploadDocument_CSV(t *testing.T) {
	h, dir := docsHandler(t)
	csv := []byte("date,description,amount\n2026-01-15,COFFEE,-4.50\n")

	resp := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "bank-export.csv", Content: csv, AttachFids: []string{"aaaa0001"}})
	d := resp.Document
	if d.ContentType != documents.ContentTypeCSV || d.ImportBatchId != "" || d.Filename != "bank-export.csv" ||
		d.Size != int64(len(csv)) || !slices.Equal(d.LinkedFids, []string{"aaaa0001"}) {
		t.Errorf("csv document = %+v", d)
	}
	if got := readFile(t, filepath.Join(dir, "documents", d.Id+".csv")); got != string(csv) {
		t.Errorf("blob holds %q, want the uploaded bytes", got)
	}
	content, err := h.GetDocumentContent(t.Context(), connect.NewRequest(&floatv1.GetDocumentContentRequest{Id: d.Id}))
	if err != nil || content.Msg.ContentType != documents.ContentTypeCSV || string(content.Msg.Content) != string(csv) {
		t.Errorf("GetDocumentContent = %+v err %v", content, err)
	}

	// A structured import that links the uploaded CSV doesn't make it that
	// batch's original file.
	imp, err := h.ImportStructuredTransactions(t.Context(), connect.NewRequest(&floatv1.ImportStructuredTransactionsRequest{
		Transactions: []*floatv1.StructuredTransaction{structuredTxn("2026-03-01", "Coffee", "expenses:food", "4.50")},
		DocumentId:   d.Id,
	}))
	if err != nil || imp.Msg.ImportedCount != 1 {
		t.Fatalf("ImportStructuredTransactions = %+v err %v", imp, err)
	}
	if _, err := getImportFile(t, h, imp.Msg.ImportBatchId); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetImportFile err = %v, want NotFound", err)
	}
	list, err := h.ListImports(t.Context(), connect.NewRequest(&floatv1.ListImportsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list.Msg.Imports {
		if s.DocumentId != "" {
			t.Errorf("import %s document_id = %q, want empty", s.ImportBatchId, s.DocumentId)
		}
	}
}

func TestUploadDocument_Attach(t *testing.T) {
	t.Run("links transactions and keeps hidden meta", func(t *testing.T) {
		h, dir := docsHandler(t)
		resp := upload(t, h, &floatv1.UploadDocumentRequest{
			Filename: "receipt.png", Content: testPNG, AttachFids: []string{"aaaa0001", "aaaa0002"},
		})
		id := resp.Document.Id
		if !slices.Equal(resp.Document.LinkedFids, []string{"aaaa0001", "aaaa0002"}) {
			t.Errorf("linked_fids = %v", resp.Document.LinkedFids)
		}
		text := monthJournal(t, dir)
		for _, want := range []string{
			"float-docs:" + id,
			"float-docs:" + documents.FormatLinks([]string{"11111111", "22222222", id}),
			"float-import:csv/2026-01-05-abcd1234",
			"float-stripe-txn:fctxn_123",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("journal missing %q:\n%s", want, text)
			}
		}
		// The link is queryable the way agents and the web UI find it.
		txns, err := h.ListTransactions(t.Context(), connect.NewRequest(&floatv1.ListTransactionsRequest{Query: []string{"tag:float-docs=" + id}}))
		if err != nil || len(txns.Msg.Transactions) != 2 {
			t.Errorf("tag:float-docs=%s matched %d (err %v), want 2", id, len(txns.Msg.GetTransactions()), err)
		}
	})

	t.Run("already-existing document is linked too", func(t *testing.T) {
		h, dir := docsHandler(t)
		first := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG})
		docsBefore := readFile(t, documents.FilePath(dir))
		again := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG, AttachFids: []string{"aaaa0003"}})
		if !again.AlreadyExisted || again.Document.Id != first.Document.Id || !slices.Equal(again.Document.LinkedFids, []string{"aaaa0003"}) {
			t.Errorf("response = %+v", again)
		}
		if readFile(t, documents.FilePath(dir)) != docsBefore {
			t.Error("documents.json changed when re-uploading an existing document")
		}
		if !strings.Contains(monthJournal(t, dir), "float-docs:"+first.Document.Id) {
			t.Error("journal missing link to the existing document")
		}
	})

	t.Run("unknown fid writes nothing", func(t *testing.T) {
		h, dir := docsHandler(t)
		existing := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG})
		docsBefore := readFile(t, documents.FilePath(dir))
		journalBefore := monthJournal(t, dir)
		_, err := h.UploadDocument(t.Context(), connect.NewRequest(&floatv1.UploadDocumentRequest{
			Filename: "s.pdf", Content: testPDF, AttachFids: []string{"aaaa0001", "deadbeef"},
		}))
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("err = %v, want NotFound", err)
		}
		if readFile(t, documents.FilePath(dir)) != docsBefore {
			t.Error("documents.json changed")
		}
		if monthJournal(t, dir) != journalBefore {
			t.Error("journal changed")
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "documents"))
		if len(entries) != 1 || entries[0].Name() != existing.Document.Id+".png" {
			t.Errorf("documents/ = %v, want only the earlier upload", entries)
		}
	})
}

func TestDocumentWrites_Undoable(t *testing.T) {
	dir := serverledger.WriteDocsFixture(t)
	h, snap := mustRealHandlerWithSnap(t, dir)
	if err := snap.Commit(t.Context(), "seed"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	path, handler := floatv1connect.NewLedgerServiceHandler(h, connect.WithInterceptors(serverledger.NewUndoInterceptor()))
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := floatv1connect.NewLedgerServiceClient(srv.Client(), srv.URL)
	ctx := t.Context()

	undo := func(trailer http.Header, what string) {
		t.Helper()
		snapshot := trailer.Get(serverledger.SnapshotTrailer)
		if len(snapshot) != 40 {
			t.Fatalf("%s: trailer %s = %q, want a commit hash", what, serverledger.SnapshotTrailer, snapshot)
		}
		if _, err := c.UndoSnapshot(ctx, connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: snapshot})); err != nil {
			t.Fatalf("%s: UndoSnapshot: %v", what, err)
		}
	}
	docsOnDisk := func() []documents.Document {
		t.Helper()
		docs, err := documents.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return docs
	}

	// Upload, then undo: the blob and the documents.json entry are gone.
	up, err := c.UploadDocument(ctx, connect.NewRequest(&floatv1.UploadDocumentRequest{Filename: "s.pdf", Content: testPDF}))
	if err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(dir, "documents", up.Msg.Document.Id+".pdf")
	if _, err := os.Stat(blob); err != nil {
		t.Fatalf("blob not written: %v", err)
	}
	snaps, err := snap.List(ctx, 1)
	if err != nil || len(snaps) != 1 || snaps[0].Message != "upload document s.pdf" {
		t.Errorf("latest snapshot = %+v (err %v), want message %q", snaps, err, "upload document s.pdf")
	}
	undo(up.Trailer(), "upload")
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Errorf("blob still present after undo: %v", err)
	}
	if docs := docsOnDisk(); len(docs) != 0 {
		t.Errorf("documents after undo = %v, want none", docs)
	}

	// An upload that dedupes onto an existing document writes nothing, so it
	// offers no undo.
	up, err = c.UploadDocument(ctx, connect.NewRequest(&floatv1.UploadDocumentRequest{Filename: "s.pdf", Content: testPDF}))
	if err != nil {
		t.Fatal(err)
	}
	id := up.Msg.Document.Id
	blob = filepath.Join(dir, "documents", id+".pdf")
	again, err := c.UploadDocument(ctx, connect.NewRequest(&floatv1.UploadDocumentRequest{Filename: "copy.pdf", Content: testPDF}))
	if err != nil {
		t.Fatal(err)
	}
	if !again.Msg.AlreadyExisted {
		t.Fatal("second upload of the same bytes did not dedupe")
	}
	if got := again.Trailer().Get(serverledger.SnapshotTrailer); got != "" {
		t.Errorf("dedupe upload set trailer %q, want none", got)
	}

	// Update, then undo: the title is back to empty.
	title := "March statement"
	upd, err := c.UpdateDocument(ctx, connect.NewRequest(&floatv1.UpdateDocumentRequest{Id: id, Title: &title}))
	if err != nil {
		t.Fatal(err)
	}
	undo(upd.Trailer(), "update")
	if docs := docsOnDisk(); len(docs) != 1 || docs[0].Title != "" {
		t.Errorf("documents after undoing update = %+v, want one with no title", docs)
	}

	// Delete (with unlink), then undo: the document, its blob and its link
	// are all back.
	if _, err := c.BulkEditTransactions(ctx, connect.NewRequest(&floatv1.BulkEditTransactionsRequest{
		Fids:       []string{"aaaa0003"},
		Operations: []*floatv1.BulkEditOperation{{Operation: &floatv1.BulkEditOperation_AttachDocument{AttachDocument: &floatv1.AttachDocumentOperation{DocumentId: id}}}},
	})); err != nil {
		t.Fatal(err)
	}
	del, err := c.DeleteDocument(ctx, connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: id, Unlink: true}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Fatalf("blob still present after delete: %v", err)
	}
	undo(del.Trailer(), "delete")
	if _, err := os.Stat(blob); err != nil {
		t.Errorf("blob not restored by undo: %v", err)
	}
	if docs := docsOnDisk(); len(docs) != 1 || docs[0].ID != id {
		t.Errorf("documents after undoing delete = %+v, want %s", docs, id)
	}
	if !strings.Contains(monthJournal(t, dir), "float-docs:"+id) {
		t.Errorf("link not restored by undo:\n%s", monthJournal(t, dir))
	}
}

func TestListDocuments(t *testing.T) {
	h, dir := docsHandler(t)
	// Distinct content per document so none dedupe.
	content := func(i int) []byte { return append(slices.Clone(testPDF), byte(i)) }
	stmt := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "chase.pdf", Content: content(1), Date: "2026-01-31", Labels: []string{"statement", "chase"}}).Document
	rcpt := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "hardware.pdf", Content: content(2), Date: "2026-01-10", Title: "Hammer", Labels: []string{"receipt"}, AttachFids: []string{"aaaa0002"}}).Document
	amex := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "amex.pdf", Content: content(3), Date: "2026-02-28", Notes: "Platinum card", Labels: []string{"statement"}}).Document
	undated := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "misc.pdf", Content: content(4)}).Document
	// Pin the undated document's upload time: its date falls back to it.
	stored, err := documents.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range stored {
		if stored[i].ID == undated.Id {
			stored[i].UploadedAt = time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
		}
	}
	if err := documents.Save(dir, stored); err != nil {
		t.Fatal(err)
	}

	ids := func(resp *floatv1.ListDocumentsResponse) []string {
		out := make([]string, len(resp.Documents))
		for i, d := range resp.Documents {
			out[i] = d.Id
		}
		return out
	}
	for _, tc := range []struct {
		name      string
		req       *floatv1.ListDocumentsRequest
		want      []string
		wantTotal int32
	}{
		// The undated document falls back to its upload date (2026-03-15), so it sorts first.
		{"all newest first", &floatv1.ListDocumentsRequest{}, []string{undated.Id, amex.Id, stmt.Id, rcpt.Id}, 4},
		{"label", &floatv1.ListDocumentsRequest{Labels: []string{"statement"}}, []string{amex.Id, stmt.Id}, 2},
		{"all labels required", &floatv1.ListDocumentsRequest{Labels: []string{"statement", "chase"}}, []string{stmt.Id}, 1},
		{"linked", &floatv1.ListDocumentsRequest{LinkFilter: floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_LINKED}, []string{rcpt.Id}, 1},
		{"unlinked", &floatv1.ListDocumentsRequest{LinkFilter: floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_UNLINKED}, []string{undated.Id, amex.Id, stmt.Id}, 3},
		{"date range inclusive", &floatv1.ListDocumentsRequest{DateFrom: "2026-01-10", DateTo: "2026-01-31"}, []string{stmt.Id, rcpt.Id}, 2},
		{"date falls back to upload date", &floatv1.ListDocumentsRequest{DateFrom: "2026-03-15"}, []string{undated.Id}, 1},
		{"date_to only", &floatv1.ListDocumentsRequest{DateTo: "2026-01-30"}, []string{rcpt.Id}, 1},
		{"search filename", &floatv1.ListDocumentsRequest{Search: "CHASE"}, []string{stmt.Id}, 1},
		{"search title", &floatv1.ListDocumentsRequest{Search: "hammer"}, []string{rcpt.Id}, 1},
		{"search notes", &floatv1.ListDocumentsRequest{Search: "platinum"}, []string{amex.Id}, 1},
		{"paging", &floatv1.ListDocumentsRequest{Limit: 2, Offset: 1}, []string{amex.Id, stmt.Id}, 4},
		{"offset past end", &floatv1.ListDocumentsRequest{Offset: 10}, []string{}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := h.ListDocuments(t.Context(), connect.NewRequest(tc.req))
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(resp.Msg); !slices.Equal(got, tc.want) || resp.Msg.Total != tc.wantTotal {
				t.Errorf("ids = %v total %d, want %v total %d", got, resp.Msg.Total, tc.want, tc.wantTotal)
			}
		})
	}

	t.Run("linked_fids populated", func(t *testing.T) {
		resp, err := h.ListDocuments(t.Context(), connect.NewRequest(&floatv1.ListDocumentsRequest{Search: "hardware"}))
		if err != nil || len(resp.Msg.Documents) != 1 || !slices.Equal(resp.Msg.Documents[0].LinkedFids, []string{"aaaa0002"}) {
			t.Errorf("resp = %+v err %v", resp, err)
		}
	})

	t.Run("same date orders by upload time desc", func(t *testing.T) {
		later := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "chase2.pdf", Content: content(5), Date: "2026-01-31"}).Document
		// Force the second upload to be strictly later than the first.
		all, _ := documents.Load(dir)
		for i := range all {
			if all[i].ID == later.Id {
				all[i].UploadedAt = all[i].UploadedAt.Add(24 * time.Hour)
			}
		}
		if err := documents.Save(dir, all); err != nil {
			t.Fatal(err)
		}
		resp, err := h.ListDocuments(t.Context(), connect.NewRequest(&floatv1.ListDocumentsRequest{DateFrom: "2026-01-31", DateTo: "2026-01-31"}))
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(resp.Msg); !slices.Equal(got, []string{later.Id, stmt.Id}) {
			t.Errorf("ids = %v, want [%s %s]", got, later.Id, stmt.Id)
		}
	})

	for _, tc := range []struct {
		name string
		req  *floatv1.ListDocumentsRequest
	}{
		{"bad date_from", &floatv1.ListDocumentsRequest{DateFrom: "jan"}},
		{"bad link filter", &floatv1.ListDocumentsRequest{LinkFilter: 99}},
		{"negative limit", &floatv1.ListDocumentsRequest{Limit: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.ListDocuments(t.Context(), connect.NewRequest(tc.req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("err = %v, want InvalidArgument", err)
			}
		})
	}

	t.Run("empty data dir", func(t *testing.T) {
		h, _ := docsHandler(t)
		resp, err := h.ListDocuments(t.Context(), connect.NewRequest(&floatv1.ListDocumentsRequest{}))
		if err != nil || len(resp.Msg.Documents) != 0 || resp.Msg.Total != 0 {
			t.Errorf("resp = %+v err %v", resp, err)
		}
	})
}

func TestGetDocument(t *testing.T) {
	h, _ := docsHandler(t)
	d := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG, Title: "Receipt", AttachFids: []string{"aaaa0003"}}).Document

	got, err := h.GetDocument(t.Context(), connect.NewRequest(&floatv1.GetDocumentRequest{Id: d.Id}))
	if err != nil || got.Msg.Document.Title != "Receipt" || !slices.Equal(got.Msg.Document.LinkedFids, []string{"aaaa0003"}) {
		t.Errorf("GetDocument = %+v err %v", got, err)
	}
	content, err := h.GetDocumentContent(t.Context(), connect.NewRequest(&floatv1.GetDocumentContentRequest{Id: d.Id}))
	if err != nil || !bytes.Equal(content.Msg.Content, testPNG) || content.Msg.ContentType != "image/png" || content.Msg.Filename != "r.png" {
		t.Errorf("GetDocumentContent = %+v err %v", content, err)
	}

	for _, tc := range []struct {
		id   string
		code connect.Code
	}{
		{"", connect.CodeInvalidArgument},
		{"../../etc", connect.CodeInvalidArgument},
		{"ABCDEF12", connect.CodeInvalidArgument},
		{"deadbeef", connect.CodeNotFound},
	} {
		if _, err := h.GetDocument(t.Context(), connect.NewRequest(&floatv1.GetDocumentRequest{Id: tc.id})); connect.CodeOf(err) != tc.code {
			t.Errorf("GetDocument(%q) err = %v, want %v", tc.id, err, tc.code)
		}
		if _, err := h.GetDocumentContent(t.Context(), connect.NewRequest(&floatv1.GetDocumentContentRequest{Id: tc.id})); connect.CodeOf(err) != tc.code {
			t.Errorf("GetDocumentContent(%q) err = %v, want %v", tc.id, err, tc.code)
		}
	}
}

func TestUpdateDocument(t *testing.T) {
	h, dir := docsHandler(t)
	d := upload(t, h, &floatv1.UploadDocumentRequest{
		Filename: "s.pdf", Content: testPDF, Title: "Old", Date: "2026-01-31", Notes: "keep", Labels: []string{"a", "b"},
	}).Document
	str := func(s string) *string { return &s }

	resp, err := h.UpdateDocument(t.Context(), connect.NewRequest(&floatv1.UpdateDocumentRequest{
		Id: d.Id, Title: str("New"), Date: str(""), AddLabels: []string{"c", "a", " "}, RemoveLabels: []string{"b", "zzz"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	u := resp.Msg.Document
	if u.Title != "New" || u.Date != "" || u.Notes != "keep" || !slices.Equal(u.Labels, []string{"a", "c"}) || u.Filename != "s.pdf" {
		t.Errorf("updated = %+v", u)
	}
	stored, _ := documents.Load(dir)
	if len(stored) != 1 || stored[0].Title != "New" || stored[0].Date != "" || !slices.Equal(stored[0].Labels, []string{"a", "c"}) {
		t.Errorf("stored = %+v", stored)
	}

	t.Run("no-op writes nothing", func(t *testing.T) {
		before := readFile(t, documents.FilePath(dir))
		resp, err := h.UpdateDocument(t.Context(), connect.NewRequest(&floatv1.UpdateDocumentRequest{Id: d.Id, Title: str("New"), AddLabels: []string{"a"}}))
		if err != nil || resp.Msg.Document.Title != "New" {
			t.Fatalf("resp %+v err %v", resp, err)
		}
		if readFile(t, documents.FilePath(dir)) != before {
			t.Error("documents.json rewritten by a no-op update")
		}
	})

	for _, tc := range []struct {
		name string
		req  *floatv1.UpdateDocumentRequest
		code connect.Code
	}{
		{"bad id", &floatv1.UpdateDocumentRequest{Id: "nope"}, connect.CodeInvalidArgument},
		{"unknown id", &floatv1.UpdateDocumentRequest{Id: "deadbeef", Title: str("x")}, connect.CodeNotFound},
		{"bad date", &floatv1.UpdateDocumentRequest{Id: d.Id, Date: str("2026/01/01")}, connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.UpdateDocument(t.Context(), connect.NewRequest(tc.req)); connect.CodeOf(err) != tc.code {
				t.Errorf("err = %v, want %v", err, tc.code)
			}
		})
	}
}

func TestDeleteDocument(t *testing.T) {
	t.Run("refused while linked, then unlink", func(t *testing.T) {
		h, dir := docsHandler(t)
		d := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG, AttachFids: []string{"aaaa0001", "aaaa0003"}}).Document
		blob := filepath.Join(dir, "documents", d.Id+".png")

		_, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: d.Id}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "aaaa0001") || !strings.Contains(err.Error(), "aaaa0003") {
			t.Fatalf("err = %v, want FailedPrecondition listing both fids", err)
		}
		if _, err := os.Stat(blob); err != nil {
			t.Fatalf("blob removed by refused delete: %v", err)
		}

		resp, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: d.Id, Unlink: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(resp.Msg.UnlinkedFids, []string{"aaaa0001", "aaaa0003"}) {
			t.Errorf("unlinked_fids = %v", resp.Msg.UnlinkedFids)
		}
		text := monthJournal(t, dir)
		if strings.Contains(text, d.Id) {
			t.Errorf("journal still references %s:\n%s", d.Id, text)
		}
		if !strings.Contains(text, "float-import:csv/2026-01-05-abcd1234") || !strings.Contains(text, "float-docs:11111111 22222222") {
			t.Errorf("unlink dropped unrelated hidden meta:\n%s", text)
		}
		if _, err := os.Stat(blob); !os.IsNotExist(err) {
			t.Errorf("blob still present: %v", err)
		}
		if docs, _ := documents.Load(dir); len(docs) != 0 {
			t.Errorf("documents.json still lists %v", docs)
		}
	})

	t.Run("unlinked document", func(t *testing.T) {
		h, dir := docsHandler(t)
		keep := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "keep.pdf", Content: testPDF}).Document
		d := upload(t, h, &floatv1.UploadDocumentRequest{Filename: "r.png", Content: testPNG}).Document
		journalBefore := monthJournal(t, dir)
		resp, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: d.Id}))
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Msg.UnlinkedFids) != 0 {
			t.Errorf("unlinked_fids = %v, want none", resp.Msg.UnlinkedFids)
		}
		docs, _ := documents.Load(dir)
		if len(docs) != 1 || docs[0].ID != keep.Id {
			t.Errorf("documents = %v, want only %s", docs, keep.Id)
		}
		if _, err := os.Stat(filepath.Join(dir, "documents", d.Id+".png")); !os.IsNotExist(err) {
			t.Errorf("blob still present: %v", err)
		}
		if monthJournal(t, dir) != journalBefore {
			t.Error("journal changed")
		}
		if _, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: d.Id})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("second delete err = %v, want NotFound", err)
		}
	})

	t.Run("bad id", func(t *testing.T) {
		h, _ := docsHandler(t)
		if _, err := h.DeleteDocument(t.Context(), connect.NewRequest(&floatv1.DeleteDocumentRequest{Id: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("err = %v, want InvalidArgument", err)
		}
	})
}
