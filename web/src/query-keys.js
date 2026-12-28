export const queryKeys = {
  accounts:             () => ["accounts"],
  balances:             (params) => ["balances", params],
  transactions:         (params) => ["transactions", params],
  accountRegister:      (params) => ["accountRegister", params],
  tags:                 () => ["tags"],
  lots:                 (query) => ["lots", query],
  prices:               () => ["prices"],
  priceUpdateSchedules: () => ["priceUpdateSchedules"],
  accountDeclarations:  () => ["accountDeclarations"],
  accountKinds:         () => ["accountKinds"],
  balanceAssertionStatus: () => ["balanceAssertionStatus"],
  unmatchedTransfers:   () => ["unmatchedTransfers"],
  snapshots:            () => ["snapshots"],
  snapshotDiff:         (hash) => ["snapshotDiff", hash],
  bankProfiles:         () => ["bankProfiles"],
  rules:                () => ["rules"],
  netWorthTimeseries:              (begin) => ["netWorthTimeseries", begin],
  netWorthBreakdown:    ({ begin, end, interval }) => ["netWorthBreakdown", begin, end, interval],
  creditUtilization:    () => ["creditUtilization"],
  incomeStatementTimeseries:       (begin, end) => ["incomeStatementTimeseries", begin, end],
  imports:              () => ["imports"],
  importedTransactions: (batchId) => ["importedTransactions", batchId],
  payees:               () => ["payees"],
  noPayeeTransactions:  () => ["noPayeeTransactions"],
  portfolioHoldings:    (accountPrefix = "") => ["portfolioHoldings", accountPrefix],
  portfolioTimeseries:  (accountPrefix = "", begin = "") => ["portfolioTimeseries", accountPrefix, begin],
  portfolioSettings:    () => ["portfolioSettings"],
  alphaVantageConfig:   () => ["alphaVantageConfig"],
  aiConfig:             () => ["aiConfig"],
  generalConfig:        () => ["generalConfig"],
  notificationConfig:   () => ["notificationConfig"],
  stripeConfig:         () => ["stripeConfig"],
  stripeLinkedAccounts: () => ["stripeLinkedAccounts"],
  templates:            () => ["templates"],
  unreviewedCount:      () => ["unreviewedCount"],
  newestUnreviewed:     (count) => ["newestUnreviewed", count],
  // Documents: ListDocuments results per filter set (all start with
  // "documents"), one document's metadata, and its bytes.
  documents:            (params) => ["documents", params],
  document:             (id) => ["document", id],
  documentContent:      (id) => ["documentContent", id],
};

// Every successful floatd write bumps its cache generation, so any ledger-derived
// query (balances, registers, payees, timeseries, portfolio, ...) may now be
// stale. Mirror that after a mutation: invalidate everything, so active queries
// refetch now and inactive ones refetch on their next mount. The one exception
// is a document's bytes: they never change for an ID (edits touch metadata
// only), so an open viewer doesn't download the file again after each write.
export function invalidateLedgerQueries(queryClient) {
  return queryClient.invalidateQueries({
    predicate: (query) => query.queryKey[0] !== "documentContent",
  });
}

// invalidateDocumentQueries is the refresh after any document change (upload,
// metadata edit, delete) and after attaching or detaching a document:
// documents carry their linked transactions and transactions carry their
// document IDs, so both sides (and anything else derived from the journal)
// are refetched. It is invalidateLedgerQueries under a name that says so.
export function invalidateDocumentQueries(queryClient) {
  return invalidateLedgerQueries(queryClient);
}
