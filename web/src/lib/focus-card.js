// What the review page (/focus) shows for one transaction, and the RPC
// operations its approval and undo send. Pure functions: the queue and the
// writes live in focus-queue.js.
import { SuggestionSource } from "../gen/float/v1/ledger_pb.js";
import { editablePostings, fieldsFromPosting, toPostingInput } from "../components/posting-fields.jsx";
import { countLabel, formatPercent } from "../format.js";
import { accountType } from "./accounts.js";

// The number keys.
const MAX_ROWS = 9;

const isBankAccount = (name) => ["asset", "liability"].includes(accountType(name));

export const isUnknownAccount = (name) => name.toLowerCase().includes("unknown");

// categoryPosting returns the posting setCategoryAccount would change: the
// first one outside assets and liabilities of a two-posting transaction, or
// undefined for splits and account transfers. Keep in sync with
// CategoryPostingIndex in internal/rules.
export function categoryPosting(tx) {
  if (tx.postings.length !== 2 || tx.postings.some((p) => p.generated)) return undefined;
  return tx.postings.find((p) => !isBankAccount(p.account));
}

// sourcePosting returns the posting whose account and amount head the card:
// the other side of the category, or a split's first bank or card posting.
export function sourcePosting(tx) {
  const category = categoryPosting(tx);
  if (category) return tx.postings.find((p) => p !== category);
  return tx.postings.find((p) => isBankAccount(p.account)) ?? tx.postings[0];
}

const SOURCES = {
  [SuggestionSource.RULE]: { status: "Matches a rule", label: () => "Rule" },
  [SuggestionSource.HISTORY]: {
    status: "Seen before",
    label: (c) => countLabel(c.historyCount, "past transaction"),
  },
  [SuggestionSource.MODEL]: { status: "New merchant", label: (c) => `Model · ${formatPercent(c.probability)}` },
};

// A model guess that would read as 0% is noise.
const worthShowing = (c) => c.source !== SuggestionSource.MODEL || Math.round(c.probability * 100) > 0;

// `unavailable` also explains ordinary gaps (a new merchant and no model);
// only failures are worth telling the user about. They say "failed": see
// Suggester.FromModel in internal/categorize.
const isFailure = (reason) => /\bfailed\b/i.test(reason);

// cardView describes a card: its category rows (best first, `source` is the
// text on the right), the account Enter approves (null if none), whether it
// can be approved, and a status line. `suggestion` is the card's entry in the
// queue's suggestions, if any.
//
// Rows only ever get appended to while a card is on screen: its own category
// comes first and doesn't wait for the guesses.
export function cardView(tx, suggestion) {
  const category = categoryPosting(tx);
  if (!category) {
    const canApprove = !tx.postings.some((p) => isUnknownAccount(p.account));
    return { hasCategory: false, rows: [], selected: null, canApprove };
  }

  const current = isUnknownAccount(category.account) ? null : category.account;
  const guesses = (suggestion?.candidates ?? []).filter((c) => worthShowing(c) && c.account !== current);
  const rows = [
    ...(current ? [{ account: current, source: "Current" }] : []),
    ...guesses.map((c) => ({ account: c.account, source: SOURCES[c.source]?.label(c) ?? "" })),
  ].slice(0, MAX_ROWS);

  const top = !current && suggestion?.confident ? guesses[0] : undefined;
  const selected = current ?? top?.account ?? null;
  const loading = !suggestion || suggestion.status === "loading";
  let status = "Not sure. Pick one";
  if (current) status = "Current category";
  else if (top) status = SOURCES[top.source]?.status ?? "";
  else if (rows.length === 0) status = loading ? "Looking for suggestions…" : "";

  return {
    hasCategory: true,
    rows,
    selected,
    canApprove: selected !== null,
    status,
    empty: rows.length === 0 && !loading,
    failure: suggestion && isFailure(suggestion.unavailable ?? "") ? suggestion.unavailable : "",
  };
}

const operation = (name, value) => ({ operation: { case: name, value } });

function reviewOperations(account, reviewed) {
  const review = operation("markReviewed", { reviewed });
  return account ? [operation("setCategoryAccount", { account }), review] : [review];
}

// approveOperations approves a transaction as `account`, or as it is for a
// split or a transfer (no account).
export const approveOperations = (account) => reviewOperations(account, true);

// revertOperations is the inverse: tx's own category back, and unreviewed.
export const revertOperations = (tx) => reviewOperations(categoryPosting(tx)?.account, false);
export const unreviewOperations = () => reviewOperations(null, false);

// restoreRequest is the UpdateTransaction that gives a transaction back what
// the editor can change. Posting comments go along (they'd be deleted
// otherwise); the transaction's own comment is kept by not sending it.
export function restoreRequest(tx) {
  return {
    fid: tx.fid,
    description: tx.description,
    date: tx.date,
    postings: editablePostings(tx.postings).map((p) => toPostingInput(fieldsFromPosting(p))),
    tags: tx.tags,
    replaceTags: true,
  };
}
