// Package documents owns the on-disk format for uploaded documents
// (statements, receipts, any supporting file): a metadata list in
// documents.json and the file bytes under documents/<id><ext>.
package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// Document is the metadata for one uploaded file.
type Document struct {
	ID          string    `json:"id"`               // 8 lowercase hex chars (ValidID)
	Filename    string    `json:"filename"`         // original name; display/download only, never a path
	ContentType string    `json:"content_type"`     // sniffed, one of the allowlisted types
	Size        int64     `json:"size"`             // bytes
	SHA256      string    `json:"sha256"`           // lowercase hex digest of the bytes
	UploadedAt  time.Time `json:"uploaded_at"`      // RFC 3339
	Title       string    `json:"title,omitempty"`  // optional, user/agent editable
	Date        string    `json:"date,omitempty"`   // optional "YYYY-MM-DD"
	Notes       string    `json:"notes,omitempty"`  // optional free text
	Labels      []string  `json:"labels,omitempty"` // free-form, e.g. "statement", "receipt" (NormalizeLabels)
	// ImportBatchID is set on the original file of a CSV import: the batch
	// it came from (the transactions' float-import tag). Set only by imports
	// and the uploads migration; never user-editable.
	ImportBatchID string `json:"import_batch_id,omitempty"`
}

// MaxSize is the largest accepted document, in bytes (25 MiB).
const MaxSize = 25 << 20

// IDLen is the length of a document ID.
const IDLen = hledger.FIDLen

const (
	documentsFile = "documents.json"
	documentsDir  = "documents"
)

var (
	// ErrUnsupportedType is returned by Sniff for content outside the allowlist.
	ErrUnsupportedType = errors.New("unsupported document type")
	// ErrEmpty is returned by Sniff for zero-length data.
	ErrEmpty = errors.New("document is empty")
	// ErrInvalidID is returned for IDs that are not exactly 8 lowercase hex chars.
	ErrInvalidID = errors.New("invalid document id")
)

// ContentTypeCSV is the content type of a CSV document: the original file of
// an import (PutImportCSV) or a CSV a user uploads as a plain attachment.
const ContentTypeCSV = "text/csv"

// Content types of the other text documents a user may upload. Like CSV they
// can't be told from the bytes alone (SniffUpload also needs the filename:
// Sniff never returns them) and clients only ever show them as text.
const (
	ContentTypeText     = "text/plain"
	ContentTypeMarkdown = "text/markdown"
	ContentTypeJSON     = "application/json"
)

// textTypesByExt maps the (lowercase) filename extension of an uploadable text
// document to its content type.
var textTypesByExt = map[string]string{
	".csv":  ContentTypeCSV,
	".txt":  ContentTypeText,
	".md":   ContentTypeMarkdown,
	".json": ContentTypeJSON,
}

// allowedTypes maps each content type Sniff recognizes to its file
// extension.
var allowedTypes = map[string]string{
	"application/pdf": ".pdf",
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/webp":      ".webp",
	"image/gif":       ".gif",
}

// internalTypes maps content types that Sniff never returns (they can't be
// told from the bytes alone) to their file extension.
var internalTypes = map[string]string{
	ContentTypeCSV:      ".csv",
	ContentTypeText:     ".txt",
	ContentTypeMarkdown: ".md",
	ContentTypeJSON:     ".json",
}

// IsText reports whether contentType is one of the text document types (CSV,
// plain text, Markdown, JSON): files that are only ever presented as text.
func IsText(contentType string) bool {
	_, ok := internalTypes[contentType]
	return ok
}

// FilePath returns the path to documents.json in dataDir.
func FilePath(dataDir string) string {
	return filepath.Join(dataDir, documentsFile)
}

// Dir returns the directory holding document blobs in dataDir.
func Dir(dataDir string) string {
	return filepath.Join(dataDir, documentsDir)
}

// Ext returns the file extension (with dot) for a known content type (the
// Sniff allowlist plus the text types), or "" for any other type.
func Ext(contentType string) string {
	if ext, ok := allowedTypes[contentType]; ok {
		return ext
	}
	return internalTypes[contentType]
}

