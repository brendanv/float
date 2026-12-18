package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/txlock"
)

// DocLinkFixtureJournal is 2026/01.journal of DocLinkFixtureDir: aa001100
// carries other hidden meta (import batch, Stripe ID) and no links, bb002200
// is linked to cccc3333 and has a user tag, cc003300 has nothing.
const DocLinkFixtureJournal = `2026-01-05 (aa001100) Coffee Shop
    ; float-import:csv/2026-01-06-deadbeef
    ; float-stripe-txn:txn_123
    expenses:food        $4.50
    assets:checking

2026-01-10 * (bb002200) Grocer | Weekly shop
    ; trip:none
    ; float-docs:cccc3333
    expenses:food        $80.00
    assets:checking

2026-01-15 (cc003300) Hardware
    expenses:shopping    $30.00
    assets:checking
`

// DocLinkFixtureDir writes a small data dir (main.journal including
// 2026/01.journal = DocLinkFixtureJournal) and returns its path. Exported for
// the ledger_test package.
func DocLinkFixtureDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte("include 2026/01.journal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026", "01.journal"), []byte(DocLinkFixtureJournal), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// SeedTestDocument stores a small PDF document with the given ID directly
// through internal/documents (documents.json + blob), standing in for
// UploadDocument in tests. Exported for the ledger_test package.
func SeedTestDocument(t *testing.T, dataDir, id string) documents.Document {
	t.Helper()
	docs, err := documents.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("%PDF-1.4\n% test document " + id + "\n")
	d := documents.Document{
		ID:          id,
		Filename:    id + ".pdf",
		ContentType: "application/pdf",
		Size:        int64(len(content)),
		SHA256:      strings.Repeat(id, 8),
		UploadedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if err := documents.WriteBlob(dataDir, d, content); err != nil {
		t.Fatal(err)
	}
	if err := documents.Save(dataDir, append(docs, d)); err != nil {
		t.Fatal(err)
	}
	return d
}

func newDocLinkHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	dir := DocLinkFixtureDir(t)
	c, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	return NewHandler(c, txlock.New(dir, c), dir, "", nil, nil, nil, nil), dir
}

// floatMeta re-reads fid's hidden meta from the journal via hledger.
func floatMeta(t *testing.T, h *Handler, fid string) map[string]string {
	t.Helper()
	txns, err := h.hl.Transactions(t.Context(), "code:"+fid)
	if err != nil {
		t.Fatal(err)
	}
	if len(txns) != 1 {
		t.Fatalf("code:%s matched %d transactions", fid, len(txns))
	}
	return txns[0].FloatMeta
}

func TestDocumentLinks(t *testing.T) {
	txns := []hledger.Transaction{
		{FID: "bb002200", FloatMeta: map[string]string{documents.LinkMetaKey: "aaaa1111 bbbb2222"}},
		{FID: "aa001100", FloatMeta: map[string]string{documents.LinkMetaKey: "bbbb2222", "float-import": "x"}},
		{FID: "cc003300", FloatMeta: map[string]string{"float-import": "x"}},
		{FID: "dd004400"},
		{FID: "", FloatMeta: map[string]string{documents.LinkMetaKey: "aaaa1111"}}, // no code: can't be referenced
		{FID: "ee005500", FloatMeta: map[string]string{documents.LinkMetaKey: "  bbbb2222   not-an-id "}},
	}
	got := documentLinks(txns)
	want := map[string][]string{
		"aaaa1111": {"bb002200"},
		"bbbb2222": {"aa001100", "bb002200", "ee005500"},
	}
	if len(got) != len(want) {
		t.Fatalf("documentLinks = %v, want %v", got, want)
	}
	for id, fids := range want {
		if !slices.Equal(got[id], fids) {
			t.Errorf("documentLinks[%s] = %v, want %v", id, got[id], fids)
		}
	}
	if got := documentLinks(nil); len(got) != 0 {
		t.Errorf("documentLinks(nil) = %v, want empty", got)
	}
}

