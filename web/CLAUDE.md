# web/

React + Vite web UI for float. Built assets are emitted to `../internal/webui/dist/` and embedded in `floatd`.

## Tech Stack

- React 19.
- TanStack Router with hash-based routing (`createHashHistory`).
- TanStack React Query for data fetching/caching.
- TanStack React Form for forms.
- TanStack React Table for transaction tables.
- ConnectRPC (`@connectrpc/connect-web`) for `LedgerService` calls to `window.location.origin`.
- TailwindCSS v4 plus shadcn/ui components configured by `components.json`.
- Playwright 1.56.1 for mocked tests/screenshots and the real-backend e2e suite — **do not upgrade** without matching system Chromium.

## Commands

```bash
cd web
bun install           # install dependencies
bun run dev           # Vite dev server on :5173 (proxies /float.v1.LedgerService → :8080)
bun run build         # build → ../internal/webui/dist/ (also: mise run web-build from root)
bun run screenshots   # capture Playwright screenshots with mocked API data
bun run test          # run every mocked Playwright spec (also: mise run web-test from root)
bun run test:e2e      # real-backend suite in e2e/ (also: mise run web-e2e from root)
bun run test:update-snapshots  # regenerate visual baselines after an intended UI change
```

During development run `mise run floatd` concurrently with `bun run dev` unless using screenshot tests, which mock the API and do not need `floatd`.

## Structure

```text
src/
├── client.js          # ConnectRPC transport + ledgerClient export
├── router.jsx         # TanStack Router route tree with hash history
├── query-keys.js      # Centralized React Query key factory
├── format.js          # Amount/date/timestamp formatting utilities, countLabel ("3 transactions") (use components/timestamp.jsx for RFC 3339 times)
├── main.jsx           # React entry point
├── style.css          # Global styles + Tailwind base/theme
├── components/
│   ├── ui/            # shadcn/ui components
│   ├── accounts/      # AccountTypeDialog (one account), SetAccountTypesDialog (all unclassified accounts)
│   ├── net-worth/     # Reports › Net worth: tiles, charts, breakdown lists, credit utilization
│   ├── focus/         # Review page: FocusCard, FocusEditor
│   ├── documents/     # DocumentViewer, DocumentUploader, DocumentList(Item), DocumentPicker, DocumentDetailDialog, LinkedTransactions, transaction attachments
│   └── *.jsx          # shared app components and tables/forms
├── hooks/
│   ├── use-mobile.js  # responsive breakpoint detection
│   ├── use-focus-queue.js # review page: runs lib/focus-queue.js, waits for its writes before leaving
│   ├── use-swipe.js   # left/right touch swipe on an element
│   └── use-documents.js # document queries (list, all documents, labels, metadata, bytes, blob URL, linked transactions)
├── lib/
│   ├── utils.js       # cn() helper (clsx + tailwind-merge)
│   ├── net-worth.js   # net worth queries, ranges and report reading (Overview, Reports › Net worth)
│   ├── chart-colors.js # categorical series colors, one fixed color per account type
│   ├── account-kinds.js # account types: catalog query and labels, what applies to an account, suggestions from names, rows of the bulk dialog
│   ├── documents.js   # document helpers: size cap, accepted types, inline-safe/text type checks, type labels, CSV text preview, names/dates
│   ├── focus-queue.js # review page: card order, serial background writes, undo stack, loading suggestions ahead
│   ├── review-session.js # review page: the id that makes a visit's writes share one snapshot
│   ├── focus-card.js  # review page: what a card shows and the operations it sends
│   ├── shortcuts.js   # isTypingTarget, overlayOpen: when a single-key shortcut must not fire
│   └── pwa.js         # service worker registration (prod only), install prompt, theme-color sync
└── pages/             # one file per route
```

## Pages / Routes

The sidebar groups routes (`src/components/nav-items.js` is the single source for the sidebar, section tabs and the ⌘K palette). Grouped routes share the group title as the page `h1` with section tabs under it.

