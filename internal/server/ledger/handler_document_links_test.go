package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/txlock"
)

// docsFixtureJournal has three transactions with fixed fids: aaaa0001 carries
// float-import and float-stripe-txn meta, aaaa0002 is already linked to two
// documents, aaaa0003 has no hidden meta.
const docsFixtureJournal = `2026-01-05 (aaaa0001) Coffee shop
    ; float-import:csv/2026-01-05-abcd1234
    ; float-stripe-txn:fctxn_123
    expenses:food         4.50 USD
    assets:checking

2026-01-10 (aaaa0002) Hardware store
    ; float-docs:11111111 22222222
    expenses:home        20.00 USD
    assets:checking

2026-01-20 * (aaaa0003) Grocery store  ; user note
    ; trip:yes
    expenses:food        55.00 USD
    assets:checking
`

// WriteDocsFixture creates a data directory holding docsFixtureJournal (as
// 2026/01.journal, included from main.journal) and returns its path. Exported
// so the external ledger_test package can share it.
func WriteDocsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte("include 2026/01.journal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026", "01.journal"), []byte(docsFixtureJournal), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func docsFixtureHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	dir := WriteDocsFixture(t)
	c, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	return NewHandler(c, txlock.New(dir, c), dir, "", nil, nil, nil, nil), dir
}

