import { Link } from "@tanstack/react-router";
import { Amount } from "@/components/amount.jsx";
import { formatPercent } from "@/format.js";
import { kindColor } from "@/lib/chart-colors";
import { deltaTone } from "@/lib/net-worth.js";
import { cn } from "@/lib/utils";

const CHANGE_CLASS = { inflow: "text-inflow", below: "text-below", ink: "text-faint" };

// ShareBar draws a part of a whole. `ratio` is clamped to the track, and a
// part too small to see still leaves a mark.
export function ShareBar({ ratio, color, className, children, ...props }) {
  const width = Math.min(Math.max(ratio ?? 0, 0), 1) * 100;
  return (
    <div className={cn("relative h-2 rounded-full bg-border", className)} {...props}>
      {width > 0 && (
        <div className="h-full min-w-1 rounded-full" style={{ width: `${width}%`, backgroundColor: color }} />
      )}
      {children}
    </div>
  );
}

// BreakdownList shows what one side of the balance sheet consists of: a row
// per account type (assetRows/debtRows of readBreakdown), largest first and
// accounts without a type last. `of` names the whole ("assets", "debts");
// `rising` says whether a growing balance is good or bad news.
export function BreakdownList({ rows, labelOf, of, rising, since }) {
  const sorted = [...rows].sort((a, b) => (!a.kind) - (!b.kind) || b.current - a.current);
  return (
    <ul className="flex flex-col gap-5">
      {sorted.map((row) => {
        const label = labelOf(row.kind);
        return (
          <li key={row.kind} data-slot="breakdown-row" data-kind={row.kind} className="flex flex-col gap-1.5">
            <div className="flex items-baseline gap-3">
              <span
                aria-hidden="true"
                className="size-2.5 shrink-0 rounded-full"
                style={{ backgroundColor: kindColor(row.kind) }}
              />
              <span className="-ml-0.5 min-w-0 flex-1 truncate" title={label}>{label}</span>
              <span className="w-10 text-right text-control text-muted-foreground">
                {row.share === null ? <span className="text-faint">—</span> : formatPercent(row.share)}
              </span>
              <Amount
                value={row.current}
                commodity="USD"
                tone={row.current < 0 && rising === "good" ? "below" : "ink"}
                className="min-w-28 text-right font-medium"
              />
            </div>
            <ShareBar
              ratio={row.share}
              color={kindColor(row.kind)}
              role="img"
              aria-label={row.share === null ? `${label}: not part of ${of}` : `${label}: ${formatPercent(row.share)} of ${of}`}
            />
            <div className="flex min-h-5 items-baseline gap-3 text-control">
              <RowNote row={row} />
              {row.change !== null && (
                <span className={cn("ml-auto whitespace-nowrap", CHANGE_CLASS[deltaTone(rising === "good" ? row.change : -row.change)])}>
                  {row.change === 0 ? "No change" : <Amount value={row.change} commodity="USD" signed />}
                  <span className="sr-only"> {since}</span>
                </span>
              )}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

function RowNote({ row }) {
  return (
    <span className="flex min-w-0 flex-col gap-0.5 text-faint">
      {!row.kind && (
        <Link
          to="/accounts"
          search={{ setTypes: true }}
          className="touch-target w-fit rounded-sm text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
        >
          Set account types
        </Link>
      )}
      {row.unpriced.length > 0 && (
        <span className="break-words">
          Not counted: <UnpricedAmounts amounts={row.unpriced} />
        </span>
      )}
    </span>
  );
}

const MAX_UNPRICED = 2;

// UnpricedAmounts lists amounts that have no price in the report's currency.
export function UnpricedAmounts({ amounts }) {
  const more = amounts.length - MAX_UNPRICED;
  return (
    <>
      {amounts.slice(0, MAX_UNPRICED).map((a, i) => (
        <span key={a.commodity}>{i > 0 && ", "}<Amount value={a.quantity} commodity={a.commodity} /></span>
      ))}
      {more > 0 && ` and ${more} more`}
    </>
  );
}