| Route | Component | Nav (group › tab) | Description |
|-------|-----------|-------------------|-------------|
| `/` | `HomePage` | Overview | Net worth hero + sparkline, assets/liabilities bars, accounts list, month spending, review and missing-transfer notices |
| `/transactions` | `TransactionsPage` | Transactions | Day-grouped transaction list / account register, search + filter chips, bulk edit (incl. Attach document), paperclip on rows with documents |
| `/focus` | `FocusPage` | Transactions | "Review": unreviewed transactions one card at a time, with ranked category guesses (`SuggestCategories`), number keys, Enter and swipes. Linked from the Overview review notice, the "Needs review" filter and ⌘K |
| `/add` | `AddTransactionPage` | Transactions | Full-page add transaction form |
| `/trends` | `TrendsPage` | Reports › Net worth | Net worth hero, tiles (assets, liabilities, liquid net worth, debt to assets), assets over time by account type, share/balance/change per type with credit utilization, home equity with loan to value (only with both real estate and a mortgage), liquid net worth, net worth chart, spending by category; range 3M/1Y/2Y/5Y/All |
| `/monthly` | `MonthlyDashboardPage` | Reports › Income & spending | Income statement matrix (sticky account column, pinned Avg/Total) |
| `/portfolio` | `PortfolioPage` | Investments › Holdings | Portfolio value hero, value chart, returns, allocation, holdings |
| `/lots` | `LotsPage` | Investments › Lots | Open lots with acquisition date, units, and cost basis |
| `/prices` | `PricesPage` | Investments › Prices | Commodity prices, per-commodity auto-update interval, and Alpha Vantage backfill |
| `/accounts` | `AccountsPage` | Organize › Accounts | Account tree (declared + used): declare, rename, delete, close/reopen; type chip per asset/liability row (faint when inherited) opening `AccountTypeDialog`, and "Set account types" for all accounts without one (`/accounts?setTypes=true` opens it) |
| `/payees` | `PayeesPage` | Organize › Payees | Payee list and descriptions without a payee |
| `/rules` | `RulesPage` | Organize › Rules | Categorization rules, AI suggestions, issue detection, preview/apply |
| `/templates` | `TemplatesPage` | Organize › Templates | Saved transaction templates |
| `/connections` | `ConnectionsPage` | Bring in › Connections | Stripe Financial Connections linking, refresh, fetch, import |
| `/import` | `ImportPage` | Bring in › Import › Import | CSV import wizard and bank profiles |
| `/imports` | `ImportsHistoryPage` | Bring in › Import › History | Import batches (a row, or its Source link, opens `/transactions?importBatchId=`); View file opens a batch's original CSV in `DocumentDetailDialog` when it is a document (`ImportSummary.documentId`), else (older CSV batches) the `GetImportFile` dialog |
| `/documents` | `DocumentsPage` | Bring in › Documents | Upload (drop zone), filter (link status, label, search) and page through documents; a row opens the detail dialog (viewer, metadata, linked transactions, download, delete). Includes CSV imports' original files (`text/csv`, labels `csv`/`import`, "From import <batch>" with a link to the batch's transactions) |
| `/settings` | `SettingsPage` | Settings › General | Timezone, export, ntfy notifications, Alpha Vantage, Stripe, AI |
| `/assertions` | `BalanceAssertionsPage` | Settings › Assertions | Balance assertion drift status; unmatched transfers grouped by route (`FindUnmatchedTransfers`, shown only when non-empty) |
| `/snapshots` | `SnapshotsPage` | Settings › Snapshots | Git snapshots and diffs; Restore (saved as a new snapshot, or a hard reset that discards later history) on every row but the newest |
| `/hledger-query` | `HledgerQueryPage` | Settings › Query | Raw hledger query and AI query helpers |
| `/logs` | `LogsPage` | Settings › Logs | Live server log stream |
| `/login` | `LoginPage` | — | Passphrase login (rendered without the app shell) |

`TransactionsPage` accepts search params: `account`, `payee`, `importBatchId`, and `search`.

## Design language (Waterline)

The UI follows the Waterline language (tokens in `src/style.css`). Prefer these primitives over one-off styling:

| Primitive | Use it for |
|-----------|------------|
| `Amount` (`components/amount.jsx`) | Every money/commodity amount: sans `tabular-nums`, `size="figure\|display"` shrinks cents, `tone="inflow\|below"`, `signed`, `negate`, `whole`. Cost/lot annotations go on its mono second line. |
| `Account`, `AccountGlyph`, `Flow` (`components/account.jsx`) | Account names: `leaf`/`path` in dense views with the type glyph, `full` (mono) in editors. `accountType()` lives in `lib/accounts.js`. |
| `StatusMark` (`components/status.jsx`) | Transaction status: nothing for Cleared, accent dot for unreviewed, amber ring for Pending. |
| `Notice` (`ui/alert.jsx`, `variant="info\|warning\|critical"`) | One-line messages with an optional action. `ErrorBanner` is the critical Notice for RPC errors. |
| `PageHeader`, `Section`, `MetricHero`, `DeltaChip`, `Sparkline`, `Eyebrow` (`page-header.jsx`, `page.jsx`) | Page title + actions slot (grouped routes pass no `title`: the group header draws it); flat sections (heading, hairline, action slot); hero figures. |
| `Segmented`, `SectionTabs`, `TagChip` | Small option toggles, group tabs (rendered by the shell), quiet `#tag` chips. |
| `ui/chart.jsx` helpers | `CHART_STROKE`, `CHART_X_AXIS`/`CHART_Y_AXIS`, `ChartAreaFill`, `chartEndLabel` (`ChartEndLabels` when line ends can be close together; `textColor` when the line color is too faint for text), `ChartTooltipRow`; animations off. Name a chart with `aria-label` on the recharts chart element. |
| `ROW_ACTION` (`lib/utils.js`) | Hover/focus-revealed row actions (rows carry `group/row`; touch always shows them). The only row-action helper. Where they would crowd a phone row (Accounts), use one `DropdownMenu` below the mobile breakpoint instead. |
| `ON_ACCENT` (`lib/utils.js`) | On any `bg-accent` selected/editing container: promotes `text-faint` to muted (faint is under 4.5:1 on accent). |
| `NET_WORTH_SUMMARY_PARAMS`/`netWorthSummary` (`lib/net-worth.js`) | Current net worth (open asset/liability accounts, valued; hledger's report total). Overview and Trends share it; floatd pre-warms it. |
| `kindColor` (`lib/chart-colors.js`) | The one color of an account type, in every chart, list and range. A debt shares the color of what it paid for (real estate/mortgage; a chart with both dashes the mortgage and names the lines); no type and unknown slugs are neutral. Never color types by position. |
| `downloadBlob` (`lib/download.js`) | Saving RPC bytes/text as a file. |

Do:

- Put content straight on the page: `Section` heading + hairline, spacing between sections. Borders, fills and shadows only for objects (dialogs, popovers, notices, form fields, the selected item).
- Use color only for a fact: accent = action/assets (and "ok"/"configured" states), `inflow` = income or a refund arriving (`isInflow` in `lib/transactions.js`; never generic success), `below` = owed/negative, `warning` = needs a look. Static balances, net worth and transfers stay ink. `--chart-*` only for categories.
- Keep tables dense (~34px rows desktop, ~48px phone), sentence-case labels and headings, `text-label` uppercase table heads.
- Check new UI in light and dark at 1280px and 390px (no horizontal page overflow; the phone tab bar covers the bottom).

Don't:

- Don't use `font-mono` for amounts; mono is for hledger syntax only (queries, regexes, raw account paths in inputs, codes, CSV rules, logs, commodity symbols).
- Don't add up postings or balances in JS. Totals, balancing, cost conversion and valuation come from hledger reports; the UI may pick values out of a report, flip a sign for display, or derive a label from a report's own totals.
- Don't wrap sections in `Card`s or nest cards; use `Section` for page sections and `Card` (`ui/card.jsx`, raised only) for genuine objects.
- Don't use `text-success`/`text-destructive` (or red/green) as decoration, show destructive row actions permanently, or add subtitles/breadcrumbs that repeat the title.

## API Access

`src/client.js` exports `ledgerClient`, a typed ConnectRPC client for `LedgerService`. The transport includes an interceptor that redirects to `#/login` when the server returns `unauthenticated` (auth is the `float_session` cookie set by `POST /api/login`; the Vite dev proxy forwards `/api` to floatd). Use the client from React Query with keys from `src/query-keys.js`:

```jsx
import { ledgerClient } from "@/client.js";
import { useQuery } from "@tanstack/react-query";
import { queryKeys } from "@/query-keys.js";

const { data } = useQuery({
  queryKey: queryKeys.balances(),
  queryFn: () => ledgerClient.getBalances({}),
});
```

Undo: a transport interceptor in `client.js` reads the `float-snapshot` trailer that floatd sets on undoable mutations (unary and streaming) and reports it through `src/lib/undo.js`; `components/undo-toaster.jsx` (mounted by the app shell, built on `sonner`) shows "<change> · Undo", calls `UndoSnapshot`, invalidates all queries and then offers Redo. Only the newest change is undoable, so there is one toast at a time. Because of this, single deletes (transaction, template, rule, price, account declaration) don't ask for confirmation; bulk delete still does. Add new undoable methods to `undoLabel` in `lib/undo.js`; for unary calls it also sees the response (e.g. an `UploadDocument` of bytes already stored, with `attachFids`, only attaches). In mocked tests, `mock-api.js` sends a fake snapshot trailer for every method in `UNDOABLE_METHODS` and answers `UndoSnapshot`; document-store writes (document RPCs and bulk attach/detach) are really reverted and redone by it, and get no trailer when they change nothing.

The review page (`/focus`) works from a snapshot of the unreviewed transactions held in `lib/focus-queue.js`, not from the query cache. Approving moves on at once and sends one `BulkEditTransactions` (`setCategoryAccount` + `markReviewed`) from a serial queue; a failed write brings its card back to the front. It has its own undo stack, because `UndoSnapshot` only reverts the newest snapshot and a second call is a redo: undo drops a write that hasn't started, else queues the inverse edit (an editor save is restored with `UpdateTransaction`). All writes of a visit end up in one snapshot ("review N transactions"): `useFocusQueue` opens a session (`lib/review-session.js`), `client.js` sends its id as the `float-review-session` header, and floatd amends the session's snapshot with each write; a delete, or a write from elsewhere, starts a new one. It hides the undo toast with `suppressUndoToast` (`lib/undo.js`), waits for pending writes before navigating away, and on leaving invalidates the ledger queries once and reports the visit's snapshot as a `REVIEW_SESSION` change, so the toast offers "N transactions reviewed · Undo" (N from the `float-reviewed-transactions` trailer: what that undo reverts). There is no toast if every approval was taken back, or if a delete was the last write. An action names the card it was meant for and does nothing if that card is no longer in front. `mockLedgerApi(page, { suggestions, applyEdits: true })` and `tests/mock-focus.js` mock it.

After any ledger mutation call `invalidateLedgerQueries(queryClient)` from `query-keys.js`: floatd bumps its cache generation on every write, so any ledger-derived query may be stale, and a hand-picked key list misses pages (with `staleTime: 30s` they would show old data). Keep query-key construction centralized in `query-keys.js`.

Documents: after uploading, editing, deleting, attaching or detaching a document call `invalidateDocumentQueries(queryClient)` (documents list their linked transactions and transactions their document IDs, so both refresh). A document's bytes (`queryKeys.documentContent`) never change for an ID, so invalidation skips them. Render bytes only through `DocumentViewer`/`useBlobUrl`, which show PDFs and the allowed image types inline and offer anything else as a download. The exception is text documents (`isTextType`: `text/csv`, `text/plain`, `text/markdown`, `application/json`): an import's original CSV (`Document.importBatchId` set) or a `.csv`/`.txt`/`.md`/`.json` the user uploaded as an attachment (no `importBatchId`; the server accepts them by extension plus UTF-8 text bytes, and `DOCUMENT_TYPES`/`DOCUMENT_ACCEPT` list them). Markdown and JSON are shown as source, never rendered. `DocumentViewer` decodes it as UTF-8 into a monospace `<pre>` (text content, never a blob URL; `textPreview` caps it at 2,000 lines / 512 KiB with a download offer), and `isInlineType` stays false for it. `documentTypeLabel` names types ("PDF", "CSV file", "Text file", ...) and `DocumentThumbnail` gives CSVs a spreadsheet icon. The mock store holds one such document (`MOCK_IMPORT_CSV_ID`, batch `MOCK_IMPORT_BATCH_ID`, linked to `MOCK_IMPORT_CSV_FIDS`), and that `mockImports` batch carries its `documentId`. Single deletes of an unlinked document don't confirm (undo covers it); a linked one asks first because it also changes those transactions (`unlink: true`). `DocumentDetailDialog` closes itself (through its host's `onOpenChange(false)`) when the document turns out to be gone, e.g. its upload was undone; `useDocument` doesn't retry a NotFound.

