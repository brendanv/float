# Plan: Account types and a net worth breakdown

## Goal

Classify asset and liability accounts (cash, retirement, real estate, mortgage,
...), mark which are liquid, record credit limits, and use that on
Reports › Net worth to show:

- tiles with sparklines: assets, liabilities, liquid net worth, debt to assets
- assets over time, stacked by type
- "Where your assets are" / "What you owe": share, balance and change per type
- credit utilization
- liquid net worth over time

## Approach

Store the metadata as hidden tags on `account` directives (like `float-closed`)
and let hledger group by them with `--pivot`. No balances are summed in Go or JS.

```journal
account assets:bank            ; float-kind: cash, float-liquid: yes
account assets:bank:5yr-cd     ; float-liquid: no
account assets:house           ; float-kind: real-estate, float-liquid: no
account liabilities:amex       ; float-kind: credit-card, float-liquid: yes, float-credit-limit: 15000 USD
```

Why tags and not `config.toml` or a new JSON file: hledger can report on them,
sub-accounts inherit them, renames keep them, and undo works (git can't restore
`config.toml`).

### Checked against hledger 2.0

- `bs --pivot float-kind` keeps the Assets/Liabilities sections (they come from
  hledger's own account type) with one row per kind. Totals and net are identical
  to today's unpivoted report. Accounts without a kind land in a row named `""`.
- Inheritance is per tag and the nearest ancestor wins: above, `5yr-cd` is
  `cash` but not liquid.
- **Don't select by tag value.** `tag:float-liquid=^yes$` also matches accounts
  that inherit `yes` but override it with `no`, so it would count the CD as
  liquid. Pivot, then read the row.
- A transaction- or posting-level `float-kind` tag can affect the pivot. The API
  never writes one, so this only matters for hand-edited journals.
- About 0.6-0.75s per report on a synthetic 15k-transaction, 8-year journal,
  whether monthly, weekly or daily. About 0.5s of that is parsing the journal.
- A period that starts before `end` but finishes after it is extended, not cut:
  monthly to 2026-12-29 reports through Dec 31. Weekly periods count from `begin`.

## Data model

| Tag | Values | Notes |
|---|---|---|
| `float-kind` | slug from the catalog | Unknown slugs from hand edits still display, using the slug as the label |
| `float-liquid` | `yes` / `no` | Missing = not liquid. Written explicitly when a kind is set, using the kind's default, so hledger can total it |
| `float-credit-limit` | `15000 USD` | Liability accounts only. No thousands separators (a comma ends a tag value) |

Kinds (default liquid in **bold**):

- Assets: **`cash`**, **`investments`**, `retirement`, `real-estate`, `vehicle`, `other-asset`
- Liabilities: **`credit-card`**, `mortgage`, `auto-loan`, `student-loan`, `other-debt`

It is called `kind` in code because `Account.type` is already hledger's type
letter. The UI says "Account type".

## Phase 1: metadata

**`internal/journal/accounts.go`**
- Generalize `setClosedTag` into `setDirectiveTag(line, tag, value)`, keeping
  other comment text and tags.
- `AccountDeclaration` gains `Kind`, `Liquid` and `CreditLimit` (directly set values).
- `SetAccountMetadata` declares the account if needed, as `SetAccountClosed` does.

**`internal/accountkind`** (new): the catalog (slug, label, section, default
liquid) and nearest-ancestor resolution of effective values. A test compares the
resolver with `bal --pivot acct:float-kind:float-liquid` on real hledger.

**Proto**
- `Account`: effective `kind`, `liquid`, `credit_limit`.
- `AccountDeclaration`: the directly set values, so the UI can tell inherited from set.
- `ListAccountKinds`: the catalog, so labels and defaults aren't duplicated in JS.
- `UpdateAccountMetadata(repeated AccountMetadataUpdate)`: optional fields, unset =
  unchanged, empty = clear. Batched so first-time setup is one snapshot and one
  undo. Rejects a kind from the wrong section and a limit on a non-liability.
  Add it to `undoableProcedures`, the `UndoSnapshotRequest` comment and `undoLabel`.

**Accounts page**
- Row chip with the type (faint when inherited) and an edit dialog: type, liquid,
  credit limit (credit cards).
- "Set account types" dialog listing unclassified asset/liability accounts, with
  types suggested from account names. Nothing is saved until the user confirms.

## Phase 2: reports

**`internal/hledger`**: `NetWorthBreakdown(begin, end, interval)` runs two reports,
both with `--historical --layout=bare --infer-market-prices --value=end,USD`:

1. `bs --pivot float-kind`: rows per kind, section totals, net worth
2. `bal --pivot float-liquid type:AL`: the `yes` row is liquid net worth

The `bs` parser currently drops rows, so it needs to keep `prRows`.

**`GetNetWorthBreakdown` RPC**
- Request: `begin`, `end`, `interval` (day/week/month).
- Response: periods (start and as-of date), rows `{section, kind, amounts per
  period}`, section totals, net worth, liquid net worth. Liabilities are positive
  (amount owed), as `bs` reports them.
- Cache key `networthbreakdown:<interval>:<begin>:<end>`. Warm the default range.

**`GetCreditUtilization` RPC**: `bal type:L tag:float-credit-limit
not:tag:float-closed --value=now,USD` for the used total and per-card balances,
plus the limits from the declarations. Selecting by tag is safe here because it
only tests that the tag is present. A limit on a parent account counts once for
all its cards.

**Fix along the way:** the `NetWorthSnapshot.liabilities` comment says negative,
but `bs` returns positive. The web mocks are negative too, and `trends.jsx` hides
the difference with `Math.abs`. Correct the comment and mocks.

## Phase 3: Reports › Net worth

Add a 3M range. Intervals: 3M daily, 1Y weekly, longer ranges monthly. Weekly
ranges start a multiple of 7 days before tomorrow so the last point is today;
monthly ranges stay month-aligned.

Page order: existing hero → four tiles → assets over time → assets and debts side
by side (stacked on phones) → liquid net worth → existing net worth chart and
spending donut.

- Tiles and lists take "today" from the report's last period, so they match the
  charts. The hero excludes closed accounts and the history includes them, so the
  two differ only if a closed account has a non-zero balance.
- Change = last period minus first period of the range. Falling debt gets the
  positive tone. Debt to assets shows points, and "—" when assets are zero.
- One fixed color per kind, the same in chart and lists and across ranges.
  Unclassified is neutral gray.
- Follows the Waterline rules: flat sections, not the rounded cards in the
  reference screenshots.
- Empty states: no kinds set → a prompt linking to "Set account types"; no liquid
  accounts or no credit limits → that block is hidden. An "Unclassified" row links
  to setup.
- An overdrawn account makes a type negative; stack with `stackOffset="sign"`.

## Tests and docs

- Go: tag editing, inheritance parity, pivoted totals equal unpivoted totals, a
  child overriding `float-liquid`, each interval's last period, undo round-trip.
- `web/tests`: mocks, tiles/breakdown/empty states, phone layout, touch targets,
  visual baselines.
- `web/e2e`: set types in the UI → check `accounts.journal` → check the report.
- Update the root, `web/`, `internal/journal`, `internal/hledger` and
  `internal/server/ledger` CLAUDE.md files, and give the fake-data script a
  house, mortgage, retirement account and types.

Each phase is one PR. Phase 1 is useful alone only as setup; the charts arrive in
phase 3.

## Open questions

1. **Fixed or custom types?** Plan: fixed catalog. Custom types would need
   somewhere to store label, color and default liquidity.
2. **Are taxable investments liquid by default?** Plan: yes, changeable per account.
3. **Where does it go?** Plan: Reports › Net worth, leaving Overview unchanged.
   The alternative is to also put the four tiles on Overview.

## Not included

Targets or alerts, property value estimates, per-type drill-down pages, new MCP
tools (`run_hledger_query` can already pivot on `float-kind`).
