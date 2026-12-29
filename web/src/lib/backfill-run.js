// The BackfillPrices calls of one run (one per commodity) carry the same id in
// this header, and floatd puts their writes in a single snapshot (see
// internal/server/ledger/backfill_run.go).
export const BACKFILL_RUN_HEADER = "float-backfill-run";