// BlobPath returns the path of d's file bytes: documents/<id><ext>, with ext
// derived from d.ContentType. Callers must have checked ValidID(d.ID) (Load
// and NewID guarantee it); WriteBlob and RemoveBlob check it themselves.
func BlobPath(dataDir string, d Document) string {
	return filepath.Join(Dir(dataDir), d.ID+Ext(d.ContentType))
}

// ValidID reports whether id is exactly IDLen lowercase hex characters.
// Use it to reject path-traversal attempts and garbage IDs from clients.
func ValidID(id string) bool {
	if len(id) != IDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// mintID is swapped in tests to force collisions.
var mintID = journal.MintFID

// maxMintAttempts bounds NewID's collision retries.
const maxMintAttempts = 100

// NewID returns a random ID that does not collide with any document in docs.
func NewID(docs []Document) (string, error) {
	taken := make(map[string]struct{}, len(docs))
	for _, d := range docs {
		taken[d.ID] = struct{}{}
	}
	for range maxMintAttempts {
		id := mintID()
		if !ValidID(id) {
			continue
		}
		if _, ok := taken[id]; !ok {
			return id, nil
		}
	}
	return "", fmt.Errorf("documents: could not mint a unique id after %d attempts", maxMintAttempts)
}

// Find returns the document with the given ID.
func Find(docs []Document, id string) (Document, bool) {
	for _, d := range docs {
		if d.ID == id {
			return d, true
		}
	}
	return Document{}, false
}

// FindBySHA256 returns the document whose bytes have the given sha256 hex
// digest (case-insensitive), used to dedupe re-uploads.
func FindBySHA256(docs []Document, sum string) (Document, bool) {
	if sum == "" {
		return Document{}, false
	}
	for _, d := range docs {
		if strings.EqualFold(d.SHA256, sum) {
			return d, true
		}
	}
	return Document{}, false
}

// heifBrands are ISO-BMFF major brands used by HEIC/HEIF images.
var heifBrands = [][]byte{
	[]byte("heic"), []byte("heix"), []byte("heim"), []byte("heis"),
	[]byte("hevc"), []byte("hevx"), []byte("mif1"), []byte("msf1"), []byte("heif"),
}

// isHEIF reports whether data starts with an ISO-BMFF ftyp box whose major
// brand is a HEIC/HEIF brand.
func isHEIF(data []byte) bool {
	if len(data) < 12 || !bytes.Equal(data[4:8], []byte("ftyp")) {
		return false
	}
	brand := data[8:12]
	for _, b := range heifBrands {
		if bytes.Equal(brand, b) {
			return true
		}
	}
	return false
}

// Sniff detects the content type of data with http.DetectContentType (never
// trusting a client-supplied type) and returns it with its file extension.
// Only PDF, JPEG, PNG, WebP and GIF are accepted; everything else (HTML, SVG,
// text, HEIC, ...) returns an error wrapping ErrUnsupportedType. Uploads go
// through SniffUpload, which also accepts CSV.
func Sniff(data []byte) (contentType, ext string, err error) {
	if len(data) == 0 {
		return "", "", ErrEmpty
	}
	if isHEIF(data) {
		return "", "", fmt.Errorf("%w: HEIC/HEIF is not supported; export the image as JPEG", ErrUnsupportedType)
	}
	detected := http.DetectContentType(data)
	ct := detected
	if mt, _, perr := mime.ParseMediaType(detected); perr == nil {
		ct = mt
	}
	ext, ok := allowedTypes[ct]
	if !ok {
		return "", "", fmt.Errorf("%w: %s (allowed: PDF, JPEG, PNG, WebP, GIF)", ErrUnsupportedType, ct)
	}
	return ct, ext, nil
}

// SniffUpload is Sniff for a user upload: it also accepts text files (CSV,
// plain text, Markdown, JSON). Those can't be told from each other by their
// bytes, so the file must be named *.csv, *.txt, *.md or *.json
// (case-insensitive) and the bytes must sniff as UTF-8 text (an optional BOM
// is fine); HTML, SVG/XML, binary data and other text names stay unsupported.
// The type comes from the extension (textTypesByExt).
func SniffUpload(data []byte, filename string) (contentType, ext string, err error) {
	contentType, ext, err = Sniff(data)
	if err == nil || !errors.Is(err, ErrUnsupportedType) {
		return contentType, ext, err
	}
	if textType, ok := textTypesByExt[strings.ToLower(filepath.Ext(filename))]; ok && isUTF8Text(data) {
		return textType, internalTypes[textType], nil
	}
	return "", "", fmt.Errorf("%w; text files are also accepted when named *.csv, *.txt, *.md or *.json", err)
}

// isUTF8Text reports whether data is valid UTF-8 that sniffs as plain text
// (so not HTML or binary) with no NUL bytes and doesn't start with markup:
// DetectContentType calls an <svg> or other unrecognized XML "text/plain".
func isUTF8Text(data []byte) bool {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	if trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '<' {
		return false
	}
	mt, params, err := mime.ParseMediaType(http.DetectContentType(data))
	return err == nil && mt == "text/plain" && strings.EqualFold(params["charset"], "utf-8")
}

// NormalizeLabels trims each label, drops empty ones, removes duplicates
// (case-sensitive) and returns them sorted. Returns nil when nothing remains.
func NormalizeLabels(labels []string) []string {
	var out []string
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Load reads documents.json from dataDir. Returns an empty slice if the file
// does not exist (not an error). Every entry must have a valid ID, so callers
// can build blob paths from loaded documents safely.
func Load(dataDir string) ([]Document, error) {
	path := FilePath(dataDir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("documents: read %s: %w", path, err)
	}
	var docs []Document
	if err := json.Unmarshal(data, &docs); err != nil {
		return nil, fmt.Errorf("documents: parse %s: %w", path, err)
	}
	for i, d := range docs {
		if !ValidID(d.ID) {
			return nil, fmt.Errorf("documents: parse %s: entry %d: %w %q", path, i, ErrInvalidID, d.ID)
		}
	}
	return docs, nil
}

// Save writes docs to documents.json in dataDir, sorted by UploadedAt then ID.
// The caller's slice is not reordered. Must be called within txlock (declare
// FilePath as an extra path with DoWith so a failed write is reverted). The
// write is atomic (temp file + rename).
func Save(dataDir string, docs []Document) error {
	sorted := slices.Clone(docs)
	if sorted == nil {
		sorted = []Document{}
	}
	slices.SortStableFunc(sorted, func(a, b Document) int {
		if c := a.UploadedAt.Compare(b.UploadedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	for i, d := range sorted {
		if !ValidID(d.ID) {
			return fmt.Errorf("documents: save: entry %d: %w %q", i, ErrInvalidID, d.ID)
		}
	}
	data, err := json.MarshalIndent(sorted, "", "  ")
	if err != nil {
		return fmt.Errorf("documents: marshal: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return fmt.Errorf("documents: mkdir %s: %w", dataDir, err)
	}
	return writeAtomic(dataDir, ".documents-*.json.tmp", FilePath(dataDir), data)
}

// WriteBlob writes d's file bytes to BlobPath, creating the documents
// directory as needed. Must be called within txlock. The write is atomic.
func WriteBlob(dataDir string, d Document, data []byte) error {
	if !ValidID(d.ID) {
		return fmt.Errorf("documents: write blob: %w %q", ErrInvalidID, d.ID)
	}
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("documents: mkdir %s: %w", dir, err)
	}
	return writeAtomic(dir, ".blob-*.tmp", BlobPath(dataDir, d), data)
}

// RemoveBlob deletes d's file bytes. A missing file is not an error. Must be
// called within txlock.
func RemoveBlob(dataDir string, d Document) error {
	if !ValidID(d.ID) {
		return fmt.Errorf("documents: remove blob: %w %q", ErrInvalidID, d.ID)
	}
	path := BlobPath(dataDir, d)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("documents: remove %s: %w", path, err)
	}
	return nil
}

// writeAtomic writes data to a temp file in dir and renames it over path.
func writeAtomic(dir, pattern, path string, data []byte) error {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("documents: create temp: %w", err)
	}
	tmpPath := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("documents: write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("documents: close temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("documents: rename %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}
