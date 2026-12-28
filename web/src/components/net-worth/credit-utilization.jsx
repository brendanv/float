import { useQuery } from "@tanstack/react-query";
import { Amount } from "@/components/amount.jsx";
import { ErrorBanner } from "@/components/error-banner.jsx";
import { formatPercent } from "@/format.js";
import { creditUtilizationQuery } from "@/lib/net-worth.js";
import { ShareBar, UnpricedAmounts } from "./breakdown-list.jsx";

// Lenders like to see less than this much of the limits used.
const GUIDE = 0.3;

function barColor(ratio) {
  if (ratio > 1) return "var(--below)";
  return ratio > GUIDE ? "var(--warning)" : "var(--primary)";
}

function markText(ratio) {
  if (ratio > 1) return "Over the limit";
  return ratio > GUIDE ? `Above the ${GUIDE * 100}% mark` : `Mark at ${GUIDE * 100}%`;
}

function Utilization({ item, showCurrency }) {
  const { limit, used, lines } = item;
  const inCurrency = used.find((a) => a.commodity === limit.commodity);
  const unpriced = used.filter((a) => a.commodity !== limit.commodity && parseFloat(a.quantity) !== 0);
  const ratio = (parseFloat(inCurrency?.quantity) || 0) / parseFloat(limit.quantity);
  const percent = formatPercent(Math.max(ratio, 0));
  const name = showCurrency ? `Credit utilization, ${limit.commodity}` : "Credit utilization";
  return (
    <div data-slot="credit-utilization" className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between gap-3 font-medium">
        <h3>{name}</h3>
        <span>{percent}</span>
      </div>
      <ShareBar
        ratio={ratio}
        color={barColor(ratio)}
        role="meter"
        aria-label={name}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(Math.min(Math.max(ratio, 0), 1) * 100)}
        aria-valuetext={`${percent} of ${lines.length === 1 ? "the limit" : "all limits"}`}
      >
        <span
          aria-hidden="true"
          className="absolute -inset-y-1 w-0.5 -translate-x-1/2 rounded-full bg-foreground ring-1 ring-background"
          style={{ left: `${GUIDE * 100}%` }}
        />
      </ShareBar>
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 text-control text-muted-foreground">
        <span>
          <Amount value={inCurrency?.quantity ?? "0"} commodity={limit.commodity} />
          {" of "}
          <Amount value={limit.quantity} commodity={limit.commodity} whole /> limit
        </span>
        <span className="text-faint">{markText(ratio)}</span>
      </div>
      {unpriced.length > 0 && (
        <p className="text-control text-faint">Not counted: <UnpricedAmounts amounts={unpriced} /></p>
      )}
    </div>
  );
}

// CreditUtilization shows how much of the credit limits is used, one block per
// currency they are set in; nothing if there are none.
export function CreditUtilization({ className }) {
  const { data, error } = useQuery(creditUtilizationQuery());
  if (error) return <ErrorBanner error={error} />;
  const items = data?.utilization ?? [];
  if (items.length === 0) return null;
  return (
    <div className={className}>
      {items.map((item) => (
        <Utilization key={item.limit.commodity} item={item} showCurrency={items.length > 1} />
      ))}
    </div>
  );
}
