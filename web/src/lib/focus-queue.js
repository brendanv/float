// The review page's queue (/focus). Three parts:
// - focusReducer: the cards, their order and the undo stack. Pure.
// - createWriteQueue: runs writes one at a time, in order.
// - createFocusQueue: ties both to the API and loads suggestions ahead.
//
// The UI moves on at once and the writes follow in the background, so the
// reducer describes what the user sees and the write queue what floatd still
// has to be told.
import { UNREVIEWED_QUERY } from "../hooks/use-review-count.js";
import {
  approveOperations,
  categoryPosting,
  restoreRequest,
  revertOperations,
  unreviewOperations,
} from "./focus-card.js";

// Suggestions are asked for in batches, at least this many cards ahead.
const SUGGEST_BATCH = 10;
const SUGGEST_AHEAD = 5;
const SUGGEST_IN_FLIGHT = 2;

// errorText is a ConnectError's message without its "[code]" prefix.
const errorText = (err) => err?.rawMessage ?? err?.message ?? String(err);

// ── state ──────────────────────────────────────────────────────────────────

// - status: "loading" | "failed" (see loadError) | "ready"
// - queue: fids still to review, the current card first
// - cards: { [fid]: { tx, error } } of every card, reviewed ones included. An
//   approval doesn't touch tx, so undoing one shows the card as it was.
// - suggestions: { [fid]: { status: "loading" | "ready" | "failed", attempts,
//   candidates, confident, unavailable } }
// - undo: what ← takes back, newest last:
//   { type: "approve", fid, writeId } | { type: "later", fid } |
//   { type: "edit", fid, before } | { type: "delete", fid }
// - refreshing: true while an edited card is read back; no card can be
//   acted on until then
// - bumps: how often a failed write has put another card in front
// - note: something to tell the user until their next action: "deleted" (the
//   last undo ran into a delete, which it can't revert) or "unread" (an edit
//   was saved but couldn't be read back)
export const initialFocusState = {
  status: "loading",
  loadError: null,
  queue: [],
  cards: {},
  suggestions: {},
  undo: [],
  refreshing: false,
  bumps: 0,
  note: null,
};

// Every card is either in the queue or reviewed, so neither is counted.
export const totalCards = (state) => Object.keys(state.cards).length;
export const reviewedCards = (state) => totalCards(state) - state.queue.length;

// changedAny reports whether the user approved or edited anything they didn't
// take back.
export const changedAny = (state) => state.undo.some((e) => e.type === "approve" || e.type === "edit");

const without = (queue, fid) => queue.filter((f) => f !== fid);
const toFront = (queue, fid) => [fid, ...without(queue, fid)];

function withCard(state, fid, patch) {
  return { ...state.cards, [fid]: { ...state.cards[fid], ...patch } };
}

export function focusReducer(state, action) {
  const { fid } = action;
  switch (action.type) {
    case "loadStarted":
      return initialFocusState;
    case "loadFailed":
      return { ...state, status: "failed", loadError: action.error };
    case "loaded":
      return {
        ...state,
        status: "ready",
        queue: action.transactions.map((tx) => tx.fid),
        cards: Object.fromEntries(action.transactions.map((tx) => [tx.fid, { tx, error: null }])),
      };

    case "approved":
      return {
        ...state,
        queue: without(state.queue, fid),
        cards: withCard(state, fid, { error: null }),
        undo: [...state.undo, { type: "approve", fid, writeId: action.writeId }],
        note: null,
      };
    case "deferred":
      return {
        ...state,
        queue: [...without(state.queue, fid), fid],
        undo: [...state.undo, { type: "later", fid }],
        note: null,
      };

    // The editor saved. Its undo entry is there before the card is read back.
    case "edited":
      return {
        ...state,
        refreshing: true,
        cards: withCard(state, fid, { error: null }),
        undo: [...state.undo, { type: "edit", fid, before: action.before }],
        note: null,
      };
    case "refreshed":
      return {
        ...state,
        refreshing: false,
        queue: action.tx.status === "Cleared" ? without(state.queue, fid) : state.queue,
        cards: withCard(state, fid, { tx: action.tx }),
      };
    // Showing the old card would invite approving it over the edit, so it
    // leaves the queue. Undo still has the transaction from before.
    case "refreshFailed": {
      const { [fid]: _, ...cards } = state.cards;
      return { ...state, refreshing: false, queue: without(state.queue, fid), cards, note: "unread" };
    }
    // Earlier steps on a deleted transaction can't be undone either.
    case "deleted": {
      const { [fid]: _, ...cards } = state.cards;
      return {
        ...state,
        refreshing: false,
        queue: without(state.queue, fid),
        cards,
        undo: [...state.undo.filter((e) => e.fid !== fid), { type: "delete", fid }],
        note: null,
      };
    }

    // ← takes back the newest entry. (The matching write is the caller's.)
    case "undone": {
      const entry = state.undo.at(-1);
      const undo = state.undo.slice(0, -1);
      if (entry.type === "delete") return { ...state, undo, note: "deleted" };
      const patch = entry.type === "edit" ? { tx: entry.before, error: null } : {};
      return {
        ...state,
        undo,
        queue: toFront(state.queue, entry.fid),
        cards: withCard(state, entry.fid, patch),
        note: null,
      };
    }

    // The card of a failed write comes back to the front with its error.
    case "writeFailed":
      return {
        ...state,
        queue: toFront(state.queue, fid),
        cards: withCard(state, fid, { error: action.error }),
        undo: state.undo.filter((e) => e.writeId === undefined || e.writeId !== action.writeId),
        bumps: state.queue[0] === fid ? state.bumps : state.bumps + 1,
      };

    case "suggesting": {
      const suggestions = { ...state.suggestions };
      for (const f of action.fids) {
        suggestions[f] = { status: "loading", attempts: (suggestions[f]?.attempts ?? 0) + 1 };
      }
      return { ...state, suggestions };
    }
    case "suggested": {
      const suggestions = { ...state.suggestions };
      for (const f of action.fids) {
        const answer = action.answers.get(f);
        suggestions[f] = {
          status: "ready",
          attempts: suggestions[f].attempts,
          candidates: answer?.candidates ?? [],
          confident: answer?.confident ?? false,
          unavailable: answer?.unavailable ?? "",
        };
      }
      return { ...state, suggestions };
    }
    case "suggestFailed": {
      const suggestions = { ...state.suggestions };
      for (const f of action.fids) {
        suggestions[f] = {
          status: "failed",
          attempts: suggestions[f].attempts,
          candidates: [],
          confident: false,
          unavailable: `Loading suggestions failed: ${action.error}`,
        };
      }
      return { ...state, suggestions };
    }
    default:
      throw new Error(`unknown action ${action.type}`);
  }
}

