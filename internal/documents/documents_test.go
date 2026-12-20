package documents

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSniff(t *testing.T) {
	ftyp := func(brand string) []byte {
		return append([]byte{0, 0, 0, 0x18}, []byte("ftyp"+brand+"\x00\x00\x00\x00mif1heic")...)
	}
	tests := []struct {
		name     string
		data     []byte
		wantType string
		wantExt  string
		wantErr  error
		errText  string
	}{
		{name: "pdf", data: []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"), wantType: "application/pdf", wantExt: ".pdf"},
		{name: "jpeg", data: []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), wantType: "image/jpeg", wantExt: ".jpg"},
		{name: "png", data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), wantType: "image/png", wantExt: ".png"},
		{name: "webp", data: []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), wantType: "image/webp", wantExt: ".webp"},
		{name: "gif", data: []byte("GIF89a\x01\x00\x01\x00"), wantType: "image/gif", wantExt: ".gif"},
		{name: "html", data: []byte("<!DOCTYPE html><html><script>alert(1)</script></html>"), wantErr: ErrUnsupportedType, errText: "text/html"},
		{name: "svg", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), wantErr: ErrUnsupportedType},
		{name: "svg with xml prolog", data: []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`), wantErr: ErrUnsupportedType},
		{name: "plain text", data: []byte("date,amount\n2026-01-01,10\n"), wantErr: ErrUnsupportedType, errText: "text/plain"},
		{name: "heic", data: ftyp("heic"), wantErr: ErrUnsupportedType, errText: "HEIC"},
		{name: "heif mif1", data: ftyp("mif1"), wantErr: ErrUnsupportedType, errText: "HEIC"},
		{name: "heix", data: ftyp("heix"), wantErr: ErrUnsupportedType, errText: "HEIC"},
		{name: "mp4 ftyp is not heic", data: ftyp("isom"), wantErr: ErrUnsupportedType, errText: "allowed:"},
		{name: "empty", data: nil, wantErr: ErrEmpty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct, ext, err := Sniff(tt.data)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Sniff err = %v, want %v", err, tt.wantErr)
				}
				if tt.errText != "" && !strings.Contains(err.Error(), tt.errText) {
					t.Errorf("Sniff err = %q, want it to mention %q", err, tt.errText)
				}
				if ct != "" || ext != "" {
					t.Errorf("Sniff returned %q %q alongside error", ct, ext)
				}
				return
			}
			if err != nil {
				t.Fatalf("Sniff: unexpected error: %v", err)
			}
			if ct != tt.wantType || ext != tt.wantExt {
				t.Errorf("Sniff = (%q, %q), want (%q, %q)", ct, ext, tt.wantType, tt.wantExt)
			}
			if Ext(ct) != ext {
				t.Errorf("Ext(%q) = %q, want %q", ct, Ext(ct), ext)
			}
		})
	}
}

func TestSniffUpload(t *testing.T) {
	csv := []byte("date,description,amount\n2026-01-01,COFFEE,-4.50\n")
	tests := []struct {
		name     string
		data     []byte
		filename string
		wantType string
		wantExt  string
		wantErr  error
	}{
		{name: "csv", data: csv, filename: "export.csv", wantType: ContentTypeCSV, wantExt: ".csv"},
		{name: "csv uppercase extension", data: csv, filename: "EXPORT.CSV", wantType: ContentTypeCSV, wantExt: ".csv"},
		{name: "csv with utf-8 bom", data: append([]byte("\xef\xbb\xbf"), csv...), filename: "bank.csv", wantType: ContentTypeCSV, wantExt: ".csv"},
		{name: "csv with non-ascii text", data: []byte("date,desc\n2026-01-01,Café\n"), filename: "bank.csv", wantType: ContentTypeCSV, wantExt: ".csv"},
		{name: "pdf keeps its type whatever the name", data: []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"), filename: "x.csv", wantType: "application/pdf", wantExt: ".pdf"},
		{name: "plain text", data: []byte("remember the milk\n"), filename: "notes.txt", wantType: ContentTypeText, wantExt: ".txt"},
		{name: "markdown", data: []byte("# Notes\n\n- one\n"), filename: "Notes.MD", wantType: ContentTypeMarkdown, wantExt: ".md"},
		{name: "json", data: []byte(`{"a": [1, 2]}`), filename: "export.json", wantType: ContentTypeJSON, wantExt: ".json"},
		{name: "text under another name", data: csv, filename: "export.log", wantErr: ErrUnsupportedType},
		{name: "text with a pdf-like name", data: csv, filename: "export.pdf", wantErr: ErrUnsupportedType},
		{name: "html named txt", data: []byte("  <html><script>alert(1)</script></html>"), filename: "a.txt", wantErr: ErrUnsupportedType},
		{name: "html in markdown", data: []byte("<script>alert(1)</script>\n# hi\n"), filename: "a.md", wantErr: ErrUnsupportedType},
		{name: "nul byte after the sniffed prefix", data: append(bytes.Repeat([]byte("a"), 600), 0), filename: "a.txt", wantErr: ErrUnsupportedType},
		{name: "text without a name", data: csv, filename: "", wantErr: ErrUnsupportedType},
		{name: "html named csv", data: []byte("<!DOCTYPE html><html><script>alert(1)</script></html>"), filename: "a.csv", wantErr: ErrUnsupportedType},
		{name: "svg named csv", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), filename: "a.csv", wantErr: ErrUnsupportedType},
		{name: "binary named csv", data: []byte("\x00\x01\x02\x03binary"), filename: "a.csv", wantErr: ErrUnsupportedType},
		{name: "invalid utf-8 named csv", data: []byte("date,desc\n2026-01-01,caf\xe9\n"), filename: "a.csv", wantErr: ErrUnsupportedType},
		{name: "heic named csv", data: append([]byte{0, 0, 0, 0x18}, []byte("ftypheic\x00\x00\x00\x00mif1heic")...), filename: "a.csv", wantErr: ErrUnsupportedType},
		{name: "empty csv", data: nil, filename: "a.csv", wantErr: ErrEmpty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct, ext, err := SniffUpload(tt.data, tt.filename)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("SniffUpload err = %v, want %v", err, tt.wantErr)
				}
				if ct != "" || ext != "" {
					t.Errorf("SniffUpload returned %q %q alongside error", ct, ext)
				}
				return
			}
			if err != nil {
				t.Fatalf("SniffUpload: unexpected error: %v", err)
			}
			if ct != tt.wantType || ext != tt.wantExt {
				t.Errorf("SniffUpload = (%q, %q), want (%q, %q)", ct, ext, tt.wantType, tt.wantExt)
			}
			if Ext(ct) != ext {
				t.Errorf("Ext(%q) = %q, want %q", ct, Ext(ct), ext)
			}
		})
	}
}

func TestValidID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"a1b2c3d4", true},
		{"00000000", true},
		{"ffffffff", true},
		{"A1B2C3D4", false},
		{"a1b2c3d", false},
		{"a1b2c3d45", false},
		{"g1b2c3d4", false},
		{"../../et", false},
		{"a1b2/3d4", false},
		{"", false},
		{"a1b2c3d\n", false},
	}
	for _, tt := range tests {
		if got := ValidID(tt.id); got != tt.want {
			t.Errorf("ValidID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func TestParseFormatLinks(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		want   []string
		format string
	}{
		{name: "empty", value: "", want: nil, format: ""},
		{name: "single", value: "abc12345", want: []string{"abc12345"}, format: "abc12345"},
		{name: "sorted", value: "def67890 abc12345", want: []string{"abc12345", "def67890"}, format: "abc12345 def67890"},
		{name: "extra whitespace", value: "  abc12345 \t def67890  ", want: []string{"abc12345", "def67890"}, format: "abc12345 def67890"},
		{name: "dedupe", value: "abc12345 abc12345", want: []string{"abc12345"}, format: "abc12345"},
		{name: "drops invalid", value: "abc12345 nope ABC12345 abc1234 ../x", want: []string{"abc12345"}, format: "abc12345"},
		{name: "commas are not separators", value: "abc12345,def67890", want: nil, format: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseLinks(tt.value)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ParseLinks(%q) = %v, want %v", tt.value, got, tt.want)
			}
			if f := FormatLinks(got); f != tt.format {
				t.Errorf("FormatLinks(%v) = %q, want %q", got, f, tt.format)
			}
			if rt := ParseLinks(FormatLinks(got)); !slices.Equal(rt, tt.want) {
				t.Errorf("round trip = %v, want %v", rt, tt.want)
			}
		})
	}
	if got := FormatLinks([]string{"def67890", "abc12345", "def67890", "bad"}); got != "abc12345 def67890" {
		t.Errorf("FormatLinks unsorted input = %q", got)
	}
}

func TestLinkMetaKey(t *testing.T) {
	if LinkMetaKey != "float-docs" {
		t.Fatalf("LinkMetaKey = %q, want float-docs", LinkMetaKey)
	}
}

func TestAddRemoveLink(t *testing.T) {
	tests := []struct {
		name        string
		meta        map[string]string
		op          string
		id          string
		wantChanged bool
		wantValue   string // "" means the key must be absent
	}{
		{name: "add to empty", meta: map[string]string{}, op: "add", id: "abc12345", wantChanged: true, wantValue: "abc12345"},
		{name: "add sorted", meta: map[string]string{LinkMetaKey: "def67890"}, op: "add", id: "abc12345", wantChanged: true, wantValue: "abc12345 def67890"},
		{name: "add existing", meta: map[string]string{LinkMetaKey: "abc12345"}, op: "add", id: "abc12345", wantChanged: false, wantValue: "abc12345"},
		{name: "add invalid", meta: map[string]string{}, op: "add", id: "../etc", wantChanged: false},
		{name: "add normalizes messy value", meta: map[string]string{LinkMetaKey: " def67890  junk "}, op: "add", id: "abc12345", wantChanged: true, wantValue: "abc12345 def67890"},
		{name: "remove one of two", meta: map[string]string{LinkMetaKey: "abc12345 def67890"}, op: "remove", id: "abc12345", wantChanged: true, wantValue: "def67890"},
		{name: "remove last deletes key", meta: map[string]string{LinkMetaKey: "abc12345"}, op: "remove", id: "abc12345", wantChanged: true},
		{name: "remove absent id", meta: map[string]string{LinkMetaKey: "abc12345"}, op: "remove", id: "def67890", wantChanged: false, wantValue: "abc12345"},
		{name: "remove from no key", meta: map[string]string{}, op: "remove", id: "abc12345", wantChanged: false},
		{name: "remove from nil map", meta: nil, op: "remove", id: "abc12345", wantChanged: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var changed bool
			switch tt.op {
			case "add":
				changed = AddLink(tt.meta, tt.id)
			case "remove":
				changed = RemoveLink(tt.meta, tt.id)
			}
			if changed != tt.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tt.wantChanged)
			}
			got, ok := tt.meta[LinkMetaKey]
			if tt.wantValue == "" {
				if ok {
					t.Errorf("key present with %q, want absent", got)
				}
			} else if got != tt.wantValue {
				t.Errorf("value = %q, want %q", got, tt.wantValue)
			}
		})
	}
	meta := map[string]string{"float-updated-at": "x", LinkMetaKey: "abc12345"}
	if got := Links(meta); !slices.Equal(got, []string{"abc12345"}) {
		t.Errorf("Links = %v", got)
	}
	RemoveLink(meta, "abc12345")
	if meta["float-updated-at"] != "x" {
		t.Errorf("RemoveLink touched other meta: %v", meta)
	}
}

func TestNormalizeLabels(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{name: "nil", in: nil, want: nil},
		{name: "only blanks", in: []string{"", "  "}, want: nil},
		{name: "trim sort dedupe", in: []string{" receipt", "statement", "receipt ", ""}, want: []string{"receipt", "statement"}},
		{name: "case sensitive", in: []string{"Receipt", "receipt"}, want: []string{"Receipt", "receipt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeLabels(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("NormalizeLabels(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestNewID(t *testing.T) {
	id, err := NewID(nil)
	if err != nil || !ValidID(id) {
		t.Fatalf("NewID = %q, %v", id, err)
	}

	orig := mintID
	t.Cleanup(func() { mintID = orig })

	// Collides twice, then returns a fresh id.
	seq := []string{"aaaaaaaa", "BAD", "aaaaaaaa", "bbbbbbbb"}
	mintID = func() string {
		next := seq[0]
		seq = seq[1:]
		return next
	}
	id, err = NewID([]Document{{ID: "aaaaaaaa"}})
	if err != nil || id != "bbbbbbbb" {
		t.Fatalf("NewID with collisions = %q, %v; want bbbbbbbb", id, err)
	}

	// Always colliding gives up with an error.
	mintID = func() string { return "aaaaaaaa" }
	if id, err := NewID([]Document{{ID: "aaaaaaaa"}}); err == nil {
		t.Fatalf("NewID always colliding = %q, want error", id)
	}
}

func TestFind(t *testing.T) {
	docs := []Document{{ID: "aaaaaaaa", SHA256: "abc"}, {ID: "bbbbbbbb", SHA256: "def"}}
	if d, ok := Find(docs, "bbbbbbbb"); !ok || d.SHA256 != "def" {
		t.Errorf("Find = %+v, %v", d, ok)
	}
	if _, ok := Find(docs, "cccccccc"); ok {
		t.Error("Find missing id returned ok")
	}
	if d, ok := FindBySHA256(docs, "ABC"); !ok || d.ID != "aaaaaaaa" {
		t.Errorf("FindBySHA256 = %+v, %v", d, ok)
	}
	if _, ok := FindBySHA256(docs, ""); ok {
		t.Error("FindBySHA256 empty sum returned ok")
	}
}

func TestLoadMissingFile(t *testing.T) {
	docs, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(docs) != 0 {
		t.Fatalf("Load: got %d docs, want 0", len(docs))
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	input := []Document{
		{ID: "cccccccc", Filename: "late.pdf", ContentType: "application/pdf", Size: 10, SHA256: "c", UploadedAt: t2},
		{ID: "bbbbbbbb", Filename: "b.png", ContentType: "image/png", Size: 5, SHA256: "b", UploadedAt: t1,
			Title: "Receipt", Date: "2026-01-01", Notes: "lunch", Labels: []string{"receipt"}},
		{ID: "aaaaaaaa", Filename: "a.pdf", ContentType: "application/pdf", Size: 7, SHA256: "a", UploadedAt: t1},
	}
	if err := Save(dir, input); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if input[0].ID != "cccccccc" {
		t.Error("Save reordered the caller's slice")
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var ids []string
	for _, d := range got {
		ids = append(ids, d.ID)
	}
	if want := []string{"aaaaaaaa", "bbbbbbbb", "cccccccc"}; !slices.Equal(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	b := got[1]
	if b.Title != "Receipt" || b.Date != "2026-01-01" || b.Notes != "lunch" || !slices.Equal(b.Labels, []string{"receipt"}) ||
		!b.UploadedAt.Equal(t1) || b.Size != 5 || b.ContentType != "image/png" || b.Filename != "b.png" {
		t.Errorf("round trip mismatch: %+v", b)
	}

	raw, err := os.ReadFile(FilePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"uploaded_at": "2026-01-02T03:04:05Z"`) {
		t.Errorf("uploaded_at not RFC 3339 in file:\n%s", raw)
	}
	if strings.Count(string(raw), `"title"`) != 1 {
		t.Errorf("optional fields not omitted when empty:\n%s", raw)
	}

	// Saving an empty list writes [] rather than null.
	if err := Save(dir, nil); err != nil {
		t.Fatalf("Save(nil): %v", err)
	}
	raw, _ = os.ReadFile(FilePath(dir))
	if strings.TrimSpace(string(raw)) != "[]" {
		t.Errorf("Save(nil) wrote %q", raw)
	}
}

