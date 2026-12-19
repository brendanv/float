package documents

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/txlock"
)

// uploadsJournal: two transactions of batch "bank/2026-01-05-aaaaaaaa", one
// of legacy batch "2026-01-07-bbbbbbbb", one of a batch whose name is a
// prefix-extension of the first ("bank/2026-01-05-aaaaaaaa2", must not be
// linked to the first batch's document), and one non-import transaction.
const uploadsJournal = `2026-01-05 (f0000001) Coffee
    ; float-import:bank/2026-01-05-aaaaaaaa
    expenses:food         4.50 USD
    assets:checking

2026-01-06 (f0000002) Lunch
    ; float-import:bank/2026-01-05-aaaaaaaa
    ; float-docs:12345678
    expenses:food        12.00 USD
    assets:checking

2026-01-07 (f0000003) Legacy
    ; float-import:2026-01-07-bbbbbbbb
    expenses:misc         1.00 USD
    assets:checking

2026-01-08 (f0000004) Other batch
    ; float-import:bank/2026-01-05-aaaaaaaa2
    expenses:misc         2.00 USD
    assets:checking

2026-01-09 (f0000005) Manual
    expenses:misc         3.00 USD
    assets:checking
`

func uploadsFixture(t *testing.T, files map[string]string) (string, *hledger.Client) {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.journal", "include 2026/01.journal\n")
	write("2026/01.journal", uploadsJournal)
	for rel, content := range files {
		write(rel, content)
	}
	c, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	return dir, c
}

func linksByFID(t *testing.T, c *hledger.Client) map[string][]string {
	t.Helper()
	txns, err := c.Transactions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, tx := range txns {
		out[tx.FID] = Links(tx.FloatMeta)
	}
	return out
}

