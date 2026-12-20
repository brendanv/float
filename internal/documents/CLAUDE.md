# internal/documents

Owns the on-disk format for uploaded documents (statements, receipts, any supporting file). Core package: no `gen/`, `internal/server` or connect imports; pure Go (no `os/exec`). Also holds the pure helpers that present a document to an AI model (`text.go`, `preview.go`).

## Storage

```text
data/
├── documents.json           # []Document, sorted by uploaded_at then id
└── documents/<id><ext>      # file bytes; ext from the sniffed content type
```

`Document` fields: `id` (8 lowercase hex, `ValidID`), `filename` (display/download only, never a path), `content_type`, `size`, `sha256` (hex; dedupes re-uploads via `FindBySHA256`), `uploaded_at` (RFC 3339, `time.Time`), optional `title`, `date` (`YYYY-MM-DD`), `notes`, `labels` (`NormalizeLabels`: trimmed, non-empty, deduped, sorted, case-sensitive), `import_batch_id` (only on import CSVs, see below; never user-editable; a text file a user uploads, CSV included, has none).

## API

- `Load(dataDir)` — missing file returns an empty slice. Rejects entries with invalid IDs, so loaded IDs are safe to build paths from.
- `Save(dataDir, docs)` — atomic write, sorted copy; writes `[]` for an empty list.
- `WriteBlob(dataDir, d, data)` / `RemoveBlob(dataDir, d)` — atomic write / delete (missing file is fine); both reject invalid IDs.
- `FilePath`, `Dir`, `BlobPath(dataDir, d)`, `Ext(contentType)` (`Sniff` allowlist plus the text types: `.csv`, `.txt`, `.md`, `.json`), `IsText(contentType)`.
- `NewID(docs)` — random ID via `journal.MintFID`, collision-checked. `ValidID(id)` — use it on every client-supplied ID.
- `Find`, `FindBySHA256`.
- `Sniff(data)` — `http.DetectContentType` on the bytes, never the client's claimed type. Allowlist: PDF, JPEG, PNG, WebP, GIF. Everything else (HTML, SVG, text incl. CSV, HEIC/HEIF) wraps `ErrUnsupportedType`; HEIC gets an "export as JPEG" message. Empty data is `ErrEmpty`. `MaxSize` is 25 MiB (enforced by callers).
- `SniffUpload(data, filename)` — what `UploadDocument` uses: `Sniff`, plus the text types for valid UTF-8 text (as `DetectContentType` sees it, with no NUL bytes and not starting with `<`, so no HTML/SVG/XML/binary) whose filename extension maps in `textTypesByExt`: `.csv` → `text/csv`, `.txt` → `text/plain`, `.md` → `text/markdown`, `.json` → `application/json` (`IsText` recognizes them; clients show them as text, never render them). The filename only decides which text type; plain text under any other name is still unsupported.

`Save`, `WriteBlob` and `RemoveBlob` modify the data directory: call them inside `txlock.DoConfig` (documents.json and blobs never change an hledger result), or `txlock.DoWith` when the same write also changes journals (e.g. linking transactions). Either way declare `FilePath` and the blob path so a failed write is reverted.

## Import CSVs (`imports.go`, `uploads.go`)

The original file of a CSV import is a document with `content_type` `ContentTypeCSV` (`text/csv`; `Sniff` never returns it, but `SniffUpload` accepts a user-uploaded `.csv` as one too, without `import_batch_id`), `import_batch_id` = the batch's `float-import` tag (`ImportMetaKey`), filename `ImportCSVFilename(batch)` (`/` → `-`, plus `.csv`), date `ImportBatchDate(batch)` (the `YYYY-MM-DD` that starts the last path segment, else empty) and labels `ImportLabels` (`csv`, `import`). Every transaction of the batch links to it with `float-docs`.

- `PutImportCSV(docs, id, batchID, data, now)` — returns the updated list and an `ImportCSV{Doc, Created, Changed}`. Identical bytes (sha256) reuse the existing document (its empty `ImportBatchID` is filled in; a set one keeps the first batch); otherwise a new document with the pre-minted `id`. Caller writes the blob when `Created` and saves when `Changed` (inside txlock, both paths declared).
- `FindByImportBatch(docs, batchID)`.
- Legacy archive: before documents, imports saved `uploads/<batchID>.csv` (`UploadsDir`, `LegacyUploadPath` — returns false on path traversal). `PlanUploadsMigration(ctx, hl, dataDir, now)` (read-only, also the dry-run report) walks `uploads/` for regular `*.csv` files (batch = slash-separated relative path minus `.csv`), assigns each a document via `PutImportCSV` (new IDs minted in the plan, so `Paths()` — documents.json, new blobs, the uploads files — can be declared with `txlock.DoWith`) and lists the transactions whose `float-import` is exactly the batch and don't link it yet (transactions without a code are skipped: links are written by fid) (`UploadBatch.LinkedFIDs`). `Apply(ctx, hl)` (inside that `DoWith`) re-checks the files and IDs against the plan, writes blobs and documents.json, links the transactions (one `BatchFormatViaHledger`, one replace per file, `float-updated-at` stamped), removes the uploads files and then empty directories under (and including) `uploads/`. Batches with no transactions still become unlinked documents; empty files are just removed. A second run finds nothing. Run by floatd at startup and `floatctl documents migrate-uploads`.

## Transaction links