func TestAttachDetachDocument(t *testing.T) {
	h, dir := newDocLinkHandler(t)
	ctx := t.Context()
	monthFile := filepath.Join(dir, "2026", "01.journal")

	// lockDo runs fn inside the write lock, as the RPCs do, and returns the
	// changed fids.
	lockDo := func(fn func() ([]string, error)) ([]string, error) {
		var changed []string
		err := h.lock.Do(ctx, "test", func() error {
			var e error
			changed, e = fn()
			if e == nil && len(changed) == 0 {
				return txlock.ErrNoChanges
			}
			return e
		})
		return changed, err
	}
	attach := func(id string, fids ...string) ([]string, error) {
		return lockDo(func() ([]string, error) { return h.attachDocument(ctx, id, fids) })
	}
	detach := func(id string, fids ...string) ([]string, error) {
		return lockDo(func() ([]string, error) { return h.detachDocument(ctx, id, fids) })
	}

	// Attach to an unlinked transaction (keeping its other hidden meta) and
	// to one already linked to another document (multi-ID tag).
	changed, err := attach("dddd4444", "aa001100", "bb002200", "aa001100")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if !slices.Equal(changed, []string{"aa001100", "bb002200"}) {
		t.Errorf("attach changed = %v, want [aa001100 bb002200]", changed)
	}
	meta := floatMeta(t, h, "aa001100")
	if meta[documents.LinkMetaKey] != "dddd4444" || meta["float-import"] != "csv/2026-01-06-deadbeef" || meta["float-stripe-txn"] != "txn_123" {
		t.Errorf("aa001100 meta after attach = %v, want float-docs added and float-import/float-stripe-txn kept", meta)
	}
	if got := floatMeta(t, h, "bb002200")[documents.LinkMetaKey]; got != "cccc3333 dddd4444" {
		t.Errorf("bb002200 float-docs = %q, want %q", got, "cccc3333 dddd4444")
	}
	text, err := os.ReadFile(monthFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "float-docs:cccc3333 dddd4444") || !strings.Contains(string(text), "trip:none") {
		t.Errorf("journal after attach missing multi-ID tag or user tag:\n%s", text)
	}

	// Re-attaching is a no-op.
	changed, err = attach("dddd4444", "aa001100", "bb002200")
	if !errors.Is(err, txlock.ErrNoChanges) && err != nil {
		t.Fatalf("re-attach: %v", err)
	}
	if len(changed) != 0 {
		t.Errorf("re-attach changed = %v, want none", changed)
	}

	// Unknown fid: ErrNotFound, nothing written.
	before, _ := os.ReadFile(monthFile)
	if _, err := attach("eeee5555", "cc003300", "ffffffff"); !errors.Is(err, journal.ErrNotFound) {
		t.Errorf("attach to unknown fid: err = %v, want ErrNotFound", err)
	}
	if _, err := detach("dddd4444", "ffffffff"); !errors.Is(err, journal.ErrNotFound) {
		t.Errorf("detach from unknown fid: err = %v, want ErrNotFound", err)
	}
	if after, _ := os.ReadFile(monthFile); string(after) != string(before) {
		t.Errorf("journal changed after failed attach:\n%s", after)
	}
	if _, err := attach("not-an-id", "cc003300"); !errors.Is(err, documents.ErrInvalidID) {
		t.Errorf("attach invalid id: err = %v, want ErrInvalidID", err)
	}

	// Detach: removing the last link deletes the key but keeps other meta;
	// unlinked transactions are skipped.
	changed, err = detach("dddd4444", "aa001100", "bb002200", "cc003300")
	if err != nil {
		t.Fatalf("detach: %v", err)
	}
	if !slices.Equal(changed, []string{"aa001100", "bb002200"}) {
		t.Errorf("detach changed = %v, want [aa001100 bb002200]", changed)
	}
	meta = floatMeta(t, h, "aa001100")
	if _, ok := meta[documents.LinkMetaKey]; ok || meta["float-import"] != "csv/2026-01-06-deadbeef" || meta["float-stripe-txn"] != "txn_123" {
		t.Errorf("aa001100 meta after detach = %v, want float-docs gone and other meta kept", meta)
	}
	if got := floatMeta(t, h, "bb002200")[documents.LinkMetaKey]; got != "cccc3333" {
		t.Errorf("bb002200 float-docs after detach = %q, want cccc3333", got)
	}
	text, _ = os.ReadFile(monthFile)
	if strings.Contains(string(text), "dddd4444") {
		t.Errorf("journal still mentions dddd4444 after detach:\n%s", text)
	}

	changed, err = detach("dddd4444", "aa001100")
	if !errors.Is(err, txlock.ErrNoChanges) && err != nil {
		t.Fatalf("re-detach: %v", err)
	}
	if len(changed) != 0 {
		t.Errorf("re-detach changed = %v, want none", changed)
	}
}

func TestRequireDocument(t *testing.T) {
	dir := t.TempDir()
	SeedTestDocument(t, dir, "dddd4444")
	tests := []struct {
		id      string
		wantErr error
	}{
		{"dddd4444", nil},
		{"eeee5555", errDocumentNotFound},
		{"../etc/x", documents.ErrInvalidID},
		{"", documents.ErrInvalidID},
	}
	for _, tt := range tests {
		err := requireDocument(dir, tt.id)
		if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
			t.Errorf("requireDocument(%q) = %v, want %v", tt.id, err, tt.wantErr)
		}
	}
}

func TestBulkEditMessageDocuments(t *testing.T) {
	attach := &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_AttachDocument{AttachDocument: &floatv1.AttachDocumentOperation{DocumentId: "dddd4444"}}}
	detach := &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_DetachDocument{DetachDocument: &floatv1.DetachDocumentOperation{DocumentId: "dddd4444"}}}
	tests := []struct {
		fids []string
		ops  []*floatv1.BulkEditOperation
		want string
	}{
		{[]string{"aa001100"}, []*floatv1.BulkEditOperation{attach}, "attach document dddd4444 to transaction aa001100"},
		{[]string{"aa001100"}, []*floatv1.BulkEditOperation{detach}, "detach document dddd4444 from transaction aa001100"},
		{[]string{"aa001100", "bb002200"}, []*floatv1.BulkEditOperation{attach}, "attach document dddd4444 to 2 transactions"},
		{[]string{"aa001100", "bb002200"}, []*floatv1.BulkEditOperation{detach}, "detach document dddd4444 from 2 transactions"},
		{[]string{"aa001100", "bb002200"}, []*floatv1.BulkEditOperation{attach, detach}, "bulk edit 2 transactions"},
	}
	for _, tt := range tests {
		if got := bulkEditMessage(tt.fids, tt.ops); got != tt.want {
			t.Errorf("bulkEditMessage(%v) = %q, want %q", tt.fids, got, tt.want)
		}
	}
}
