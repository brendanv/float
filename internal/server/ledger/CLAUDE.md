# internal/server/ledger

ConnectRPC handler implementing `LedgerService`. This is the main application service used by the web UI.

## Handler

`Handler` holds references to the hledger client, txlock, data directory, config path, generation cache, a recently-used-accounts LRU, gitsnap repo, in-memory config, and log broadcaster. Construct it with `NewHandler(...)` from `cmd/floatd`.

RPCs are grouped by feature area, one file each: `handler.go` (the `Handler` type, constructor, config load/save, `RunHledgerQuery`), `handler_cache.go` (cache keys and `cached*`/`filtered*` helpers), `handler_convert.go` (shared `toProto*` conversions), and `handler_<area>.go` for `queries`, `transactions` (incl. bulk edit/delete), `timeseries`, `net_worth_breakdown`, `credit_utilization`, `portfolio`, `accounts`, `account_metadata`, `prices`, `snapshots`, `bank_profiles`, `imports`, `structured_import`, `rules`, `templates`, `documents` (plus `document_links` for the shared link helpers), `transfers`, `ai`, `suggest_categories`, `general_config` and `logs`; Stripe lives in `stripe*.go`, the background loop in `daily_update.go` and automatic price updates in `price_update.go`. Tests mirror the same split (`handler_<area>_test.go`), with shared fixtures and handler constructors in `handler_test.go`.

All accounting queries delegate to `internal/hledger`. All journal/config/rules/import mutations must run in `lock.Do(ctx, "message", fn)` unless they are purely read-only.

**Publish in-memory state only after the write commits.** `h.cfg` (and any other in-memory mirror of data-dir files) must change only once the txlock call has succeeded. `Do`/`DoWith` run `hledger check` *after* `fn` returns and revert the files (config.toml included) on failure, but cannot revert memory, so never call `h.cfg.Store` inside a `Do`/`DoWith` callback. Use `lock.DoWithPublish` / `lock.DoConfigPublish` and end `fn` with `return h.saveCfg(&newCfg)`: `saveCfg` writes config.toml and returns a publish func that txlock runs after validation succeeds, still under the mutex (storing after the lock call returns would let a concurrent writer read the stale config as its base and clobber the update). Read the base config with `h.loadCfg()` inside `fn`. Existing `DoConfig` callbacks that `Store` as their last step are safe only because `DoConfig` has no post-`fn` failure path.

## Cache Keys

Cached query helpers produce deterministic namespaced keys. Query tokens are sorted before joining, so `[]string{"b", "a"}` and `[]string{"a", "b"}` share entries.

Current cached families include:

- `transactions:<sorted-query>`
- `balances:<depth>:<sorted-query>` (`balancestree:…` for `--tree` reports)
- `balancesvalued:<valueSpec>:<depth>:<sorted-query>` (`balancesvaluedtree:…` for `--tree` reports)
- `lots:<sorted-query>` (not warmed)
- `aregister:<account>:<sorted-query>`
- `accounts`, `closedaccounts`, `tags`, `payees`
- `categorizehistory` (the `categorize.History` index of reviewed transactions; not warmed)
- `networth:<begin>:<end>`
- `networthbreakdown:<interval>:<begin>:<end>` (interval `day`, `week` or `month`)
- `incomestmt:<begin>:<end>`
- `portfolio:<accounts>:<begin>` and `portfoliocost:<accounts>:<begin>`

Pagination (`limit`/`offset`) is applied after loading/caching the full hledger result.

## Proactive Warming (`warm.go`)

