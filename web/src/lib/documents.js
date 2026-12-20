// Pure helpers for documents (statements, receipts, ... stored by floatd; see
// the Documents section of ledger.proto). Components live in
// components/documents/, React Query hooks in hooks/use-documents.js.
import { countLabel } from "../format.js";

// MAX_DOCUMENT_SIZE mirrors documents.MaxSize on the server (25 MiB). Files
// over it are refused in the browser before any bytes are sent.
export const MAX_DOCUMENT_SIZE = 25 * 1024 * 1024;

// The text types floatd stores (by file extension on upload): shown as text
// only, never rendered. A .csv is stored as-is, not imported.
const TEXT_TYPES = ["text/csv", "text/plain", "text/markdown", "application/json"];
const TEXT_EXTENSIONS = [".csv", ".txt", ".md", ".json"];

// The types floatd stores. The server sniffs the bytes and is the authority
// (it rejects HEIC and everything else); this list only shapes the picker.
export const DOCUMENT_TYPES = ["application/pdf", "image/jpeg", "image/png", "image/webp", "image/gif", ...TEXT_TYPES];

// DOCUMENT_ACCEPT is the file input's accept attribute. image/* makes phones
// offer the camera; iOS converts camera photos to JPEG for such inputs. The
// extensions cover browsers that report a text file as some other type (e.g.
// a CSV as application/vnd.ms-excel) or none.
export const DOCUMENT_ACCEPT = [...DOCUMENT_TYPES, "image/*", ...TEXT_EXTENSIONS].join(",");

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

// isCsvType reports a CSV document: an import's original file or a .csv
// uploaded as an attachment (only the former has importBatchId).
export function isCsvType(contentType) {
  return contentType === "text/csv" || contentType?.startsWith("text/csv;");
}

// isTextType reports a text document (CSV, plain text, Markdown, JSON).
// DocumentViewer shows these as text in a <pre> (never interpreted, never
// through a blob URL), so they stay out of isInlineType.
export function isTextType(contentType) {
  const base = contentType?.split(";")[0].trim();
  return TEXT_TYPES.includes(base);
}

const TYPE_LABEL = {
  "application/pdf": "PDF",
  "image/jpeg": "JPEG image",
  "image/png": "PNG image",
  "image/webp": "WebP image",
  "image/gif": "GIF image",
  "text/csv": "CSV file",
  "text/plain": "Text file",
  "text/markdown": "Markdown file",
  "application/json": "JSON file",
};

// documentTypeLabel names a content type for people, e.g. "PDF" or "CSV
// file"; an unknown type is shown as is.
export function documentTypeLabel(contentType) {
  if (isCsvType(contentType)) return TYPE_LABEL["text/csv"];
  return TYPE_LABEL[contentType] ?? contentType;
}

// The text preview of a text document stops at whichever comes first; the
// whole file is a download away.
export const TEXT_PREVIEW_MAX_LINES = 2000;
export const TEXT_PREVIEW_MAX_BYTES = 512 * 1024;

// textPreview decodes `bytes` as UTF-8 (invalid sequences become U+FFFD)
// and cuts it to the preview limits: { text, truncated }.
export function textPreview(bytes, { maxLines = TEXT_PREVIEW_MAX_LINES, maxBytes = TEXT_PREVIEW_MAX_BYTES } = {}) {
  if (!bytes) return { text: "", truncated: false };
  let truncated = bytes.length > maxBytes;
  // A cut mid-character decodes its tail to U+FFFD; stream mode drops it.
  let text = new TextDecoder("utf-8").decode(truncated ? bytes.subarray(0, maxBytes) : bytes, { stream: truncated });
  let lines = 0;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) !== 10) continue;
    lines++;
    if (lines === maxLines && i < text.length - 1) {
      text = text.slice(0, i + 1);
      truncated = true;
      break;
    }
  }
  return { text, truncated };
}

// importTransactionsSearch is the /transactions search that lists one
// import batch's transactions.
export function importTransactionsSearch(importBatchId) {
  return { importBatchId, account: "", payee: "" };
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