// nextSuggestions picks the fids to ask about next: the current card and those
// after it that haven't been asked about, once one of the next few lacks an
// answer. A failed card is asked about once more when it is the current one.
export function nextSuggestions({ queue, cards, suggestions }) {
  const wanted = (fid, i) => {
    if (!categoryPosting(cards[fid].tx)) return false;
    const known = suggestions[fid];
    return !known || (i === 0 && known.status === "failed" && known.attempts < 2);
  };
  const first = queue.findIndex(wanted);
  if (first === -1 || first > SUGGEST_AHEAD) return [];
  return queue.filter(wanted).slice(0, SUGGEST_BATCH);
}

// ── writes ─────────────────────────────────────────────────────────────────

// createWriteQueue runs jobs one at a time in the order they were added, so
// the last action on a transaction wins. A failed job doesn't stop the rest.
export function createWriteQueue() {
  const jobs = []; // jobs[0] is running
  let nextId = 1;
  let started = false;
  let waiting = [];

  function settle() {
    waiting = waiting.filter(({ done, resolve }) => {
      if (!done()) return true;
      resolve();
      return false;
    });
  }

  async function run() {
    while (jobs.length > 0) {
      const job = jobs[0];
      started = true;
      let failure = null;
      try {
        await job.run();
      } catch (err) {
        failure = { err };
      }
      jobs.shift();
      if (failure) job.onError(failure.err, { superseded: jobs.some((j) => j.fid === job.fid) });
      settle();
    }
  }

  function until(done) {
    if (done()) return Promise.resolve();
    return new Promise((resolve) => waiting.push({ done, resolve }));
  }

  return {
    // add queues run() and returns the job's id. onError(err, { superseded })
    // is called if it fails; superseded means a newer write for the same
    // transaction is queued behind it, so its outcome no longer matters.
    add({ fid, run: start, onError }) {
      const id = nextId++;
      jobs.push({ id, fid, run: start, onError });
      if (jobs.length === 1) run();
      return id;
    },
    // drop removes a job that hasn't started and reports whether it did.
    drop(id) {
      const i = jobs.findIndex((j) => j.id === id);
      if (i < 1) return false;
      jobs.splice(i, 1);
      settle();
      return true;
    },
    pending: () => jobs.length,
    started: () => started,
    // settled resolves once nothing is queued for a transaction (all of them
    // without a fid).
    settled: (fid) => until(() => !jobs.some((j) => fid === undefined || j.fid === fid)),
  };
}

// ── queue ──────────────────────────────────────────────────────────────────

