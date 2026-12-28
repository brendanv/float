# internal/categorize

Guesses the category account of one transaction. Read-only and transport-free; the caller supplies transactions, rules, accounts and the model client. Plan and rationale: `docs/plans/focus-mode.md`.

`Suggester.Suggest` stops at the first tier that has a guess:

1. **Rule**: `rules.Match`, if the rule sets an account.
2. **History**: reviewed transactions with the same merchant key or payee, ranked by count. Transactions in `Suggester.Closed` accounts don't count at all. It is `Decisive` when seen at least twice and 80% agree (`decisiveCount`, `decisiveShare`). If nothing matches, the raw merchant key is compared with past payees (`Result.PayeeOnly`), so `CORNER GROCER #0042` finds `Corner Grocer | Weekly groceries`.
3. **Model**: a `Decider` (`*ai.Client`) picks from `Suggester.Accounts` (see `CategoryAccounts`), only if history has no match at all, by payee included. In backtests it was no better than history for seen merchants, even indecisive ones. Nil = tiers 1 and 2 only.

`Result.Confident` decides whether the first guess may be preselected: a rule, a decisive history that isn't `PayeeOnly`, or a model probability of at least `confidentProbability` without `NoneFits`.

`AnswerCache` reuses model answers across Suggesters, per FID, `Target`, model and set of offered accounts, so a renamed, closed or new account asks again. It never holds failures or refusals. Rules and history are recomputed every time and win over a cached answer.

`History.Lookup` and `Suggester.FromModel` run one tier alone and `Combine` merges them, so `floatctl categorize eval` can compare them without asking the model twice. `Combine` must follow the same rule as `Suggest`, or the eval's "tiered" row stops measuring what ships. The eval's `Lookup` does count accounts that are now closed, since they were open at the time. `History.MostUsed` is that eval's baseline (most-used accounts for the same direction of money, whatever the merchant), not a tier.

## Invariants

- **History is only what the user confirmed**: `ReviewedCategory` requires `Cleared` and a category that isn't an `unknown` account.
- **Date bounds are strict and apply everywhere**: lookups, similar examples, and the merchants describing each option. Anything new derived from history must go through `History.until`, or backtests will see the future.
- **Past payees are a fallback, never mixed with direct matches**, so they can't change a guess that direct matches already make. Compare them by `merchantKey` on both sides (`byPayeeMerchant`), whole keys only: `payeeKey` normalizes differently. The reverse, a target's payee against past raw descriptions, is left out on purpose: such a target almost always matches by its own raw text or payee, and the eval strips payees, so it couldn't be measured.
- **`PayeeOnly` history is never preselected**: the backtest found only 9 consistent matches (all right), too few to rely on. The eval's "Seen only as a payee" rows measure it.
- **`Target` never holds the current category**, so it can't be sent to the model.
- **A merchant key is never empty or generic** (`merchantKey`): a description made only of a processor prefix and numbers keeps its full text.
- **`modelState` and the options are everything that leaves the machine.** If you add to them, update the notice `floatctl categorize eval` prints and the one on the Settings page (`DecisionModelSetting` in `web/src/pages/settings.jsx`).
- Requests stay well under 32 KB, above which decision models get slower and less accurate. See the limits at the top of `model.go`.

History can suggest an open account the model isn't offered, such as a clearing account like `equity:transfers`.
