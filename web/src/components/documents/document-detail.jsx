import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, Plus, Trash2, X } from "lucide-react";
import { ledgerClient } from "../../client.js";
import { invalidateDocumentQueries, queryKeys } from "../../query-keys.js";
import { ErrorBanner } from "../error-banner.jsx";
import { Loading } from "../loading.jsx";
import { Timestamp } from "../timestamp.jsx";
import { TagChip } from "../tag-editor.jsx";
import { DocumentViewer, downloadDocumentContent } from "./document-viewer.jsx";
import { LinkedTransactions } from "./linked-transactions.jsx";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Notice } from "@/components/ui/alert";
import { Form, FormActions, FormField } from "@/components/ui/form";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";
import { isNotFound, useDocument, useDocumentContent, useDocumentLabels } from "@/hooks/use-documents.js";
import {
  documentName,
  documentTypeLabel,
  formatBytes,
  importTransactionsSearch,
  linkedCount,
} from "@/lib/documents.js";
import { countLabel } from "@/format.js";

// LabelEditor edits a list of labels: chips with a remove button and an
// input that adds one on Enter (or the + button). `suggestions` feed the
// input's datalist.
export function LabelEditor({ id, value, onChange, suggestions = [] }) {
  const [draft, setDraft] = useState("");
  const listId = `${id}-suggestions`;

  function add() {
    const label = draft.trim();
    if (label && !value.includes(label)) onChange([...value, label]);
    setDraft("");
  }

  return (
    <div className="flex min-w-0 flex-col gap-2">
      {value.length > 0 && (
        <ul aria-label="Current labels" className="flex flex-wrap gap-1.5">
          {value.map((label) => (
            <li key={label}>
              <TagChip className="gap-1 pr-0.5">
                {label}
                <button
                  type="button"
                  aria-label={`Remove label ${label}`}
                  onClick={() => onChange(value.filter((l) => l !== label))}
                  className="touch-target inline-flex size-3.5 items-center justify-center rounded-sm text-faint hover:text-foreground"
                >
                  <X className="size-3" aria-hidden="true" />
                </button>
              </TagChip>
            </li>
          ))}
        </ul>
      )}
      <div className="flex gap-1.5">
        <Input
          id={id}
          list={listId}
          placeholder="Add a label, e.g. receipt"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              add();
            }
          }}
        />
        <Button type="button" variant="outline" size="icon" aria-label="Add label" disabled={!draft.trim()} onClick={add}>
          <Plus />
        </Button>
        <datalist id={listId}>
          {suggestions.filter((s) => !value.includes(s)).map((s) => <option key={s} value={s} />)}
        </datalist>
      </div>
    </div>
  );
}

function fieldsFrom(doc) {
  return {
    title: doc.title ?? "",
    date: doc.date ?? "",
    notes: doc.notes ?? "",
    labels: [...(doc.labels ?? [])],
  };
}

// updateRequest is the UpdateDocument request for the edited fields, or
// null when nothing changed. Unchanged title/date/notes are left unset.
function updateRequest(doc, fields) {
  const req = { id: doc.id, addLabels: [], removeLabels: [] };
  const title = fields.title.trim();
  const notes = fields.notes.trim();
  if (title !== (doc.title ?? "")) req.title = title;
  if (fields.date !== (doc.date ?? "")) req.date = fields.date;
  if (notes !== (doc.notes ?? "")) req.notes = notes;
  const before = new Set(doc.labels ?? []);
  const after = new Set(fields.labels);
  req.addLabels = fields.labels.filter((l) => !before.has(l));
  req.removeLabels = [...before].filter((l) => !after.has(l));
  const changed = "title" in req || "date" in req || "notes" in req || req.addLabels.length || req.removeLabels.length;
  return changed ? req : null;
}

