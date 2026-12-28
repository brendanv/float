// The net worth reports for mocked tests. A household is
//   { rows: [[section, kind, ({ day, month }) => dollars]], liquid, creditLimit, hasLiquidAccounts }
// with rows in the order the server returns them and `liquid` the weight of
// each liquid kind (1 asset, -1 debt). A row's balance depends on how long
// before "today" it is (`day` and `month` are 0 or negative), and "today" is
// the last day of the requested range, so charts look alive on any real date
// and every range ends in the same balances. A row can return a list of
// amounts instead of dollars. mock-api.js has the default household, which
// agrees with the other mocked balances.

const DAY_MS = 24 * 60 * 60 * 1000;

// Used for an open bound of a monthly range: the first and last journal month.
const JOURNAL_BEGIN = "2025-04-01";
const JOURNAL_END = "2026-04-01";

const wave = (day, length) => Math.sin(day / length);

// A household with something in most account types, for the full page.
export const HOUSEHOLD = {
  rows: [
    ["ASSETS", "cash", ({ day }) => 23400 + 9 * day + 1500 * wave(day, 9)],
    ["ASSETS", "investments", ({ day }) => 64000 + 24 * day + 2500 * wave(day, 23)],
    ["ASSETS", "retirement", ({ day }) => 210000 + 58 * day + 4000 * wave(day, 31)],
    ["ASSETS", "real-estate", ({ day }) => 550000 + 900 * Math.ceil(day / 30)],
    ["ASSETS", "vehicle", ({ day }) => 18000 - 7 * day],
    ["LIABILITIES", "credit-card", ({ day }) => 3460 + 1200 * wave(day, 5)],
    ["LIABILITIES", "mortgage", ({ day }) => 410000 - 26 * day],
    ["LIABILITIES", "auto-loan", ({ day }) => 6200 - 13 * day],
  ],
  liquid: { cash: 1, investments: 1, "credit-card": -1 },
  creditLimit: 55000,
};

const parse = (date) => Date.parse(`${date}T00:00:00Z`);
const format = (ms) => new Date(ms).toISOString().slice(0, 10);

function addPeriods(ms, interval, n) {
  if (interval === "DAY") return ms + n * DAY_MS;
  if (interval === "WEEK") return ms + n * 7 * DAY_MS;
  const d = new Date(ms);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, d.getUTCDate());
}

// A date in months, with a month's end as a whole number.
function months(ms) {
  const d = new Date(ms);
  const length = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0)).getUTCDate();
  return 12 * d.getUTCFullYear() + d.getUTCMonth() + d.getUTCDate() / length;
}

const usd = (cents) => [{ commodity: "USD", quantity: (cents / 100).toFixed(2) }];

// mockNetWorthBreakdown answers a GetNetWorthBreakdown request (proto JSON)
// the way floatd does, and throws where it answers InvalidArgument.
export function mockNetWorthBreakdown({ begin = "", end = "", interval: requested } = {}, { rows, liquid = {}, hasLiquidAccounts }) {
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
  const today = asOf.at(-1);

  // Lists of amounts, with USD in cents so that the totals add up exactly.
  const cells = rows.map(([, , balance]) => asOf.map((ms) => {
    const value = balance({ day: (ms - today) / DAY_MS, month: months(ms) - months(today) });
    const amounts = Array.isArray(value) ? value : [{ commodity: "USD", quantity: value }];
    const inUsd = amounts.find((a) => a.commodity === "USD");
    return { cents: Math.round(100 * (inUsd?.quantity ?? 0)), other: amounts.filter((a) => a !== inUsd) };
  }));
  const amounts = (cell) => ({ amounts: [...cell.other, ...(cell.cents ? usd(cell.cents) : [])] });
  const total = (weight) => asOf.map((_, i) => {
    const counted = rows.flatMap(([section, kind], r) => (weight(section, kind) ? [{ ...cells[r][i], weight: weight(section, kind) }] : []));
    return amounts({
      cents: counted.reduce((sum, c) => sum + c.weight * c.cents, 0),
      other: counted.flatMap((c) => c.other),
    });
  });

  return {
    periods: starts.map((ms, i) => ({ startDate: format(ms), asOfDate: format(asOf[i]) })),
    rows: rows.map(([section, kind], r) => ({
      section: `ACCOUNT_SECTION_${section}`,
      kind,
      perPeriodAmounts: cells[r].map(amounts),
    })),
    assets: total((section) => (section === "ASSETS" ? 1 : 0)),
    liabilities: total((section) => (section === "LIABILITIES" ? 1 : 0)),
    netWorth: total((section) => (section === "ASSETS" ? 1 : -1)),
    liquidNetWorth: total((_, kind) => liquid[kind] ?? 0),
    hasLiquidAccounts: hasLiquidAccounts ?? Object.keys(liquid).length > 0,
  };
}

// mockNetWorthReports derives a household's other net worth mocks: the
// summary rows, the monthly timeseries and the use of its credit limit.
export function mockNetWorthReports(household) {
  const monthly = mockNetWorthBreakdown({}, household);
  const now = (field) => monthly[field].at(-1).amounts;
  const negate = (amounts) => amounts.map((a) => ({ ...a, quantity: String(-a.quantity) }));
  const summaryRows = household.rows.length === 0 ? [] : [
    { fullName: "assets", displayName: "assets", amounts: now("assets") },
    { fullName: "liabilities", displayName: "liabilities", amounts: negate(now("liabilities")) },
  ];
  const card = monthly.rows.find((r) => r.kind === "credit-card")?.perPeriodAmounts.at(-1).amounts;
  const limit = { commodity: "USD", quantity: String(household.creditLimit) };
  return {
    summaryRows,
    summaryTotal: now("netWorth"),
    snapshots: monthly.periods.map((p, i) => ({
      date: p.startDate,
      assets: monthly.assets[i].amounts,
      liabilities: monthly.liabilities[i].amounts,
      netWorth: monthly.netWorth[i].amounts,
    })),
    creditUtilization: {
      utilization: household.creditLimit
        ? [{ limit, used: card, lines: [{ account: "liabilities:card", limit, accounts: [{ account: "liabilities:card", used: card }] }] }]
        : [],
    },
  };
}
