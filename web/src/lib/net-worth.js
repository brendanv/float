import { ledgerClient } from "@/client.js";
import { AccountSection, ReportInterval } from "@/gen/float/v1/ledger_pb.js";
import { keepPreviousData } from "@tanstack/react-query";
import { queryKeys } from "@/query-keys.js";
import { monthName } from "@/format.js";
import { OPEN_ACCOUNTS_QUERY } from "@/lib/accounts";

// Shared by Overview and Reports › Net worth so both read the same
// net-worth summary and GetNetWorthTimeseries query (and cache entries).

// NET_WORTH_SUMMARY_PARAMS is the current net worth as one hledger report:
// top-level asset and liability balances of open accounts, valued today.
// The report total is hledger's net worth. floatd pre-warms exactly this
// query (openAssetLiabilityQuery in internal/server/ledger/warm.go); keep in sync.
export const NET_WORTH_SUMMARY_PARAMS = {
  depth: 1,
  value: "now,USD",
  query: [...OPEN_ACCOUNTS_QUERY, "type:AL"],
};

// netWorthSummaryQuery is the React Query options object for the summary.
export function netWorthSummaryQuery() {
  return {
    queryKey: queryKeys.balances(NET_WORTH_SUMMARY_PARAMS),
    queryFn: () => ledgerClient.getBalances(NET_WORTH_SUMMARY_PARAMS),
  };
}

// netWorthSummary picks the assets and liabilities rows and hledger's total
// out of the summary report. `netWorth` is null until the report has rows.
export function netWorthSummary(report) {
  const rows = report?.rows || [];
  const assets = rows.find((r) => r.fullName === "assets")?.amounts;
  const liabilities = rows.find((r) => r.fullName === "liabilities")?.amounts;
  const total = usdAmount(report?.total) ?? report?.total?.[0];
  const known = rows.length > 0;
  return {
    assets,
    liabilities,
    netWorth: known ? parseFloat(total?.quantity) || 0 : null,
    commodity: total?.commodity ?? assets?.[0]?.commodity ?? liabilities?.[0]?.commodity ?? "USD",
  };
}

// isoDate formats a local date as "YYYY-MM-DD".
function isoDate(d) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// timeseriesBegin returns the first of the month `months` months before the
// current one (local time), or "" for all history. The bound must be
// month-aligned: a mid-month begin makes hledger anchor every period to that
// day (Dec 20 – Jan 19, ...), so period labels and month-over-month changes
// stop lining up with calendar months (and floatd can't serve it from the
// cached full-history report). The extra month gives a baseline snapshot:
// its end-of-month value is the net worth at the start of the range.
export function timeseriesBegin(months) {
  if (!months) return "";
  const now = new Date();
  return isoDate(new Date(now.getFullYear(), now.getMonth() - months, 1));
}

// netWorthTimeseriesQuery is the React Query options object for
// GetNetWorthTimeseries from `begin` to now.
export function netWorthTimeseriesQuery(begin) {
  return {
    queryKey: queryKeys.netWorthTimeseries(begin),
    queryFn: () => ledgerClient.getNetWorthTimeseries({ begin, end: "" }),
  };
}

// usdAmount picks the USD amount out of a list valued in USD. A commodity
// without a USD price keeps its own amount next to it, in no useful order.
export function usdAmount(amounts) {
  return amounts?.find((a) => a.commodity === "USD");
}

// firstQuantity reads a valued list as one number: its USD amount, or the
// first one if nothing in it could be valued.
export function firstQuantity(amounts) {
  return parseFloat((usdAmount(amounts) ?? amounts?.[0])?.quantity) || 0;
}

