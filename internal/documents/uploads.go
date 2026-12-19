package documents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// UploadsDirName is the legacy directory where CSV imports used to archive
// their original file, as uploads/<batchID>.csv. MigrateUploads moves those
// files into documents.
const UploadsDirName = "uploads"

// ImportMetaKey is the hidden transaction tag holding the import batch ID.
const ImportMetaKey = hledger.HiddenMetaPrefix + "import"

// UploadsDir returns the legacy uploads directory of dataDir.
func UploadsDir(dataDir string) string {
	return filepath.Join(dataDir, UploadsDirName)
}

// LegacyUploadPath returns uploads/<batchID>.csv for batchID, or false when
// batchID would resolve outside the uploads directory (path traversal).
func LegacyUploadPath(dataDir, batchID string) (string, bool) {
	dir := filepath.Clean(UploadsDir(dataDir))
	p := filepath.Clean(filepath.Join(dir, filepath.FromSlash(batchID+".csv")))
	if batchID == "" || !strings.HasPrefix(p, dir+string(filepath.Separator)) {
		return "", false
	}
	return p, true
}

// UploadBatch is one legacy uploads file in an UploadsMigration.
type UploadBatch struct {
	BatchID    string // slash-separated path under uploads/ without ".csv"
	Path       string // absolute path of the uploads file
	DocumentID string // document that holds (or will hold) the bytes
	// Reused: the bytes were already a document (an earlier upload or
	// another batch in the same migration), so no new document is created.
	Reused bool
	// LinkedFIDs are the transactions of the batch that gain a float-docs
	// link to DocumentID (already-linked ones are not listed), sorted.
	LinkedFIDs []string

	sha  string
	data []byte
}

// UploadsMigration moves legacy uploads/**/*.csv files into documents. Make
// one with PlanUploadsMigration (read-only), declare Paths with
// txlock.DoWith, and call Apply inside it.
type UploadsMigration struct {
	dataDir string
	now     time.Time
	Batches []UploadBatch
	newDocs []Document // documents Apply creates, with their minted IDs
}

// PlanUploadsMigration finds every regular *.csv file under uploads/ and
// plans its migration without writing anything: which document holds each
// file (identical bytes, by sha256, reuse one document; new documents get
// IDs minted now) and which transactions (exact float-import=<batchID>
// match) get linked. A plan with no Batches means there is nothing to do.
// The result is also the dry-run report.
func PlanUploadsMigration(ctx context.Context, hl *hledger.Client, dataDir string, now time.Time) (*UploadsMigration, error) {
	m := &UploadsMigration{dataDir: dataDir, now: now}
	files, err := listUploads(dataDir)
	if err != nil || len(files) == 0 {
		return m, err
	}
	docs, err := Load(dataDir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return nil, fmt.Errorf("documents: migrate uploads: read %s: %w", f.path, err)
		}
		b := UploadBatch{BatchID: f.batchID, Path: f.path, data: data}
		if len(data) == 0 {
			// An empty file has nothing worth keeping as a document; it is
			// simply removed.
			m.Batches = append(m.Batches, b)
			continue
		}
		sum := sha256.Sum256(data)
		b.sha = hex.EncodeToString(sum[:])
		id, err := NewID(docs)
		if err != nil {
			return nil, err
		}
		var put ImportCSV
		docs, put, err = PutImportCSV(docs, id, f.batchID, data, now)
		if err != nil {
			return nil, err
		}
		b.DocumentID, b.Reused = put.Doc.ID, !put.Created
		if put.Created {
			m.newDocs = append(m.newDocs, put.Doc)
		}
		m.Batches = append(m.Batches, b)
	}
	if _, err := m.linkTransactions(ctx, hl, false); err != nil {
		return nil, err
	}
	return m, nil
}

// Paths returns the absolute paths Apply may create, modify or delete
// besides journal files: documents.json, each new document's blob and each
// uploads file. Declare them with txlock.DoWith.
func (m *UploadsMigration) Paths() []string {
	if len(m.Batches) == 0 {
		return nil
	}
	paths := []string{FilePath(m.dataDir)}
	for _, d := range m.newDocs {
		paths = append(paths, BlobPath(m.dataDir, d))
	}
	for _, b := range m.Batches {
		paths = append(paths, b.Path)
	}
	return paths
}

