// Categorical series colors (CSS variables from style.css, so they follow
// the light/dark theme). Assign in this order and never cycle: callers with
// more categories than slots fold the remainder into an "Other" bucket.
export const SERIES_COLORS = [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `var(--chart-${i})`);

// foldToOther keeps the first `SERIES_COLORS.length - 1` items and sums the
// rest into one `{ [nameKey]: "Other" }` item when there are more items than
// colors. Items must already be sorted by importance.
export function foldToOther(items, { nameKey = "name", valueKey = "amount" } = {}) {
  if (items.length <= SERIES_COLORS.length) return items;
  const keep = SERIES_COLORS.length - 1;
  const rest = items.slice(keep).reduce((sum, item) => sum + item[valueKey], 0);
  return [...items.slice(0, keep), { [nameKey]: "Other", [valueKey]: rest, isOther: true }];
}

// One fixed color per account type (slugs from ListAccountKinds), so a type
// looks the same in every chart, list and range. A debt shares the color of
// what it paid for. The order of the asset colors matters: types next to each
// other in a stack must stay distinguishable (color-blind too), also when one
// between them is missing.
const KIND_COLORS = {
  cash: "var(--chart-4)",
  investments: "var(--chart-3)",
  retirement: "var(--chart-8)",
  "real-estate": "var(--chart-1)",
  mortgage: "var(--chart-1)",
  vehicle: "var(--chart-6)",
  "auto-loan": "var(--chart-6)",
  "other-asset": "var(--chart-5)",
  "other-debt": "var(--chart-5)",
  "credit-card": "var(--chart-2)",
  "student-loan": "var(--chart-7)",
};

// kindColor returns a type's color. Accounts without a type are neutral, and
// so is a slug from a hand-edited journal, in a darker shade.
export function kindColor(kind) {
  if (!kind) return "var(--acct-other)";
  return Object.hasOwn(KIND_COLORS, kind) ? KIND_COLORS[kind] : "var(--muted-foreground)";
}