func fixtureMeta(t *testing.T, h *Handler, fid string) map[string]string {
	t.Helper()
	txns, err := h.hl.Transactions(t.Context(), "code:"+fid)
	if err != nil || len(txns) != 1 {
		t.Fatalf("lookup %s: %v (%d found)", fid, err, len(txns))
	}
	return txns[0].FloatMeta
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

func TestDocumentLinks(t *testing.T) {
	txns := []hledger.Transaction{
		{FID: "bb002200", FloatMeta: map[string]string{documents.LinkMetaKey: "aaaa1111 bbbb2222"}},
		{FID: "aa001100", FloatMeta: map[string]string{documents.LinkMetaKey: "bbbb2222", "float-import": "x"}},
		{FID: "cc003300", FloatMeta: map[string]string{"float-import": "x"}},
		{FID: "dd004400"},
		{FID: "", FloatMeta: map[string]string{documents.LinkMetaKey: "aaaa1111"}}, // no code: can't be referenced
		{FID: "ee005500", FloatMeta: map[string]string{documents.LinkMetaKey: "  bbbb2222   not-an-id "}},
		{FID: "ff006600", FloatMeta: map[string]string{documents.LinkMetaKey: "bad id"}}, // invalid ids dropped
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
	const doc = "33333333"

	t.Run("attach preserves other hidden meta and adds to existing links", func(t *testing.T) {
		h, _ := docsFixtureHandler(t)
		var changed []string
		err := h.lock.Do(t.Context(), "attach", func() error {
			var err error
			changed, err = h.attachDocument(t.Context(), doc, []string{"aaaa0002", "aaaa0001", "aaaa0001"})
			return err
		})
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		if !slices.Equal(changed, []string{"aaaa0001", "aaaa0002"}) {
			t.Errorf("changed = %v, want [aaaa0001 aaaa0002]", changed)
		}
		m1 := fixtureMeta(t, h, "aaaa0001")
		if m1[documents.LinkMetaKey] != doc {
			t.Errorf("aaaa0001 float-docs = %q, want %q", m1[documents.LinkMetaKey], doc)
		}
		if m1["float-import"] != "csv/2026-01-05-abcd1234" || m1["float-stripe-txn"] != "fctxn_123" {
			t.Errorf("aaaa0001 lost hidden meta: %v", m1)
		}
		if m1["float-updated-at"] == "" {
			t.Errorf("aaaa0001 has no float-updated-at stamp: %v", m1)
		}
		if got := fixtureMeta(t, h, "aaaa0002")[documents.LinkMetaKey]; got != "11111111 22222222 33333333" {
			t.Errorf("aaaa0002 float-docs = %q, want all three ids", got)
		}
	})

	t.Run("attach preserves user tags, comment and status", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		err := h.lock.Do(t.Context(), "attach", func() error {
			_, err := h.attachDocument(t.Context(), doc, []string{"aaaa0003"})
			return err
		})
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		txns, err := h.hl.Transactions(t.Context(), "code:aaaa0003")
		if err != nil || len(txns) != 1 {
			t.Fatalf("lookup: %v", err)
		}
		tx := txns[0]
		if tx.Status != "Cleared" || !strings.Contains(tx.Comment, "user note") {
			t.Errorf("status/comment changed: %q %q", tx.Status, tx.Comment)
		}
		data, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		if !strings.Contains(string(data), "trip:yes") || !strings.Contains(string(data), "float-docs:"+doc) {
			t.Errorf("journal missing user tag or link:\n%s", data)
		}
	})

	t.Run("no-ops are skipped", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		before, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		err := h.lock.Do(t.Context(), "noop", func() error {
			changed, err := h.attachDocument(t.Context(), "11111111", []string{"aaaa0002"})
			if err != nil || len(changed) != 0 {
				t.Errorf("attach already-linked: changed=%v err=%v", changed, err)
			}
			changed, err = h.detachDocument(t.Context(), doc, []string{"aaaa0001", "aaaa0002", "aaaa0003"})
			if err != nil || len(changed) != 0 {
				t.Errorf("detach unlinked: changed=%v err=%v", changed, err)
			}
			changed, err = h.attachDocument(t.Context(), doc, nil)
			if err != nil || len(changed) != 0 {
				t.Errorf("attach no fids: changed=%v err=%v", changed, err)
			}
			return txlock.ErrNoChanges
		})
		if err != nil {
			t.Fatal(err)
		}
		after, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		if string(before) != string(after) {
			t.Errorf("no-op calls changed the journal:\n%s", after)
		}
	})

	t.Run("detach removes one id, then the whole tag", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		err := h.lock.Do(t.Context(), "detach", func() error {
			changed, err := h.detachDocument(t.Context(), "11111111", []string{"aaaa0002"})
			if err != nil || !slices.Equal(changed, []string{"aaaa0002"}) {
				t.Errorf("detach: changed=%v err=%v", changed, err)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := fixtureMeta(t, h, "aaaa0002")[documents.LinkMetaKey]; got != "22222222" {
			t.Errorf("float-docs after first detach = %q, want 22222222", got)
		}
		err = h.lock.Do(t.Context(), "detach", func() error {
			_, err := h.detachDocument(t.Context(), "22222222", []string{"aaaa0002"})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := fixtureMeta(t, h, "aaaa0002")[documents.LinkMetaKey]; ok {
			t.Error("float-docs tag still present after removing the last id")
		}
		data, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		if strings.Contains(string(data), "float-docs") {
			t.Errorf("journal still has a float-docs tag:\n%s", data)
		}
	})

	t.Run("attach then detach keeps other meta and skips unlinked", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		err := h.lock.Do(t.Context(), "attach", func() error {
			_, err := h.attachDocument(t.Context(), doc, []string{"aaaa0001", "aaaa0002"})
			return err
		})
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		var changed []string
		err = h.lock.Do(t.Context(), "detach", func() error {
			var err error
			changed, err = h.detachDocument(t.Context(), doc, []string{"aaaa0003", "aaaa0002", "aaaa0001"})
			return err
		})
		if err != nil {
			t.Fatalf("detach: %v", err)
		}
		if !slices.Equal(changed, []string{"aaaa0001", "aaaa0002"}) {
			t.Errorf("detach changed = %v, want [aaaa0001 aaaa0002]", changed)
		}
		m1 := fixtureMeta(t, h, "aaaa0001")
		if _, ok := m1[documents.LinkMetaKey]; ok || m1["float-import"] != "csv/2026-01-05-abcd1234" || m1["float-stripe-txn"] != "fctxn_123" {
			t.Errorf("aaaa0001 meta after detach = %v, want float-docs gone and other meta kept", m1)
		}
		if got := fixtureMeta(t, h, "aaaa0002")[documents.LinkMetaKey]; got != "11111111 22222222" {
			t.Errorf("aaaa0002 float-docs after detach = %q, want the original two ids", got)
		}
		data, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		if strings.Contains(string(data), doc) {
			t.Errorf("journal still mentions %s after detach:\n%s", doc, data)
		}
	})

	t.Run("unknown fid is NotFound and writes nothing", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		before, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		err := h.lock.Do(t.Context(), "attach", func() error {
			_, err := h.attachDocument(t.Context(), doc, []string{"aaaa0001", "deadbeef"})
			return err
		})
		if !errors.Is(err, journal.ErrNotFound) {
			t.Fatalf("attach: err = %v, want journal.ErrNotFound", err)
		}
		err = h.lock.Do(t.Context(), "detach", func() error {
			_, err := h.detachDocument(t.Context(), "11111111", []string{"aaaa0002", "deadbeef"})
			return err
		})
		if !errors.Is(err, journal.ErrNotFound) {
			t.Fatalf("detach: err = %v, want journal.ErrNotFound", err)
		}
		err = h.lock.Do(t.Context(), "attach", func() error {
			_, err := h.attachDocument(t.Context(), doc, []string{""})
			return err
		})
		if !errors.Is(err, journal.ErrNotFound) {
			t.Fatalf("attach empty fid: err = %v, want journal.ErrNotFound", err)
		}
		after, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		if string(before) != string(after) {
			t.Errorf("journal changed after failed attach:\n%s", after)
		}
	})

	t.Run("invalid document id is rejected", func(t *testing.T) {
		h, _ := docsFixtureHandler(t)
		if _, err := h.attachDocument(t.Context(), "../etc", []string{"aaaa0001"}); !errors.Is(err, documents.ErrInvalidID) {
			t.Errorf("err = %v, want ErrInvalidID", err)
		}
	})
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

func TestBulkEditMessageSetCategory(t *testing.T) {
	category := &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_SetCategoryAccount{SetCategoryAccount: &floatv1.SetCategoryAccountOperation{Account: "expenses:dining out"}}}
	reviewed := &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_MarkReviewed{MarkReviewed: &floatv1.MarkReviewedOperation{Reviewed: true}}}
	unreviewed := &floatv1.BulkEditOperation{Operation: &floatv1.BulkEditOperation_MarkReviewed{MarkReviewed: &floatv1.MarkReviewedOperation{}}}
	one, two := []string{"aa001100"}, []string{"aa001100", "bb002200"}
	tests := []struct {
		fids []string
		ops  []*floatv1.BulkEditOperation
		want string
	}{
		{one, []*floatv1.BulkEditOperation{category}, `set category to "expenses:dining out" in transaction aa001100`},
		{two, []*floatv1.BulkEditOperation{category}, `set category to "expenses:dining out" in 2 transactions`},
		{one, []*floatv1.BulkEditOperation{category, reviewed}, `approve transaction aa001100 as "expenses:dining out"`},
		{one, []*floatv1.BulkEditOperation{reviewed, category}, `approve transaction aa001100 as "expenses:dining out"`},
		{two, []*floatv1.BulkEditOperation{category, reviewed}, `approve 2 transactions as "expenses:dining out"`},
		{one, []*floatv1.BulkEditOperation{category, unreviewed}, `return transaction aa001100 to review as "expenses:dining out"`},
		{one, []*floatv1.BulkEditOperation{category, category}, "bulk edit 1 transactions"},
		{one, []*floatv1.BulkEditOperation{category, reviewed, reviewed}, "bulk edit 1 transactions"},
	}
	for _, tt := range tests {
		if got := bulkEditMessage(tt.fids, tt.ops); got != tt.want {
			t.Errorf("bulkEditMessage(%v, %v) = %q, want %q", tt.fids, tt.ops, got, tt.want)
		}
	}
}

// Register rows carry the same document_ids as Transaction, and float-docs
// stays out of their user-facing tags.
func TestGetAccountRegisterDocumentIDs(t *testing.T) {
	h, _ := docsFixtureHandler(t)
	resp, err := h.GetAccountRegister(t.Context(), connect.NewRequest(&floatv1.GetAccountRegisterRequest{Account: "assets:checking"}))
	if err != nil {
		t.Fatalf("GetAccountRegister: %v", err)
	}
	want := map[string][]string{"aaaa0002": {"11111111", "22222222"}}
	if len(resp.Msg.Rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(resp.Msg.Rows))
	}
	for _, row := range resp.Msg.Rows {
		if !slices.Equal(row.DocumentIds, want[row.Fid]) {
			t.Errorf("%s document_ids = %v, want %v", row.Fid, row.DocumentIds, want[row.Fid])
		}
		if _, ok := row.Tags[documents.LinkMetaKey]; ok {
			t.Errorf("%s: %s leaked into tags", row.Fid, documents.LinkMetaKey)
		}
	}
}
