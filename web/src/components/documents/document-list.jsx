import { useEffect, useRef, useState } from "react";
import { FileImage, FileSpreadsheet, FileText, Link2 } from "lucide-react";
import { TagChip } from "../tag-editor.jsx";
import { useBlobUrl, useDocumentContent } from "@/hooks/use-documents.js";
import {
  documentDate,
  documentName,
  formatBytes,
  isCsvType,
  isImageType,
  linkedCount,
} from "@/lib/documents.js";
import { cn, ON_ACCENT } from "@/lib/utils";
import { countLabel } from "@/format.js";

// Images up to this size get a real thumbnail in lists; larger ones (phone
// photos are often several MB) and PDFs show a type icon. There is no
// thumbnail RPC, so a thumbnail is the whole file: it is fetched only once
// the row scrolls into view, and the cached bytes are reused by the viewer.
export const THUMBNAIL_MAX_BYTES = 1024 * 1024;

function useInView(ref) {
  const [inView, setInView] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el || inView) return undefined;
    if (typeof IntersectionObserver === "undefined") {
      setInView(true);
      return undefined;
    }
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) setInView(true);
    }, { rootMargin: "200px" });
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref, inView]);
  return inView;
}

function ImageThumbnail({ document: doc }) {
  const ref = useRef(null);
  const inView = useInView(ref);
  const { data } = useDocumentContent(doc.id, { enabled: inView });
  const url = useBlobUrl(data?.content, data?.contentType);
  return (
    <span ref={ref} className="block size-full">
      {url ? (
        <img src={url} alt="" loading="lazy" className="size-full object-cover" />
      ) : (
        <FileImage aria-hidden="true" className="m-auto size-full p-2 text-faint" strokeWidth={1.6} />
      )}
    </span>
  );
}

// DocumentThumbnail is a document's square list glyph: a lazy image
// thumbnail for small images, else a PDF, image or spreadsheet (CSV) icon.
export function DocumentThumbnail({ document: doc, className }) {
  const image = isImageType(doc.contentType);
  const Icon = image ? FileImage : isCsvType(doc.contentType) ? FileSpreadsheet : FileText;
  return (
    <span
      data-slot="document-thumbnail"
      className={cn("flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-md bg-muted", className)}
    >
      {image && Number(doc.size) <= THUMBNAIL_MAX_BYTES ? (
        <ImageThumbnail document={doc} />
      ) : (
        <Icon aria-hidden="true" className="size-4.5 text-faint" strokeWidth={1.7} />
      )}
    </span>
  );
}

// DocumentLinkCount reads "2 linked" with a link glyph, or "Unlinked".
export function DocumentLinkCount({ document: doc, className }) {
  const n = linkedCount(doc);
  if (n === 0) return <span className={cn("text-[12px] text-faint", className)}>Unlinked</span>;
  return (
    <span
      className={cn("inline-flex items-center gap-1 text-[12px] text-muted-foreground tabular-nums", className)}
      title={`Linked to ${countLabel(n, "transaction")}`}
    >
      <Link2 aria-hidden="true" className="size-3" />
      {n} linked
    </span>
  );
}

// DocumentLabels renders labels as quiet chips.
export function DocumentLabels({ labels, className }) {
  if (!labels?.length) return null;
  return (
    <span className={cn("flex min-w-0 flex-wrap gap-1", className)}>
      {labels.map((l) => (
        <TagChip key={l} className="h-4 text-[11px]">{l}</TagChip>
      ))}
    </span>
  );
}

// DocumentListItem is one document as a full-width row button: thumbnail,
// name (title, else filename) with filename and labels under it, then date,
// size and link count (date and size move under the name on phones).
//
// Props: document, onSelect(document), selected (accent fill), trailing
// (an extra node at the end, e.g. a picker's "Attach" hint), className.
export function DocumentListItem({ document: doc, onSelect, selected = false, trailing, className }) {
  const name = documentName(doc);
  const date = documentDate(doc);
  const showFilename = doc.title && doc.title !== doc.filename;
  return (
    <button
      type="button"
      data-slot="document-row"
      data-id={doc.id}
      aria-label={`${name}, ${date}`}
      aria-pressed={onSelect && selected ? true : undefined}
      onClick={() => onSelect?.(doc)}
      className={cn(
        "grid w-full min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 border-b border-border px-2 py-1.5 text-left outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset sm:grid-cols-[auto_minmax(0,1fr)_6.5rem_4.5rem_5.5rem]",
        selected && cn("bg-accent hover:bg-accent", ON_ACCENT),
        className,
      )}
    >
      <DocumentThumbnail document={doc} />
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate font-medium">{name}</span>
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] text-faint">
          <span className="tabular-nums sm:hidden">{date}</span>
          <span className="tabular-nums sm:hidden">{formatBytes(doc.size)}</span>
          {showFilename && <span className="min-w-0 max-w-full truncate">{doc.filename}</span>}
          {doc.importBatchId && (
            <span data-slot="document-import" className="min-w-0 max-w-full truncate">
              From import <span className="font-mono">{doc.importBatchId}</span>
            </span>
          )}
          <DocumentLabels labels={doc.labels} />
        </span>
      </span>
      <span className="hidden text-muted-foreground tabular-nums sm:block">{date}</span>
      <span className="hidden text-right text-[12px] text-faint tabular-nums sm:block">{formatBytes(doc.size)}</span>
      <span className="flex items-center justify-end gap-2">
        <DocumentLinkCount document={doc} />
        {trailing}
      </span>
    </button>
  );
}

// DocumentList renders documents as DocumentListItem rows.
// Props: documents, onSelect(document), selectedId, className.
export function DocumentList({ documents, onSelect, selectedId, className }) {
  return (
    <div data-slot="document-list" className={cn("flex min-w-0 flex-col border-t border-border", className)}>
      {documents.map((doc) => (
        <DocumentListItem key={doc.id} document={doc} onSelect={onSelect} selected={doc.id === selectedId} />
      ))}
    </div>
  );
}
