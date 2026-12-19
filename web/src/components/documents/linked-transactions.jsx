import { Link } from "@tanstack/react-router";
import { Amount } from "../amount.jsx";
import { ErrorBanner } from "../error-banner.jsx";
import { Loading } from "../loading.jsx";
import { useLinkedTransactions } from "@/hooks/use-documents.js";
import { displayAmounts, isIncome } from "@/lib/transactions.js";
import { cn } from "@/lib/utils";

// LinkedTransactions lists the transactions linked to a document
// (ListTransactions with tag:float-docs=<id>), compactly: date, payee or
// description linking to the transaction on /transactions, and its amount.
//
// Props: documentId; linkedCount (from Document.linked_fids, so an unlinked
// document needs no request); onNavigate (called when a link is followed,
// e.g. to close a dialog); className.
export function LinkedTransactions({ documentId, linkedCount, onNavigate, className }) {
  const enabled = linkedCount === undefined || linkedCount > 0;
  const { data, isLoading, error } = useLinkedTransactions(documentId, { enabled });

  if (!enabled) {
    return <p className={cn("text-control text-muted-foreground", className)}>Not linked to any transaction.</p>;
  }
  if (isLoading) return <Loading />;
  if (error) return <ErrorBanner error={error} />;
  const transactions = data?.transactions ?? [];
  if (transactions.length === 0) {
    return <p className={cn("text-control text-muted-foreground", className)}>Not linked to any transaction.</p>;
  }
  return (
    <ul data-slot="linked-transactions" className={cn("flex min-w-0 flex-col divide-y divide-border border-y border-border", className)}>
      {transactions.map((tx) => {
        const income = isIncome(tx);
        return (
          <li key={tx.fid} data-slot="linked-transaction" data-fid={tx.fid} className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 py-1.5">
            <span className="text-[12px] text-faint tabular-nums">{tx.date}</span>
            <Link
              to="/transactions"
              search={{ search: `code:${tx.fid}` }}
              onClick={onNavigate}
              className="touch-target min-w-0 hover:underline"
              title={tx.description}
            >
              {/* truncate on an inner span: overflow:hidden on the link
                  itself would clip its touch-target hit area. */}
              <span className="block truncate">{tx.payee || tx.description}</span>
            </Link>
            <Amount value={displayAmounts(tx)} tone={income ? "inflow" : "auto"} signed={income} />
          </li>
        );
      })}
    </ul>
  );
}
