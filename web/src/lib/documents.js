// Pure helpers for documents (statements, receipts, ... stored by floatd; see
// the Documents section of ledger.proto). Components live in
// components/documents/, React Query hooks in hooks/use-documents.js.

// MAX_DOCUMENT_SIZE mirrors documents.MaxSize on the server (25 MiB). Files
// over it are refused in the browser before any bytes are sent.
export const MAX_DOCUMENT_SIZE = 25 * 1024 * 1024;

// The types floatd stores. The server sniffs the bytes and is the authority
// (it rejects HEIC and everything else); this list only shapes the picker.
export const DOCUMENT_TYPES = ["application/pdf", "image/jpeg", "image/png", "image/webp", "image/gif"];

// DOCUMENT_ACCEPT is the file input's accept attribute. image/* makes phones
// offer the camera; iOS converts camera photos to JPEG for such inputs.
export const DOCUMENT_ACCEPT = [...DOCUMENT_TYPES, "image/*"].join(",");

const IMAGE_TYPES = new Set(DOCUMENT_TYPES.filter((t) => t.startsWith("image/")));

// isImageType / isPdfType decide how a document may be shown inline. Any
// other type is never rendered, only offered as a download.
export function isImageType(contentType) {
  return IMAGE_TYPES.has(contentType);
}

export function isPdfType(contentType) {
  return contentType === "application/pdf";
}

export function isInlineType(contentType) {
  return isImageType(contentType) || isPdfType(contentType);
}

// formatBytes renders a byte count (number or the bigint int64 fields
// decode to) as "840 B", "12 KB" or "3.4 MB".
export function formatBytes(size) {
  const n = Number(size ?? 0);
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  const mb = n / (1024 * 1024);
  return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB`;
}

// documentName is how a document is named in lists and headings: its title,
// else the uploaded filename.
export function documentName(doc) {
  return doc?.title || doc?.filename || "Untitled document";
}

// documentDate is the date a document is listed under: its own date (e.g. a
// statement's end date), else the upload day. ListDocuments sorts and
// filters by the same fallback.
export function documentDate(doc) {
  return doc?.date || (doc?.uploadedAt ? doc.uploadedAt.slice(0, 10) : "");
}

// linkedCount is the number of transactions linked to a document.
export function linkedCount(doc) {
  return doc?.linkedFids?.length ?? 0;
}

// linkedTransactionsQuery is the ListTransactions query for the transactions
// linked to a document (the hidden float-docs tag holds space-separated IDs,
// so an infix match on the fixed-length hex ID is exact).
export function linkedTransactionsQuery(documentId) {
  return [`tag:float-docs=${documentId}`];
}

// countLabel renders "1 transaction" / "3 transactions".
export function countLabel(n, one, many = `${one}s`) {
  return `${n} ${n === 1 ? one : many}`;
}

// attachDocumentOp / detachDocumentOp are BulkEditTransactions operations
// that link or unlink a document on every listed transaction.
export function attachDocumentOp(documentId) {
  return { operation: { case: "attachDocument", value: { documentId } } };
}

export function detachDocumentOp(documentId) {
  return { operation: { case: "detachDocument", value: { documentId } } };
}

// attachmentsLabel is the accessible name of a row's paperclip, e.g.
// "2 documents attached".
export function attachmentsLabel(n) {
  return `${countLabel(n, "document")} attached`;
}
