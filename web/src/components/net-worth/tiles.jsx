import { useId } from "react";
import { Amount } from "@/components/amount.jsx";
import { DeltaChip, Eyebrow, Sparkline } from "@/components/page.jsx";
import { deltaTone, periodLabel } from "@/lib/net-worth.js";
import { formatPercent } from "@/format.js";
import { cn } from "@/lib/utils";

const points = (ratio) => Math.round(ratio * 1000) / 10;

// Tile is one figure of the report: now, its change over the range, and, with
// `labels` for its points, how it got there. `rising` says whether going up is
// good or bad news.
export function Tile({ label, figure, rising = "good", format, formatChange, formatPoint = format, labels }) {
  const id = useId();
  const { values, current, change } = figure;
  // The tone follows the rounded change, so "$0" is never good or bad news.
  const shown = change === null ? null : formatChange(change);
  return (
    <div role="group" aria-labelledby={id} data-slot="metric-tile" className="flex min-w-0 flex-col items-start gap-2">
      <Eyebrow id={id}>{label}</Eyebrow>
      <div className="text-figure font-medium">
        {current === undefined ? <span className="text-faint">—</span> : format(current)}
      </div>
      <div className="flex min-h-5 items-center">
        {shown && (
          <DeltaChip tone={deltaTone(rising === "good" ? shown.rounded : -shown.rounded)}>{shown.text}</DeltaChip>
        )}
      </div>
      {labels && (
        <Sparkline
          className="w-full"
          endDot
          values={values}
          labels={labels}
          formatValue={formatPoint}
          label={`${label}, ${labels[0]} to today`}
          axis={[labels[0], "Today"]}
        />
      )}
    </div>
  );
}

export const MONEY = {
  format: (v) => <Amount value={v} commodity="USD" whole tone={v < 0 ? "below" : "ink"} />,
  formatPoint: (v) => <Amount value={v} commodity="USD" />,
  formatChange: (v) => ({ rounded: Math.round(v), text: <Amount value={v} commodity="USD" whole signed /> }),
};

export const RATIO = {
  format: formatPercent,
  formatPoint: (v) => `${points(v).toFixed(1)}%`,
  formatChange: (v) => ({
    rounded: points(v),
    text: `${points(v) > 0 ? "+" : ""}${points(v).toFixed(1)} pts`,
  }),
};

// NetWorthTiles are the headline figures of a breakdown (readBreakdown).
export function NetWorthTiles({ breakdown, interval }) {
  const { periods, assets, liabilities, liquid, debtRatio } = breakdown;
  const labels = periods.map((p) => periodLabel(p, interval));
  return (
    <section
      aria-label="Key figures"
      className={cn("grid grid-cols-2 gap-x-6 gap-y-8 sm:gap-x-12", liquid ? "xl:grid-cols-4" : "lg:grid-cols-3")}
    >
      <Tile label="Assets" figure={assets} labels={labels} {...MONEY} />
      <Tile label="Liabilities" figure={liabilities} labels={labels} rising="bad" {...MONEY} />
      {liquid && <Tile label="Liquid net worth" figure={liquid} labels={labels} {...MONEY} />}
      <Tile label="Debt to assets" figure={debtRatio} labels={labels} rising="bad" {...RATIO} />
    </section>
  );
}
