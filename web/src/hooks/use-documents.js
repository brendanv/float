import { useEffect, useState } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { ledgerClient } from "../client.js";
import { queryKeys } from "../query-keys.js";
import { isInlineType, linkedTransactionsQuery } from "../lib/documents.js";

// useDocuments lists documents with ListDocuments. `params` is the request
// (labels, linkFilter, search, dateFrom/dateTo, limit, offset); the previous
// page stays on screen while the next one loads.
export function useDocuments(params = {}, { enabled = true } = {}) {
  return useQuery({
    queryKey: queryKeys.documents(params),
    queryFn: () => ledgerClient.listDocuments(params),
    placeholderData: keepPreviousData,
    enabled,
  });
}

// useAllDocuments lists every document (metadata only, no bytes) with one
// shared ListDocuments, the source for label menus and for resolving
// attachment IDs.
export function useAllDocuments({ enabled = true } = {}) {
  return useQuery({
    queryKey: queryKeys.documents({}),
    queryFn: () => ledgerClient.listDocuments({}),
    enabled,
  });
}

// useDocumentLabels returns every label in use, sorted, for filter menus and
// label suggestions.
export function useDocumentLabels() {
  const { data } = useAllDocuments();
  const labels = new Set();
  for (const doc of data?.documents ?? []) for (const l of doc.labels) labels.add(l);
  return [...labels].sort((a, b) => a.localeCompare(b));
}

// isNotFound reports whether err is an RPC NotFound (e.g. a document that
// was deleted, or whose upload was undone).
export function isNotFound(err) {
  return !!err && ConnectError.from(err).code === Code.NotFound;
}

// useDocument fetches one document's metadata. `placeholder` (e.g. the row
// the user clicked) renders until GetDocument answers. A NotFound isn't
// retried: the document is gone.
export function useDocument(id, { placeholder, enabled = true } = {}) {
  return useQuery({
    queryKey: queryKeys.document(id),
    queryFn: async () => (await ledgerClient.getDocument({ id })).document,
    placeholderData: placeholder,
    enabled: enabled && !!id,
    retry: (failures, err) => failures < 1 && !isNotFound(err),
  });
}

// useDocumentContent fetches a document's bytes (GetDocumentContent). Bytes
// never change for an ID, so they are never stale (invalidateLedgerQueries
// skips them too); they leave the cache a minute after the last viewer
// closes, since a file can be up to 25 MiB.
export function useDocumentContent(id, { enabled = true } = {}) {
  return useQuery({
    queryKey: queryKeys.documentContent(id),
    queryFn: () => ledgerClient.getDocumentContent({ id }),
    enabled: enabled && !!id,
    staleTime: Infinity,
    gcTime: 60_000,
  });
}

// useBlobUrl returns an object URL for `bytes` typed `contentType`, or null.
// Only the inline-safe types (PDF and the allowed images) get a URL: anything
// else is offered as a download, never rendered. The URL is revoked when the
// bytes change or the component unmounts.
export function useBlobUrl(bytes, contentType) {
  const [url, setUrl] = useState(null);
  useEffect(() => {
    if (!bytes || !isInlineType(contentType)) {
      setUrl(null);
      return undefined;
    }
    const next = URL.createObjectURL(new Blob([bytes], { type: contentType }));
    setUrl(next);
    return () => URL.revokeObjectURL(next);
  }, [bytes, contentType]);
  return url;
}

// useLinkedTransactions lists the transactions linked to a document.
export function useLinkedTransactions(documentId, { enabled = true } = {}) {
  const params = { query: linkedTransactionsQuery(documentId) };
  return useQuery({
    queryKey: queryKeys.transactions(params),
    queryFn: () => ledgerClient.listTransactions(params),
    enabled: enabled && !!documentId,
  });
}

// useDocumentsByIds resolves document IDs (e.g. a transaction's
// documentIds) to their metadata, in the given order: [{ id, document }],
// with document null for an ID the server doesn't know. It reads
// useAllDocuments, so a list of attachments costs one shared request and a
// deleted document just drops out on the next refresh instead of failing a
// GetDocument.
export function useDocumentsByIds(ids, { enabled = true } = {}) {
  const query = useAllDocuments({ enabled: enabled && ids.length > 0 });
  const byId = new Map((query.data?.documents ?? []).map((d) => [d.id, d]));
  const items = ids.map((id) => ({ id, document: byId.get(id) ?? null }));
  return { items, isLoading: query.isLoading, error: query.error, loaded: !!query.data };
}
