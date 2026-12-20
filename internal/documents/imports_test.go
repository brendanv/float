package documents

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestSniffRejectsCSV(t *testing.T) {
	for _, data := range []string{
		"date,description,amount\n2026-01-15,COFFEE,-4.50\n",
		"\"Date\",\"Amount\"\r\n\"01/15/2026\",\"-4.50\"\r\n",
	} {
		if _, _, err := Sniff([]byte(data)); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("Sniff(%q) error = %v, want ErrUnsupportedType", data, err)
		}
	}
}

func TestExtCSV(t *testing.T) {
	if got := Ext(ContentTypeCSV); got != ".csv" {
		t.Errorf("Ext(text/csv) = %q, want .csv", got)
	}
	if got := BlobPath("/data", Document{ID: "abcd1234", ContentType: ContentTypeCSV}); got != "/data/documents/abcd1234.csv" {
		t.Errorf("BlobPath = %q", got)
	}
	for ct, want := range map[string]string{"text/plain": ".txt", "text/markdown": ".md", "application/json": ".json", "text/html": "", "image/svg+xml": ""} {
		if got := Ext(ct); got != want {
			t.Errorf("Ext(%s) = %q, want %q", ct, got, want)
		}
		if got := IsText(ct); got != (want != "") {
			t.Errorf("IsText(%s) = %v, want %v", ct, got, want != "")
		}
	}
}

func TestImportBatchHelpers(t *testing.T) {
	tests := []struct {
		batch, filename, date string
	}{
		{"chase-checking/2026-01-15-a1b2c3d4", "chase-checking-2026-01-15-a1b2c3d4.csv", "2026-01-15"},
		{"2025-12-01-deadbeef", "2025-12-01-deadbeef.csv", "2025-12-01"},
		{"bank/notadate-xx", "bank-notadate-xx.csv", ""},
		{"short", "short.csv", ""},
	}
	for _, tt := range tests {
		if got := ImportCSVFilename(tt.batch); got != tt.filename {
			t.Errorf("ImportCSVFilename(%q) = %q, want %q", tt.batch, got, tt.filename)
		}
		if got := ImportBatchDate(tt.batch); got != tt.date {
			t.Errorf("ImportBatchDate(%q) = %q, want %q", tt.batch, got, tt.date)
		}
	}
}

func TestLegacyUploadPath(t *testing.T) {
	tests := []struct {
		batch string
		ok    bool
	}{
		{"bank/2026-01-15-a1b2c3d4", true},
		{"2026-01-15-a1b2c3d4", true},
		{"../secrets", false},
		{"bank/../../x", false},
		{"", false},
	}
	for _, tt := range tests {
		if _, ok := LegacyUploadPath("/data", tt.batch); ok != tt.ok {
			t.Errorf("LegacyUploadPath(%q) ok = %v, want %v", tt.batch, ok, tt.ok)
		}
	}
}

func TestPutImportCSV(t *testing.T) {
	now := time.Date(2026, 2, 3, 4, 5, 6, 7, time.UTC)
	data := []byte("date,amount\n2026-01-15,-4.50\n")

	docs, put, err := PutImportCSV(nil, "aaaa0001", "bank/2026-01-15-a1b2c3d4", data, now)
	if err != nil {
		t.Fatal(err)
	}
	if !put.Created || !put.Changed || len(docs) != 1 {
		t.Fatalf("first put = %+v (%d docs), want created", put, len(docs))
	}
	d := put.Doc
	if d.ID != "aaaa0001" || d.ContentType != ContentTypeCSV || d.ImportBatchID != "bank/2026-01-15-a1b2c3d4" ||
		d.Filename != "bank-2026-01-15-a1b2c3d4.csv" || d.Date != "2026-01-15" || d.Size != int64(len(data)) ||
		!slices.Equal(d.Labels, []string{"csv", "import"}) || !d.UploadedAt.Equal(now.Truncate(time.Second)) {
		t.Errorf("new document = %+v", d)
	}

	// Identical bytes from a later batch reuse the document and keep its batch.
	docs2, put2, err := PutImportCSV(docs, "aaaa0002", "bank/2026-02-01-ffffffff", data, now)
	if err != nil {
		t.Fatal(err)
	}
	if put2.Created || put2.Changed || put2.Doc.ID != "aaaa0001" || put2.Doc.ImportBatchID != "bank/2026-01-15-a1b2c3d4" || len(docs2) != 1 {
		t.Errorf("dedupe put = %+v (%d docs)", put2, len(docs2))
	}

	// A matching document without a batch gets this one; the input is not modified.
	plain := []Document{{ID: "bbbb0001", SHA256: d.SHA256, ContentType: ContentTypeCSV}}
	docs3, put3, err := PutImportCSV(plain, "aaaa0003", "x/2026-01-01-11111111", data, now)
	if err != nil {
		t.Fatal(err)
	}
	if put3.Created || !put3.Changed || put3.Doc.ImportBatchID != "x/2026-01-01-11111111" || docs3[0].ImportBatchID != "x/2026-01-01-11111111" || plain[0].ImportBatchID != "" {
		t.Errorf("backfill put = %+v, docs %+v, input %+v", put3, docs3, plain)
	}

	if _, _, err := PutImportCSV(nil, "aaaa0001", "b", nil, now); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty data error = %v", err)
	}
	if _, _, err := PutImportCSV(nil, "bad", "b", data, now); !errors.Is(err, ErrInvalidID) {
		t.Errorf("invalid id error = %v", err)
	}
	if _, _, err := PutImportCSV([]Document{{ID: "aaaa0001"}}, "aaaa0001", "b", data, now); err == nil {
		t.Error("taken id: want error")
	}

	if got, ok := FindByImportBatch(docs, "bank/2026-01-15-a1b2c3d4"); !ok || got.ID != "aaaa0001" {
		t.Errorf("FindByImportBatch = %+v, %v", got, ok)
	}
	if _, ok := FindByImportBatch(docs, ""); ok {
		t.Error("FindByImportBatch(\"\") found a document")
	}
}
