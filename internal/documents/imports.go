package documents

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// ImportLabels are the labels of every import CSV document.
var ImportLabels = []string{"csv", "import"}

// ImportCSVFilename is the display filename of an import batch's original
// CSV: the batch ID with "/" replaced by "-", plus ".csv"
// ("chase-checking/2026-01-15-a1b2c3d4" -> "chase-checking-2026-01-15-a1b2c3d4.csv").
func ImportCSVFilename(batchID string) string {
	return strings.ReplaceAll(batchID, "/", "-") + ".csv"
}

// ImportBatchDate returns the YYYY-MM-DD date at the start of a batch ID's
// last path segment ("<slug>/<date>-<fid>" or legacy "<date>-<fid>"), or ""
// when it doesn't start with a valid date.
func ImportBatchDate(batchID string) string {
	seg := batchID
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	if len(seg) < 10 {
		return ""
	}
	if _, err := time.Parse("2006-01-02", seg[:10]); err != nil {
		return ""
	}
	return seg[:10]
}

// FindByImportBatch returns the document whose ImportBatchID is batchID.
func FindByImportBatch(docs []Document, batchID string) (Document, bool) {
	if batchID == "" {
		return Document{}, false
	}
	for _, d := range docs {
		if d.ImportBatchID == batchID {
			return d, true
		}
	}
	return Document{}, false
}

// ImportCSV is the outcome of PutImportCSV.
type ImportCSV struct {
	Doc Document // the document holding the bytes (new or reused)
	// Created: Doc is a new entry; the caller must WriteBlob its bytes.
	Created bool
	// Changed: the returned list differs from the input (Created, or a
	// reused document got its empty ImportBatchID filled in); Save it.
	Changed bool
}

// PutImportCSV records data, the original CSV file of import batch batchID,
// as a document in docs and returns the updated list. Identical bytes
// (sha256) reuse the existing document, whose ImportBatchID is set to batchID
// only when empty (a re-imported file keeps its first batch). Otherwise a new
// ContentTypeCSV document is added with the given pre-minted id (see NewID),
// filename ImportCSVFilename, date ImportBatchDate, labels ImportLabels and
// UploadedAt now. CSV bytes are never sniffed: only imports call this.
// docs is not modified; the caller saves the result and writes the blob
// inside txlock.
func PutImportCSV(docs []Document, id, batchID string, data []byte, now time.Time) ([]Document, ImportCSV, error) {
	if len(data) == 0 {
		return docs, ImportCSV{}, ErrEmpty
	}
	if batchID == "" {
		return docs, ImportCSV{}, fmt.Errorf("documents: import csv: empty batch id")
	}
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])
	if existing, ok := FindBySHA256(docs, shaHex); ok {
		if existing.ImportBatchID != "" {
			return docs, ImportCSV{Doc: existing}, nil
		}
		existing.ImportBatchID = batchID
		out := make([]Document, len(docs))
		for i, d := range docs {
			if d.ID == existing.ID {
				d = existing
			}
			out[i] = d
		}
		return out, ImportCSV{Doc: existing, Changed: true}, nil
	}
	if !ValidID(id) {
		return docs, ImportCSV{}, fmt.Errorf("documents: import csv: %w %q", ErrInvalidID, id)
	}
	if _, taken := Find(docs, id); taken {
		return docs, ImportCSV{}, fmt.Errorf("documents: import csv: id %s is already taken", id)
	}
	d := Document{
		ID:            id,
		Filename:      ImportCSVFilename(batchID),
		ContentType:   ContentTypeCSV,
		Size:          int64(len(data)),
		SHA256:        shaHex,
		UploadedAt:    now.UTC().Truncate(time.Second),
		Date:          ImportBatchDate(batchID),
		Labels:        NormalizeLabels(ImportLabels),
		ImportBatchID: batchID,
	}
	out := append(append(make([]Document, 0, len(docs)+1), docs...), d)
	return out, ImportCSV{Doc: d, Created: true, Changed: true}, nil
}