A transaction links to documents with one hidden tag, `LinkMetaKey` = `float-docs`:

```text
    ; float-docs:abc12345 def67890
```

IDs are **space-separated** (an hledger tag value ends at a comma), sorted, deduplicated. Query with `tag:float-docs=<id>`; fixed-length hex IDs make the infix match exact.

- `ParseLinks(value)` / `FormatLinks(ids)` — tolerate extra whitespace, drop invalid IDs, sort, dedupe.
- `Links(meta)` — linked IDs from a transaction's `FloatMeta`.
- `AddLink(meta, id)` / `RemoveLink(meta, id)` — edit a `FloatMeta` map in place and report whether it changed; `RemoveLink` deletes the key when the list empties. `AddLink` needs a non-nil map. Write the result with `journal.ModifyFloatMeta` (inside txlock).

## Presenting documents to a model

Pure functions on the file bytes; inputs are untrusted, so both bound their work and never panic.

- `ExtractPDFText(ctx, data) ([]PageText, error)` (`text.go`) — per-page text (`PageText{Number, Text}`, 1-based). Parsing via `github.com/ledongthuc/pdf`; the text operators are interpreted here (Tm/Td/TD/T*/TJ, `cm`, `q`/`Q`, form XObjects, simple and Type0/CID font widths) and laid out by position: lines top to bottom, runs left to right, one space for a word gap and up to four for wider gaps, so statement table rows stay on one line with columns apart. The same string redrawn starting before the previous copy's midpoint is fake bold and dropped (a repeated glyph drawn next to itself is kept). The library's `GetPlainText`/`GetTextByRow` lose spacing/rows; don't switch to them.
  - A PDF with no text layer (scan) returns pages with empty `Text` and no error — callers must say so rather than guess.
  - Caps (all untrusted-input bounds; each has a regression test in `text_limits_test.go` with time and heap limits): `MaxPDFPages` (200; the last page gets a note), `MaxPDFTextBytes` (1 MiB total; the page that crosses it is cut and gets a note, later pages are dropped), `MaxPDFPageContentBytes` (4 MiB decoded content per page, every form invocation counted; over it the page gets a note — compression bombs), `MaxPDFContentBytes` (32 MiB decoded for the whole document: every page and form invocation, failed pages included, plus ToUnicode CMaps; when it runs out extraction stops with a note), `MaxPDFOperands` (64K operands before one operator, counted by a pre-pass tokenizer because the parser stacks them all; over it the page gets a note). Internal: ≤ 1024 streams per Contents array, ToUnicode CMaps ≤ 4 MiB (else that font's text is dropped with a note), `maxDecodeWork` (the parser's CMap lookup is linear, so decoding is memoized per code and each new code costs the font's entry count). Fonts are cached per document by PDF object number (read from the parser's unexported `Value.ptr` by reflection; `TestObjectNumber` catches a parser change), so each CMap is parsed and charged once. A cancelled `ctx` stops between operators and returns the pages so far with a note and no error. Notes for stopping early start with `PDFTruncatedMarker`. A page that fails to parse gets a bracketed note; error only when the file can't be opened or no page could be read. Encrypted PDFs work only with an empty user password; `%PDF-2.x` headers are accepted.
  - Tests use `extractPDFText` with `testLimits()`: the real limits, or an eighth of them under `-race` (`raceEnabled`), since CI runs only race tests.
  - Fixtures in `testdata/` (`statement.pdf`, `scan.pdf`, `truncated.pdf`) are built by `pdf_fixtures_test.go`; `TestPDFFixtures` fails on drift. Regenerate: `go test ./internal/documents -run TestPDFFixtures -update-fixtures`.
- `ModelImage(data, maxEdge) ([]byte, error)` (`preview.go`) — JPEG/PNG/WebP/GIF (first frame) → JPEG (quality `ModelImageQuality` = 85) with long edge ≤ `maxEdge` (≤0 → `DefaultModelImageEdge` = 1568), never upscaled. Catmull-Rom downscaling, transparency composited onto white, JPEG EXIF orientation applied (small built-in parser), metadata not copied. The resampler is `scaleCatmullRom` (`resample.go`), a streaming separable filter using `draw.CatmullRom`'s kernel with x/image's weights; don't switch back to `draw.CatmullRom.Scale`, whose scratch buffer is dstWidth × srcHeight × 32 bytes (~310 MB for a 6000×6000 photo → 1568 px) and isn't covered by the decode budget. `scaleCatmullRom` keeps only the horizontally filtered rows the vertical pass still needs: scratch is under 1 MB for photos and under 10 MB for any accepted image, beyond the output itself (`TestScaleCatmullRomMemory`; `TestScaleCatmullRomMatchesXImage` checks output within ±2 of x/image). Before decoding, `checkDecodeSize` refuses headers over `MaxModelImagePixels` (50 MP), `MaxModelImageSide` (65535 px per side, the JPEG/GIF limit; bounds the resampler's per-axis buffers) or `MaxModelImageDecodedBytes` (256 MiB: pixels × bytes per pixel of the header's color model, e.g. 8 for 16-bit RGBA PNGs, YCbCr counted as 4:4:4, unknown models as 8) with `ErrImageTooLarge`; non-images wrap `ErrUnsupportedType`. `testdata/*.webp` come from `golang.org/x/image/testdata`; sources and licenses are in `testdata/README.md` (keep it current when adding fixtures).
