import { useEffect, useState } from "react";
import { ChevronLeft, ChevronRight, Files } from "lucide-react";
import { Loading } from "../components/loading.jsx";
import { ErrorBanner } from "../components/error-banner.jsx";
import { EmptyState } from "../components/empty-state.jsx";
import { PageHeader } from "../components/page-header.jsx";
import { Page, Section } from "../components/page.jsx";
import { Segmented } from "../components/segmented.jsx";
import { DocumentUploader } from "../components/documents/document-uploader.jsx";
import { DocumentList } from "../components/documents/document-list.jsx";
import { DocumentDetailDialog } from "../components/documents/document-detail.jsx";
import {
  DocumentSearchInput,
  LINK_FILTER_OPTIONS,
  linkFilterFor,
  useDebounced,
} from "../components/documents/document-picker.jsx";
import { Button } from "@/components/ui/button";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { useDocumentLabels, useDocuments } from "@/hooks/use-documents.js";

export const DOCUMENTS_PAGE_SIZE = 25;

function Pager({ offset, pageSize, total, onChange }) {
  if (total <= pageSize) return null;
  const from = offset + 1;
  const to = Math.min(offset + pageSize, total);
  return (
    <div data-slot="documents-pager" className="flex items-center justify-end gap-2 text-control text-faint">
      <span className="tabular-nums">{from}–{to} of {total}</span>
      <Button
        aria-label="Go to previous page"
        size="icon-sm"
        variant="ghost"
        disabled={offset === 0}
        onClick={() => onChange(Math.max(0, offset - pageSize))}
      >
        <ChevronLeft className="size-4" />
      </Button>
      <Button
        aria-label="Go to next page"
        size="icon-sm"
        variant="ghost"
        disabled={to >= total}
        onClick={() => onChange(offset + pageSize)}
      >
        <ChevronRight className="size-4" />
      </Button>
    </div>
  );
}

export function DocumentsPage() {
  const [search, setSearch] = useState("");
  const [link, setLink] = useState("all");
  const [label, setLabel] = useState("");
  const [offset, setOffset] = useState(0);
  const [selected, setSelected] = useState(null);
  const debouncedSearch = useDebounced(search.trim());
  const labels = useDocumentLabels();
  // A label filter whose label is no longer on any document (e.g. it was
  // just removed from the only one) would match nothing and, with no labels
  // left, have no menu to clear it from: drop it.
  if (label && !labels.includes(label)) {
    setLabel("");
    setOffset(0);
  }

  const params = {
    search: debouncedSearch,
    linkFilter: linkFilterFor(link),
    labels: label ? [label] : [],
    limit: DOCUMENTS_PAGE_SIZE,
    offset,
  };
  const { data, isLoading, error } = useDocuments(params);
  const documents = data?.documents ?? [];
  const total = data?.total ?? 0;
  const filtered = !!(debouncedSearch || link !== "all" || label);

  // A filter change starts over at the first page.
  function filterSetter(set) {
    return (value) => {
      set(value);
      setOffset(0);
    };
  }

  // If the last page emptied (e.g. after a delete), step back.
  const pastEnd = !isLoading && offset > 0 && documents.length === 0 && total > 0;
  useEffect(() => {
    if (pastEnd) setOffset(Math.floor((total - 1) / DOCUMENTS_PAGE_SIZE) * DOCUMENTS_PAGE_SIZE);
  }, [pastEnd, total]);

  return (
    <Page>
      <PageHeader title="Documents" />

      <Section title="Upload">
        <DocumentUploader onOpenDocument={setSelected} />
      </Section>

      <Section title="All documents" description={total > 0 ? total : null}>
        <div className="flex flex-wrap items-center gap-2">
          <DocumentSearchInput value={search} onChange={filterSetter(setSearch)} />
          <Segmented label="Link status" options={LINK_FILTER_OPTIONS} value={link} onChange={filterSetter(setLink)} />
          {labels.length > 0 && (
            <NativeSelect
              aria-label="Label"
              size="sm"
              value={label}
              onChange={(e) => filterSetter(setLabel)(e.target.value)}
            >
              <NativeSelectOption value="">All labels</NativeSelectOption>
              {labels.map((l) => (
                <NativeSelectOption key={l} value={l}>{l}</NativeSelectOption>
              ))}
            </NativeSelect>
          )}
        </div>

        {isLoading && <Loading />}
        {error && <ErrorBanner error={error} />}
        {!isLoading && !error && documents.length === 0 && (
          filtered ? (
            <EmptyState icon={Files} title="No matching documents" description="Try another search or filter." />
          ) : (
            <EmptyState
              icon={Files}
              title="No documents yet"
              description="Upload statements, receipts or invoices, then link them to transactions."
            />
          )
        )}
        {documents.length > 0 && (
          <>
            <DocumentList documents={documents} onSelect={setSelected} selectedId={selected?.id} />
            <Pager offset={offset} pageSize={DOCUMENTS_PAGE_SIZE} total={total} onChange={setOffset} />
          </>
        )}
      </Section>

      <DocumentDetailDialog
        documentId={selected?.id}
        document={selected ?? undefined}
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
      />
    </Page>
  );
}