function MetadataForm({ doc }) {
  const queryClient = useQueryClient();
  const suggestions = useDocumentLabels();
  const [fields, setFields] = useState(() => fieldsFrom(doc));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(null);
  const req = updateRequest(doc, fields);
  const set = (key) => (value) => setFields((f) => ({ ...f, [key]: value }));
  const idBase = `document-${doc.id}`;

  async function save(e) {
    e.preventDefault();
    if (!req) return;
    setSaving(true);
    setError(null);
    try {
      const res = await ledgerClient.updateDocument(req);
      queryClient.setQueryData(queryKeys.document(doc.id), res.document);
      setFields(fieldsFrom(res.document));
      await invalidateDocumentQueries(queryClient);
    } catch (err) {
      setError(err);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Form onSubmit={save} aria-label="Document details">
      <FormField label="Title" htmlFor={`${idBase}-title`}>
        <Input
          id={`${idBase}-title`}
          value={fields.title}
          placeholder={doc.filename}
          onChange={(e) => set("title")(e.target.value)}
        />
      </FormField>
      <FormField label="Date" htmlFor={`${idBase}-date`} description="The date it refers to, e.g. a statement's end date.">
        <Input
          id={`${idBase}-date`}
          type="date"
          value={fields.date}
          onChange={(e) => set("date")(e.target.value)}
        />
      </FormField>
      <FormField label="Notes" htmlFor={`${idBase}-notes`}>
        <Textarea
          id={`${idBase}-notes`}
          value={fields.notes}
          onChange={(e) => set("notes")(e.target.value)}
        />
      </FormField>
      <FormField label="Labels" htmlFor={`${idBase}-labels`}>
        <LabelEditor id={`${idBase}-labels`} value={fields.labels} onChange={set("labels")} suggestions={suggestions} />
      </FormField>
      {error && <ErrorBanner error={error} />}
      <FormActions>
        <Button type="button" variant="outline" size="sm" disabled={!req || saving} onClick={() => setFields(fieldsFrom(doc))}>
          Reset
        </Button>
        <Button type="submit" size="sm" disabled={!req} isLoading={saving}>
          Save
        </Button>
      </FormActions>
    </Form>
  );
}

// Facts lists the file's name, type, size and upload time; for a CSV
// import's original file also the import batch, linking to its transactions.
function Facts({ doc, onNavigate }) {
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-control">
      <dt className="text-faint">File</dt>
      <dd className="min-w-0 truncate" title={doc.filename}>{doc.filename}</dd>
      <dt className="text-faint">Type</dt>
      <dd>{documentTypeLabel(doc.contentType)} · {formatBytes(doc.size)}</dd>
      <dt className="text-faint">{doc.importBatchId ? "Imported" : "Uploaded"}</dt>
      <dd><Timestamp value={doc.uploadedAt} absolute /></dd>
      {doc.importBatchId && (
        <>
          <dt className="text-faint">Import</dt>
          <dd data-slot="document-import" className="min-w-0">
            <Link
              to="/transactions"
              search={importTransactionsSearch(doc.importBatchId)}
              onClick={onNavigate}
              title="Show this import's transactions"
              className="touch-target inline-block max-w-full align-bottom font-mono text-code hover:underline"
            >
              <span className="block truncate">{doc.importBatchId}</span>
            </Link>
          </dd>
        </>
      )}
    </dl>
  );
}

function SubHeading({ children, aside }) {
  return (
    <div className="flex items-baseline gap-2 border-b border-border pb-1.5">
      <h3 className="text-control font-semibold">{children}</h3>
      {aside && <span className="text-control text-muted-foreground">{aside}</span>}
    </div>
  );
}

