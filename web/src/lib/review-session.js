// A visit to the review page. While one is open the client sends its id with
// every call, and floatd puts the writes that carry the same id in a single
// snapshot (see internal/server/ledger/review_session.go).

export const REVIEW_SESSION_HEADER = "float-review-session";

let current = null;

// startReviewSession opens a session and returns the function that ends it.
export function startReviewSession() {
  // Not crypto.randomUUID: it is missing when floatd is served over plain HTTP.
  const id = Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(16).padStart(8, "0")).join("");
  current = id;
  return () => {
    if (current === id) current = null;
  };
}

export const reviewSession = () => current;
