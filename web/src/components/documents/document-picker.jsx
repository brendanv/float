import { useEffect, useState } from "react";
import { Files, Search } from "lucide-react";
import { Loading } from "../loading.jsx";
import { ErrorBanner } from "../error-banner.jsx";
import { EmptyState } from "../empty-state.jsx";
import { Segmented } from "../segmented.jsx";
import { DocumentListItem } from "./document-list.jsx";
import { Input } from "@/components/ui/input";
import { DocumentLinkFilter } from "@/gen/float/v1/ledger_pb.js";
import { useDocuments } from "@/hooks/use-documents.js";
import { cn } from "@/lib/utils";

// LINK_FILTER_OPTIONS are the Segmented options for ListDocuments'
// link_filter, keyed by a string (Segmented values are compared with ===).
export const LINK_FILTER_OPTIONS = [
  { value: "all", label: "All", filter: DocumentLinkFilter.UNSPECIFIED },
  { value: "unlinked", label: "Unlinked", filter: DocumentLinkFilter.UNLINKED },
  { value: "linked", label: "Linked", filter: DocumentLinkFilter.LINKED },
];

export function linkFilterFor(value) {
  return (LINK_FILTER_OPTIONS.find((o) => o.value === value) ?? LINK_FILTER_OPTIONS[0]).filter;
}

// useDebounced returns `value` once it has stopped changing for `ms`.
export function useDebounced(value, ms = 250) {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return debounced;
}

// DocumentSearchInput is the search box over filename, title and notes.
export function DocumentSearchInput({ value, onChange, className, autoFocus }) {
  return (
    <div className={cn("relative w-full sm:max-w-xs", className)}>
      <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-faint" />
      <Input
        type="search"
        aria-label="Search documents"
        placeholder="Search documents…"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="pl-8"
        autoFocus={autoFocus}
      />
    </div>
  );
}

// DocumentPicker chooses an existing document, e.g. to attach to a
// transaction: a search box and a linked/unlinked filter over ListDocuments,
// then a list of rows; clicking one calls onSelect(document).
//
// Props:
// - onSelect(document): required.
// - excludeIds: document IDs to leave out (e.g. those already attached).
// - initialLinkFilter: "all" (default), "unlinked" or "linked".
// - limit: how many matches to show (default 50; refine the search for more).
// - className: on the wrapper.
export function DocumentPicker({ onSelect, excludeIds = [], initialLinkFilter = "all", limit = 50, className }) {
  const [search, setSearch] = useState("");
  const [link, setLink] = useState(initialLinkFilter);
  const debounced = useDebounced(search.trim());
  const { data, isLoading, error } = useDocuments({
    search: debounced,
    linkFilter: linkFilterFor(link),
    limit,
  });
  const excluded = new Set(excludeIds);
  const documents = (data?.documents ?? []).filter((d) => !excluded.has(d.id));
  const more = (data?.total ?? 0) - (data?.documents?.length ?? 0);

  return (
    <div data-slot="document-picker" className={cn("flex min-w-0 flex-col gap-3", className)}>
      <div className="flex flex-wrap items-center gap-2">
        <DocumentSearchInput value={search} onChange={setSearch} className="sm:max-w-none sm:flex-1" autoFocus />
        <Segmented label="Link status" options={LINK_FILTER_OPTIONS} value={link} onChange={setLink} />
      </div>
      {isLoading && <Loading />}
      {error && <ErrorBanner error={error} />}
      {!isLoading && !error && documents.length === 0 && (
        <EmptyState
          icon={Files}
          title="No documents found"
          description={debounced ? "Try another search." : "Upload a document first."}
          className="py-6"
        />
      )}
      {documents.length > 0 && (
        <div className="flex min-w-0 flex-col border-t border-border">
          {documents.map((doc) => (
            <DocumentListItem key={doc.id} document={doc} onSelect={onSelect} />
          ))}
        </div>
      )}
      {more > 0 && (
        <p className="text-[12px] text-faint">{more} more — refine the search to find them.</p>
      )}
    </div>
  );
}
