// Undoable changes. floatd sets the "float-snapshot" response trailer on
// mutations that can be undone (see UndoSnapshotRequest in ledger.proto); the
// client interceptor in client.js reports them here and UndoToaster offers
// to undo the latest one.

import { countLabel } from "../format.js";

export const SNAPSHOT_TRAILER = "float-snapshot";

// On the writes of a review session: how many transactions its snapshot, and
// so its undo, covers.
export const REVIEWED_TRAILER = "float-reviewed-transactions";

const listeners = new Set();

// onUndoable subscribes fn({ method, hash, request, response, reviewed }) and
// returns an unsubscribe function. request and response are the unary messages
// (undefined for streaming calls), reviewed is the REVIEWED_TRAILER (undefined
// outside a review session).
export function onUndoable(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function reportUndoable(change) {
  for (const fn of listeners) fn(change);
}

// Pages with an undo of their own (the review page) hide the toast while they
// are open: suppressUndoToast returns the function that ends it.
// onUndoSuppressed subscribes fn, called when a page starts suppressing, and
// returns an unsubscribe function.
let suppressors = 0;
const suppressListeners = new Set();

export function suppressUndoToast() {
  suppressors++;
  for (const fn of suppressListeners) fn();
  let active = true;
  return () => {
    if (active) suppressors--;
    active = false;
  };
}

export function undoToastSuppressed() {
  return suppressors > 0;
}

export function onUndoSuppressed(fn) {
  suppressListeners.add(fn);
  return () => suppressListeners.delete(fn);
}

// REVIEW_SESSION is the `method` of the change the review page reports when it
// is left: everything in the visit's snapshot.
export const REVIEW_SESSION = "ReviewSession";

// bulkEditLabel names a BulkEditTransactions change: attaching or detaching a
// document (the transactions UI sends either alone) reads as such, anything
// else as "N transactions updated".
function bulkEditLabel(request) {
  const n = request?.fids?.length ?? 0;
  const ops = (request?.operations ?? []).map((o) => o.operation?.case);
  const many = n > 1 ? ` ${n} transactions` : "";
  if (ops.length > 0 && ops.every((c) => c === "attachDocument")) return `Document attached${many && ` to${many}`}`;
  if (ops.length > 0 && ops.every((c) => c === "detachDocument")) return `Document detached${many && ` from${many}`}`;
  return n === 1 ? "Transaction updated" : `${countLabel(n, "transaction")} updated`;
}

// uploadLabel names an UploadDocument change. Bytes already stored with
// attachFids only add links (floatd sends no trailer when nothing changed).
function uploadLabel(request, response) {
  if (!request?.attachFids?.length) return "Document uploaded";
  return response?.alreadyExisted ? "Document attached" : "Document uploaded and attached";
}

// undoLabel describes a change in its toast, e.g. "Transaction deleted".
export function undoLabel({ method, request, response, reviewed }) {
  switch (method) {
    case REVIEW_SESSION:
      return `${countLabel(reviewed, "transaction")} reviewed`;
    case "DeleteTransaction":
      return "Transaction deleted";
    case "UpdateTransaction":
      return "Transaction saved";
    case "BulkEditTransactions":
      return bulkEditLabel(request);
    case "BulkDeleteTransactions":
      return "Transactions deleted";
    case "ApplyRules":
      return "Rules applied";
    case "ImportTransactions":
    case "ImportStructuredTransactions":
      return "Transactions imported";
    case "DeleteRule":
      return "Rule deleted";
    case "DeleteTemplate":
      return "Template deleted";
    case "DeletePrice":
      return "Price deleted";
    case "DeleteAccountDeclaration":
      return "Account declaration deleted";
    case "SetAccountClosed":
      return request?.closed ? "Account closed" : "Account reopened";
    case "UpdateAccountMetadata": {
      const n = request?.updates?.length ?? 0;
      return n === 1 ? "Account type saved" : `${countLabel(n, "account type")} saved`;
    }
    case "RestoreSnapshot":
      return "Snapshot restored";
    case "UploadDocument":
      return uploadLabel(request, response);
    case "UpdateDocument":
      return "Document updated";
    case "DeleteDocument":
      return "Document deleted";
    default:
      return "Change saved";
  }
}
