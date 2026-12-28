import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { ListChecks, Undo2, X } from "lucide-react";
import { ledgerClient } from "../client.js";
import { countLabel, formatAmounts } from "../format.js";
import { queryKeys } from "../query-keys.js";
import { EmptyState } from "../components/empty-state.jsx";
import { ErrorBanner } from "../components/error-banner.jsx";
import { FocusCard } from "../components/focus/focus-card.jsx";
import { FocusEditor } from "../components/focus/focus-editor.jsx";
import { Kbd } from "../components/kbd.jsx";
import { Loading } from "../components/loading.jsx";
import { Notice } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { useFocusQueue } from "@/hooks/use-focus-queue.js";
import { UNREVIEWED_SEARCH } from "@/hooks/use-review-count.js";
import { useSwipe } from "@/hooks/use-swipe.js";
import { cardView, sourcePosting } from "@/lib/focus-card.js";
import { reviewedCards, totalCards } from "@/lib/focus-queue.js";
import { isTypingTarget, overlayOpen } from "@/lib/shortcuts.js";

// useFocusKeys calls actions[key] for a key press that is meant for the page:
// not one held down, typed in a field, aimed at an open dialog or list, or
// pressing the focused button or link.
function useFocusKeys(actions) {
  useEffect(() => {
    function onKeyDown(event) {
      if (event.defaultPrevented || event.isComposing || event.repeat) return;
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      const focused = document.activeElement;
      if (isTypingTarget(focused) || overlayOpen()) return;
      if (event.key === "Enter" && focused?.closest("button, a, [role=button]")) return;
      const action = actions[event.key.toLowerCase()];
      if (!action) return;
      event.preventDefault();
      action();
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  });
}

// useCardFocus moves focus to a new card (or the end screen), so that keyboard
// and screen reader users aren't left on a button that is gone, and Enter
// doesn't press a button of the previous card again.
function useCardFocus(fid, editing) {
  const ref = useRef(null);
  useEffect(() => {
    if (editing || overlayOpen() || isTypingTarget(document.activeElement)) return;
    ref.current?.focus({ preventScroll: true });
    if (ref.current?.getBoundingClientRect().top < 0) ref.current.scrollIntoView({ block: "start" });
  }, [fid, editing]);
  return ref;
}

function Header({ reviewed, total, leaving, onExit }) {
  return (
    <header className="flex flex-col gap-3">
      <div className="flex min-h-8 items-center gap-3">
        <h1 className="text-title font-semibold">Review</h1>
        {total > 0 && (
          <span className="text-control text-muted-foreground tabular-nums">
            {Math.min(reviewed + 1, total)} of {total}
          </span>
        )}
        <Button variant="ghost" className="-mr-2.5 ml-auto text-muted-foreground" isLoading={leaving} loadingText="Saving…" onClick={onExit}>
          <X data-icon="inline-start" /> Exit
        </Button>
      </div>
      {total > 0 && (
        <div
          role="progressbar"
          aria-label="Reviewed"
          aria-valuemin={0}
          aria-valuemax={total}
          aria-valuenow={reviewed}
          className="h-1 overflow-hidden rounded-full bg-border"
        >
          <div
            className="h-full rounded-full bg-primary transition-[width] duration-200 motion-reduce:transition-none"
            style={{ width: `${(reviewed / total) * 100}%` }}
          />
        </div>
      )}
    </header>
  );
}

const NOTES = {
  deleted: {
    text: "A deleted transaction can’t be brought back here. Restore it from Snapshots.",
    link: <Link to="/snapshots">Snapshots</Link>,
  },
  unread: {
    text: "The edit was saved, but the transaction couldn’t be read back.",
    link: <Link to="/transactions" search={UNREVIEWED_SEARCH}>Transactions</Link>,
  },
};

function Key({ children, label }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className="inline-flex items-center gap-1">{children}</span>
      {label}
    </span>
  );
}

// Hints lists the keys, or on a touch device the swipes around an Undo button.
function Hints({ canApprove, canUndo, onUndo }) {
  return (
    <>
      <div
        data-slot="focus-keys"
        className="flex flex-wrap items-center justify-center gap-x-4 gap-y-2 text-[12.5px] text-faint pointer-coarse:hidden"
      >
        <Key label="pick and approve"><Kbd>1</Kbd>–<Kbd>9</Kbd></Key>
        <Key label="approve"><Kbd>Enter</Kbd></Key>
        <Key label="later"><Kbd>→</Kbd></Key>
        <button
          type="button"
          disabled={!canUndo}
          onClick={onUndo}
          className="rounded-sm outline-none enabled:hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
        >
          <Key label="undo"><Kbd>←</Kbd></Key>
        </button>
        <Key label="edit"><Kbd>e</Kbd></Key>
      </div>
      <div
        data-slot="focus-swipes"
        className="hidden grid-cols-[1fr_auto_1fr] items-center gap-2 text-xs text-faint pointer-coarse:grid"
      >
        <span>← Swipe for later</span>
        <Button variant="outline" className="text-foreground" disabled={!canUndo} onClick={onUndo}>
          <Undo2 data-icon="inline-start" /> Undo
        </Button>
        <span className={canApprove ? "text-right" : "text-right opacity-50"}>Swipe to approve →</span>
      </div>
    </>
  );
}