// Apply performs the plan. Must be called inside txlock.DoWith with Paths
// declared. It re-reads documents.json and the transactions (so LinkedFIDs
// reflect what was written), writes new blobs and documents.json, links the
// transactions, deletes the uploads files and then any directories under
// uploads/ (and uploads/ itself) left empty. It fails without writing if an
// uploads file changed or a planned ID was taken since the plan; plan again.
func (m *UploadsMigration) Apply(ctx context.Context, hl *hledger.Client) error {
	if len(m.Batches) == 0 {
		return nil
	}
	docs, err := Load(m.dataDir)
	if err != nil {
		return err
	}
	for _, b := range m.Batches {
		data, err := os.ReadFile(b.Path)
		if err != nil {
			return fmt.Errorf("documents: migrate uploads: read %s: %w", b.Path, err)
		}
		if !bytes.Equal(data, b.data) {
			return fmt.Errorf("documents: migrate uploads: %s changed since the plan", b.Path)
		}
	}
	changed := false
	for _, b := range m.Batches {
		if len(b.data) == 0 {
			continue
		}
		var id string
		if i := slices.IndexFunc(m.newDocs, func(d Document) bool { return d.ID == b.DocumentID }); i >= 0 {
			id = m.newDocs[i].ID
		}
		var put ImportCSV
		docs, put, err = PutImportCSV(docs, id, b.BatchID, b.data, m.now)
		if err != nil {
			return fmt.Errorf("documents: migrate uploads: %s: %w", b.BatchID, err)
		}
		if put.Doc.ID != b.DocumentID {
			return fmt.Errorf("documents: migrate uploads: %s: documents changed since the plan", b.BatchID)
		}
		if put.Created {
			if err := WriteBlob(m.dataDir, put.Doc, b.data); err != nil {
				return err
			}
		}
		changed = changed || put.Changed
	}
	if changed {
		if err := Save(m.dataDir, docs); err != nil {
			return err
		}
	}
	if _, err := m.linkTransactions(ctx, hl, true); err != nil {
		return err
	}
	for _, b := range m.Batches {
		if err := os.Remove(b.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("documents: migrate uploads: remove %s: %w", b.Path, err)
		}
	}
	removeEmptyDirs(UploadsDir(m.dataDir))
	return nil
}

// linkTransactions fills each batch's LinkedFIDs with the transactions whose
// float-import tag is exactly its batch ID and that don't link its document
// yet; with write, it adds the links and rewrites those transactions in
// place (one hledger format call, one replace per file).
func (m *UploadsMigration) linkTransactions(ctx context.Context, hl *hledger.Client, write bool) (int, error) {
	byBatch := make(map[string]int, len(m.Batches))
	for i := range m.Batches {
		m.Batches[i].LinkedFIDs = nil
		if m.Batches[i].DocumentID != "" {
			byBatch[m.Batches[i].BatchID] = i
		}
	}
	if len(byBatch) == 0 {
		return 0, nil
	}
	txns, err := hl.Transactions(ctx, "tag:"+ImportMetaKey)
	if err != nil {
		return 0, fmt.Errorf("documents: migrate uploads: query imported transactions: %w", err)
	}
	var (
		fids   []string
		inputs []journal.TransactionInput
		srcs   []journal.SourceLocation
	)
	for _, t := range txns {
		i, ok := byBatch[t.FloatMeta[ImportMetaKey]]
		if !ok || t.FID == "" {
			continue
		}
		b := &m.Batches[i]
		if slices.Contains(Links(t.FloatMeta), b.DocumentID) {
			continue
		}
		b.LinkedFIDs = append(b.LinkedFIDs, t.FID)
		if !write {
			continue
		}
		if len(t.SourcePos) == 0 || t.SourcePos[0].File == "" {
			return 0, fmt.Errorf("documents: migrate uploads: fid %q has no source position", t.FID)
		}
		in, err := journal.InputFromTransaction(t)
		if err != nil {
			return 0, fmt.Errorf("documents: migrate uploads: fid %q: %w", t.FID, err)
		}
		in.FloatMeta = maps.Clone(in.FloatMeta)
		if in.FloatMeta == nil {
			in.FloatMeta = make(map[string]string)
		}
		AddLink(in.FloatMeta, b.DocumentID)
		journal.StampUpdatedAt(in.FloatMeta)
		fids = append(fids, t.FID)
		inputs = append(inputs, in)
		srcs = append(srcs, journal.SourceLocation{File: t.SourcePos[0].File, Line: t.SourcePos[0].Line})
	}
	for i := range m.Batches {
		slices.Sort(m.Batches[i].LinkedFIDs)
	}
	if !write || len(fids) == 0 {
		return len(fids), nil
	}
	texts, err := journal.BatchFormatViaHledger(ctx, hl, inputs, fids)
	if err != nil {
		return 0, fmt.Errorf("documents: migrate uploads: format: %w", err)
	}
	byFile := make(map[string][]journal.BatchReplacement)
	for i, src := range srcs {
		byFile[src.File] = append(byFile[src.File], journal.BatchReplacement{HeaderLine: src.Line, FID: fids[i], NewText: texts[i]})
	}
	for file, reps := range byFile {
		if err := journal.BatchReplaceTransactions(file, reps); err != nil {
			return 0, fmt.Errorf("documents: migrate uploads: replace in %s: %w", file, err)
		}
	}
	return len(fids), nil
}

type uploadFile struct {
	batchID string
	path    string
}

// listUploads returns the regular *.csv files under uploads/, sorted by
// batch ID. A missing uploads directory is not an error.
func listUploads(dataDir string) ([]uploadFile, error) {
	root := UploadsDir(dataDir)
	var out []uploadFile
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".csv") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		out = append(out, uploadFile{batchID: rel[:len(rel)-len(".csv")], path: p})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("documents: migrate uploads: list %s: %w", root, err)
	}
	slices.SortFunc(out, func(a, b uploadFile) int { return strings.Compare(a.batchID, b.batchID) })
	return out, nil
}

// removeEmptyDirs removes dir's empty subdirectories (deepest first) and
// then dir itself if it is empty. Errors are ignored: a directory that is
// not empty (or can't be read) simply stays.
func removeEmptyDirs(dir string) {
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, d := range slices.Backward(dirs) {
		_ = os.Remove(d) // fails (and is kept) unless empty
	}
}
