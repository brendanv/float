# Plan: Documents (statements, receipts, any file) linked to transactions

## Goal

Let a user store arbitrary files (PDF statements, receipt photos, invoices) in
float, link them to transactions, and let an agent read them over MCP to create
or match transactions. Typical flows:

- **Statement:** user uploads `chase-2026-11.pdf` in the web UI → tells their
  agent "import my new Chase statement" → agent lists unlinked documents, reads
  the statement, dry-runs `import_structured_transactions` with `document_id`,
  then imports. Every transaction it writes is linked to the PDF.
- **Receipt:** user snaps a photo from a transaction's edit dialog ("upload &
  attach"), or uploads it unlinked and asks the agent to find the matching
  charge and attach it.

Chat clients (claude.ai, ChatGPT) cannot send a file's raw bytes to an MCP
tool, so **files always enter float through the web UI (or the RPC, for
scripts)**. Agents only read them.

## Decisions (settled)

- Documents are generic: no statement-specific model. Statements become a usage
  pattern (document + balance assertion), described in the MCP instructions.
- Files are **committed by gitsnap** like everything else in the data dir.
- The link lives **on the transaction** as a hidden `float-` tag, exposed in the
  API as `Transaction.document_ids`.

## Data model

### Storage (`internal/documents`, new package)

```text
data/
├── documents.json            # metadata for all documents
└── documents/<id>.<ext>      # the file bytes; ext from the sniffed type
```

`documents.json` holds a list sorted by `uploaded_at`:

| field | notes |
|---|---|
| `id` | 8 lowercase hex chars (same shape as fids); collision-checked |
| `filename` | original name, for display/download only (never used as a path) |
| `content_type` | sniffed, from an allowlist |
| `size`, `sha256` | sha256 dedupes re-uploads |
| `uploaded_at` | RFC 3339 |
| `title`, `date`, `notes` | optional, user/agent editable |
| `labels` | free-form, e.g. `statement`, `receipt` |

The package owns the format, like `templates`/`rules`: `Load`, `Save`,
`FilePath`, `BlobPath(id)`, `NewID`, `Sniff(bytes) (contentType, ext, error)`.
Add it to the forbidigo exclusion list in `.golangci.yml` (the owning-package
list, not a widened rule).

- **Type allowlist:** PDF, JPEG, PNG, WebP, GIF (HEIC is rejected), detected with
  `http.DetectContentType` and never taken from the client's header. Other types,
  including HTML, SVG and anything that is text-like, are rejected. That keeps
  same-origin XSS out of any future inline viewer.
- **Size cap:** 25 MiB per file (a constant). Set `connect.WithReadMaxBytes` on the service
  handler in `cmd/floatd` (today it has no limit).
- **Dedup:** an upload whose sha256 matches an existing document returns that
  document with `already_existed = true` and writes nothing.

### Links (journal)

- One hidden tag per transaction: `; float-docs:abc12345 def67890`. The IDs are
  **space-separated**, because in hledger a tag value ends at a comma. They are
  sorted, with no duplicates. Pure helpers `documents.ParseLinks` and
  `documents.FormatLinks` handle the format.
- `hledger.HiddenMetaPrefix` already keeps it out of `Transaction.tags`. Add
  `repeated string document_ids = 12;` to `Transaction` and fill it in
  `toProtoTransaction`.
- `journal.UpdateTransaction` already keeps hidden meta, so edits never drop links.
  Deleting a transaction drops its links automatically.
- **Querying:** `tag:float-docs=<id>` works both in hledger and in `txfilter`
  (infix regex match). IDs are fixed-length hex and the separator is a space,
  so an infix match can't produce a false hit. The web UI and agents use
  `list_transactions` with that query; no new "transactions for document" RPC
  is needed.
- **Link state:** a document's linked fids are computed by scanning the cached
  `transactions:(nil)` fetch. That data is already warm, so it's cheap; there
  is no reverse index to keep in sync.

## API (proto + `internal/server/ledger/handler_documents.go`)

New messages: `Document` (the fields above plus `repeated string linked_fids`)
and `DocumentLinkFilter` (`ANY`/`LINKED`/`UNLINKED`).

