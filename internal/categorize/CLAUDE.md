# internal/categorize

Guesses the category account of one transaction. Read-only and transport-free; the caller supplies transactions, rules, accounts and the model client. Plan and rationale: `docs/plans/focus-mode.md`.

`Suggester.Suggest` stops at the first tier that answers:

1. **Rule**: `rules.Match`, if the rule sets an account.
2. **History**: reviewed transactions with the same merchant key or payee, when seen at least twice and 80% agree (`decisiveCount`, `decisiveShare`). An inconclusive ranking is still returned if the model has nothing.
3. **Model**: a `Decider` (`*ai.Client`) picks from `Suggester.Accounts`. Nil = tiers 1 and 2 only.

`History.Lookup` and `Suggester.FromModel` run one tier alone and `Combine` merges them, so `floatctl categorize eval` can compare them without asking the model twice. `History.MostUsed` is that eval's baseline (most-used accounts for the same direction of money, whatever the merchant), not a tier.

## Invariants

- **History is only what the user confirmed**: `ReviewedCategory` requires `Cleared` and a category that isn't an `unknown` account.
- **Date bounds are strict and apply everywhere**: lookups, similar examples, and the merchants describing each option. Anything new derived from history must go through `History.until`, or backtests will see the future.
- **`Target` never holds the current category**, so it can't be sent to the model.
- **A merchant key is never empty or generic** (`merchantKey`): a description made only of a processor prefix and numbers keeps its full text.
- **`modelState` and the options are everything that leaves the machine.** If you add to them, update the notice `floatctl categorize eval` prints.
- Requests stay well under 32 KB, above which decision models get slower and less accurate. See the limits at the top of `model.go`.

History can suggest an account the model isn't offered: a closed one, or a clearing account like `equity:transfers`.
