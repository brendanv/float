# Plan: Focus mode for reviewing transactions, backed by a decision model

Status: PR 1 (client and backtest), PR 2 (suggestions and settings) and PR 3 (the
review page) are done; PR 4 (offer a rule) is not started. The
[backtest](#backtest-results) justified the model tier and changed two of its rules.

## Goal

Review unreviewed transactions one at a time: float shows a card with ranked
category guesses, the user picks one with a number key or accepts the top one
with Enter, and the next card is already loaded. Modelled on Dumpling's Focus
mode: number keys pick, Enter approves, ← undoes; on a phone, swipe right
approves and left defers; after a pick it offers a rule for similar transactions.

The guesses need a backend first. Today a transaction gets a category from a
rule or not at all, and `SuggestRules` is a slow chat completion that proposes
rules, not a category for a transaction.

## Approach

A category guess comes from the first tier that can answer:

1. **Rule**: `rules.Match`. Mostly for transactions imported before the rule existed.
2. **History**: reviewed transactions with the same payee or normalized
   description, ranked by how often each category was used. If there are none,
   those whose payee is this description's merchant (see
   [Matching past payees](#matching-past-payees)).
3. **Decision model**: Jev picks from the user's own category accounts. Asked
   only about merchants with no history at all.

Tiers 1 and 2 are free, local and instant, so focus mode works with no API key,
and only unfamiliar merchants leave the machine.

A decision model fits tier 3 better than the chat client: the answer can only be
one of the options sent (no invented accounts), it returns a probability per
option (which gives the ranking for the number keys), and it is fast and cheap.
It returns no reasoning, so the UI shows where a guess came from
("Rule", "12 past transactions", "Model · 84%") rather than an explanation.

## Jev contract

Called through OpenRouter's Decisions API, so it reuses `OPENROUTER_API_KEY`.

```jsonc
// POST https://openrouter.ai/api/v1/decisions
{
  "model": "typesafe/jev-1.14",
  "provider": { "data_collection": "deny" },
  "state": { "description": "SQ *BLUE BOTTLE 0412", "amount": "-6.50 USD",
             "date": "2026-12-20", "source_account": "liabilities:amex",
             "similar_reviewed": [{ "description": "...", "category": "..." }] },
  "questions": {
    "category": {
      "type": "choice",
      "instructions": "Which category account does this transaction belong to? ...",
      "criteria": { "expenses:dining:coffee": "e.g. Philz, Starbucks",
                    "expenses:groceries": "e.g. Safeway",
                    "none": "No listed category clearly fits" }
    }
  }
}
// → answers.category = { "type": "choice", "choice": "expenses:dining:coffee",
//                        "confidence": 0.81, "probabilities": { ... } }
//   or { "type": "refusal" }; plus usage.cost, truncated
```

| Fact | Source | Effect on the design |
|---|---|---|
| Request/response shapes, refusals, `provider.data_collection`/`zdr`, 402/413/429/529 errors | `@openrouter/sdk` 1.5.290 types | Safe to build against |
| Up to 255 options per choice | Third-party docs | Cap the list; drop least-used accounts first |
| Above ~32 KB of text it switches to a slower, less accurate mode | Search summary | One transaction per request, bounded examples |
| ~$0.042 per 1M input tokens, output free | Search summary of OpenRouter's page | At an assumed 3k tokens each, 1,000 guesses ≈ $0.13 |
| It rarely picks "none" when no option fits, and stays confident | arXiv 2609.39496 and a similar report from another finance app | Never auto-approve on confidence alone |

Everything not marked as SDK types came from search results: the docs sites were
unreachable while planning. PR 1 confirms these with real calls.

## PR 1: Client and backtest (decides whether to continue)

- `internal/ai/decisions.go`: `Client.DecideChoice(ctx, model, state, question)`
  asks one choice question. Chat and decisions share a client and its HTTP
  status checks. Decisions retry 429/5xx once, and treat a refusal or an option
  we didn't send as "no answer".
- `internal/categorize`, a new transport-free package:
  - `History`: an index of reviewed transactions by merchant. `Lookup` is tier 2;
    `Candidates` describes each category account by its most common recent
    merchants and leaves out `*unknown*` accounts. Every lookup takes a date
    bound, so a backtest can't see the future.
  - `Suggester`: runs the tiers and returns ranked guesses with their source, or
    the reason there are none.
- `floatctl categorize eval <data-dir> [--n 200] [--model ...] [--history-only]`:
  takes the newest N reviewed two-posting income and expense transactions, hides
  each one's category and payee (a payee is often added during review), and shows
  the suggester only what is dated before it. Compares **most used** (a baseline:
  the user's most-used accounts for money moving the same way, whatever the
  merchant), **history only**, **model only** and **tiered**, for all
  transactions and separately for seen and new merchants. Rules are left out:
  they have no creation date, so they could give the answer away. Reports top-1,
  top-3, coverage, accuracy by confidence band, latency and cost. Read-only.
  Prints what it will send and asks before sending anything.

**Continue with Jev if**, on merchants with no history, the model's top-3 is
clearly better than the most-used baseline and good enough in absolute terms to
be worth showing. Beating history there would prove nothing, because history
scores 0 on those by definition. If the model falls short, ship focus mode on
tiers 1 and 2; nothing later depends on the model. The eval also sets the
threshold for preselecting a guess and shows how often a wrong guess is a
confident one.

### Backtest results

Run on 2,500 reviewed transactions from a real ledger:

| | top-1 | top-3 |
|---|---|---|
| New merchants (336): most used | 11.3% | 32.4% |
| New merchants (336): Jev | 69.3% | 83.0% |
| Seen merchants (2,164): history | 99.6% | 99.7% |
| Seen merchants (2,164): Jev | 99.1% | 99.4% |

Jev's accuracy by confidence, seen and new merchants together:

| Confidence | Guesses | Right |
|---|---|---|
| < 0.5 | 97 | 20.6% |
| 0.5–0.7 | 42 | 52.4% |
| 0.7–0.9 | 83 | 84.3% |
| >= 0.9 | 2,278 | 99.5% |

Latency was p50 139 ms and p95 248 ms, the whole run cost $0.23, no request
failed, and "none" was chosen for 2.9%.

What follows from it:

- **The model is worth having for new merchants**, by a wide margin over the
  baseline. That was the condition for continuing.
- **Ask the model only when history has no match**, not whenever history is
  indecisive. History was decisive for 2,019 of the seen merchants and right for
  99.9% of those. For the other 145 its first guess was right 139 times; asking
  Jev instead got 138. So the model adds nothing there, and skipping it sends less.
- **Preselect a model guess only at probability >= 0.9.** Below that it is wrong
  too often to be one Enter away from approval.

Most confident guesses in the second table are for seen merchants, so 99.5%
may overstate how reliable >= 0.9 is for new ones. Another reason to preselect only,
never approve.

### Matching past payees

Added after PR 3; the results above are from before it. A raw bank line with no
payee (`CORNER GROCER #0042`) didn't match a reviewed `Corner Grocer | Weekly
groceries`, because raw descriptions were only compared with raw descriptions.
Now, if nothing matches directly, the line's merchant key is compared with the
merchant keys of past payees. Only equal keys match.

- Direct matches win outright instead of being pooled with payee matches, so
  guesses for the "seen merchants" above can't change.
- A payee match means the model isn't asked, so fewer requests are sent.
- It is never preselected, however consistent, because too few have been measured.

The same backtest again, on 2,500 transactions, history only. The eval reports
these matches as "Seen only as a payee":

| | top-1 | consistent matches that were right |
|---|---|---|
| Seen merchants (2,164) | 99.6% (unchanged) | 2,017 of 2,019 |
| Seen only as a payee (12) | 12 of 12 | 9 of 9 |
| New merchants (324, was 336) | none | none |

So the matches look right but are rare: 12 of the 336 merchants that were new
before. Nine consistent ones can't show a rate near 99.9%, and preselecting them
would save very little. If a later eval has many more and they hold up, drop the
exception in `Result.Confident`.

## PR 2: `SuggestCategories` RPC and settings

```proto
// Ranks likely category accounts for transactions. Read-only.
rpc SuggestCategories(SuggestCategoriesRequest) returns (SuggestCategoriesResponse);

message SuggestCategoriesRequest { repeated string fids = 1; } // at most 25
message CategorySuggestions {
  string fid = 1;
  repeated CategoryCandidate candidates = 2; // best first, at most 9
  bool confident = 3;       // top candidate is good enough to preselect
  string unavailable = 4;   // why there are none, e.g. a split or a model error
}
message CategoryCandidate {
  string account = 1;
  SuggestionSource source = 2;  // RULE, HISTORY, MODEL
  double probability = 3;       // model only
  string rule_id = 4;
  int32 history_count = 5;
}
```

- Only transactions with a clear category posting (`rules.CategoryPostingIndex`)
  get guesses. Splits and account-to-account transfers go to the full editor.
- `confident` means a rule matched, history is decisive (and not from payees
  alone), or the model's first
  guess has probability >= 0.9 and it didn't answer "none". The decision lives in
  `internal/categorize`.
- Closed accounts are never suggested from history; past transactions in them
  don't count as a match. Open clearing accounts like `equity:transfers` are fine.
- About 4 model calls in parallel. One failure affects one transaction, never the
  whole response.
- Model answers are cached in memory by FID, transaction content and model, **not**
  in `internal/cache`: every approval bumps the generation and would discard them
  all. Tiers 1 and 2 are recomputed each time, so a merchant categorized a minute
  ago beats an older model answer.
- Settings: `[ai] decision_model` in `config.toml`, empty = off. Sending
  descriptions automatically is new (AI features today run only on a click), so
  it is opt-in and the setting says what is sent.
- Not exposed over MCP: an agent calling it already has a model.

## PR 3: Focus mode UI

**One write per approval.** Add a `set_category_account` bulk edit operation.
`update_unknown_account` only touches accounts containing "unknown", and
`UpdateTransaction` replaces all postings. `BulkEditTransactions` with
`set_category_account` + `mark_reviewed` is a single snapshot and keeps tags,
comments and documents. It rejects asset and liability accounts: with one, no
category posting would be left for undo to change back. Account search on the page
leaves them out too; use the full editor for those.

**Page** `/focus`, reached from the Overview review notice and the Transactions
"Needs review" view:

| Action | Keyboard | Phone |
|---|---|---|
| Pick guess *n* and approve | `1`–`9` | tap |
| Approve the preselected or current category | `Enter` | swipe right |
| Search all accounts | `/` | search button |
| Come back later | `→` | swipe left |
| Undo the last action | `←` | undo button |
| Open the full editor | `e` | edit button |

- The queue is a snapshot of unreviewed FIDs taken on entry, newest first, with a
  progress count and an end screen. "Later" moves a card to the back.
- A category that is already set and isn't `unknown` is preselected; otherwise a
  confident guess is. With neither, nothing is preselected and Enter does nothing.
- "Later" has a clock icon: it is → on a keyboard but a left swipe on a phone, so
  an arrow would mislead.
- Guesses load ahead in batches; a card never waits for them, and account search
  always works.
- Advance immediately and send writes one at a time in the background, because
  each runs `hledger check` under the lock. A failed write puts its card back
  with the error. Leaving the page waits for pending writes. Refresh ledger
  queries on exit, not after every card.
- **Undo needs its own stack.** `UndoSnapshot` only reverts the newest snapshot,
  and undoing twice is a redo, so it can't step back through several cards. Keep
  each card's previous category and send the inverse bulk edit. Hide the undo
  toast on this page. A Pending transaction comes back Unmarked; both count as
  unreviewed.
- Not undoable here: deleting a transaction from the full editor. The page points
  to Snapshots instead.

Tests: mocked specs for keys, swipe, failed writes and running without a model;
one e2e spec that approves, defers and undoes three cards and checks the journal;
a visual baseline.

## PR 4: Offer a rule

After a pick for a merchant with no rule and other unreviewed matches: "Always
use *Coffee* for BLUE BOTTLE? 6 more match". Accepting it creates the rule,
applies it to the matches and drops them from the queue. The pattern is the
escaped normalized description, editable before saving, with no LLM involved.
`PreviewApplyRules` only accepts saved rules, so it needs a draft-rule option to
get the count first.

## Later, if the numbers justify it

- Guesses during import preview and after the daily Stripe import.
- Payee cleanup, or a "is this a transfer?" question in the same request.
- Auto-categorizing (still unreviewed) above a high threshold.

## Decisions (settled)

1. **OpenRouter**, not TypeSafe directly: the key, settings and billing are
   already there, and changing decision model is a config change.
2. **Privacy:** every request sends `data_collection: "deny"`. `zdr: true` is
   stricter, but whether any Jev endpoint qualifies is unconfirmed; if none does,
   calls fail.
3. **A number key approves at once** rather than only selecting, since undo is
   one key.