| RPC | behavior | lock |
|---|---|---|
| `UploadDocument(filename, content, title?, date?, notes?, labels, attach_fids)` | sniff → dedupe → write blob + metadata; optionally link to `attach_fids` in the same write ("upload & attach") | `DoConfig` (blob, documents.json), or `DoWith` with those paths when `attach_fids` is set so a failed `hledger check` also removes the blob |
| `ListDocuments(labels, link_filter, date_from/to, search, limit, offset)` | newest first; includes `linked_fids` | read |
| `GetDocument(id)` | metadata + `linked_fids` | read |
| `GetDocumentContent(id)` | bytes + content_type + filename (mirrors `GetImportFile`) | read |
| `UpdateDocument(id, optional title/date/notes, add_labels, remove_labels)` | metadata only | `DoConfig` |
| `DeleteDocument(id, unlink)` | refused with `FailedPrecondition` (listing fids) while linked unless `unlink`; with `unlink` it also strips the ID from every linked transaction | `DoConfig`, or `DoWith` when unlinking |

Changes to existing RPCs:

- `BulkEditOperation` gets `attach_document {document_id}` and
  `detach_document {document_id}`. It checks that the document exists inside
  the lock, then applies `ModifyFloatMeta` read-merge-write per fid. This also
  covers single-transaction attach and detach from the web UI.
- `ImportStructuredTransactionsRequest` gets `string document_id = 6`, which
  links every written transaction. It's validated on dry runs too, so a bad ID
  fails before anything is written.
- Upload, update and delete are undoable through the existing `Float-Snapshot`
  trailer, because every declared path is tracked by gitsnap. Verify with a
  `Receipt.Undoable()` test.
- `DeleteDocument` removes the file from the working tree only; the file stays in
  git history. Say so in the proto comment and the UI's confirm text. Purging
  from history is out of scope.

Proto comments are agent-facing documentation (MCP schemas are generated from
them), so write them for agents.

## MCP (`internal/server/mcpserver`)

Three new tools (10 → 13):

- **`list_documents`** (read-only): a unary adapter over `ListDocuments`.
  Its description steers agents to `link_filter: UNLINKED` as the work queue.
- **`get_document`** (read-only): a custom result builder, like `import_summary.go`.
  It calls `GetDocumentContent` and `GetDocument` and returns:
  - `TextContent` with the metadata and `linked_fids`;
  - **images:** `ImageContent`, downscaled to ≤1568 px on the long edge and
    re-encoded as JPEG (`golang.org/x/image/draw`, `x/image/webp` for decoding)
    so it stays under client limits;
  - **PDFs:** text extracted per page with `--- page N ---` markers, using a
    pure-Go library (candidate: `github.com/ledongthuc/pdf`; evaluate on real bank
    statements before committing to it). Also an `EmbeddedResource` blob
    (`application/pdf`) when the file is under a cap, for clients that forward
    PDFs to the model. If the PDF has no text layer, say so plainly so the
    agent asks the user instead of guessing.
  - Has its own result cap (~5 MiB) in place of the 256 KiB `maxResultBytes`.
- **`update_document`** (idempotent, not destructive): a unary adapter over
  `UpdateDocument`, for setting title, date, notes and labels after reading a
  document.

Text extraction is a pure function in `internal/documents/text.go`, so other
features (for example the OpenRouter AI helpers) can reuse it later.

`import_structured_transactions` and `bulk_edit_transactions` pick up the new
fields automatically through the generated schemas. Update their tool
descriptions.

`instructions.md`, a new "Documents" section:

- Files are uploaded by the user in the web UI; agents cannot upload.
- **Statement workflow:** `list_documents` (unlinked) → `get_document` →
  `import_structured_transactions` with `dry_run` + `document_id`, putting the
  statement's closing balance as a `balance_assertion` on the account's posting
  in the last transaction, so `hledger check` verifies the transcription → fix
  any mismatch → import. Then label the document `statement` and set its title and
  date with `update_document`.