// netWorthChanges compares the current net worth with:
// - monthChange: the end of the previous calendar month (the latest snapshot
//   starting before this month; snapshots are labeled by period start and
//   hold the end-of-period balance). `prevMonth` is that snapshot's month name.
// - ytdChange: the end of last December (the latest snapshot starting before
//   this year). Null when the fetched range doesn't reach back that far.
// Values are null when unknown.
export function netWorthChanges(snapshots, current) {
  const list = (snapshots || []).filter((s) => s.date);
  const now = new Date();
  const monthStart = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-01`;
  const prev = list.findLast((s) => s.date < monthStart);
  const year = now.getFullYear().toString();
  const lastDecember = list.findLast((s) => s.date < `${year}-01-01`);
  const known = current !== null && current !== undefined;
  return {
    monthChange: known && prev ? current - firstQuantity(prev.netWorth) : null,
    prevMonth: prev ? monthName(parseInt(prev.date.slice(5, 7), 10)) : "",
    ytdChange: known && lastDecember ? current - firstQuantity(lastDecember.netWorth) : null,
  };
}

// NET_WORTH_RANGES are the ranges of Reports › Net worth. `since` completes
// "+$950.00 …"; the open range is described by its first period instead.
export const NET_WORTH_RANGES = [
  { id: "3M", interval: ReportInterval.DAY, months: 3, since: "past 3 months" },
  { id: "1Y", interval: ReportInterval.WEEK, days: 53 * 7, since: "past year" },
  { id: "2Y", interval: ReportInterval.MONTH, months: 24, since: "past 2 years" },
  { id: "5Y", interval: ReportInterval.MONTH, months: 60, since: "past 5 years" },
  { id: "All", interval: ReportInterval.MONTH },
];

// breakdownRequest is the GetNetWorthBreakdown request for a range, from
// local calendar dates (adding milliseconds would slip a day at a DST change).
// Days and weeks end today, so `end` is tomorrow; weeks need a multiple of 7
// days for that. Months run from a 1st to the next 1st, which floatd serves
// from one cached report; their last period ends after today, at the end of
// this month. The first period is the baseline that changes are measured from.
export function breakdownRequest({ interval, months, days }, now = new Date()) {
  const [y, m, d] = [now.getFullYear(), now.getMonth(), now.getDate()];
  if (interval === ReportInterval.MONTH) {
    return { begin: timeseriesBegin(months), end: isoDate(new Date(y, m + 1, 1)), interval };
  }
  const end = new Date(y, m, d + 1);
  let begin = new Date(y, m, d + 1 - (days ?? 0));
  if (months) {
    const first = new Date(end.getFullYear(), end.getMonth() - months, 1);
    const lastDay = new Date(first.getFullYear(), first.getMonth() + 1, 0).getDate();
    begin = new Date(first.getFullYear(), first.getMonth(), Math.min(end.getDate(), lastDay));
  }
  return { begin: isoDate(begin), end: isoDate(end), interval };
}

// netWorthBreakdownQuery is the React Query options object for a range's
// report. The result carries its range: while another one loads, the page
// keeps showing this one and must keep describing it as what it is.
export function netWorthBreakdownQuery(range) {
  const request = breakdownRequest(range);
  return {
    queryKey: queryKeys.netWorthBreakdown(request),
    queryFn: async () => ({ range, report: await ledgerClient.getNetWorthBreakdown(request) }),
    placeholderData: keepPreviousData,
  };
}

export function creditUtilizationQuery() {
  return {
    queryKey: queryKeys.creditUtilization(),
    queryFn: () => ledgerClient.getCreditUtilization({}),
  };
}

const toCents = (n) => Math.round(n * 100) / 100;

const usdSeries = (lists) => lists.map(({ amounts }) => parseFloat(usdAmount(amounts)?.quantity) || 0);

// changeOver is last minus first, or null without two periods to compare.
// Undefined points (an unknown ratio) make it null too.
function changeOver(values) {
  const change = values.at(-1) - values[0];
  return values.length > 1 && Number.isFinite(change) ? change : null;
}

const series = (values) => ({ values, current: values.at(-1), change: changeOver(values) });

function money(lists) {
  const s = series(usdSeries(lists));
  return { ...s, change: s.change === null ? null : toCents(s.change) };
}

const isUnpriced = (a) => a.commodity !== "USD" && parseFloat(a.quantity) !== 0;

// readBreakdown turns a GetNetWorthBreakdown response into numbers to draw.
// Each figure is { values, current, change }: USD per period, the last one,
// and last minus first. Totals are the report's own.
// - assetRows, debtRows: one figure per account type, plus `kind`, its `share`
//   of the section now, and `unpriced`, the current amounts without a USD
//   price (left out of every figure).
// - liquid: null if no account counts as liquid.
// - debtRatio: debt / assets; points are undefined without assets.
// - homeEquity: see readHomeEquity.
// - unpriced: commodities left out { now, earlier } (the latter only in
//   periods before the last).
export function readBreakdown(report) {
  const { periods } = report;
  const assets = money(report.assets);
  const liabilities = money(report.liabilities);
  const rowsOf = (section, total) => withShares(
    report.rows.filter((r) => r.section === section).map((r) => ({
      kind: r.kind,
      ...money(r.perPeriodAmounts),
      unpriced: (r.perPeriodAmounts.at(-1)?.amounts ?? []).filter(isUnpriced),
    })),
    total.current,
  );
  return {
    periods,
    assets,
    liabilities,
    netWorth: money(report.netWorth),
    liquid: report.hasLiquidAccounts ? money(report.liquidNetWorth) : null,
    debtRatio: series(assets.values.map((a, i) => (a > 0 ? Math.max(liabilities.values[i], 0) / a : undefined))),
    assetRows: rowsOf(AccountSection.ASSETS, assets),
    debtRows: rowsOf(AccountSection.LIABILITIES, liabilities),
    homeEquity: readHomeEquity(report.rows),
    unpriced: unpricedCommodities(report.rows),
  };
}

function unpricedCommodities(rows) {
  const names = (lists) => new Set(lists.flatMap(({ amounts }) => amounts.filter(isUnpriced).map((a) => a.commodity)));
  const now = names(rows.flatMap((r) => r.perPeriodAmounts.slice(-1)));
  const ever = names(rows.flatMap((r) => r.perPeriodAmounts));
  return { now: [...now].sort(), earlier: [...ever].filter((c) => !now.has(c)).sort() };
}

// unpricedText says which commodities are left out. Those missing today matter
// most: the ones that only lack an earlier price are named if there are none.
export function unpricedText({ now, earlier }) {
  const missing = now.length > 0 ? now : earlier;
  const names = missing.length > 4 ? `${missing.slice(0, 3).join(", ")} and ${missing.length - 3} more` : missing.join(", ");
  const [have, are] = missing.length === 1 ? ["has", "is"] : ["have", "are"];
  return now.length > 0
    ? `${names} ${have} no USD price and ${are} left out of these figures.`
    : `${names} ${have} no USD price for the start of this range and ${are} left out there.`;
}

// readHomeEquity compares all real estate with all mortgages, or returns null
// if the report doesn't have both. Points are undefined where a comparison
// would mislead:
// - home, mortgage: where the balance is known only in unpriced commodities;
//   that isn't zero.
// - equity: also where a mortgage has no real estate value to set it against
//   (the loan is booked days before the house, or paid off days after a sale).
// - ltv (mortgage / home): wherever there is no real estate value. An overpaid
//   mortgage counts as 0%.
// unpriced has the commodities left out, as in readBreakdown.
function readHomeEquity(rows) {
  const find = (section, kind) => rows.find((r) => r.section === section && r.kind === kind);
  const homeRow = find(AccountSection.ASSETS, "real-estate");
  const mortgageRow = find(AccountSection.LIABILITIES, "mortgage");
  if (!homeRow || !mortgageRow) return null;

  const known = ({ perPeriodAmounts: lists }) => usdSeries(lists).map(
    (value, i) => (value === 0 && lists[i].amounts.some(isUnpriced) ? undefined : value),
  );
  const home = known(homeRow);
  const mortgage = known(mortgageRow);
  const equity = home.map((value, i) => {
    const owed = mortgage[i];
    if (value === undefined || owed === undefined || (value <= 0 && owed > 0)) return undefined;
    return toCents(value - owed);
  });
  return {
    home,
    mortgage,
    equity: series(equity),
    ltv: series(home.map((value, i) => (
      value > 0 && mortgage[i] !== undefined ? Math.max(mortgage[i], 0) / value : undefined
    ))),
    unpriced: unpricedCommodities([homeRow, mortgageRow]),
  };
}

// withShares adds each row's share of its section. A negative row (an
// overdrawn account, an overpaid card) has none, and is taken back out of the
// reported total so that the others still are parts of 100%.
function withShares(rows, total) {
  const whole = rows.reduce((left, r) => (r.current < 0 ? left - r.current : left), total);
  return rows.map((r) => ({ ...r, share: r.current >= 0 && whole > 0 ? r.current / whole : null }));
}

const SHORT_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// shortMonthLabel formats "2025-04-01" as "Apr ’25".
export function shortMonthLabel(dateStr) {
  if (!dateStr) return "";
  const [year, month] = dateStr.split("-");
  return `${SHORT_MONTHS[parseInt(month, 10) - 1]} ’${year.slice(2)}`;
}

// periodLabel names a period of a breakdown: "Apr 2025" for a month, else the
// day its balances are from, "Apr 7, 2025".
export function periodLabel({ asOfDate }, interval) {
  const [year, month, day] = asOfDate.split("-");
  const name = SHORT_MONTHS[parseInt(month, 10) - 1];
  return interval === ReportInterval.MONTH ? `${name} ${year}` : `${name} ${parseInt(day, 10)}, ${year}`;
}

// deltaTone maps a change to a DeltaChip tone: up is inflow, down is below.
export function deltaTone(change) {
  if (change === null || change === undefined || change === 0) return "ink";
  return change > 0 ? "inflow" : "below";
}
