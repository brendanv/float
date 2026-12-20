import { useMemo } from "react";
import { Download, FileText } from "lucide-react";
import { Loading } from "../loading.jsx";
import { ErrorBanner } from "../error-banner.jsx";
import { Button } from "@/components/ui/button";
import { useBlobUrl, useDocumentContent } from "@/hooks/use-documents.js";
import { documentName, isImageType, isPdfType, isTextType, textPreview } from "@/lib/documents.js";
import { downloadBlob } from "@/lib/download.js";
import { cn } from "@/lib/utils";

// downloadDocumentContent saves a GetDocumentContent response under its
// original filename.
export function downloadDocumentContent(content) {
  downloadBlob(content.content, content.filename || "document", content.contentType || "application/octet-stream");
}

function Fallback({ content, children }) {
  return (
    <div className="flex flex-col items-center gap-3 px-4 py-10 text-center text-muted-foreground">
      <FileText className="size-6 text-faint" strokeWidth={1.7} aria-hidden="true" />
      <p className="max-w-xs text-control">{children}</p>
      {content && (
        <Button variant="outline" size="sm" onClick={() => downloadDocumentContent(content)}>
          <Download data-icon="inline-start" />
          Download
        </Button>
      )}
    </div>
  );
}

// TextPreview shows a text document (CSV, TXT, Markdown, JSON) as plain text (React renders it as text
// content, so nothing in the file is interpreted), cut to the preview limits
// with a note offering the full file.
function TextPreview({ content, name }) {
  const { text, truncated } = useMemo(() => textPreview(content.content), [content.content]);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <pre
        data-slot="document-text"
        aria-label={name}
        tabIndex={0}
        className="min-h-0 flex-1 overflow-auto p-3 font-mono text-code leading-relaxed whitespace-pre"
      >
        {text}
      </pre>
      {truncated && (
        <div
          data-slot="document-text-truncated"
          className="flex flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2 text-control text-muted-foreground"
        >
          <span>Preview truncated — download for the full file.</span>
          <Button variant="outline" size="xs" onClick={() => downloadDocumentContent(content)}>
            <Download data-icon="inline-start" />
            Download
          </Button>
        </div>
      )}
    </div>
  );
}

// DocumentViewer shows a document inline: it fetches the bytes with
// GetDocumentContent and renders them from a blob URL, as an <img> for the
// allowed image types or an <object> for PDFs (with a download fallback for
// browsers that can't show PDFs inline, e.g. Android Chrome). Text files (CSV,
// TXT, Markdown, JSON) are shown as text (TextPreview), never through a blob
// URL and never interpreted. Any other
// type is never rendered, only offered as a download. The blob URL is revoked on
// unmount.
//
// `document` is the Document metadata (id, contentType, filename, title).
// `className` sizes the frame; the default suits a dialog.
export function DocumentViewer({ document: doc, className }) {
  const { data: content, isLoading, error } = useDocumentContent(doc?.id);
  const contentType = content?.contentType ?? "";
  const url = useBlobUrl(content?.content, contentType);
  const name = documentName(doc);
  const text = !!content && isTextType(contentType);

  let body;
  if (isLoading) body = <Loading />;
  else if (error) body = <div className="p-3"><ErrorBanner error={error} /></div>;
  else if (!content) body = null;
  else if (text) body = <TextPreview content={content} name={name} />;
  else if (!url) body = <Fallback content={content}>This file can't be previewed here.</Fallback>;
  else if (isImageType(contentType)) {
    body = (
      <img
        src={url}
        alt={name}
        data-slot="document-image"
        className="mx-auto block max-h-[inherit] w-auto max-w-full object-contain"
      />
    );
  } else if (isPdfType(contentType)) {
    body = (
      <object
        data={url}
        type="application/pdf"
        aria-label={name}
        data-slot="document-pdf"
        className="block h-full w-full"
      >
        <Fallback content={content}>This browser can't show PDFs inline.</Fallback>
      </object>
    );
  }

  return (
    <div
      data-slot="document-viewer"
      className={cn(
        "flex min-h-64 items-center justify-center overflow-auto rounded-lg bg-muted",
        (isPdfType(contentType) && url) || text ? "h-[70svh] items-stretch" : "max-h-[70svh]",
        text && "overflow-hidden",
        className,
      )}
    >
      {body}
    </div>
  );
}