- **Receipt workflow:** `get_document` → find the charge with `list_transactions`
  (date window, amount, payee) → `bulk_edit_transactions` `attach_document`.
  Optionally split the postings with `update_transaction`.
- `tag:float-docs=<id>` finds the transactions linked to a document.

## Web UI

- **Documents page** (`#/documents`, in the nav):
  - a multi-file drop zone; on mobile, the file input uses
    `accept="image/*,application/pdf"` so the camera is offered
  - a list or grid with an image thumbnail or PDF icon, labels, date and link count
  - filters: label, linked/unlinked, search
  - a detail drawer: inline viewer (blob URL → `<img>`, or `<object>` for PDF,
    since a sandboxed `<iframe>` disables Chrome's built-in PDF viewer),
    editable metadata, linked transactions (`ListTransactions` with
    `tag:float-docs=<id>`), download, and delete (with an unlink confirm when
    linked)
- **Transactions:**
  - a paperclip icon on rows with `document_ids`
  - an "Attachments" section in the edit dialog: view, detach, attach an
    existing document (picker over `ListDocuments`), and "Upload & attach"
    (`UploadDocument` with `attach_fids`)
  - bulk selection gets an "Attach document" action
- Add query keys; invalidate documents and transactions after every document
  mutation; show undo toasts the same way as other undoable writes.

## Tests

- `internal/documents`: table-driven tests for `ParseLinks`/`FormatLinks`,
  `Sniff` (allowlist, rejects HTML/SVG), ID generation, Load/Save round-trip, and
  text extraction on fixture PDFs (text layer and no text layer).
- `internal/txfilter`: extend the fixtures/cases with a `float-docs` multi-ID
  tag and assert `tag:float-docs=<id>` gives the same result in Go and in hledger.
- Ledger handler tests (real hledger):
  - upload, dedupe, list and filter
  - attach and detach through bulk edit
  - import with `document_id` (including a dry run with a bad ID)
  - delete refused while linked; delete with unlink
  - upload & attach rolled back when `hledger check` fails (blob gone,
    documents.json unchanged)
  - undo trailer present on upload
- `mcpserver/server_test.go`: `list_documents`; `update_document`; `get_document` returns
  `ImageContent` for a PNG and text plus a resource for a PDF; result cap.
- `cmd/floatd/main_test.go`: upload round trip behind auth, and the oversized
  upload is rejected.
- `web/tests`: mocks plus a visual baseline for the Documents page and the
  attachments section.
- `web/e2e`: upload a PDF, attach it to a transaction, and assert that the
  journal has `float-docs:<id>` and the file is under `documents/`; detach and
  delete.

## Docs to update

- Root `CLAUDE.md`: the journal organization tree (`documents.json`,
  `documents/`) and the API layer list.
- `internal/server/ledger/CLAUDE.md`: a new feature-area section and the RPC
  categories.
- `internal/server/mcpserver/CLAUDE.md`: the tool count and list, and
  `get_document`'s custom result.
- `internal/txlock/CLAUDE.md`: the declared extra paths (documents.json and blobs).

## Suggested PR sequence

1. **Core + API:** `internal/documents`, the proto, the document RPCs,
   `Transaction.document_ids`, attach/detach ops, `document_id` on structured
   import, and the read-size limit. Includes Go tests.
2. **MCP:** `list_documents`, `get_document`, `update_document`, PDF text extraction and image
   downscaling, `instructions.md`.
3. **Web UI:** the Documents page, transaction attachments, bulk attach, and the
   Playwright suites.

## Resolved questions

1. **HEIC:** not supported. The server rejects it with a clear error, and the
   web UI relies on iOS converting photos to JPEG for `accept="image/*"` inputs.
2. **Size cap:** a 25 MiB constant, not configurable.
3. **`update_document` MCP tool:** yes. It's a third new tool (10 → 13), so the agent
   can title, date and label documents after reading them. It edits metadata only,
   is idempotent, and wraps `UpdateDocument`.
4. **CSV import originals:** done later: each CSV import now stores its original file as a `text/csv` document linked to the batch, and legacy `uploads/<batch>.csv` files are migrated into documents at floatd startup (`documents.PlanUploadsMigration`).