// createFocusQueue is the store behind the page. `client` is the ledger
// client; onLeft runs once after close(), when the last write is through, with
// whether anything may have been written.
export function createFocusQueue(client, { onLeft }) {
  let state = initialFocusState;
  let changed = false; // the editor saved or deleted something
  let failures = 0;
  let suggesting = 0;
  let closed = false;
  const listeners = new Set();
  const writes = createWriteQueue();
  const suggestAbort = new AbortController();

  function dispatch(action) {
    state = focusReducer(state, action);
    for (const fn of listeners) fn();
  }

  // ── reading ──

  async function load() {
    dispatch({ type: "loadStarted" });
    try {
      const res = await client.listTransactions({ query: [UNREVIEWED_QUERY], limit: 0, offset: 0 });
      // Without a fid a transaction can't be edited. The sort is stable, so a
      // day's transactions keep the order the Transactions page shows.
      const transactions = res.transactions
        .filter((tx) => tx.fid)
        .sort((a, b) => b.date.localeCompare(a.date));
      dispatch({ type: "loaded", transactions });
    } catch (err) {
      dispatch({ type: "loadFailed", error: errorText(err) });
    }
    suggest();
  }

  async function suggest() {
    if (closed || suggesting >= SUGGEST_IN_FLIGHT) return;
    const fids = nextSuggestions(state);
    if (fids.length === 0) return;
    suggesting++;
    dispatch({ type: "suggesting", fids });
    try {
      const res = await client.suggestCategories({ fids }, { signal: suggestAbort.signal });
      dispatch({ type: "suggested", fids, answers: new Map(res.suggestions.map((s) => [s.fid, s])) });
    } catch (err) {
      dispatch({ type: "suggestFailed", fids, error: errorText(err) });
    }
    suggesting--;
    suggest();
  }

  // ── writing ──

  function write(fid, run, describe = (message) => message) {
    const writeId = writes.add({
      fid,
      run,
      onError: (err, { superseded }) => {
        if (superseded) return;
        failures++;
        dispatch({ type: "writeFailed", fid, writeId, error: describe(errorText(err)) });
        suggest();
      },
    });
    return writeId;
  }

  const bulkEdit = (fid, operations) => client.bulkEditTransactions({ fids: [fid], operations });

  // The actions name the card the user was looking at, and do nothing if it is
  // no longer the current one (a failed write may have put another in front).
  const actionable = (fid) => fid !== undefined && fid === state.queue[0] && !state.refreshing;

  // approve approves a card as `account` (none for a split or a transfer,
  // which stays as it is) and moves on.
  function approve(fid, account) {
    if (!actionable(fid)) return false;
    if (!!account !== !!categoryPosting(state.cards[fid].tx)) return false;
    const writeId = write(fid, () => bulkEdit(fid, approveOperations(account)));
    dispatch({ type: "approved", fid, writeId });
    suggest();
    return true;
  }

  function later(fid) {
    if (!actionable(fid) || state.queue.length < 2) return false;
    dispatch({ type: "deferred", fid });
    suggest();
    return true;
  }

  // undo takes back the newest action. An approval that hasn't been sent yet
  // is dropped; otherwise its inverse is queued behind it, which is harmless
  // if the approval then fails. UndoSnapshot isn't used: it only reverts the
  // newest snapshot, and calling it twice is a redo.
  function undo() {
    const entry = state.undo.at(-1);
    if (!entry || state.refreshing) return false;
    const { fid } = entry;
    const describe = (message) => `Couldn't undo: ${message}`;
    if (entry.type === "approve" && !writes.drop(entry.writeId)) {
      const operations = revertOperations(state.cards[fid].tx);
      write(fid, () => bulkEdit(fid, operations), describe);
    }
    if (entry.type === "edit") {
      write(fid, async () => {
        await client.updateTransaction(restoreRequest(entry.before));
        await bulkEdit(fid, unreviewOperations());
      }, describe);
    }
    dispatch({ type: "undone" });
    suggest();
    return true;
  }

  // ── the full editor, which saves on its own ──

  // edited reads a saved transaction back; one that is now reviewed is done.
  // `before` is the transaction the editor started from.
  async function edited(fid, before) {
    changed = true;
    if (closed) return onLeft(true);
    dispatch({ type: "edited", fid, before });
    try {
      const tx = await fetchTransaction(client, fid);
      dispatch(tx ? { type: "refreshed", fid, tx } : { type: "deleted", fid });
    } catch {
      dispatch({ type: "refreshFailed", fid });
    }
    suggest();
  }

  function deleted(fid) {
    changed = true;
    if (closed) return onLeft(true);
    dispatch({ type: "deleted", fid });
    suggest();
  }

  // close ends the session. Writes still queued are finished first.
  async function close() {
    closed = true;
    suggestAbort.abort();
    await writes.settled();
    onLeft(changed || writes.started());
  }

  return {
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    getState: () => state,
    load,
    approve,
    later,
    undo,
    edited,
    deleted,
    close,
    pendingWrites: writes.pending,
    // settled(fid) resolves once no write is queued for fid (or at all).
    settled: writes.settled,
    // failures counts the failed writes shown to the user.
    failures: () => failures,
  };
}

// fetchTransaction reads one transaction as saved, or undefined.
export async function fetchTransaction(client, fid) {
  const res = await client.listTransactions({ query: [`code:${fid}`], limit: 1, offset: 0 });
  return res.transactions[0];
}
