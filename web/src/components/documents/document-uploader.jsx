import { useId, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, CircleAlert, Copy, Loader2, Upload, X } from "lucide-react";
import { ledgerClient } from "../../client.js";
import { invalidateDocumentQueries } from "../../query-keys.js";
import { Button } from "@/components/ui/button";
import { DOCUMENT_ACCEPT, MAX_DOCUMENT_SIZE, documentName, formatBytes } from "@/lib/documents.js";
import { cn } from "@/lib/utils";

// errorText is an RPC error's message without Connect's "[code]" prefix.
function errorText(err) {
  return (err?.message || String(err)).replace(/^\[[^\]]+\]\s*/, "");
}

const STATUS = {
  queued: { icon: Loader2, text: "Waiting…", className: "text-faint", spin: false },
  uploading: { icon: Loader2, text: "Uploading…", className: "text-muted-foreground", spin: true },
  done: { icon: Check, text: "Uploaded", className: "text-primary" },
  existing: { icon: Copy, text: "Already uploaded", className: "text-muted-foreground" },
  error: { icon: CircleAlert, text: "", className: "text-below" },
};

function UploadItem({ item, onOpenDocument }) {
  const s = STATUS[item.status];
  const Icon = s.icon;
  const canOpen = onOpenDocument && item.document;
  const name = canOpen ? documentName(item.document) : item.name;
  return (
    <li data-slot="document-upload" data-status={item.status} className="flex min-w-0 items-start gap-2.5 py-1.5">
      <Icon
        aria-hidden="true"
        className={cn("mt-0.5 size-3.5 shrink-0", s.className, s.spin && "animate-spin")}
      />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-baseline gap-2">
          {canOpen ? (
            <button
              type="button"
              onClick={() => onOpenDocument(item.document)}
              className="touch-target min-w-0 text-left font-medium hover:underline"
            >
              {/* Truncate inside: overflow:hidden here would clip the hit area. */}
              <span className="block truncate">{name}</span>
            </button>
          ) : (
            <span className="min-w-0 truncate font-medium">{name}</span>
          )}
          <span className="shrink-0 text-[12px] text-faint tabular-nums">{formatBytes(item.size)}</span>
        </div>
        <p className={cn("text-[12px]", s.className)}>{item.status === "error" ? item.error : s.text}</p>
      </div>
    </li>
  );
}

// DocumentUploader is the drop zone + file picker for documents (PDF, JPEG,
// PNG, WebP, GIF; on phones the picker offers the camera). It takes several
// files at once and uploads them one after another with UploadDocument,
// listing each with its status: files over 25 MiB are refused before
// sending, an identical file already stored reads "Already uploaded" (not an
// error), and server errors (e.g. HEIC) show on their file.
//
// Props:
// - attachFids: transaction FIDs to link every uploaded document to, in the
//   same write ("upload & attach"). Default none.
// - onUploaded(documents): called once per batch with the Document of every
//   file that is now stored (new or already existing), in order; not called
//   when none succeeded.
// - onOpenDocument(document): when set, uploaded file names become buttons
//   that call it (e.g. to open the document's detail).
// - compact: a smaller drop zone for dialogs.
// - className: on the outer wrapper.
export function DocumentUploader({ attachFids = [], onUploaded, onOpenDocument, compact = false, className }) {
  const queryClient = useQueryClient();
  const inputId = useId();
  const [items, setItems] = useState([]);
  const [dragging, setDragging] = useState(false);
  const busy = items.some((i) => i.status === "queued" || i.status === "uploading");
  const nextKey = useRef(0);

  function update(key, patch) {
    setItems((prev) => prev.map((i) => (i.key === key ? { ...i, ...patch } : i)));
  }

  async function uploadFiles(fileList) {
    const files = Array.from(fileList ?? []);
    if (files.length === 0) return;
    const batch = files.map((file) => {
      const tooBig = file.size > MAX_DOCUMENT_SIZE;
      return {
        key: nextKey.current++,
        file,
        name: file.name,
        size: file.size,
        status: tooBig ? "error" : "queued",
        error: tooBig ? `Larger than ${formatBytes(MAX_DOCUMENT_SIZE)}, the most a document can be` : "",
        document: null,
      };
    });
    // Newest batch first, so the files just picked are on top.
    setItems((prev) => [...batch, ...prev]);

    const stored = [];
    for (const item of batch) {
      if (item.status === "error") continue;
      update(item.key, { status: "uploading" });
      try {
        const content = new Uint8Array(await item.file.arrayBuffer());
        const res = await ledgerClient.uploadDocument({
          filename: item.file.name,
          content,
          attachFids,
        });
        update(item.key, { status: res.alreadyExisted ? "existing" : "done", document: res.document });
        stored.push(res.document);
      } catch (err) {
        update(item.key, { status: "error", error: errorText(err) });
      }
    }
    if (stored.length > 0) {
      await invalidateDocumentQueries(queryClient);
      onUploaded?.(stored);
    }
  }

  function onInputChange(e) {
    const files = e.target.files;
    uploadFiles(files);
    // Let the same file be picked again (e.g. after an error).
    e.target.value = "";
  }

  return (
    <div className={cn("flex min-w-0 flex-col gap-2", className)}>
      <label
        htmlFor={inputId}
        data-slot="document-dropzone"
        data-dragging={dragging || undefined}
        className={cn(
          "flex cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border border-dashed border-input text-center transition-colors focus-within:border-ring focus-within:ring-1 focus-within:ring-ring/50",
          compact ? "px-4 py-4" : "px-6 py-8",
          dragging ? "border-primary bg-accent" : "hover:border-primary/50 hover:bg-muted/50",
        )}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget)) setDragging(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          uploadFiles(e.dataTransfer.files);
        }}
      >
        <Upload className="mb-1 size-5 text-faint" aria-hidden="true" />
        <span className="font-medium">
          Drop files here or <span className="text-primary">browse</span>
        </span>
        <span className="text-control text-muted-foreground">PDF, JPEG, PNG, WebP or GIF, up to 25 MB each</span>
        <input
          id={inputId}
          type="file"
          multiple
          accept={DOCUMENT_ACCEPT}
          aria-label="Upload documents"
          className="sr-only"
          onChange={onInputChange}
        />
      </label>
      {items.length > 0 && (
        <div className="flex min-w-0 flex-col">
          <ul aria-label="Uploads" className="flex min-w-0 flex-col divide-y divide-border">
            {items.map((item) => (
              <UploadItem key={item.key} item={item} onOpenDocument={onOpenDocument} />
            ))}
          </ul>
          {!busy && (
            <Button
              variant="ghost"
              size="xs"
              className="self-end text-muted-foreground"
              onClick={() => setItems([])}
            >
              <X data-icon="inline-start" />
              Clear
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
