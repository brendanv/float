import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { useBlocker } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { ledgerClient } from "@/client.js";
import { invalidateLedgerQueries } from "@/query-keys.js";
import { changedAny, createFocusQueue } from "@/lib/focus-queue.js";
import { startReviewSession } from "@/lib/review-session.js";
import { onUndoable, reportUndoable, REVIEW_SESSION, suppressUndoToast } from "@/lib/undo.js";

// A failed write puts its card in front at any moment. An approval this soon
// after was meant for the card it replaced.
const BUMP_GUARD_MS = 400;

// startVisit hides the undo toast and opens a review session. It returns the
// function that ends both, which gives the visit's snapshot ({ hash, reviewed })
// the first time, if that can be undone: a delete is a snapshot of its own, and
// one made after the visit's is in the way.
function startVisit() {
  let snapshot = null;
  const stops = [
    suppressUndoToast(),
    startReviewSession(),
    onUndoable(({ hash, reviewed }) => { snapshot = reviewed === undefined ? null : { hash, reviewed }; }),
  ];
  return () => {
    for (const stop of stops) stop();
    const last = snapshot;
    snapshot = null;
    return last;
  };
}

// useFocusQueue runs the review page's queue: it loads on mount, hides the
// undo toast (the page has its own undo), opens a review session so that all
// its writes share a snapshot, and on leaving waits for the last write, then
// refreshes the ledger queries and offers to undo the visit, once. The queue
// is a copy: it isn't in the query cache, so nothing refetches it under the
// user.
export function useFocusQueue() {
  const queryClient = useQueryClient();
  const endVisit = useRef(null);
  const [queue] = useState(() =>
    createFocusQueue(ledgerClient, {
      onLeft(wrote) {
        const snapshot = endVisit.current();
        if (wrote) invalidateLedgerQueries(queryClient);
        if (snapshot && changedAny(queue.getState())) reportUndoable({ ...snapshot, method: REVIEW_SESSION });
      },
    }),
  );
  const state = useSyncExternalStore(queue.subscribe, queue.getState);

  useEffect(() => {
    endVisit.current = startVisit();
    queue.load();
    return () => void queue.close();
  }, [queue]);

  const bumpedAt = useRef(-Infinity);
  useLayoutEffect(() => {
    if (state.bumps > 0) bumpedAt.current = performance.now();
  }, [state.bumps]);

  // Navigating away waits for the writes. If one fails meanwhile the page
  // stays, showing it; the next attempt goes through.
  const [leaving, setLeaving] = useState(false);
  const shouldBlockFn = useCallback(async ({ next }) => {
    // The client redirects to the login page when the session has expired.
    if (next.pathname === "/focus" || next.pathname === "/login") return false;
    if (queue.pendingWrites() === 0) return false;
    const failures = queue.failures();
    setLeaving(true);
    await queue.settled();
    const failed = queue.failures() > failures;
    if (failed) setLeaving(false);
    return failed;
  }, [queue]);
  const enableBeforeUnload = useCallback(() => queue.pendingWrites() > 0, [queue]);
  useBlocker({ shouldBlockFn, enableBeforeUnload });

  return {
    queue,
    state,
    leaving,
    approve: (fid, account) =>
      !leaving && performance.now() - bumpedAt.current > BUMP_GUARD_MS && queue.approve(fid, account),
    later: (fid) => !leaving && queue.later(fid),
    undo: () => !leaving && queue.undo(),
  };
}
