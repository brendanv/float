package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/documents"
)

func TestRunDocumentsMigrateUploads(t *testing.T) {
	if err := runDocumentsMigrateUploads(nil); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("no args: err = %v", err)
	}

	dir := journalDataDir(t)
	upload := filepath.Join(dir, "uploads", "bank", "2026-01-15-a1b2c3d4.csv")
	if err := os.MkdirAll(filepath.Dir(upload), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upload, []byte("date,amount\n2026-01-15,-4.50\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	flush := captureStdout(t)
	if err := runDocumentsMigrateUploads([]string{dir, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if out := flush(); !strings.Contains(out, "bank/2026-01-15-a1b2c3d4") || !strings.Contains(out, "would migrate 1 file(s)") {
		t.Errorf("dry-run output = %q", out)
	}
	if _, err := os.Stat(upload); err != nil {
		t.Fatalf("dry run removed the upload: %v", err)
	}

	flush = captureStdout(t)
	if err := runDocumentsMigrateUploads([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if out := flush(); !strings.Contains(out, "migrated 1 file(s)") {
		t.Errorf("output = %q", out)
	}
	if _, err := os.Stat(upload); !os.IsNotExist(err) {
		t.Errorf("upload still exists (%v)", err)
	}
	docs, err := documents.Load(dir)
	if err != nil || len(docs) != 1 || docs[0].ImportBatchID != "bank/2026-01-15-a1b2c3d4" {
		t.Fatalf("documents = %+v, %v", docs, err)
	}

	flush = captureStdout(t)
	if err := runDocumentsMigrateUploads([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if out := flush(); !strings.Contains(out, "nothing to migrate") {
		t.Errorf("second run output = %q", out)
	}
}
