import { ledgerClient } from "@/client.js";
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
  const total = report?.total?.[0];
  const known = rows.length > 0;
  return {
    assets,
    liabilities,
    netWorth: known ? parseFloat(total?.quantity) || 0 : null,
    commodity: total?.commodity ?? assets?.[0]?.commodity ?? liabilities?.[0]?.commodity ?? "USD",
  };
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
  const d = new Date(now.getFullYear(), now.getMonth() - months, 1);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-01`;
}

// netWorthTimeseriesQuery is the React Query options object for
// GetNetWorthTimeseries from `begin` to now.
export function netWorthTimeseriesQuery(begin) {
  return {
    queryKey: queryKeys.netWorthTimeseries(begin),
    queryFn: () => ledgerClient.getNetWorthTimeseries({ begin, end: "" }),
  };
}

// firstQuantity reads the first amount of a single-commodity (valued) list.
export function firstQuantity(amounts) {
  if (!amounts || amounts.length === 0) return 0;
  return parseFloat(amounts[0].quantity) || 0;
}

// netWorthChanges compares the current net worth with:
// - monthChange: the end of the previous calendar month (the latest snapshot
//   starting before this month; snapshots are labeled by period start and
//   hold the end-of-period balance). `prevMonth` is that snapshot's month name.
// - ytdChange: the end of last December (the latest snapshot starting before
//   this year). Null when the fetched range doesn't reach back that far.
// - rangeChange: the first snapshot in `snapshots`, i.e. since the start of
//   the fetched range.
// Values are null when unknown.
export function netWorthChanges(snapshots, current) {
  const list = (snapshots || []).filter((s) => s.date);
  const now = new Date();
  const monthStart = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-01`;
  const prev = list.findLast((s) => s.date < monthStart);
  const year = now.getFullYear().toString();
  const lastDecember = list.findLast((s) => s.date < `${year}-01-01`);
  const first = list[0];
  const known = current !== null && current !== undefined;
  return {
    monthChange: known && prev ? current - firstQuantity(prev.netWorth) : null,
    prevMonth: prev ? monthName(parseInt(prev.date.slice(5, 7), 10)) : "",
    ytdChange: known && lastDecember ? current - firstQuantity(lastDecember.netWorth) : null,
    rangeChange: known && first && first !== list[list.length - 1] ? current - firstQuantity(first.netWorth) : null,
    rangeStart: first?.date ?? "",
  };
}

const SHORT_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// shortMonthLabel formats "2025-04-01" as "Apr ’25".
export function shortMonthLabel(dateStr) {
  if (!dateStr) return "";
  const [year, month] = dateStr.split("-");
  return `${SHORT_MONTHS[parseInt(month, 10) - 1]} ’${year.slice(2)}`;
}

// deltaTone maps a change to a DeltaChip tone: up is inflow, down is below.
export function deltaTone(change) {
  if (change === null || change === undefined || change === 0) return "ink";
  return change > 0 ? "inflow" : "below";
}
