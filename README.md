# float

float is a self-hostable personal finance manager built on top of [hledger](https://hledger.org/). Track your spending, net worth, and investments from a nice web UI, while all of your data lives in plain-text journal files that you own forever.

![Overview](docs/screenshots/overview.png)

# Features

- Backed by [hledger](https://hledger.org/). All of your data is stored as plain-text journals, and hledger handles all of the accounting math, validation, and reporting, so your files are always valid hledger and work with any other hledger tool.
- Automatic snapshots of your data after every change, stored as commits in a git repository inside your data directory. Browse, diff, and restore old versions right from the UI.
- Import CSVs from your bank with reusable per-bank profiles, preview everything before it hits your journal, and skip duplicates automatically.
  - Plus, optionally connect your bank accounts via Stripe Financial Connections and have new transactions pulled in daily.
- Keep statements and receipts with your books. Upload PDFs and photos, attach them to transactions, and find them again from either side.
- Categorization rules automatically clean up payees and assign accounts and tags as transactions come in, or retroactively across your whole history.
- Review mode: go through new transactions one card at a time, with category guesses from your rules and history (and optionally an AI model). Pick with a number key, approve with Enter, or swipe on your phone.
- Net worth reports: assets and debts broken down by account type, liquid net worth, credit utilization and home equity over time.
- Monthly income and spending.
- Investment tracking with lots, cost basis, returns, and allocation.

## Screenshots

### Review

![Review mode](docs/screenshots/focus.png)

### Net worth

![Net worth over time](docs/screenshots/net-worth.png)

![Assets and debts by type, credit utilization and home equity](docs/screenshots/net-worth-breakdown.png)

### Investments

![Investments](docs/screenshots/investments.png)

### On your phone

<p align="center">
  <img src="docs/screenshots/overview-mobile.png" width="30%" alt="Overview on a phone">
  &nbsp;
  <img src="docs/screenshots/focus-mobile.png" width="30%" alt="Review mode on a phone">
  &nbsp;
  <img src="docs/screenshots/transactions-mobile.png" width="30%" alt="Transactions on a phone">
</p>

### Everything else

| | |
|---|---|
| ![Transactions](docs/screenshots/transactions.png) | ![Income and spending](docs/screenshots/reports.png) |
| ![Import](docs/screenshots/import.png) | ![Documents](docs/screenshots/documents.png) |
| ![Document detail](docs/screenshots/document-detail.png) | |

# Installation

The easiest way to run float is with Docker. The image bundles hledger, so there's nothing else to install. To get up and running quickly:

- Download a copy of the [docker-compose.yml](docker-compose.yml) file from this repository
- Change `FLOAT_AUTH_PASSPHRASE` to something secret, and optionally uncomment the Stripe and OpenRouter variables to enable those integrations
- Run `docker compose up -d` and you should be able to access float at `your-server.com:8080`

```yaml
services:
  float:
    image: ghcr.io/brendanv/float:latest
    container_name: float
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      # Your journals, config.toml, and snapshot history live here.
      - ./data:/data
    environment:
      # Required to enable auth. Without it, anyone who can reach the server has full access.
      FLOAT_AUTH_PASSPHRASE: change-me
      # Optional: bank connections via Stripe Financial Connections.
      # STRIPE_SECRET_KEY: sk_live_...
      # STRIPE_PUBLISHABLE_KEY: pk_live_...
      # Optional: AI features via OpenRouter.
      # OPENROUTER_API_KEY: sk-or-...
      # OPENROUTER_MODEL: ...
```

If you'd rather build it yourself, install [mise](https://mise.jdx.dev/) and run:

```bash
mise install
mise run build
./floatd --data-dir ./data
```

## Bringing your existing journal

Already using hledger? Just add an `include` for your existing journal in `data/main.journal` and float will pick it up. New transactions that float writes go into monthly files like `data/2026/01.journal`, and get a short code like `(a1b2c3d4)` so float can find them again later. Any metadata float needs is stored in `float-*` tags, which are hidden in the UI.

## Versions and upgrading

Releases are tagged `vX.Y.Z`, and each one publishes the Docker images `ghcr.io/brendanv/float:X.Y.Z`, `:X.Y` and `:X`. `:latest` follows the newest stable release, while `:edge` tracks the `main` branch, which can change at any time. To avoid surprise upgrades, pin an exact version in your compose file (`image: ghcr.io/brendanv/float:X.Y.Z`) and bump it when you're ready.

To see what you're running, check the first line of floatd's log (`floatd starting`) or run `floatd --version` (and `floatctl version`). Builds from source report the git revision, e.g. `dev-1a2b3c4`.

To upgrade, pull the new image and restart:

```bash
docker compose pull && docker compose up -d
```

Newer versions occasionally migrate your data directory on startup (for example, assigning codes to older transactions or moving import CSVs into the documents store). Migrations run through the same path as any other write: they're validated with `hledger check` and recorded as a snapshot. Still, take a backup before upgrading.

## Backups

Everything float knows lives in the data directory (`/data` in the container), so backing up means copying that one directory: journals, `config.toml`, rules, and uploaded documents. Stop float first, or copy while it's idle, so you don't catch it mid-write. Restoring is the reverse: put the directory back and start float.

The automatic snapshots are a git repository *inside* the data directory. They're great for undoing a bad import or edit, but they live on the same disk as your data, so they don't protect you from losing the disk. Keep a copy of the directory somewhere else too.

Note that `config.toml` can contain API keys and is part of what you'd be copying, so store backups somewhere private.

# Configuration

float creates an empty `config.toml` on first start, and most settings (bank profiles, API keys, timezone, notifications) can be managed from the Settings and Import pages. A few things are configured via environment variables instead:

- `STRIPE_SECRET_KEY` and `STRIPE_PUBLISHABLE_KEY`: enables bank connections via Stripe.
- `OPENROUTER_API_KEY` (and optionally `OPENROUTER_MODEL`): enables the AI features.

You'll probably want to set `timezone = "America/New_York"` (or wherever you are) at the top of `config.toml` so that "today" means the same thing to float as it does to you.

## Error notifications

float can push a notification through [ntfy](https://ntfy.sh) when something fails in the background, such as the daily bank import or saving a snapshot. Set a topic under Settings › Notifications (and a server and access token if you self-host ntfy or use a protected topic), subscribe to it in the ntfy app, then use "Send test".

- On ntfy.sh, anyone who knows an unreserved topic's name can read it, so pick one that's hard to guess. Error details, which can quote account names and transactions, are left out unless you turn them on.
- Failed requests (an edit in the web UI, an agent's call) are only included if you turn that on, since whoever made the request already sees the error.
- The same error is sent at most once every 24 hours, or again after a restart.
- If floatd can't start at all, it can't notify you. Use your container host or an uptime monitor for that.

## Authentication

float uses a single shared passphrase, set via the `FLOAT_AUTH_PASSPHRASE` environment variable. There are no per-user accounts: anyone with the passphrase gets full access.

- In the web UI, you log in with the passphrase once and get a long-lived session cookie.
- API clients send it as a bearer token: `Authorization: Bearer <passphrase>`.
- Changing the passphrase immediately logs out every existing session.

> [!WARNING]
> If `FLOAT_AUTH_PASSPHRASE` isn't set, auth is disabled entirely and anyone who can reach the server can see and edit your finances. Since there's only one passphrase, it's best to keep float on your home network or behind a VPN.

### Running behind HTTPS

floatd speaks plain HTTP and doesn't terminate TLS itself, and the passphrase and session cookie travel in the clear over plain HTTP. If you're exposing float beyond a network you fully trust, put it behind a reverse proxy (Caddy, nginx, Traefik, a Cloudflare Tunnel, Tailscale Serve, ...) that provides HTTPS, and don't publish port 8080 directly.

- Point the proxy at `http://float:8080`. The web UI works over ordinary HTTP/1.1.
- gRPC clients (such as `buf curl` or `grpcurl`) need the proxy to speak HTTP/2 to floatd (h2c); the Connect protocol and the MCP endpoint at `/mcp` work over plain HTTP/1.1.
- Don't expose `/mcp` or the API without auth enabled.
- Login and bearer-auth attempts are rate-limited (per client IP, plus a global cap) to slow down brute-forcing the shared passphrase. Still, choose a long, random passphrase.

Behind a reverse proxy, every request reaches floatd from the proxy's address, so per-IP limiting collapses to a single key and the **global** cap is what actually protects you. You can set `[server] trust_proxy = true` in `config.toml` to make floatd read the client IP from the left-most `X-Forwarded-For` entry instead, which restores per-IP limiting — but only do this when a trusted proxy sets that header, because `X-Forwarded-For` is client-spoofable and would otherwise let an attacker evade the per-IP limit. The limits are tunable via the optional `login_rate_burst`, `login_rate_every_seconds`, `global_rate_burst`, and `global_rate_every_seconds` keys under `[server]`.

# Scripting and the API

float speaks gRPC, gRPC-Web, and Connect on the same port, with server reflection turned on, so tools like `buf curl` and `grpcurl` work without any local protos:

```bash
buf curl --protocol grpc --http2-prior-knowledge \
  --header "Authorization: Bearer $FLOAT_AUTH_PASSPHRASE" \
  --reflect-header "Authorization: Bearer $FLOAT_AUTH_PASSPHRASE" \
  http://localhost:8080/float.v1.LedgerService/GetBalances --data '{}'
```

If you're writing a script (or pointing an agent at float) to turn some export into transactions, use `ImportStructuredTransactions`. It validates the whole batch up front, supports dry runs, skips anything that's already in your journal so re-running it is safe, and the result can be undone just like a CSV import.

## Connecting an agent (MCP)

floatd serves a [Model Context Protocol](https://modelcontextprotocol.io) endpoint at `/mcp` (streamable HTTP), so agents like Claude Code can read and edit your ledger through a small set of tools: listing transactions, running read-only hledger reports, net worth by account type and credit utilization, importing transactions (with dry runs), editing and deleting them, categorization rules, and the statements and receipts you've uploaded (an agent can read a PDF or photo, import its transactions, and link them to it). With auth on, the endpoint takes the same passphrase as a bearer token (the web UI's cookie isn't accepted):

```bash
claude mcp add --transport http float http://localhost:8080/mcp \
  --header "Authorization: Bearer $FLOAT_AUTH_PASSPHRASE"
```

Other clients take the same URL and header in their MCP config. Tools are annotated as read-only or destructive, so a client can ask you before anything that deletes or overwrites data.

There's also `floatctl`, an admin CLI that operates on the data directory directly, which is handy for debugging, poking at config, or restoring snapshots without the server running. Run `go run ./cmd/floatctl help` to see everything it can do.

## Contributing

Contributions are welcome but no guarantees that they'll be accepted - I mostly built float for myself so I'm somewhat opinionated on how it should evolve :)

To get a dev environment going, run `mise run floatd` and `mise run web-dev` side by side. `mise run check-all` runs lint and tests, and `mise run ci` runs everything CI does.
