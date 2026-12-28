import { useId } from "react";
import { Area, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from "recharts";
import { Amount } from "@/components/amount.jsx";
import { ReportInterval } from "@/gen/float/v1/ledger_pb.js";
import { kindColor } from "@/lib/chart-colors";
import { periodLabel, shortMonthLabel } from "@/lib/net-worth.js";
import {
  CHART_STROKE,
  CHART_X_AXIS,
  CHART_Y_AXIS,
  ChartAreaFill,
  ChartContainer,
  ChartEndLabels,
  ChartTooltip,
  ChartTooltipContent,
  ChartTooltipRow,
  compactCurrency,
} from "@/components/ui/chart";

// The charts of a net worth breakdown (readBreakdown in lib/net-worth.js).
// They share the x axis: one point per period, at the day its balances are
// from. Days are labelled "Mar 28", weeks and months by their month.

// monthTicks picks the first period of every month, so that a month isn't
// labelled twice on a weekly axis. If the first month is cut short its label
// would crowd the next one, so it gets none.
function monthTicks(periods, interval) {
  const [, ...starts] = periods.filter((p, i) => p.asOfDate.slice(0, 7) !== periods[i - 1]?.asOfDate.slice(0, 7));
  const partial = interval === ReportInterval.WEEK && Number(periods[0].asOfDate.slice(8)) > 7;
  return [...(partial ? [] : periods.slice(0, 1)), ...starts].map((p) => p.asOfDate);
}

function xAxisProps(periods, interval) {
  const daily = interval === ReportInterval.DAY;
  return {
    ...CHART_X_AXIS,
    dataKey: "asOf",
    ticks: daily ? undefined : monthTicks(periods, interval),
    interval: "equidistantPreserveStart",
    minTickGap: 32,
    tickFormatter: (date) => (daily ? periodLabel({ asOfDate: date }, interval).split(",")[0] : shortMonthLabel(date)),
  };
}

const yAxisProps = { ...CHART_Y_AXIS, tickFormatter: (v) => compactCurrency(v, "USD", 2) };

// tooltip lists the series under the pointer, in the order they are drawn from
// top to bottom if `itemSorter` is given, else largest first.
function tooltip(series, interval, itemSorter) {
  return (
    <ChartTooltip
      {...(itemSorter && { itemSorter })}
      content={(
        <ChartTooltipContent
          labelFormatter={(_, payload) => periodLabel({ asOfDate: payload[0].payload.asOf }, interval)}
          formatter={(value, name) => (
            <ChartTooltipRow color={series[name].color} label={series[name].label}>
              <Amount value={value} commodity="USD" />
            </ChartTooltipRow>
          )}
        />
      )}
    />
  );
}

function ChartFrame({ series, className, children }) {
  return (
    <ChartContainer config={series} className={`aspect-auto w-full ${className}`}>
      {children}
    </ChartContainer>
  );
}

// AssetsChart stacks the asset types, with the reported total as a line on
// top. An overdrawn type hangs below zero instead of eating into the others.
export function AssetsChart({ breakdown, interval, labelOf }) {
  const { periods, assets, assetRows } = breakdown;
  // Keyed by position: a hand-edited slug can be any text.
  const kinds = assetRows
    .filter((r) => r.values.some((v) => v !== 0))
    .map((r, i) => ({ ...r, key: `kind${i}`, label: labelOf(r.kind), color: kindColor(r.kind) }));
  const series = {
    total: { label: "Total", color: "var(--foreground)" },
    ...Object.fromEntries(kinds.map(({ key, label, color }) => [key, { label, color }])),
  };
  const data = periods.map((p, i) => ({
    asOf: p.asOfDate,
    total: assets.values[i],
    ...Object.fromEntries(kinds.map((k) => [k.key, k.values[i]])),
  }));
  const fromTop = ["total", ...kinds.map((k) => k.key).reverse()];

  return (
    <div className="flex flex-col gap-3">
      <ChartFrame series={series} className="assets-chart h-72">
        <ComposedChart
          accessibilityLayer
          aria-label="Assets over time by account type"
          data={data}
          stackOffset="sign"
          margin={{ top: 8, left: 4, right: 12, bottom: 0 }}
        >
          <CartesianGrid vertical={false} />
          <XAxis {...xAxisProps(periods, interval)} />
          <YAxis {...yAxisProps} />
          {tooltip(series, interval, (item) => fromTop.indexOf(item.dataKey))}
          {kinds.map((k) => (
            <Area
              key={k.key}
              dataKey={k.key}
              stackId="assets"
              type="monotone"
              fill={k.color}
              fillOpacity={0.8}
              stroke="var(--background)"
              strokeWidth={1.5}
              dot={false}
              activeDot={false}
              isAnimationActive={false}
            />
          ))}
          <Line
            dataKey="total"
            type="monotone"
            stroke="var(--color-total)"
            strokeWidth={CHART_STROKE}
            dot={false}
            isAnimationActive={false}
          />
        </ComposedChart>
      </ChartFrame>
      <ul aria-label="Account types" className="flex flex-wrap gap-x-5 gap-y-1.5 text-control text-muted-foreground">
        {kinds.map((k) => (
          <li key={k.key} className="flex items-center gap-2">
            <span aria-hidden="true" className="size-2.5 rounded-full" style={{ backgroundColor: k.color }} />
            {k.label}
          </li>
        ))}
        <li className="flex items-center gap-2">
          <span aria-hidden="true" className="h-0.5 w-3.5 rounded-full bg-foreground" />
          Total
        </li>
      </ul>
    </div>
  );
}

const LIQUID_SERIES = { liquid: { label: "Liquid net worth", color: "var(--foreground)" } };

export function LiquidChart({ breakdown, interval }) {
  const fillId = useId().replace(/:/g, "");
  const { periods, liquid } = breakdown;
  return (
    <ChartFrame series={LIQUID_SERIES} className="liquid-chart h-64">
      <ComposedChart
        accessibilityLayer
        aria-label="Liquid net worth over time"
        data={periods.map((p, i) => ({ asOf: p.asOfDate, liquid: liquid.values[i] }))}
        margin={{ top: 8, left: 4, right: 12, bottom: 0 }}
      >
        <ChartAreaFill id={fillId} color="var(--color-liquid)" opacity={0.12} />
        <CartesianGrid vertical={false} />
        <XAxis {...xAxisProps(periods, interval)} />
        {/* Not from zero: this line is about ups and downs, not size. */}
        <YAxis {...yAxisProps} domain={["auto", "auto"]} />
        {tooltip(LIQUID_SERIES, interval)}
        <Area
          dataKey="liquid"
          type="monotone"
          stroke="var(--color-liquid)"
          strokeWidth={CHART_STROKE}
          fill={`url(#${fillId})`}
          dot={false}
          isAnimationActive={false}
        />
      </ComposedChart>
    </ChartFrame>
  );
}

// Net worth is ink (the primary series, with an area fill); assets and
// liabilities take their account-type colors. Three series, so they are
// labelled at their line ends instead of in a legend.
const NET_WORTH_SERIES = {
  netWorth: { label: "Net worth", color: "var(--foreground)" },
  assets: { label: "Assets", color: "var(--acct-asset)" },
  liabilities: { label: "Liabilities", color: "var(--acct-liability)" },
};

export function NetWorthChart({ breakdown, interval }) {
  const fillId = useId().replace(/:/g, "");
  const { periods } = breakdown;
  const names = Object.keys(NET_WORTH_SERIES);
  const data = periods.map((p, i) => ({
    asOf: p.asOfDate,
    ...Object.fromEntries(names.map((name) => [name, breakdown[name].values[i]])),
  }));
  const line = (name) => ({
    dataKey: name,
    type: "monotone",
    stroke: `var(--color-${name})`,
    strokeWidth: CHART_STROKE,
    dot: false,
    isAnimationActive: false,
  });
  return (
    <ChartFrame series={NET_WORTH_SERIES} className="trends-chart h-80">
      <ComposedChart
        accessibilityLayer
        aria-label="Net worth, assets and liabilities over time"
        data={data}
        margin={{ top: 8, left: 4, right: 76, bottom: 0 }}
      >
        <ChartAreaFill id={fillId} color="var(--color-netWorth)" opacity={0.1} />
        <CartesianGrid vertical={false} />
        <XAxis {...xAxisProps(periods, interval)} />
        <YAxis {...yAxisProps} />
        {tooltip(NET_WORTH_SERIES, interval)}
        <Line {...line("liabilities")} />
        <Line {...line("assets")} />
        <Area {...line("netWorth")} fill={`url(#${fillId})`} />
        <ChartEndLabels
          ends={names.map((name) => ({
            name: NET_WORTH_SERIES[name].label,
            color: `var(--color-${name})`,
            value: breakdown[name].current,
          }))}
        />
      </ComposedChart>
    </ChartFrame>
  );
}
