// A visit to the review page. While one is open the client sends its id with
// every call, and floatd puts the writes that carry the same id in a single
// snapshot (see internal/server/ledger/review_session.go).

import { randomId } from "./random-id.js";

export const REVIEW_SESSION_HEADER = "float-review-session";

let current = null;

// startReviewSession opens a session and returns the function that ends it.
export function startReviewSession() {
  const id = randomId();
  current = id;
  return () => {
    if (current === id) current = null;
  };
}

export const reviewSession = () => current;
