# CLAUDE.md

`float` is a self-hostable personal finance manager wrapping [hledger](https://hledger.org/). float provides the UX layer (Connect/gRPC API, web UI, imports, snapshots, and integrations) and delegates all accounting math, parsing, validation, reports, and CSV rule parsing to hledger. **Never reimplement accounting logic that hledger already handles.**

Two binaries:

- `floatd` — server: ConnectRPC over h2c, embedded web UI, background daily update (Stripe auto-import, commodity prices).
- `floatctl` — admin/debug CLI that bypasses the API and operates on the data directory directly.

## Commands

```bash
mise run test        # go test ./...
mise run lint        # golangci-lint run ./...
mise run check       # lint + test
mise run check-all   # lint + vet + test (fast pre-commit gate)
mise run ci          # everything CI runs: lint, vet, race tests, proto lint/breaking/codegen drift, web build, Playwright (mocked + real-backend)
mise run web-test    # mocked Playwright suite (web/tests), incl. visual baselines
mise run web-e2e     # real-backend Playwright suite (web/e2e): real floatd + hledger per test
mise run proto-gen   # buf generate for Go + JS (after editing .proto files)
mise run web-gen     # generate JS protobuf code only
mise run web-build   # build web UI → internal/webui/dist/
mise run build       # web UI + compile floatd
mise run web-dev     # Vite dev server on :5173 (proxies API to floatd on :8080)
```

Tool versions are managed by `mise`. Run `mise install` to get pinned Go, buf, golangci-lint, hledger, and related tools.

## Running floatd

```bash
mise run floatd
FLOAT_DATA_DIR=/path/to/data mise run floatd
FLOAT_ADDR=:9090 mise run floatd
```

A data directory must contain `config.toml`; `floatd` creates an empty `main.journal` if it is missing. For web UI development run `mise run floatd` and `mise run web-dev` concurrently.

## Querying floatd

`floatd` supports gRPC, gRPC-Web, and Connect protocols on the same h2c endpoint. Use `buf curl` from the repo root:

```bash
buf curl --schema . --protocol grpc --http2-prior-knowledge \
  http://localhost:8080/float.v1.LedgerService/GetBalances --data '{}'
```

The server also exposes gRPC server reflection (v1 and v1alpha), so `--schema .` can be dropped and tools like `grpcurl` work without local protos. With auth enabled, `buf curl` sends `--header` only to the RPC, so pass the bearer to reflection too via `--reflect-header`:

```bash
buf curl --protocol grpc --http2-prior-knowledge \
  --reflect-header "Authorization: Bearer $FLOAT_AUTH_PASSPHRASE" \
  --list-methods http://localhost:8080
```

Mise shortcuts include `mise run grpc-balances`, `mise run grpc-transactions`, `mise run grpc-accounts`, `mise run grpc-delete`, and `mise run grpc-modify-tags`. They support `FLOAT_DEPTH`, `FLOAT_QUERY`, and `FLOAT_ADDR` where relevant.

## Architecture

### Core Constraint: hledger Is the Accounting Engine

float shells out to hledger for accounting: parsing journals, computing balances/registers/net worth/income reports, validating correctness, importing CSVs, applying market values, and account discovery. `internal/hledger/` wraps these CLI calls and returns typed Go structs. Do not parse `.journal` files for accounting logic in Go.

### Write Flow

All writes go through `internal/txlock/` — see `internal/txlock/CLAUDE.md`. `txlock.Do()` serializes mutations, snapshots journal files in memory, runs `hledger check`, reverts on failure, bumps the generation counter, and (when configured as in `floatd`) asks `internal/gitsnap/` to commit a snapshot.

### Query Cache (`internal/cache/`)

The cache sits between `internal/server/ledger` handlers and `internal/hledger`. Entries are grouped by `txlock.TxLock.Generation`; any successful write bumps the generation and effectively invalidates the whole cache. `sync.RWMutex` plus `singleflight` prevents duplicate concurrent hledger invocations for the same key and generation.

### Journal File Organization

```text
data/
├── main.journal          # include directives
├── accounts.journal      # account declarations
├── prices.journal        # P directives for commodity prices (auto-created)
├── rules/                # hledger CSV rules files per bank profile
├── rules.json            # float categorization rules (post-import / bulk apply)
├── templates.json        # saved transaction templates for quick entry (auto-created)
├── documents.json        # metadata for uploaded documents (statements, receipts, ...)
├── documents/            # document file bytes, <id>.<ext> (committed by gitsnap); incl. each CSV import's original file
├── uploads/              # legacy archive of import CSVs; migrated into documents at floatd startup
├── 2026/01.journal       # transactions grouped by month
└── config.toml           # server, bank profiles, Stripe, Alpha Vantage, AI, transfers account, notifications, timezone
```

`internal/journal/` handles text-level file manipulation only. Every float-written transaction gets an 8-character code field, e.g. `(a1b2c3d4)`, and lookups use `code:a1b2c3d4`. Hidden float metadata is stored in tags with the `float-` prefix and is filtered from user-facing APIs.

### API Layer

ConnectRPC powers all clients. Protobufs live in `proto/float/v1/` and generated code is produced with Buf. `LedgerService` currently includes:

- Core queries: transactions (with pagination), balances (raw or valued), account register, lots, accounts, tags, payees, net worth, net worth by account type with liquid net worth, credit utilization, income statement, portfolio holdings/timeseries, unmatched transfers (one-sided transfers through the `equity:transfers` clearing account, scoped to its per-counterparty-pair sub-accounts).
- Mutations: add/update/delete transactions, status/date changes, bulk edit/delete, account declarations, account rename, close/reopen accounts (`float-closed` account tag), account types, liquidity and credit limits (`float-kind`/`float-liquid`/`float-credit-limit` account tags; catalog and inheritance in `internal/accountkind`), prices, Alpha Vantage price backfill and per-commodity automatic updates, snapshots (forward restore or hard reset), and undo: undoable mutations return their snapshot in the `Float-Snapshot` trailer and `UndoSnapshot` reverts it while it is still the newest snapshot (see `internal/server/ledger/CLAUDE.md`).
- Imports/rules: bank profile CRUD, CSV preview/import with import batches (the original CSV is stored as a `text/csv` document linked to the batch's transactions), structured (JSON) transaction import for scripts/agents (`ImportStructuredTransactions`), categorization rule CRUD, preview/apply rules.
- Templates: saved transaction shapes (CRUD) stored in `templates.json` for quick recurring-transaction entry.
- Documents: upload (PDF/JPEG/PNG/WebP/GIF, or a `.csv`/`.txt`/`.md`/`.json` text file kept as a plain attachment (a CSV is not imported), 25 MiB, deduped by sha256, optional attach to transactions in the same write), list/filter, get metadata or bytes, update metadata, delete (unlink optional). Files live in `documents/` with metadata in `documents.json` (`internal/documents`); links live on the transaction as the hidden `float-docs` tag.
- Integrations/settings/debug: Stripe Financial Connections, daily Stripe auto-import toggles, AI helper RPCs via OpenRouter, Alpha Vantage API key, ntfy error notifications (`internal/notify`), timezone, raw hledger query, server log stream.

### MCP Endpoint (`internal/server/mcpserver/`)

floatd also serves a stateless streamable-HTTP MCP endpoint at `/mcp` that exposes a curated subset of `LedgerService` RPCs as agent tools — see `internal/server/mcpserver/CLAUDE.md`. Tool calls go through an in-process Connect client to the same handler and interceptors, so they behave exactly like API calls. Input schemas are generated from the proto descriptors, with field descriptions taken from `.proto` comments via the embedded `ledger.binpb` descriptor set (regenerated by `mise run proto-gen`, drift-checked by `proto-check`), so **proto comments are agent-facing documentation**: keep them accurate.

### Authentication

A single shared passphrase (no per-user accounts) supplied via the `FLOAT_AUTH_PASSPHRASE` environment variable in floatd's environment. When unset, auth is disabled and the server runs with open access. `internal/auth/` implements the layer:

- A Connect interceptor rejects RPCs lacking a valid credential with `CodeUnauthenticated`. Credentials are an `Authorization: Bearer` header (the passphrase or the derived session token) or the `float_session` cookie.
- Plain HTTP endpoints `GET /api/auth`, `POST /api/login`, and `POST /api/logout` drive the web UI login flow; login sets a long-lived session cookie. The session token is a static HMAC derived from the passphrase, so changing the passphrase invalidates all sessions.
- `/mcp` accepts only the `Authorization: Bearer` header (`auth.RequireBearer`), not the cookie.
- The web UI redirects to `#/login` on unauthenticated errors. Static web assets are served without auth (the SPA shell is needed to render the login page).
- The `mise run grpc-*` shortcuts add the bearer header automatically when `FLOAT_AUTH_PASSPHRASE` is set. For manual `buf curl`, add `--header "Authorization: Bearer $FLOAT_AUTH_PASSPHRASE"`.

### Scripted / Agent Writes

Agents should normally connect through the MCP endpoint (`/mcp`) rather than raw RPCs. Automated clients that turn an export into transactions should use `ImportStructuredTransactions` (`import_structured_transactions` over MCP), not repeated `AddTransaction` calls: it validates the whole batch through hledger (errors name the offending index), supports `dry_run`, skips transactions already on disk by fingerprint (so re-sending is safe), optionally applies categorization rules, writes everything under one `txlock` call as a single import batch (undo with `GetImportedTransactions` + `BulkDeleteTransactions`), and leaves transactions Unmarked so they show up for review. `source` labels the batch (default `"api"`). `document_id` links every written transaction to a document the user already uploaded (find it with `ListDocuments`, `list_documents` over MCP, e.g. `link_filter` UNLINKED; read it with `get_document`, which returns images as images and PDFs as per-page text); agents can't upload files themselves. `AddTransaction` defaults to `Cleared` for the web UI's manual entry; automated callers should send `status: ""`.

### Web UI

The web UI is React + Vite + TanStack + shadcn/ui under `web/` and is embedded in `floatd` through `internal/webui`.

## CI and Verification

CI (`.github/workflows/ci.yml`) runs the same mise tasks as `mise run ci`; keep the two in sync. Before reporting a change as done, run `mise run check-all`, plus `mise run web-test` and `mise run web-e2e` for web or RPC-behavior changes and `mise run proto-check` for `.proto` changes.

Test layers, from fastest to most realistic:

- Go unit/integration tests per package (real hledger against `testdata/`).
- `cmd/floatd/main_test.go`: starts the whole server through `run()` (config, startup migrations, txlock + gitsnap, auth, interceptors, reflection) and checks auth, a write round-trip and startup failure.
- `web/tests` (mocked RPCs): UI behavior and screenshots. Every mocked response is decoded with the generated proto schema, so mocks can't drift from the protos. `tests/visual.spec.js` compares key pages against committed baselines in `web/test-snapshots/` rendered by Playwright's bundled Chromium (it skips when `PW_CHROMIUM_PATH` selects another build); after an intended UI change, regenerate them (see `web/CLAUDE.md`) and commit the new images.
- `web/e2e` (real backend): each test gets its own `floatd` on a copy of `web/e2e/data` and asserts on journal files and RPC results as well as the screen. Use it to verify any change that crosses the UI/server boundary — see `web/CLAUDE.md`.

- `.golangci.yml` enforces the architecture rules below with depguard/forbidigo: `os/exec` only in `internal/hledger`; no `gen/`, `internal/server` or connect imports from core packages; no direct data-dir file writes outside the owning packages; no `context.Background()` in tests; gofmt. Don't widen a rule to get green; use a targeted `//nolint:<linter> // <reason>` only when the code is genuinely correct (e.g. a write already inside a `txlock` callback).
- `protoc-gen-go`/`protoc-gen-connect-go` are pinned as `tool` deps in `go.mod` and run via `go tool`, so `buf generate` is reproducible.
- Playwright specs fail on browser errors and unmocked RPCs — see `web/CLAUDE.md`.

## Go Practices

- Return typed structs from `internal/hledger/`, never raw JSON or `[]byte` from production APIs.
- Integration tests in `internal/hledger/` run real hledger against `testdata/` fixtures.
- Use `internal/txlock/` for every mutation — never write journal files outside `txlock.Do()`.
- `internal/gitsnap/` uses go-git (pure Go); do not shell out to `git` in production code.
- Use `t.Context()` in tests, not `context.Background()`.
- Prefer table-driven tests for functions with multiple input/output variants.

## Web UI Screenshots

Playwright in `web/` captures screenshots with mocked API data, so no live `floatd` is required. Use the `web-screenshots` skill or `cd web && bun run screenshots`. Config: `web/playwright.config.js`, `web/tests/*.spec.js`, `web/tests/mock-api.js`. To see a change against real data instead, write or run a spec in `web/e2e/` (`playwright.e2e.config.js`). `@playwright/test` is pinned to **1.56.1** — do not upgrade without matching the system Chromium.