func TestSaveLoadRejectInvalidID(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, []Document{{ID: "../../x"}}); !errors.Is(err, ErrInvalidID) {
		t.Errorf("Save invalid id err = %v", err)
	}
	if err := os.WriteFile(FilePath(dir), []byte(`[{"id":"../evil"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrInvalidID) {
		t.Errorf("Load invalid id err = %v", err)
	}
}

func TestBlobs(t *testing.T) {
	dir := t.TempDir()
	d := Document{ID: "abc12345", ContentType: "application/pdf"}
	wantPath := filepath.Join(dir, "documents", "abc12345.pdf")
	if got := BlobPath(dir, d); got != wantPath {
		t.Fatalf("BlobPath = %q, want %q", got, wantPath)
	}
	if Dir(dir) != filepath.Join(dir, "documents") {
		t.Errorf("Dir = %q", Dir(dir))
	}

	if err := WriteBlob(dir, d, []byte("%PDF-1.4 hello")); err != nil {
		t.Fatalf("WriteBlob: %v", err)
	}
	got, err := os.ReadFile(wantPath)
	if err != nil || string(got) != "%PDF-1.4 hello" {
		t.Fatalf("read blob = %q, %v", got, err)
	}
	entries, _ := os.ReadDir(Dir(dir))
	if len(entries) != 1 {
		t.Errorf("documents dir has %d entries, want 1 (no temp files left)", len(entries))
	}

	if err := RemoveBlob(dir, d); err != nil {
		t.Fatalf("RemoveBlob: %v", err)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Errorf("blob still exists: %v", err)
	}
	if err := RemoveBlob(dir, d); err != nil {
		t.Errorf("RemoveBlob missing file: %v", err)
	}

	bad := Document{ID: "../../etc", ContentType: "application/pdf"}
	if err := WriteBlob(dir, bad, []byte("x")); !errors.Is(err, ErrInvalidID) {
		t.Errorf("WriteBlob invalid id err = %v", err)
	}
	if err := RemoveBlob(dir, bad); !errors.Is(err, ErrInvalidID) {
		t.Errorf("RemoveBlob invalid id err = %v", err)
	}
}