Transaction attachments live in `components/documents/transaction-attachments.jsx`: `AttachmentIndicator` (the paperclip in a row's description cell on desktop and next to the amount on phone cards; a button that opens the document, or a menu of them when there are several, except on phone rows that open the editor on tap, where it is a labelled glyph), `TransactionAttachments` (the editor's Attachments section, rendered by `EditableDetailRow` after its form because it saves at once: open, detach, Attach existing, Upload & attach) and `AttachDocumentDialog` (DocumentPicker → one `BulkEditTransactions` `attachDocument`, also the bulk bar's Attach document). The add-transaction form has no attachments (links need a saved FID); attach from the editor after saving. Register rows carry `documentIds` too. Attach/detach are bulk edits, labelled "Document attached/detached" by `undoLabel`; the `BulkEditTransactions` mock applies them to the document store, and mocked transactions and register rows report `documentIds` from it.

Account types ("kind" in the API): labels, sections and default liquidity come from `ListAccountKinds`, never from JS; show an unknown slug as it is. `Account.kind`/`liquid`/`creditLimit` are what applies to an account, `AccountDeclaration`'s are what is set on it. An account that isn't in `ListAccounts` (a parent nobody declared or posted to) takes its parent's values: use `accountMetadataLookup`. `planAccountTypes` decides the bulk dialog's rows so a type isn't written to both a parent and its sub-accounts.

Reports › Net worth draws everything below the hero from one `GetNetWorthBreakdown` report per range (`NET_WORTH_RANGES`, `netWorthBreakdownQuery`), so its figures always agree: "today" is the report's last period and a change is last minus first period. `breakdownRequest` picks the bounds (3M days and 1Y weeks end today; longer ranges are calendar months, which floatd serves from its warm cache), from local calendar dates. `readBreakdown` turns the report into numbers: totals are the report's own, only shares, ratios and differences are computed, always from USD amounts; commodities without a USD price are listed as left out. Home equity (`readHomeEquity`) is the total of all real estate minus all mortgages, not per property, and is absent unless the report has both rows; its points are undefined, not zero, where a side has no USD value or a mortgage has no home against it. The hero uses Overview's queries instead, which skip closed accounts and include future-dated transactions, so it can differ from the tiles. Query results carry their `range`, because the previous report stays on screen while another one loads.

Build hledger query tokens from UI values with `src/lib/hledger-query.js`: `payee:`/`desc:`/`tag:` values are regexes, so literal names must go through `escapeRegex`/`exactRegex` (e.g. `SQ *COFFEE`), and `dateRangeQuery` handles open-ended ranges. `isHledgerQuery` decides whether search text is a raw hledger query (sent as tokens, shown in mono) or literal description text.

`UpdateTransaction` replaces all postings: send every posting's `comment` and `balanceAssertion` (with its `inclusive`/`total` flags) back (`fieldsFromPosting` → `toPostingInput` carry them) or they are deleted. The same goes for `type` (virtual postings) and `status` (a posting's own mark), which `toPostingInput` always sends (except the type of an account typed in hledger's `(…)`/`[…]` brackets, which says it already): floatd refuses the update if they are missing on a transaction that has virtual or marked postings. `toPostingInput` also owns commodity defaults: a blank commodity with a quantity becomes `DEFAULT_COMMODITY` (`USD`, the placeholder the fields show), and a posting with no quantity sends no commodity (auto-balance). An empty `comment`/`tags` keeps the existing value; set `replaceComment`/`replaceTags` to clear.

## Content Security Policy

floatd serves the built UI with a strict CSP (`internal/webui/csp.go`): scripts only from the app's own origin plus the SHA-256 of the inline theme script in `index.html` (computed from the built file at startup) and Stripe.js; no `unsafe-inline`/`unsafe-eval` for scripts. Consequences for UI code:

- No new inline `<script>` or inline event-handler attributes (React's `onClick` etc. are fine), and no `eval`/`new Function`. Put script in a module under `src/` (or a file in `public/`).
- Any other origin the app talks to or embeds (an API, image host, iframe) must be added to the matching directive in `csp.go`, and its test updated, or the browser blocks it. External links the user clicks (`<a href>`) are not affected.
- Document bytes shown inline use `blob:` URLs (`img-src`, `object-src` and `frame-src` allow `blob:` for images and the PDF `<object>`); text documents never go through a blob.
- The Vite dev server (`bun run dev`) and the mocked Playwright suite run without the CSP; `web/e2e` runs the real, embedded build, and its fixture fails a test on the console errors a CSP violation produces. Check a change that adds scripts, frames or remote requests against a built `floatd` (`mise run build`).

## Installable app (PWA)

`public/manifest.webmanifest`, `public/sw.js` and the `icon-*`/`apple-touch-icon` PNGs make the UI installable. The service worker only caches the app shell (`/`, network first) and hashed `/assets/*` (cache first); it never touches RPCs or `/api/*`. It is registered in production builds only, so `bun run dev` and Playwright run without it. Settings › App offers the browser's install prompt or platform instructions. Browsers only install over HTTPS (or `localhost`).

## Adding a New Page

1. Create `src/pages/my-page.jsx`.
2. Add a lazy route and route entry in `src/router.jsx`.
3. Make it reachable: add a sidebar item to `NAV_GROUPS` or a tab to `SECTION_TABS` in `src/components/nav-items.js` (the command palette lists both).
4. Add or extend mocked data in `tests/mock-api.js` and screenshot specs if the page is visual/user-facing.

## shadcn Components

Add components with `bunx shadcn@latest add <component>`, which writes to `src/components/ui/`. Use the `shadcn` skill when composing or repairing shadcn components.

## Real-backend e2e (`e2e/`)

`playwright.e2e.config.js` runs `e2e/*.spec.js` against real servers: global setup builds the web UI and a `floatd` embedding it (skip with `FLOAT_E2E_BIN=<binary>`), and the `floatd` fixture in `e2e/fixtures.js` starts one per test on a fresh copy of `e2e/data` (a small hand-written ledger, Jan–Feb 2026, with a bank profile, an investment lot, unreviewed and uncategorized transactions), with auth on. `page` starts logged in (`test.use({ loggedIn: false })` to test login) and the browser clock is pinned to `FIXTURE_NOW` so "this month" views show fixture data. Tests run in parallel and may write freely.

Assert on what the backend did, not only on the screen: `floatd.readFile("2026/02.journal")`, `floatd.journalText()`, `floatd.rpc("GetBalances", {...})`, and `balanceOf(floatd, account)` (returns `["72.00 USD"]`, so a stray second commodity fails). Helpers: `settle(page)` waits for spinners and in-flight RPCs, `pickAccount(page, label, account)` drives an account combobox. The fixture fails a test on page errors, `console.error`, or any RPC error response (`allowedErrors` as above). On failure the floatd log and journal are attached to the report.

Use this suite to check a change in the real app: add a spec (or a temporary one) and run `bun run test:e2e -g "<name>"`. Prefer role/label locators; the posting editor labels its fields `Posting N account|commodity|amount` (and `… price`, `… lot cost`, `… balance assertion`), and a `Combobox` without an `id`/`<label htmlFor>` takes its `ariaLabel` prop or placeholder as its name.

## Touch Targets

On touch devices (`pointer: coarse`) every control must offer a ≥40px hit area; desktop sizing is unchanged. The `components/ui` primitives (Button, Input, NativeSelect, Select, Combobox, Tabs, Checkbox, menu items, Calendar, sidebar) already grow via `pointer-coarse:min-h-10` / `min-w-10`, so prefer them over raw `<button>`s. For a small inline control whose visual size should stay (sort header, chip ✕, tree chevron) add the `touch-target` utility from `style.css`, which extends the hit area with an invisible `::after` (don't combine it with components that already use `::after`, e.g. tabs or checkbox). `tests/touch-targets.spec.js` enforces this on every route; links inside running text are exempt. Don't put `truncate` (`overflow: hidden`) on a `touch-target` element: it clips the `::after`. Truncate an inner `<span className="block truncate">` instead (the spec hit-tests a few such targets with `elementFromPoint`).

The Waterline primitives follow the same rule without changing their look: `Segmented` options and the toolbar filter chips in `search-controls.jsx` (and their ✕) use `touch-target`, and the chip row pads itself vertically on coarse pointers so its sideways scroll doesn't clip the extended area. Note that `overflow-x-auto` clips an `::after` vertically too, so inside a scrolling row either make room with padding or grow the control (as `SectionTabs` does with `pointer-coarse:pt-2.5`; its underline is an inset shadow, not `::after`).

## Screenshots / Visual Testing

Playwright specs in `tests/` mock ConnectRPC responses using `tests/mock-api.js`; no live server is required. Desktop, mobile, and feature-specific screenshot specs cover major pages. Use the `web-screenshots` skill or `bun run screenshots` to regenerate. Config lives in `playwright.config.js`.

Specs must import `test`/`expect` from `./fixtures.js`, not `@playwright/test`. The fixture fails a test on any uncaught page error, `console.error` (including React dev warnings), a visible Vite error overlay, a `LedgerService` RPC that falls through to the `default` case in `mock-api.js`, or a mocked response that doesn't decode with the method's generated response schema (unknown or renamed field, wrong type). `GetNetWorthBreakdown` is generated by `tests/mock-net-worth.js` for whatever range and interval is asked for, from a household that agrees with the other mocked balances (`mockNetWorth` in `mock-api.js`). It has few account types; pass `mockLedgerApi(page, { netWorth: HOUSEHOLD })`, or a household of your own, for a full Net worth page: its summary, monthly history and credit utilization follow from it. Mocks are proto JSON: camelCase field names, and a oneof is written as its field (`{ progress: {...} }`), never protobuf-es's `{ case, value }`; server-streaming RPCs are answered with `fulfillStream` in `mock-api.js`, which validates each message (a streaming method mocked as a plain JSON body fails the test). Fix the cause instead of suppressing it; a test that deliberately triggers an error can use `test.use({ allowedErrors: [/status of 400/] })`.

`tests/visual.spec.js` is the only spec that compares screenshots (`toHaveScreenshot`, baselines in `test-snapshots/`, pinned clock). Its tolerance (`maxDiffPixels`) absorbs rendering noise but not a changed word. Baselines are rendered by Playwright's bundled Chromium (as in CI); other Chromium builds place glyphs differently, so the spec skips itself when `PW_CHROMIUM_PATH` is set. After an intended UI change on those pages, run `bun run test:update-snapshots` with the bundled browser, or, where only another build is available (Claude Code on the web), push, let CI fail, and commit the `*-actual.png` images from the run's `playwright-screenshots` artifact as `test-snapshots/visual.spec.js-snapshots/<name>-chromium-linux.png` after looking at them.

React is 19: `ref` is a regular prop, so new components that receive a ref (anything used as a base-ui `render` element, or as a Radix/vaul child) can take it from props; the existing `forwardRef` wrappers still work. base-ui primitives (`Dialog*`, `Tooltip*`, …) take `render={<Button />}`, not `asChild`; vaul's `Drawer*` primitives still use `asChild`.

To render mobile with touch styles use `hasTouch: true, isMobile: true` and take viewport (not `fullPage`) screenshots, or measure before the screenshot: in Chromium a `fullPage` screenshot resets touch emulation, so `(pointer: coarse)` stops matching for the rest of the test.

If the preinstalled Chromium doesn't match the pinned Playwright, set `PW_CHROMIUM_PATH` (e.g. `/opt/pw-browsers/chromium` in Claude Code on the web).
