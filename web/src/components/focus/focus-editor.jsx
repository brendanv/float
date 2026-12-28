import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ledgerClient } from "@/client.js";
import { queryKeys } from "@/query-keys.js";
import { fetchTransaction } from "@/lib/focus-queue.js";
import { ErrorBanner } from "../error-banner.jsx";
import { Loading } from "../loading.jsx";
import { EditableDetailRow } from "../transaction-editors.jsx";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";

// EditorBody edits the transaction as saved, not as the card shows it: an undo
// of this card may still be on its way. It is a query so that attaching a
// document, which refreshes them all, shows up here.
function EditorBody({ queue, fid, accounts, onClose }) {
  const [settled, setSettled] = useState(false);
  const before = useRef(null);

  useEffect(() => {
    queue.settled(fid).then(() => setSettled(true));
  }, [queue, fid]);

  const { data: tx, error } = useQuery({
    queryKey: queryKeys.transactions({ fid }),
    queryFn: async () => {
      const found = await fetchTransaction(ledgerClient, fid);
      if (!found) throw new Error("This transaction no longer exists.");
      before.current ??= found;
      return found;
    },
    enabled: settled,
    gcTime: 0,
  });

  if (error && !tx) return <ErrorBanner error={error} className="mb-4" />;
  if (!tx) return <Loading />;
  return (
    <EditableDetailRow
      inDialog
      tx={tx}
      accounts={accounts}
      onSaved={() => { queue.edited(fid, before.current); onClose(); }}
      onDeleted={() => { queue.deleted(fid); onClose(); }}
      onCancel={onClose}
    />
  );
}

// FocusEditor is the full transaction editor over the review page, open while
// `fid` is set.
export function FocusEditor({ fid, onClose, ...props }) {
  // Keeps the content in place while the dialog animates out.
  const [shown, setShown] = useState(fid);
  if (fid && fid !== shown) setShown(fid);
  return (
    <ResponsiveDialog open={!!fid} onOpenChange={(open) => { if (!open) onClose(); }}>
      <ResponsiveDialogContent size="lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>Edit Transaction</ResponsiveDialogTitle>
        </ResponsiveDialogHeader>
        <EditorBody key={shown} fid={shown} onClose={onClose} {...props} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