// Actions: download and delete. Deleting an unlinked document needs no
// confirmation (the undo toast covers it, as for other single deletes);
// deleting a linked one also changes those transactions, so it asks first
// and then sends unlink.
function Actions({ doc, onDeleted }) {
  const queryClient = useQueryClient();
  const { data: content } = useDocumentContent(doc.id);
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState(null);
  const linked = linkedCount(doc);

  async function remove(unlink) {
    setDeleting(true);
    setError(null);
    try {
      await ledgerClient.deleteDocument({ id: doc.id, unlink });
      onDeleted?.(doc);
      // Drop the document's metadata query: the refresh below must not
      // refetch a document that no longer exists while the dialog closes.
      // (Its bytes are never refetched; they age out of the cache.)
      queryClient.removeQueries({ queryKey: queryKeys.document(doc.id) });
      await invalidateDocumentQueries(queryClient);
    } catch (err) {
      setError(err);
      setDeleting(false);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      {confirming ? (
        <Notice
          variant="warning"
          data-slot="delete-document-confirm"
          action={
            <>
              <Button variant="ghost" size="xs" disabled={deleting} onClick={() => setConfirming(false)}>
                Cancel
              </Button>
              <Button variant="destructive" size="xs" isLoading={deleting} onClick={() => remove(true)}>
                Delete and unlink
              </Button>
            </>
          }
        >
          Linked to {countLabel(linked, "transaction")}. Deleting removes the link from{" "}
          {linked === 1 ? "it" : "them"}; the file stays in snapshot history.
        </Notice>
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" disabled={!content} onClick={() => downloadDocumentContent(content)}>
            <Download data-icon="inline-start" />
            Download
          </Button>
          <Button
            variant="destructive-ghost"
            size="sm"
            isLoading={deleting}
            loadingText="Deleting…"
            onClick={() => (linked > 0 ? setConfirming(true) : remove(false))}
          >
            <Trash2 data-icon="inline-start" />
            Delete
          </Button>
        </div>
      )}
      {error && <ErrorBanner error={error} />}
    </div>
  );
}

// DocumentDetail is a document's full view: the inline viewer, file facts,
// download/delete, editable metadata (UpdateDocument) and the linked
// transactions. Used inside DocumentDetailDialog.
// Props: document, onDeleted(document), onNavigate (a link was followed).
export function DocumentDetail({ document: doc, onDeleted, onNavigate }) {
  const linked = linkedCount(doc);
  return (
    <div data-slot="document-detail" className="grid min-w-0 gap-6 pb-4 md:grid-cols-[minmax(0,1fr)_20rem] md:pb-0">
      <DocumentViewer document={doc} className="max-md:h-[45svh] max-md:max-h-[45svh]" />
      <div className="flex min-w-0 flex-col gap-5">
        <Facts doc={doc} onNavigate={onNavigate} />
        <Actions doc={doc} onDeleted={onDeleted} />
        {/* Remount when the document changes underneath (e.g. after undo). */}
        <MetadataForm key={`${doc.id}:${doc.title}:${doc.date}:${doc.notes}:${doc.labels.join(",")}`} doc={doc} />
        <section className="flex min-w-0 flex-col gap-2" aria-label="Linked transactions">
          <SubHeading aside={linked > 0 ? linked : null}>Linked transactions</SubHeading>
          <LinkedTransactions documentId={doc.id} linkedCount={linked} onNavigate={onNavigate} />
        </section>
      </div>
    </div>
  );
}

// DocumentDetailDialog shows DocumentDetail in a dialog (a bottom drawer on
// phones) for `documentId`. `document` (e.g. the clicked list row) renders
// at once while GetDocument refreshes it.
//
// Props: documentId, document, open, onOpenChange(open), onDeleted(document)
// (the dialog closes itself after a delete, and when the document turns out
// to be gone, e.g. its upload was undone or another tab deleted it).
export function DocumentDetailDialog({ documentId, document: placeholder, open, onOpenChange, onDeleted }) {
  const queryClient = useQueryClient();
  const { data: doc, isLoading, error } = useDocument(documentId, { placeholder, enabled: open });
  const gone = open && isNotFound(error);
  useEffect(() => {
    if (!gone) return;
    // Forget the failed lookup so a later reopen (e.g. after Redo) starts
    // fresh instead of closing again on the cached NotFound.
    queryClient.removeQueries({ queryKey: queryKeys.document(documentId) });
    onOpenChange(false);
  }, [gone, documentId, onOpenChange, queryClient]);
  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent size="xl">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle className="truncate pr-8">{doc ? documentName(doc) : "Document"}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription className="sr-only">Document preview and details</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        {isLoading && !doc && <Loading />}
        {error && !gone && <ErrorBanner error={error} />}
        {doc && !gone && (
          <DocumentDetail
            document={doc}
            onDeleted={(d) => {
              onOpenChange(false);
              onDeleted?.(d);
            }}
            onNavigate={() => onOpenChange(false)}
          />
        )}
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
