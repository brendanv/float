// GetNetWorthBreakdown for mocked tests: balances that are a fixed function of
// the date, so every range and interval agrees on them. The household is larger
// than the one behind the balances in mock-api.js, to have a value in most
// account types.

const DAY_MS = 24 * 60 * 60 * 1000;
const EPOCH = Date.UTC(2025, 0, 1);

// Used for an open bound of a monthly range: the first and last journal month.
const JOURNAL_BEGIN = "2025-04-01";
const JOURNAL_END = "2026-04-01";

const wave = (day, length) => Math.sin(day / length);

// [section, kind, dollars after `day` days], in the order the server returns.
const ROWS = [
  ["ASSETS", "cash", (d) => 18500 + 6 * d + 1500 * wave(d, 9)],
  ["ASSETS", "investments", (d) => 64000 + 24 * d + 2500 * wave(d, 23)],
  ["ASSETS", "retirement", (d) => 182000 + 58 * d + 4000 * wave(d, 31)],
  ["ASSETS", "real-estate", (d) => 420000 + 900 * Math.floor(d / 30)],
  ["ASSETS", "vehicle", (d) => 21000 - 7 * d],
  ["ASSETS", "", () => 3200], // no account type set
  ["LIABILITIES", "credit-card", (d) => 1230 + 600 * wave(d, 5)],
  ["LIABILITIES", "mortgage", (d) => 298000 - 26 * d],
  ["LIABILITIES", "auto-loan", (d) => Math.max(0, 14500 - 13 * d)],
];
const LIQUID = { cash: 1, investments: 1, "credit-card": -1 };

const parse = (date) => Date.parse(`${date}T00:00:00Z`);
const format = (ms) => new Date(ms).toISOString().slice(0, 10);

function addPeriods(ms, interval, n) {
  if (interval === "DAY") return ms + n * DAY_MS;
  if (interval === "WEEK") return ms + n * 7 * DAY_MS;
  const d = new Date(ms);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, d.getUTCDate());
}

// mockNetWorthBreakdown answers a GetNetWorthBreakdown request (proto JSON)
// the way floatd does, and throws where it answers InvalidArgument.
export function mockNetWorthBreakdown({ begin = "", end = "", interval: requested } = {}) {
  let interval = (requested ?? "").replace("REPORT_INTERVAL_", "");
  if (interval === "" || interval === "UNSPECIFIED") interval = "MONTH";
  if (interval !== "MONTH" && (!begin || !end)) throw new Error("begin and end are required");
  const from = parse(begin || JOURNAL_BEGIN);
  const to = parse(end || JOURNAL_END);
  if (begin && end && !(from < to)) throw new Error("begin must be before end");

  const starts = [from];
  for (let next = addPeriods(from, interval, 1); next < to; next = addPeriods(from, interval, starts.length)) {
    starts.push(next);
  }
  if (starts.length > (interval === "MONTH" ? 1200 : 400)) throw new Error("range has too many periods");
  // A period that contains `end` is not cut off there.
  const asOf = starts.map((_, i) => addPeriods(from, interval, i + 1) - DAY_MS);

  // In cents, so that the totals add up exactly.
  const cents = ROWS.map(([, , dollars]) => asOf.map((ms) => Math.round(100 * dollars((ms - EPOCH) / DAY_MS))));
  const amounts = (perPeriod) =>
    perPeriod.map((c) => ({ amounts: [{ commodity: "USD", quantity: (c / 100).toFixed(2) }] }));
  const total = (weight) =>
    asOf.map((_, i) => ROWS.reduce((sum, [section, kind], r) => sum + weight(section, kind) * cents[r][i], 0));

  return {
    periods: starts.map((ms, i) => ({ startDate: format(ms), asOfDate: format(asOf[i]) })),
    rows: ROWS.map(([section, kind], r) => ({
      section: `ACCOUNT_SECTION_${section}`,
      kind,
      perPeriodAmounts: amounts(cents[r]),
    })),
    assets: amounts(total((section) => (section === "ASSETS" ? 1 : 0))),
    liabilities: amounts(total((section) => (section === "LIABILITIES" ? 1 : 0))),
    netWorth: amounts(total((section) => (section === "ASSETS" ? 1 : -1))),
    liquidNetWorth: amounts(total((_, kind) => LIQUID[kind] ?? 0)),
    hasLiquidAccounts: true,
  };
}
