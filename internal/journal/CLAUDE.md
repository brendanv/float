# internal/journal

Text-level journal file manipulation: month files, transaction append/update/delete, include directives, account declarations, commodity/price directives, tag/meta rewrites, migrations, and account renames. This package manipulates text and source locations; accounting validation belongs to hledger and txlock.

## Invariants

- Callers must wrap mutations in `txlock.Do()`.
- Transactions written by float use an 8-character transaction code (`(a1b2c3d4)`) minted by `MintFID()`.
- Hidden float metadata uses `float-*` tags; user-facing tag operations preserve these hidden tags.
- Formatting goes through hledger (`FormatViaHledger` / `BatchFormatViaHledger`) whenever new transaction text is produced.

## Transactions

- `MintFID()` — random 8-character lowercase hex code from UUID v4.
- `WriteTransaction(ctx, client, dataDir, input, src)` — unified writer. `src == nil` appends as new; non-nil replaces the block at `SourceLocation` and moves it if the date changes month. Stamps `float-updated-at`.
- `AppendTransaction(ctx, client, dataDir, tx)` — append-only path: ensure month file, update include, format via hledger, append.
- `DeleteTransaction(ctx, client, dataDir, fid)` — find by `code:<fid>` using hledger source positions and remove the text block.
- `BatchDeleteTransactions(ctx, client, fids, onProgress)` — grouped deletion for bulk delete; emits progress.
- `UpdateTransaction(ctx, client, dataDir, fid, description, newDate, comment, tags, postings, newStatus)` — replace editable transaction fields while preserving FID and hidden meta. A nil `comment` (`*string`) or nil `tags` keeps the existing value; non-nil (including `""`/empty map) replaces it. `freeTextComment` strips tags from the kept comment using hledger's tag syntax (value runs to the next comma), so a mixed line like `note, trip:paris` keeps `note` without writing the tag twice.
  It keeps the secondary date, and refuses with `ErrWouldLoseData` if the existing transaction has virtual (or marked) postings and one of `postings` leaves `Type` (or `Status`) empty.
- `UpdateTransactionDate(ctx, client, dataDir, fid, newDate)` — date-only update, including cross-month moves. The secondary date stays as it is.
- `UpdateTransactionStatus(ctx, client, dataDir, fid, newStatus)` — status marker update (`""`, `"Pending"`, `"Cleared"`).
- `ModifyTags(ctx, client, dataDir, fid, tags)` — replace user-visible tags while preserving hidden metadata and comments.
- `ModifyFloatMeta(ctx, client, dataDir, fid, meta)` — replace hidden metadata while preserving user tags and comments.
- `InputFromTransaction` / `HledgerTxnToInput` — convert parsed hledger transactions back into writable `TransactionInput`.
- `TxnFingerprint` — duplicate-detection fingerprint for imports.
- `ParseInputs(ctx, client, inputs)` — parse draft `TransactionInput`s through hledger in one call without writing anything; returns canonical `hledger.Transaction`s (inferred amounts filled in, placeholder FIDs). On failure, re-parses individually and returns `*InputError` with the offending index.

## Formatting Types