`Handler.WarmEntries()` returns the fixed, priority-ordered `[]warm.Entry` that `cmd/floatd` feeds to an `internal/warm.Warmer`: `transactions:(nil)`, `accounts`/`closedaccounts`/`tags`/`payees`, `balances:0:(nil)`, `balancesvalued:now,USD` at depth 0 and 1 (plus depth 1 with `openAssetLiabilityQuery`, the web UI's net-worth summary on Overview and Trends, and the `--tree` report with the same query, the home page account list), full-history `networth`/`incomestmt`, full-history monthly `networthbreakdown`, plus one `aregister:<account>:(nil)` entry per account in `recentAccounts` — a small in-memory LRU (`recentAccountsCap` = 20) updated by every `GetAccountRegister` call. `WarmEntries` is called fresh at the start of each warm pass (not cached), so the LRU-derived entries reflect the latest accounts touched. Returns `nil` when `h.cache == nil`. Daily and weekly breakdowns are not warmed: the server doesn't know which range a client will ask for, and those that end today have a new key every day, so they are loaded on demand (two hledger reports, about 0.7s on 15k transactions).

## Filtering in Go (`internal/txfilter`)

`ListTransactions`, `GetImportedTransactions`, `ListImports`, and `GetAccountRegister` prefer serving a query from a single canonical unfiltered fetch — `transactions:(nil)` / `aregister:<account>:(nil)` — filtered in Go, instead of a query-keyed hledger invocation. `filteredTransactions`/`filteredAregister` call `txfilter.Parse(query)` first: if every token is within its supported vocabulary (`date`, `acct`, `tag`, `payee`, `desc`, `status`, `code`, and `not:` negations), they load the unfiltered fetch and filter in memory; otherwise they fall back to a dedicated cached hledger query exactly as before. `internal/txfilter` has table-driven tests that run real hledger over fixtures and assert equivalence — extend those fixtures/cases rather than hand-verifying new token behavior.

`hledger areg`'s `date:` filtering matches on ANY posting's effective date (including posting-date overrides on legs other than the focused account), which differs from `print`'s transaction-date-only semantics that `txfilter`'s date predicate assumes. Rather than reimplement areg's exact rule, `filteredAregister` falls back to `cachedAregister` (a real hledger `areg` query) whenever the query contains a `date:`/`not:date:` token, keeping the Go path for the tag/status/payee/desc filters it was built for.

`GetPortfolioHoldings` and `GetPortfolioTimeseries` fetch the unfiltered `balances:0:(nil)`/`transactions:(nil)` datasets and filter by `AccountPrefix` in Go (`accountMatchesPrefix`/`transactionTouchesPrefix`) — this is a plain account-name-prefix match, not hledger's general regex matching, and is fine because `AccountPrefix` is always a literal prefix from the UI, not accounting logic.

`GetNetWorthTimeseries`, `GetIncomeStatementTimeseries` and monthly `GetNetWorthBreakdown` serve a sliceable range (`canSliceTimeseries`: each bound `""` or a valid first-of-month date, and `begin < end` when both are set) by fetching the full-history timeseries once and reshaping it in Go (`sliceBalanceSheetTimeseries`/`sliceIncomeStatementTimeseries`/`sliceNetWorthBreakdown`). Anything else goes straight to hledger: a non-month-aligned bound makes `bs`/`is --monthly` emit a partial period anchored to that exact date, and an empty/inverted range yields a dateless period. The slice reproduces hledger's ranged output exactly (`TestTimeseriesSliceMatchesHledger` runs real hledger for every begin/end shape and compares, `TestNetWorthBreakdownSliceMatchesHledger` does for the breakdown; extend them rather than hand-verifying):

- Periods (`slicedMonths`): a missing begin defaults to the first full-history period and a missing end to the month after the last (the journal span, which for `bs --value` includes price directives; both fetches use identical flags). If that span is empty — begin-only at/after the last period, end-only at/before the first, or an empty journal — hledger emits a single period at the given bound.
- `bs --historical` values are cumulative regardless of begin, so each month takes the latest full-history period at or before it: zero before the ledger's first period, carried forward after its last (`periodSources` with `carry`). Breakdown rows that are zero throughout the range are dropped.
- `is` months absent from the full history are empty (no flow). Row totals (`ISRow.TotalAmounts`) are recomputed over the sliced periods (`sumAmounts`) and rows with no activity in range are dropped. hledger's `--tree` elides a parent with no own postings and a single active child branch, which the full-history rows can't decide; when any sliced parent row has exactly one active child branch (`ambiguousTreeElision`), `sliceIncomeStatementTimeseries` returns `ok=false` and the handler queries hledger for that range directly.

## RPC Categories

**Cached queries:** `ListTransactions`, `GetBalances`, `GetAccountRegister`, `ListLots`, `ListAccounts`, `ListTags`, `ListPayees`, `GetNetWorthTimeseries`, `GetNetWorthBreakdown`, `GetCreditUtilization`, `GetIncomeStatementTimeseries`, `SuggestCategories` (transactions, accounts and history index; model answers separately, see AI), portfolio timeseries helpers.

**Read/query helpers with limited or no cache:** `GetPortfolioHoldings` (uses balances plus `prices.journal`), `GetBalanceAssertionStatus`, `FindUnmatchedTransfers`, `ListPrices`, `ListAccountDeclarations`, `ListAccountKinds`, `ListSnapshots`, `GetSnapshotDiff`, `ListBankProfiles`, `GetBankProfileContent`, `PreviewImport`, `ImportStructuredTransactions` with `dry_run`, `GetImportedTransactions`, `ListImports`, `GetImportFile`, `ListRules`, `PreviewApplyRules`, `ListDocuments`/`GetDocument`/`GetDocumentContent` (link state from the cached `transactions:(nil)`), settings reads, `RunHledgerQuery`, `ExportJournal`, and `StreamLogs`.

**Mutations through txlock:** transaction add/update/delete/status/date/tag changes, bulk edit/delete, price add/delete/backfill, account declaration CRUD/rename, account metadata, snapshot restore, bank profile CRUD, CSV import, structured import, rule CRUD/apply, template CRUD, document upload/update/delete, Alpha Vantage/AI/Stripe/timezone settings, and Stripe link/unlink/import metadata writes.

**Streaming RPCs:** `ImportTransactions`, `BulkDeleteTransactions`, `ApplyRules`, `ImportStripeTransactions`, `ImportAllStripeTransactions`, `RefreshStripeAccount`, `RefreshAllStripeAccounts`, and `StreamLogs`.

## Feature Areas

### Transactions / Bulk Editing

Transaction writes convert proto input into `journal.TransactionInput`, call journal text helpers under txlock, then re-read via hledger before returning. `UpdateTransaction` keeps the existing comment/tags when `comment`/`tags` are empty (proto3 can't distinguish unset from empty) unless `replace_comment`/`replace_tags` is set; postings are replaced wholesale, including their comments and balance assertions (all four forms are exposed: `inclusive`/`total` select `=*`/`==`/`==*`; omitting an assertion removes it). Edits that would drop something from the journal (`journal.ErrWouldLoseData`) are refused with FailedPrecondition: `UpdateTransaction` needs `type` on every posting if the transaction has virtual ones and `status` on every posting if any has its own mark, and `UpdateTransaction`/`ModifyTags` can't change the value of a repeated tag. Responses set `Posting.type`/`status` on exactly those transactions (`addPostingTypesAndStatuses`), so sending postings back unchanged always works. Convert client postings with `protoToJournalPostings`. `AddTransaction` writes `Cleared` unless the optional `status` is set. Bulk edit supports mark reviewed/unreviewed, add/remove tag, set/clear payee, update unknown account, set_category_account (changes only the account of the posting `rules.CategoryPostingIndex` picks, not the status; one split or transfer fails the whole edit with FailedPrecondition; sent with mark_reviewed it approves a transaction in one snapshot, and the same pair with the old account and `reviewed: false` takes that back), attach_document/detach_document (`float-docs` links; attaching requires the document to exist, checked inside the lock), and delete. It rewrites transactions through `rewriteTransactions` (`handler_document_links.go`), the shared in-place edit core also used by the document link helpers: one hledger `code:` lookup, edit a copy of each input, stamp `float-updated-at` on changed transactions (as `journal.WriteTransaction` does), one batch format through hledger, one replace per file. Bulk delete streams progress.

### Prices / Portfolio / Alpha Vantage

`ListPrices` reads `prices.journal`. `BackfillPrices` uses `internal/alphavantage`, skips already-present commodity/date prices, and writes new price directives inside txlock. The web UI backfills one commodity per call and sends the same `Float-Backfill-Run: <id>` header on all of a run's calls; `backfill_run.go` puts them in one `txlock.Group`, so a run makes a single snapshot, "backfill prices: N commodities <start> to <end>" (a lone write keeps its own message). Portfolio holdings aggregate raw commodity balances by account/symbol, use latest price directives for value/allocation, and derive cost basis from hledger cost annotations.

**Automatic updates** (`price_update.go`): `SetPriceUpdateSchedule` stores a per-commodity interval in `alpha_vantage.price_updates` (UNSPECIFIED removes it), `ListPriceUpdateSchedules` reads them. `maybeUpdatePrices` fetches one quote for each scheduled commodity whose newest price in `prices.journal` (however it got there) is at least the interval old, at most once per 23h per commodity (`last_checked_at`), so weekends and unknown symbols don't use up the free tier's 25 requests a day. Requests are 12s apart, oldest price first. `ErrNoQuote` counts as checked; any other fetch error ends the run and leaves the remaining commodities due at the next tick. New prices and `last_checked_at` are written in one `DoWithPublish` (`DoConfigPublish` when there are no new prices).

### Accounts and Assertions

Account declarations are managed in `accounts.journal`. `RenameAccount` renames the account and its sub-accounts (exact name or `old:` prefix, via `journal.RenameAccountName`) in declarations, posting lines, and float's own references to it — rule `account`/`match_account` in `rules.json`, template posting accounts in `templates.json`, and Stripe linked accounts' `hledger_account`, `portfolio.excluded_account_prefixes` and the effective `transfers.account` (so renaming the default `equity:transfers` writes the new name) in `config.toml` — all in one `DoWith` declaring those three files, so a failed `hledger check` reverts everything. The new in-memory config is published only after the lock succeeds (`CompareAndSwap` against the config it was derived from; if another config writer slipped in between, the config rename is re-applied under `DoConfig`). `GetBalanceAssertionStatus` ranks asset/liability accounts by transactions since their last balance assertion, skipping closed accounts.

`FindUnmatchedTransfers` (`handler_transfers.go`) is read-only: it runs `internal/transfers.FindUnmatched` over the cached `transactions:(nil)` fetch with the configured clearing account (`transfers.account`, default `equity:transfers`), the default 5-day window and today in the config timezone. Matching is scoped to routes (the clearing account's direct children, e.g. `equity:transfers:Schwab-Amex`); each unmatched side carries its route and the accounts its other side was expected on. `from_date` only filters the results; matching always uses all history. Results are newest first.

Closed accounts: `SetAccountClosed` toggles the `float-closed` tag on the account directive (float-only metadata; hledger reports are unaffected). `ListAccounts` sets `Account.closed` from `cachedClosedAccounts` (hledger `accounts tag:float-closed`, so sub-accounts inherit), and `ListAccountDeclarations` reports the directly-set flag. The web UI hides closed accounts from account pickers (`filterAndSortAccountNames`, opt back in with `includeClosed`) and the home account list, and computes home totals with `not:tag:float-closed`.

Account types (`handler_account_metadata.go`): "kind" in code (`Account.type` is hledger's type letter), "Account type" in the UI. `internal/accountkind` holds the fixed catalog and resolves inherited values; its test compares the resolver with `hledger bal --pivot`. `ListAccounts` reports what applies to each account, `ListAccountDeclarations` only what is set on the declaration. `UpdateAccountMetadata` writes a batch in one `lock.Do`:

- An unset field is unchanged, an empty one is cleared. Setting a kind without `liquidity` also writes the kind's default `float-liquid` (hledger totals liquid accounts by that tag); clearing a kind without it clears `float-liquid` too. The credit limit is never touched implicitly.
- Kind, amount and account-name syntax are checked before the lock. Whether a kind, liquidity or limit fits the account is checked inside it against `hledger accounts --types`, after the write so an account the update declares has a type as well; a mismatch is InvalidArgument and reverts the whole batch. Clearing is allowed on any account.
- A batch that changes nothing makes no snapshot.

### Net Worth Breakdown and Credit Utilization

`GetNetWorthBreakdown` (`handler_net_worth_breakdown.go`) converts `hledger.NetWorthBreakdown`: rows per kind and section (catalog order, then hand-edited values, then `""` for no kind), section totals, net worth and liquid net worth, each with one entry per period. Liabilities are positive amounts owed, as in `GetNetWorthTimeseries`. `as_of_date` is hledger's exclusive period end minus a day. `has_liquid_accounts` separates "nothing is liquid" from a zero. Closed accounts are included because their history belongs to past net worth.

To bound the work it rejects (InvalidArgument) more than 400 daily or weekly periods or 1200 monthly ones. Daily and weekly need both bounds, since an open one would follow the journal's own span. For months an open bound is allowed; the other is then measured against today.

`GetCreditUtilization` (`handler_credit_utilization.go`) picks the accounts in Go: open accounts of type L whose nearest limit parses. `tag:float-credit-limit` would also match an empty or unparsable limit and count its balance as used against no limit. It then asks hledger for exactly those accounts (`acct:^(…)$`) through `cachedBalancesValued`, so the used total and valuation are hledger's; only the sign is flipped. Limits are metadata, added exactly by `accountkind.SumLimits`. There is one entry, and one report valued in that commodity, per commodity that limits are set in, so currencies are never mixed. A limit counts once, on the account that sets it (`Metadata.CreditLimitAccount`), and covers its sub-accounts except those with their own.

Both are MCP tools (`get_net_worth_breakdown`, `get_credit_utilization`); `internal/server/mcpserver/CLAUDE.md` says why.

### Imports and Bank Profiles

Bank profiles live in config and point to hledger CSV rules files under the data directory. CSV preview runs `hledger print --rules-file`, applies float categorization rules, marks duplicates by fingerprint, and returns import candidates. Imports write selected candidates, assign an import batch ID and stream progress. The source CSV is stored as a `text/csv` document (`documents.PutImportCSV`: ID minted before the lock so documents.json and the blob are declared in the `DoWith`; identical bytes reuse the existing document) and each written transaction gets its `float-docs` link in `FloatMeta` before `AppendTransaction`, so no rewrite is needed; nothing is stored when every candidate was a duplicate. Undo reverts the document with the transactions (both paths are gitsnap-tracked).

`importDocuments` resolves a batch's CSV document: the one whose `import_batch_id` is the batch, else a `text/csv` document with an `import_batch_id` linked from any of the batch's transactions (a plain CSV a user uploaded and attached has no `import_batch_id`, so it is never taken for the batch's file; a re-import of identical bytes links the first batch's document), lowest ID first. `ListImports` sets `ImportSummary.document_id` from it. `GetImportFile` returns that document's bytes, filename and `document_id`, else falls back to a not-yet-migrated legacy `uploads/<batch>.csv` (`documents.LegacyUploadPath`, InvalidArgument on traversal; empty `document_id`), else NotFound. Legacy uploads are migrated at floatd startup (`documents.PlanUploadsMigration`).

`ImportStructuredTransactions` (`handler_structured_import.go`) is the unary, CSV-free equivalent for scripts and agents. It validates each `StructuredTransaction` in Go, optionally applies float rules (matched on the bare description; an explicit payee/tag/status on the input wins over the rule's), then parses the whole batch through hledger with `journal.ParseInputs` — validation plus the canonical form used for fingerprints and the returned candidates. `dry_run` stops there (duplicates flagged from the cache). Otherwise, inside one `lock.Do`, it re-fingerprints against the on-disk journal, skips duplicates unless `include_duplicates`, and appends the rest with hidden `float-import` (batch ID `<source>/<date>-<fid>`) and `float-import-source` metadata. An optional `document_id` must name an existing document (checked on dry runs too, and again inside the lock); each written transaction gets `float-docs:<id>`, and only candidates that are (or would be) written show it in `document_ids`. Default status is Unmarked. `ListImports` reports `float-import-source` as `ImportSummary.source` when present, else `stripe`/`csv` by batch ID. No CSV document is created, so `GetImportFile` returns NotFound for these batches (a `document_id` that is a plain uploaded CSV has no `import_batch_id`, so it doesn't count).

### Documents (`handler_documents.go`, `handler_document_links.go`)

Uploaded files (statements, receipts, ...) stored by `internal/documents`: metadata in `documents.json`, bytes in `documents/<id><ext>`. A transaction links to documents with the hidden `float-docs` tag (space-separated IDs); a document's `linked_fids` are computed by `documentLinks` over the cached `transactions:(nil)` fetch, so there is no reverse index. Every client-supplied ID goes through `documents.ValidID` first (InvalidArgument), unknown documents are NotFound.

- `UploadDocument` checks size (`documents.MaxSize`) and type (`documents.Sniff`, never the client's claim) before the lock, mints the ID from a pre-lock read (the blob path must be declared up front) and re-checks it inside. Identical bytes (sha256) return the existing document with `already_existed` and ignore the request's metadata. Without `attach_fids` it runs under `DoConfig` (a dedupe hit writes nothing); with them, under `DoWith` declaring documents.json and the blob, linking first so an unknown fid (NotFound) or a failed `hledger check` leaves no blob or metadata behind.
- `ListDocuments` filters in Go (all labels, link state, inclusive dates on the document date falling back to the upload date in the config timezone, case-insensitive search of filename/title/notes) and sorts newest first (date, then upload time, then ID); `total` counts before paging.
- `UpdateDocument` edits title/date/notes (proto3 `optional`: nil = unchanged, `""` clears) and labels under `DoConfig`; a no-op writes nothing.
- `DeleteDocument` reads the links from hledger inside the lock: linked without `unlink` is FailedPrecondition listing the fids; with `unlink` it runs under `DoWith` and detaches every link before removing the blob and entry. The file stays in git history.
- `attachDocument`/`detachDocument` (call inside txlock) apply `documents.AddLink`/`RemoveLink` to a copy of each fid's current `FloatMeta` via `rewriteTransactions` (other `float-*` meta untouched) and rewrite only the transactions that changed; they return the changed fids, sorted. An unknown fid wraps `journal.ErrNotFound` and writes nothing.
- `documentErr` is the one error mapper for document failures (also used by bulk edit and structured import): Connect errors pass through, unknown documents/fids are NotFound, invalid IDs InvalidArgument, the rest Internal.

### Categorization Rules

Rules are stored in `rules.json` and handled through `internal/rules`. Add/update/delete mutate `rules.json` under txlock. Preview/apply can target rule IDs and optional hledger query tokens; apply streams progress.

### Stripe Financial Connections

Stripe handlers live in `stripe.go` and read credentials from environment variables (`STRIPE_SECRET_KEY`, `STRIPE_PUBLISHABLE_KEY`). Customer ID, linked accounts, daily auto-import toggle, and timestamps are stored in config.

Fetch RPCs only list already-available settled transactions and hide duplicates by hidden `float-stripe-txn` metadata. Each linked account may have an `import_from` cutoff (YYYY-MM-DD, set via `CompleteStripeLinking` or `SetStripeAccountImportFrom`); `stripeTxnImportable` drops transactions dated before it (transacted_at in the config timezone) from fetch, both import RPCs and daily auto-import. It exists for relinked accounts: Stripe gives a relinked account new transaction IDs, so ID dedup alone would offer the whole history again. `CompleteStripeLinking` with an empty `import_from` keeps an existing cutoff. Refresh RPCs kick off/poll Stripe refreshes and stream progress/results, honoring Stripe's per-account throttle. Import RPCs re-read existing Stripe IDs inside txlock to prevent double writes during races with auto-import.

Shared plumbing: `stripePrereqs` (config + `STRIPE_SECRET_KEY` FailedPrecondition checks), `loadStripeImportState` (imported Stripe IDs + rules), `stripeCandidates` (both fetch RPCs), `addImportedStripeTxnIDs` (the in-lock re-read), `appendStripeTxn` (rule application + append) and `withLastFetchedAt`. `ImportStripeTransactions` and `ImportAllStripeTransactions` validate their requests (unlinked account → NotFound) and hand one or more account selections to `runStripeImport`, which lists each account once outside the lock, writes everything as one import batch, stamps `LastFetchedAt` on every selected account and returns the batch ID. Daily auto-import uses the same helpers.

### Daily Update (`daily_update.go`)

`StartDailyUpdate` runs in the server context: 30s after startup and then hourly it runs the Stripe auto-import and the price update. Each decides for itself whether it is enabled and due, so prices update without Stripe.

**Stripe auto-import** (`stripe_auto_import.go`): when enabled in config, it refreshes or lists accounts according to Stripe throttles, imports new settled transactions, and updates `LastDailyImportAt`.

### AI

AI handlers use `internal/ai` and OpenRouter via `OPENROUTER_API_KEY`. They can suggest rules for transactions, flag existing rules that are duplicates/contradictions/combinable (`FindRuleIssues`, read-only — it does not modify rules), translate natural language into hledger query tokens, and answer questions by running hledger and summarizing the output. Model/prompt config is persisted in `config.toml`.

`SuggestCategories` (`handler_suggest_categories.go`, read-only) ranks category accounts for 1–25 fids with `internal/categorize`, which owns the tiers, thresholds and `confident`; the handler only loads data once per request, fans out (at most 4 at once, 10s of model time each) and converts. An unknown fid, a split or a failed model call is reported in that transaction's `unavailable`, never as a request error.

- The model is asked only if `OPENROUTER_API_KEY` and `[ai] decision_model` (`SetAIDecisionModel`, empty = off by default) are both set; otherwise rules and history still answer and nothing is sent. What is sent is described in `internal/categorize/CLAUDE.md` and to the user in Settings › AI; keep the two in step.
- Model answers live in `Handler.modelAnswers` (a bounded `categorize.AnswerCache`), not `h.cache`: every approval bumps the generation, which would re-ask for all remaining transactions.
- Failures are logged at Warn with the fid only, never the transaction.
- It is not an MCP tool: an agent can judge categories itself from `list_transactions`.

### Snapshots

`RestoreSnapshot` defaults to a forward restore: the data directory is set back to the snapshot's tracked files and txlock commits that as a new snapshot (`restore snapshot <hash8> ("<message>")`), so later snapshots stay in history and the restore can itself be restored away. `hard_reset` instead discards the later snapshots, but only after `hledger check` has passed on the restored files. See `internal/gitsnap/CLAUDE.md` for the mechanics.

### Undo (`handler_undo.go`)

`NewUndoInterceptor` (registered by `cmd/floatd`) wraps the procedures in `undoableProcedures` — single-transaction delete/update, bulk edit/delete, apply rules, CSV and structured import, rule/template/price/account-declaration delete, close/reopen, account metadata, forward restore, document upload/update/delete — with a `txlock.Receipt` and, when the call made one undoable write, sets the `Float-Snapshot` response trailer (trailers, so server-streaming RPCs work too). Keep the list in sync with the `UndoSnapshotRequest` proto comment and the web's `undoLabel`. Writes that also touch `config.toml` (rename, Stripe, settings) never get the trailer because git can't restore that file.

`UndoSnapshot(hash)` plans with `gitsnap.PlanUndo` and applies under `lock.DoWith` (plan paths declared, `hledger check`, file-for-file revert on failure). It commits `undo: <message>` (undoing an undo commits `redo: …`) and returns that snapshot, so the client can offer Redo. If `hash` is no longer the newest snapshot — any other write landed, undoable or not — it returns `FailedPrecondition` and changes nothing; older history is for `RestoreSnapshot`.

Review sessions (`review_session.go`): the web UI's review page sends a `Float-Review-Session: <id>` header, and the undo interceptor puts `BulkEditTransactions`, `UpdateTransaction` and `UploadDocument` calls with the same id in one `txlock.Group`, so a visit makes a single snapshot, "review N transactions" (a lone write keeps its own message). Each write replaces the snapshot, so only the newest `Float-Snapshot` hash can be undone, and that undoes the whole visit; the `Float-Reviewed-Transactions` trailer says how many transactions it covers. `DeleteTransaction` is left out on purpose: the page can't undo a delete, so it gets a snapshot that can be restored on its own, and the session continues in a new one.

### Settings / Logs / Debug

Settings handlers manage Alpha Vantage API key, AI model/prompt, Stripe customer/daily import config, ntfy notifications (`handler_notifications.go`: the access token is write-only, and is dropped when the server URL changes without a new one), and timezone. `RunHledgerQuery` runs a constrained raw hledger command with `-f <journal>` automatically prepended. `ExportJournal` runs `hledger print -f <journal>` and returns the flattened journal (all includes inlined) as bytes plus a suggested filename, for a one-file download of the entire ledger. `StreamLogs` streams broadcast slog entries filtered by minimum level.

## Adding a New RPC

1. Add the method/messages to `proto/float/v1/ledger.proto` and run `mise run proto-gen`.
2. Implement the method on `*Handler` in a focused file in this package.
3. For query RPCs, add deterministic cache keys and `cached*` helpers when useful.
4. For mutation RPCs, wrap writes in `lock.Do(ctx, "description", fn)` and re-check race-prone state inside the lock.
5. Update the web client and this documentation when adding user-visible behavior.
