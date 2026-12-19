# internal/documents

Owns the on-disk format for uploaded documents (statements, receipts, any supporting file). Core package: no `gen/`, `internal/server` or connect imports. No PDF text extraction or image processing here.

## Storage

```text
data/
├── documents.json           # []Document, sorted by uploaded_at then id
└── documents/<id><ext>      # file bytes; ext from the sniffed content type
```

`Document` fields: `id` (8 lowercase hex, `ValidID`), `filename` (display/download only, never a path), `content_type`, `size`, `sha256` (hex; dedupes re-uploads via `FindBySHA256`), `uploaded_at` (RFC 3339, `time.Time`), optional `title`, `date` (`YYYY-MM-DD`), `notes`, `labels` (`NormalizeLabels`: trimmed, non-empty, deduped, sorted, case-sensitive).

## API

- `Load(dataDir)` — missing file returns an empty slice. Rejects entries with invalid IDs, so loaded IDs are safe to build paths from.
- `Save(dataDir, docs)` — atomic write, sorted copy; writes `[]` for an empty list.
- `WriteBlob(dataDir, d, data)` / `RemoveBlob(dataDir, d)` — atomic write / delete (missing file is fine); both reject invalid IDs.
- `FilePath`, `Dir`, `BlobPath(dataDir, d)`, `Ext(contentType)`.
- `NewID(docs)` — random ID via `journal.MintFID`, collision-checked. `ValidID(id)` — use it on every client-supplied ID.
- `Find`, `FindBySHA256`.
- `Sniff(data)` — `http.DetectContentType` on the bytes, never the client's claimed type. Allowlist: PDF, JPEG, PNG, WebP, GIF. Everything else (HTML, SVG, text, HEIC/HEIF) wraps `ErrUnsupportedType`; HEIC gets an "export as JPEG" message. Empty data is `ErrEmpty`. `MaxSize` is 25 MiB (enforced by callers).

`Save`, `WriteBlob` and `RemoveBlob` modify the data directory: call them inside `txlock.DoConfig` (documents.json and blobs never change an hledger result), or `txlock.DoWith` when the same write also changes journals (e.g. linking transactions). Either way declare `FilePath` and the blob path so a failed write is reverted.

## Transaction links

A transaction links to documents with one hidden tag, `LinkMetaKey` = `float-docs`:

```text
    ; float-docs:abc12345 def67890
```

IDs are **space-separated** (an hledger tag value ends at a comma), sorted, deduplicated. Query with `tag:float-docs=<id>`; fixed-length hex IDs make the infix match exact.

- `ParseLinks(value)` / `FormatLinks(ids)` — tolerate extra whitespace, drop invalid IDs, sort, dedupe.
- `Links(meta)` — linked IDs from a transaction's `FloatMeta`.
- `AddLink(meta, id)` / `RemoveLink(meta, id)` — edit a `FloatMeta` map in place and report whether it changed; `RemoveLink` deletes the key when the list empties. `AddLink` needs a non-nil map. Write the result with `journal.ModifyFloatMeta` (inside txlock).
