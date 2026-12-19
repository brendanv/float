import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { FileQuestion, Link2, Paperclip, Upload, X } from "lucide-react";
import { ledgerClient } from "../../client.js";
import { invalidateDocumentQueries } from "../../query-keys.js";
import { ErrorBanner } from "../error-banner.jsx";
import { Loading } from "../loading.jsx";
import { DocumentDetailDialog } from "./document-detail.jsx";
import { DocumentListItem } from "./document-list.jsx";
import { DocumentPicker } from "./document-picker.jsx";
import { DocumentUploader } from "./document-uploader.jsx";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuGroup,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";
import { useDocumentsByIds } from "@/hooks/use-documents.js";
import {
  attachDocumentOp,
  attachmentsLabel,
  detachDocumentOp,
  documentName,
} from "@/lib/documents.js";
import { countLabel } from "@/format.js";
import { cn, ROW_ACTION } from "@/lib/utils";

// Transaction attachments: the paperclip on transaction rows, the
// Attachments section of the transaction editor, and the attach dialog that
// both it and the bulk bar use. Links are the transaction's documentIds
// (the hidden float-docs tag); every change is one BulkEditTransactions
// (or UploadDocument with attachFids), so the undo toast covers it.

const stop = (e) => e.stopPropagation();

// AttachmentIndicator is a row's paperclip (with the count when there are
// several), labelled "2 documents attached". Rows without documents render
// nothing; the cell around it is flexible, so no column moves.
//
// interactive: a button that opens the document in DocumentDetailDialog, or
// with several, a menu to pick one. Clicks stay inside it (the row's own
// click, e.g. expanding the editor, doesn't fire). Not interactive (phone
// rows that open the editor on tap), it is only a labelled glyph: the
// editor's Attachments section lists the documents.
export function AttachmentIndicator({ documentIds = [], interactive = true, className }) {
  const n = documentIds.length;
  const [openId, setOpenId] = useState(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const { items } = useDocumentsByIds(documentIds, { enabled: menuOpen });
  if (n === 0) return null;
  const label = attachmentsLabel(n);
  const glyph = (
    <>
      <Paperclip aria-hidden="true" className="size-3 shrink-0" />
      {n > 1 && <span className="text-[11px] tabular-nums">{n}</span>}
    </>
  );
  const glyphClass = "inline-flex shrink-0 items-center gap-0.5 text-faint";

  if (!interactive) {
    return (
      <span role="img" aria-label={label} title={label} data-slot="attachment-indicator" className={cn(glyphClass, className)}>
        {glyph}
      </span>
    );
  }

  const triggerClass = cn(
    glyphClass,
    "touch-target cursor-pointer rounded-sm px-0.5 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
    className,
  );
  return (
    <span className="inline-flex shrink-0" onClick={stop}>
      {n === 1 ? (
        <button
          type="button"
          data-slot="attachment-indicator"
          aria-label={label}
          title={`${label} — click to view`}
          className={triggerClass}
          onClick={() => setOpenId(documentIds[0])}
        >
          {glyph}
        </button>
      ) : (
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger
            data-slot="attachment-indicator"
            aria-label={label}
            title={label}
            className={triggerClass}
          >
            {glyph}
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-64">
            <DropdownMenuGroup>
              <DropdownMenuLabel>{label}</DropdownMenuLabel>
              {items.map(({ id, document: doc }) => (
                <DropdownMenuItem key={id} onClick={() => setOpenId(id)}>
                  <Paperclip aria-hidden="true" className="size-3.5 text-faint" />
                  <span className="min-w-0 truncate">{doc ? documentName(doc) : `Document ${id}`}</span>
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <DocumentDetailDialog
        documentId={openId}
        open={!!openId}
        onOpenChange={(open) => { if (!open) setOpenId(null); }}
      />
    </span>
  );
}

// AttachDocumentDialog picks an existing document (DocumentPicker) and
// attaches it to `fids` with one BulkEditTransactions. Documents in
// excludeIds (already attached) aren't offered.
export function AttachDocumentDialog({ open, onOpenChange, fids, excludeIds = [], onAttached }) {
  const queryClient = useQueryClient();
  const [working, setWorking] = useState(false);
  const [error, setError] = useState(null);

  async function attach(doc) {
    if (working) return;
    setWorking(true);
    setError(null);
    try {
      await ledgerClient.bulkEditTransactions({ fids, operations: [attachDocumentOp(doc.id)] });
      await invalidateDocumentQueries(queryClient);
      onOpenChange(false);
      onAttached?.(doc);
    } catch (err) {
      setError(err);
    } finally {
      setWorking(false);
    }
  }

  return (
    <ResponsiveDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setError(null);
        onOpenChange(next);
      }}
    >
      <ResponsiveDialogContent size="lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>Attach a document</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {fids.length === 1
              ? "Pick a document to attach to this transaction."
              : `Pick a document to attach to ${countLabel(fids.length, "transaction")}.`}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <div className="flex min-w-0 flex-col gap-3 pb-4 md:pb-0">
          {error && <ErrorBanner error={error} />}
          {/* Mounted only while open, so the search starts empty each time. */}
          {open && (
            <DocumentPicker
              onSelect={attach}
              excludeIds={excludeIds}
              className={cn(working && "pointer-events-none opacity-60")}
            />
          )}
        </div>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

function AttachmentRow({ id, document: doc, detaching, onOpen, onDetach }) {
  const name = doc ? documentName(doc) : `Document ${id}`;
  return (
    <li data-slot="attachment" data-id={id} className="group/row flex min-w-0 items-center gap-1 border-b border-border">
      {doc ? (
        <DocumentListItem document={doc} onSelect={onOpen} className="min-w-0 flex-1 border-b-0" />
      ) : (
        // A link to a document that no longer exists (e.g. removed outside
        // float): nothing to open, but it can still be detached.
        <span className="flex min-w-0 flex-1 items-center gap-3 px-2 py-1.5 text-muted-foreground">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted">
            <FileQuestion aria-hidden="true" className="size-4.5 text-faint" strokeWidth={1.7} />
          </span>
          <span className="min-w-0 truncate">Missing document <span className="font-mono text-code">{id}</span></span>
        </span>
      )}
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={`Detach ${name}`}
        title="Detach (the document is kept)"
        className={cn("mr-1 text-muted-foreground", ROW_ACTION)}
        isLoading={detaching}
        onClick={() => onDetach(id)}
      >
        <X />
      </Button>
    </li>
  );
}

// TransactionAttachments is the editor's Attachments section for a saved
// transaction: the attached documents (open one in DocumentDetailDialog,
// detach), "Attach existing" (AttachDocumentDialog) and "Upload & attach"
// (a compact DocumentUploader with attachFids). Changes apply at once,
// independent of the editor's Save, so the section sits outside its form;
// its dialogs must too (a nested dialog's submit would bubble to the form).
export function TransactionAttachments({ tx, className }) {
  const queryClient = useQueryClient();
  const ids = tx.documentIds ?? [];
  const { items, isLoading, error } = useDocumentsByIds(ids);
  const [openDoc, setOpenDoc] = useState(null);
  const [picking, setPicking] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [detaching, setDetaching] = useState(null);
  const [detachError, setDetachError] = useState(null);

  async function detach(id) {
    setDetaching(id);
    setDetachError(null);
    try {
      await ledgerClient.bulkEditTransactions({ fids: [tx.fid], operations: [detachDocumentOp(id)] });
      await invalidateDocumentQueries(queryClient);
    } catch (err) {
      setDetachError(err);
    } finally {
      setDetaching(null);
    }
  }

  return (
    <section data-slot="transaction-attachments" aria-label="Attachments" className={cn("flex min-w-0 flex-col gap-2", className)}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-border pb-1">
        <h3 className="text-control font-semibold">Attachments</h3>
        {ids.length > 0 && <span className="text-control text-muted-foreground tabular-nums">{ids.length}</span>}
        <div className="ml-auto flex gap-1">
          <Button variant="ghost" size="xs" className="text-muted-foreground" onClick={() => setPicking(true)}>
            <Link2 data-icon="inline-start" />
            Attach existing
          </Button>
          <Button
            variant="ghost"
            size="xs"
            className="text-muted-foreground"
            aria-expanded={uploading}
            onClick={() => setUploading((u) => !u)}
          >
            <Upload data-icon="inline-start" />
            Upload &amp; attach
          </Button>
        </div>
      </div>
      {ids.length === 0 && (
        <p className="text-control text-muted-foreground">No documents attached.</p>
      )}
      {ids.length > 0 && isLoading && <Loading />}
      {error && <ErrorBanner error={error} />}
      {detachError && <ErrorBanner error={detachError} />}
      {ids.length > 0 && !isLoading && !error && (
        <ul aria-label="Attached documents" className="flex min-w-0 flex-col">
          {items.map(({ id, document: doc }) => (
            <AttachmentRow
              key={id}
              id={id}
              document={doc}
              detaching={detaching === id}
              onOpen={setOpenDoc}
              onDetach={detach}
            />
          ))}
        </ul>
      )}
      {uploading && (
        <DocumentUploader compact attachFids={[tx.fid]} onOpenDocument={setOpenDoc} />
      )}
      <AttachDocumentDialog open={picking} onOpenChange={setPicking} fids={[tx.fid]} excludeIds={ids} />
      <DocumentDetailDialog
        documentId={openDoc?.id}
        document={openDoc}
        open={!!openDoc}
        onOpenChange={(open) => { if (!open) setOpenDoc(null); }}
      />
    </section>
  );
}
