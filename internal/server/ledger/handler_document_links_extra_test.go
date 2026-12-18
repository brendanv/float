package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

func TestDocumentLinksFixture(t *testing.T) {
	txns := []hledger.Transaction{
		{FID: "bbbb0002", FloatMeta: map[string]string{documents.LinkMetaKey: "11111111 22222222"}},
		{FID: "bbbb0001", FloatMeta: map[string]string{documents.LinkMetaKey: "22222222", "float-import": "x"}},
		{FID: "bbbb0003", FloatMeta: map[string]string{"float-import": "x"}},
		{FID: "bbbb0004"},
		{FID: "", FloatMeta: map[string]string{documents.LinkMetaKey: "33333333"}},       // no fid: skipped
		{FID: "bbbb0005", FloatMeta: map[string]string{documents.LinkMetaKey: "bad id"}}, // invalid ids dropped
	}
	got := documentLinks(txns)
	want := map[string][]string{
		"11111111": {"bbbb0002"},
		"22222222": {"bbbb0001", "bbbb0002"},
	}
	if len(got) != len(want) {
		t.Fatalf("documentLinks = %v, want %v", got, want)
	}
	for id, fids := range want {
		if !slices.Equal(got[id], fids) {
			t.Errorf("documentLinks[%s] = %v, want %v", id, got[id], fids)
		}
	}
	if len(documentLinks(nil)) != 0 {
		t.Error("documentLinks(nil) is not empty")
	}
}

func TestAttachDetachDocumentPreservesMeta(t *testing.T) {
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

	t.Run("unknown fid is NotFound and writes nothing", func(t *testing.T) {
		h, dir := docsFixtureHandler(t)
		before, _ := os.ReadFile(filepath.Join(dir, "2026", "01.journal"))
		err := h.lock.Do(t.Context(), "attach", func() error {
			_, err := h.attachDocument(t.Context(), doc, []string{"aaaa0001", "deadbeef"})
			return err
		})
		if !errors.Is(err, journal.ErrNotFound) {
			t.Fatalf("err = %v, want journal.ErrNotFound", err)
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