func migrate(t *testing.T, dir string, c *hledger.Client) *UploadsMigration {
	t.Helper()
	m, err := PlanUploadsMigration(t.Context(), c, dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return applyPlan(t, dir, c, m)
}

func applyPlan(t *testing.T, dir string, c *hledger.Client, m *UploadsMigration) *UploadsMigration {
	t.Helper()
	if len(m.Batches) == 0 {
		return m
	}
	lock := txlock.New(dir, c)
	if err := lock.DoWith(t.Context(), "migrate", m.Paths(), func() error { return m.Apply(t.Context(), c) }); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestUploadsMigration(t *testing.T) {
	const (
		csvA = "date,desc,amount\n2026-01-05,Coffee,-4.50\n"
		csvB = "legacy,file\n"
	)
	dir, c := uploadsFixture(t, map[string]string{
		"uploads/bank/2026-01-05-aaaaaaaa.csv":  csvA,
		"uploads/2026-01-07-bbbbbbbb.csv":       csvB,
		"uploads/old/2025-12-01-cccccccc.csv":   "orphan,batch\n", // no transactions left
		"uploads/dup/2026-01-01-dddddddd.csv":   csvA,             // identical bytes to batch A
		"uploads/empty/2026-01-02-eeeeeeee.csv": "",
		"uploads/bank/notes.txt":                "not a csv",
	})

	// Dry run: a plan writes nothing.
	before := snapshotTree(t, dir)
	plan, err := PlanUploadsMigration(t.Context(), c, dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshotTree(t, dir); !mapsEqual(before, after) {
		t.Fatal("PlanUploadsMigration changed the data directory")
	}
	got := map[string]UploadBatch{}
	for _, b := range plan.Batches {
		got[b.BatchID] = b
	}
	wantBatches := []string{"2026-01-07-bbbbbbbb", "bank/2026-01-05-aaaaaaaa", "dup/2026-01-01-dddddddd", "empty/2026-01-02-eeeeeeee", "old/2025-12-01-cccccccc"}
	if len(got) != len(wantBatches) {
		t.Fatalf("planned batches = %v, want %v", plan.Batches, wantBatches)
	}
	for _, id := range wantBatches {
		if _, ok := got[id]; !ok {
			t.Fatalf("batch %s not planned (got %v)", id, plan.Batches)
		}
	}
	a := got["bank/2026-01-05-aaaaaaaa"]
	if !slices.Equal(a.LinkedFIDs, []string{"f0000001", "f0000002"}) || a.Reused {
		t.Errorf("batch A plan = %+v", a)
	}
	if dup := got["dup/2026-01-01-dddddddd"]; dup.DocumentID != a.DocumentID || !dup.Reused || len(dup.LinkedFIDs) != 0 {
		t.Errorf("dup batch plan = %+v, want reuse of %s", dup, a.DocumentID)
	}
	if e := got["empty/2026-01-02-eeeeeeee"]; e.DocumentID != "" {
		t.Errorf("empty file plan = %+v, want no document", e)
	}

	planned := map[string]UploadBatch{}
	for _, b := range plan.Batches {
		planned[b.BatchID] = b
	}
	m := applyPlan(t, dir, c, plan)
	for _, b := range m.Batches {
		if pb := planned[b.BatchID]; pb.DocumentID != b.DocumentID || !slices.Equal(pb.LinkedFIDs, b.LinkedFIDs) {
			t.Errorf("applied %+v differs from plan %+v", b, pb)
		}
	}

	docs, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 {
		t.Fatalf("documents = %+v, want 3 (A, B, orphan)", docs)
	}
	for batch, content := range map[string]string{
		"bank/2026-01-05-aaaaaaaa": csvA,
		"2026-01-07-bbbbbbbb":      csvB,
		"old/2025-12-01-cccccccc":  "orphan,batch\n",
	} {
		d, ok := FindByImportBatch(docs, batch)
		if !ok {
			t.Fatalf("no document for batch %s", batch)
		}
		if d.ContentType != ContentTypeCSV || d.Filename != ImportCSVFilename(batch) {
			t.Errorf("document for %s = %+v", batch, d)
		}
		data, err := os.ReadFile(BlobPath(dir, d))
		if err != nil || string(data) != content {
			t.Errorf("blob for %s = %q, %v", batch, data, err)
		}
	}

	dA, _ := FindByImportBatch(docs, "bank/2026-01-05-aaaaaaaa")
	dB, _ := FindByImportBatch(docs, "2026-01-07-bbbbbbbb")
	links := linksByFID(t, c)
	want := map[string][]string{
		"f0000001": {dA.ID},
		"f0000002": sortedIDs("12345678", dA.ID),
		"f0000003": {dB.ID},
		"f0000004": nil,
		"f0000005": nil,
	}
	for fid, w := range want {
		if !slices.Equal(links[fid], w) {
			t.Errorf("links of %s = %v, want %v", fid, links[fid], w)
		}
	}

	if _, err := os.Stat(UploadsDir(dir)); err != nil {
		// notes.txt keeps uploads/bank/ (and uploads/) alive.
		t.Fatalf("uploads dir with a non-csv file was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "uploads", "bank", "notes.txt")); err != nil {
		t.Errorf("non-csv file removed: %v", err)
	}
	for _, gone := range []string{"uploads/old", "uploads/dup", "uploads/empty", "uploads/2026-01-07-bbbbbbbb.csv", "uploads/bank/2026-01-05-aaaaaaaa.csv"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still exists (%v)", gone, err)
		}
	}

	// Second run: nothing to do.
	if m2 := migrate(t, dir, c); len(m2.Batches) != 0 {
		t.Errorf("second run planned %+v", m2.Batches)
	}
}

func TestUploadsMigrationRemovesEmptyUploadsDir(t *testing.T) {
	dir, c := uploadsFixture(t, map[string]string{
		"uploads/bank/2026-01-05-aaaaaaaa.csv": "a,b\n",
	})
	migrate(t, dir, c)
	if _, err := os.Stat(UploadsDir(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("uploads dir still exists (%v)", err)
	}
}

func TestUploadsMigrationNoUploads(t *testing.T) {
	dir, c := uploadsFixture(t, nil)
	m, err := PlanUploadsMigration(t.Context(), c, dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Batches) != 0 || m.Paths() != nil {
		t.Errorf("plan = %+v", m)
	}
	if err := m.Apply(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(FilePath(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("documents.json created without uploads")
	}
}

func TestUploadsMigrationApplyRejectsChangedFile(t *testing.T) {
	dir, c := uploadsFixture(t, map[string]string{
		"uploads/bank/2026-01-05-aaaaaaaa.csv": "a,b\n",
	})
	m, err := PlanUploadsMigration(t.Context(), c, dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uploads", "bank", "2026-01-05-aaaaaaaa.csv"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t.Context(), c); err == nil {
		t.Fatal("Apply after the file changed: want error")
	}
	if _, err := os.Stat(FilePath(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("Apply wrote documents.json despite failing")
	}
}

func sortedIDs(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func snapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[p] = "<dir>"
			return nil
		}
		data, err := os.ReadFile(p)
		out[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !bytes.Equal([]byte(v), []byte(w)) {
			return false
		}
	}
	return true
}