- `TransactionInput` — date, optional secondary date (`Date2`), status, payee/description/comment, tags, postings, import batch, and Stripe transaction ID.
- `PostingInput` — account, commodity/quantity, comment, optional cost, optional lot cost basis, optional simple balance assertion, `Type` (real, virtual, balanced virtual; when it is set, `Account` doesn't include the brackets) and the posting's own `Status` mark. Empty `Type`/`Status` means "not stated". No quantity means auto-balance: any commodity is ignored (a bare commodity would not parse).
- `CostInput` — unit or total cost annotations.
- `CostBasisInput` — hledger lot selector/cost basis, rendered as `{DATE, "LABEL", COST}` before any `@` cost; empty parts are omitted and an all-empty value renders nothing.
- `BalanceAssertionInput` — simple `=` balance assertion only.

## What a rewrite must keep

Every edit of an existing transaction goes hledger JSON → `InputFromTransaction` → `draftFormat`, so anything `TransactionInput` can't hold is silently dropped; `hledger check` doesn't notice (a balanced virtual posting written as a real one still balances). When adding a field to the input types, fill it in `InputFromTransaction` and extend `TestRewritePreservesTransaction` in `internal/server/ledger`. If an edit can't keep something, return `ErrWouldLoseData`.

A tag can occur more than once (`p:1, p:2`). `TransactionInput.Tags` has the last value, like the API; the private `repeatedTags` has them all. Change the tags of an existing transaction only through (`tags.go`):

- `AddTag` — sets a tag; for a repeated tag it adds the value instead.
- `RemoveTag` — removes all values.
- `ReplaceTags` — complete new set: a repeated tag stays whole if sent with its last value, goes if missing, and is refused (`ErrWouldLoseData`) with any other value.

`txnHeaderRe` accepts the date forms hledger does (`-`, `/`, `.`, no leading zeros, `=DATE2`), so every transaction with a fid can be edited or deleted, and `MigrateFIDs` gives such transactions a code.

## Lots

Round-tripping (`InputFromTransaction`, `HledgerTxnToInput`) copies `acostbasis` into `PostingInput.CostBasis` and skips postings hledger generated (`Posting.Generated()`, i.e. inferred capital-gain postings) so hledger re-infers them. On acquire postings the redundant `@` cost hledger reports alongside the basis is dropped, except a total `@@` cost: that is kept and the basis cost dropped instead, because hledger reports the per-unit basis rounded to 10 places and it would no longer balance. The web UI's `fieldsFromPosting` applies the same rule.

Accepted consequence: for a lotful commodity, a round-tripped disposal is written with the selector hledger inferred (e.g. `{2026-01-15, $50}`), which pins that lot. Formatting via `print --infer-costs` on a temp file without the commodity's `lots:` directive may also add a redundant `@ COST` to acquires; this is valid and leaves lots unchanged.

Balance assertions that are more complex than the simple `=` form are preserved by line-oriented rewrites but not represented in the public input type.

## Month Files / Includes

- `EnsureMonthFile(dataDir, year, month)` — creates `YYYY/MM.journal`; returns relative path and whether it was created.
- `UpdateMainIncludes(mainJournalPath, relPath)` — idempotently add an `include <relPath>` directive.

## Accounts / Commodities / Prices

- `ListAccountDeclarations`, `AppendAccountDeclaration`, `DeleteAccountDeclaration`, `RenameAccountDeclaration` — manage `accounts.journal` declaration lines. Rename replaces only the name, preserving same-line comments/tags. A declaration includes the indented comment lines directly under it (`editAccountDirectives`): hledger reads tags from those too, so they are parsed, edited in place, and deleted with it.
- `SetAccountClosed(dataDir, name, closed)` — add/remove the `float-closed:` tag in a declaration's same-line comment (preserving other tags such as `type:`). Closing an undeclared account appends a declaration; reopening an undeclared one is a no-op. `AccountDeclaration.Closed` reports the directly-set tag only (not inheritance).
- `SetAccountMetadata(dataDir, name, AccountMetadata)` — set, clear (`""`) or leave alone (nil) the `float-kind`, `float-liquid` and `float-credit-limit` tags; returns whether the file changed. Setting a tag on an undeclared account declares it. Rejects names and values that would end the directive or tag early (`ValidateAccountName`); whether a value makes sense is the caller's check. `AccountDeclaration` embeds `AccountMetadata` with the directly set values (nil = no tag, `""` = present but empty, which in hledger blocks inheritance); `internal/accountkind` resolves what applies.
- `setDirectiveTag` — the one tag editor for declarations: replaces a tag where it is or appends it to the same-line comment, keeping other text. Tag syntax follows hledger: a comma ends a value, and only the first `name:` in a comma-separated part is a tag. A `;` after a single space belongs to the account name.
- `EnsureAccountsFile`, `EnsureAccountsInclude` — startup bootstrap for account declarations.
- `RenameAccountInJournalFiles(dataDir, oldName, newName)` — line-oriented posting account rename across journal files. Parses the posting's account field like hledger: optional `*`/`!` status, optional `()`/`[]` virtual brackets, and a name that may contain single spaces and ends at two or more blanks (spaces/tabs) or end of line; everything else on the line is preserved byte-for-byte. Declaration parsing (`accountDeclRe`) uses the same name rule.
- `RenameAccountName(name, oldName, newName)` — the shared exact-or-`old:`-sub-account rename rule, also used by the handler for rules/templates/config references.
- `EnsureCommodityDirective(dataDir, code)` — ensure a `commodity` directive exists.
- `ListPrices`, `AppendPrice`, `DeletePrice` — manage `prices.journal` `P` directives with generated PIDs and an include in `main.journal`.

## Migrations

- `MigrateFIDs(dataDir)` — converts legacy `; fid:` tags to code fields and mints codes for untagged transactions; safe to rerun.
- `MigrateStripeTxnTag(ctx, client, dataDir)` — moves legacy `stripe-txn` tags into hidden `float-stripe-txn` metadata.

## Low-Level Replacement Helpers

`BatchReplaceTransactions` and internal delete/replace helpers operate on line numbers from hledger source positions. Use them only after hledger has identified source locations; do not infer transaction boundaries manually for accounting decisions.
