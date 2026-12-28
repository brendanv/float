---
name: gen-fake-data
description: Generate a fake float data directory populated with realistic transactions so floatd can be started immediately. TRIGGER when the user asks to generate fake data, seed a data directory, populate test data, create sample journal entries, or set up a development data directory for float.
---

# gen-fake-data skill

Generate a complete float data directory with fake but realistic transactions using `scripts/gen-fake-data/main.go`.

## What gets created

| File | Description |
|------|-------------|
| `config.toml` | Server on port 8080, 3 bank profiles |
| `accounts.journal` | Account declarations (assets, liabilities, expenses, income, equity), with account types, liquidity and a credit limit on the assets and liabilities |
| `prices.journal` | Weekly prices of the two funds held (VTI, VTTHX) |
| `main.journal` | Include directives for all files |
| `rules/chase-checking.rules` | CSV import rules for checking account |
| `rules/chase-savings.rules` | CSV import rules for savings account |
| `rules/amex-credit.rules` | CSV import rules for credit card |
| `YYYY/MM.journal` | One file per requested month with ~25 transactions each |

The opening balances include a house with a mortgage, a brokerage and a retirement account, so Reports › Net worth has something in every section.

Each month includes: two payroll deposits with a retirement contribution, a mortgage payment, a fund purchase, utilities, gas, groceries, streaming subscriptions, restaurant meals, shopping (credit card), payment of last month's credit card statement, and savings interest; every quarter the house gets a new value. The current month stops at today.

## Step 1 — Determine arguments

Ask or infer from context:
- **Output directory** — where to write files. Use `./data` unless the user specifies otherwise or a data directory is already referenced in the conversation.
- **Months** — how many months of history to generate. Default 15, which fills one-year reports; use a higher number (24–60) if the user wants longer ranges.
- **Seed** — omit unless the user wants reproducible output.

## Step 2 — Run the script

```bash
go run ./scripts/gen-fake-data \
  -output-dir <OUTPUT_DIR> \
  -months <N> \
  [-seed <SEED>]
```

Example for a fresh `./data` directory with two years:

```bash
go run ./scripts/gen-fake-data -output-dir ./data -months 24
```

## Step 3 — Validate with hledger

Always confirm the journal is well-formed before reporting success:

```bash
hledger -f <OUTPUT_DIR>/main.journal check
```

If `check` exits non-zero, read the error and fix the underlying issue before continuing.

## Step 4 — Report to the user

Tell the user:
- The output directory (absolute path)
- How many months and total transactions were generated
- That floatd can now be started with:
  ```
  floatd --data-dir <OUTPUT_DIR>
  ```
- The two pre-created user accounts (`admin` / `viewer`) — note the passphrase hashes are placeholder values since auth is not yet implemented