function EndScreen({ ref, reviewed, canUndo, onUndo }) {
  return (
    <div ref={ref} tabIndex={-1} className="outline-none">
      <EmptyState
        icon={ListChecks}
        title={reviewed > 0 ? "All caught up" : "Nothing to review"}
        description={reviewed > 0 ? `${countLabel(reviewed, "transaction")} approved.` : "Every transaction has been reviewed."}
        action={
          <div className="flex flex-wrap justify-center gap-2">
            {canUndo && (
              <Button variant="ghost" onClick={onUndo}>
                <Undo2 data-icon="inline-start" /> Undo
              </Button>
            )}
            <Link to="/transactions" className={buttonVariants({ variant: "outline" })}>Transactions</Link>
            <Link to="/" className={buttonVariants({ variant: "outline" })}>Overview</Link>
          </div>
        }
      />
    </div>
  );
}

function announcement(state, tx) {
  if (state.status !== "ready") return "";
  if (!tx) return "All transactions are reviewed.";
  const position = `${reviewedCards(state) + 1} of ${totalCards(state)}`;
  return `${position}: ${tx.payee || tx.description}, ${formatAmounts(sourcePosting(tx)?.amounts)}`;
}

// FocusPage reviews the unreviewed transactions one card at a time. The queue,
// its writes and undo live in lib/focus-queue.js, what a card shows in
// lib/focus-card.js.
export function FocusPage() {
  const navigate = useNavigate();
  const { queue, state, leaving, approve, later, undo } = useFocusQueue();
  const { data: accountsData } = useQuery({
    queryKey: queryKeys.accounts(),
    queryFn: () => ledgerClient.listAccounts({}),
  });
  const accounts = accountsData?.accounts ?? [];

  const fid = state.queue[0];
  const { tx, error } = state.cards[fid] ?? {};
  const view = tx && cardView(tx, state.suggestions[fid]);
  const [editing, setEditing] = useState(null); // a fid
  const [searching, setSearching] = useState(null); // a fid, so a new card starts closed
  const disabled = leaving || state.refreshing;
  const cardRef = useCardFocus(fid, editing);

  const pick = (account) => approve(fid, account);
  const approveSelected = () => !!view?.canApprove && approve(fid, view.selected);
  const defer = () => later(fid);
  const edit = () => {
    if (!tx || disabled) return;
    // Closing the editor returns focus here, not to the Edit button, where
    // Enter would open it again.
    cardRef.current.focus({ preventScroll: true });
    setEditing(fid);
  };
  const search = () => { if (view?.hasCategory && !disabled) setSearching(fid); };

  useFocusKeys({
    ...Object.fromEntries((view?.rows ?? []).map((row, i) => [i + 1, () => pick(row.account)])),
    enter: approveSelected,
    arrowright: defer,
    arrowleft: undo,
    e: edit,
    "/": search,
  });
  const swipe = useSwipe({ onLeft: defer, onRight: approveSelected, canRight: !!view?.canApprove && !disabled });

  const canUndo = state.undo.length > 0 && !disabled;
  const note = NOTES[state.note];

  return (
    <div className="mx-auto flex w-full max-w-xl flex-col gap-4">
      <Header
        reviewed={reviewedCards(state)}
        total={totalCards(state)}
        leaving={leaving}
        onExit={() => navigate({ to: "/transactions", search: UNREVIEWED_SEARCH })}
      />
      <p aria-live="polite" className="sr-only">{announcement(state, tx)}</p>
      {note && <Notice action={note.link}>{note.text}</Notice>}
      {state.status === "loading" && <Loading />}
      {state.status === "failed" && (
        <>
          <ErrorBanner error={state.loadError} />
          <Button variant="outline" className="self-center" onClick={queue.load}>Try again</Button>
        </>
      )}
      {state.status === "ready" && !tx && (
        <EndScreen ref={cardRef} reviewed={reviewedCards(state)} canUndo={canUndo} onUndo={undo} />
      )}
      {tx && (
        <>
          {/* The clip keeps a swiped card from widening the page. */}
          <div className="-mx-4 overflow-x-clip px-4">
            <div {...swipe} className="rounded-lg data-swipe:ring-2 data-swipe:ring-primary/50">
              <FocusCard
                key={fid}
                ref={cardRef}
                tx={tx}
                view={view}
                error={error}
                disabled={disabled}
                canDefer={state.queue.length > 1}
                search={{
                  accounts,
                  open: searching === fid,
                  onOpenChange: (open) => setSearching(open ? fid : null),
                  finalFocus: cardRef,
                }}
                onPick={pick}
                onApprove={approveSelected}
                onLater={defer}
                onEdit={edit}
              />
            </div>
          </div>
          <Hints canApprove={view.canApprove} canUndo={canUndo} onUndo={undo} />
        </>
      )}
      <FocusEditor fid={editing} onClose={() => setEditing(null)} queue={queue} accounts={accounts} />
    </div>
  );
}
