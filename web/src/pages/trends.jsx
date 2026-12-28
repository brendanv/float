import { useState, useMemo } from "react";
import { Link } from "@tanstack/react-router";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ChartLine, Shapes } from "lucide-react";
import { PieChart, Pie, Cell } from "recharts";
import { ledgerClient } from "../client.js";
import { queryKeys } from "../query-keys.js";
import { Loading } from "../components/loading.jsx";
import { EmptyState } from "../components/empty-state.jsx";
import { ErrorBanner } from "../components/error-banner.jsx";
import { PageHeader } from "../components/page-header.jsx";
import { Amount } from "../components/amount.jsx";
import { MetricHero, Page, Section } from "../components/page.jsx";
import { Segmented } from "../components/segmented.jsx";
import { BreakdownList } from "../components/net-worth/breakdown-list.jsx";
import { AssetsChart, LiquidChart, NetWorthChart } from "../components/net-worth/charts.jsx";
import { CreditUtilization } from "../components/net-worth/credit-utilization.jsx";
import { NetWorthTiles } from "../components/net-worth/tiles.jsx";
import { Notice } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { accountKindsQuery, kindLabel } from "@/lib/account-kinds.js";
import { SERIES_COLORS, foldToOther } from "@/lib/chart-colors";
import {
  NET_WORTH_RANGES,
  breakdownRequest,
  deltaTone,
  netWorthBreakdownQuery,
  netWorthChanges,
  netWorthSummary,
  netWorthSummaryQuery,
  netWorthTimeseriesQuery,
  periodLabel,
  readBreakdown,
  timeseriesBegin,
} from "@/lib/net-worth.js";
import { cn } from "@/lib/utils";
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  ChartTooltipRow,
} from "@/components/ui/chart";

// NetWorthHero is the current net worth as on Overview (same queries), with
// the change since last month and, once the report is in, over its range.
function NetWorthHero({ breakdown, since }) {
  const { data: summaryData, isPending, error } = useQuery(netWorthSummaryQuery());
  const { data: monthlyData } = useQuery(netWorthTimeseriesQuery(timeseriesBegin(12)));

  const { netWorth, commodity } = netWorthSummary(summaryData?.report);
  const { monthChange, prevMonth } = netWorthChanges(monthlyData?.snapshots, netWorth);
  const known = netWorth !== null;
  const rangeChange = known && commodity === "USD" ? breakdown?.netWorth.change ?? null : null;

  if (error) return <ErrorBanner error={error} />;
  return (
    <MetricHero
      label="Net worth"
      value={known ? undefined : <span className="text-faint">{isPending ? "\u00a0" : "—"}</span>}
      amount={known ? { commodity, quantity: String(netWorth) } : undefined}
      tone={known && netWorth < 0 ? "below" : "ink"}
      delta={monthChange !== null && (
        <>
          <Amount value={monthChange} commodity={commodity} signed />
          {prevMonth && ` vs ${prevMonth}`}
        </>
      )}
      deltaTone={deltaTone(monthChange)}
      sub={rangeChange !== null && (
        <><Amount value={rangeChange} commodity={commodity} signed /> {since}</>
      )}
    />
  );
}

// UnpricedNotice says which commodities are missing from every figure below.
function UnpricedNotice({ unpriced: { now, earlier } }) {
  const missing = now.length > 0 ? now : earlier;
  if (missing.length === 0) return null;
  const names = missing.length > 4 ? `${missing.slice(0, 3).join(", ")} and ${missing.length - 3} more` : missing.join(", ");
  const have = missing.length === 1 ? "has" : "have";
  const are = missing.length === 1 ? "is" : "are";
  return (
    <Notice variant="warning" action={<Link to="/prices" className="touch-target">Add prices</Link>}>
      {now.length > 0
        ? `${names} ${have} no USD price and ${are} left out of these figures.`
        : `${names} ${have} no USD price for the start of this range and ${are} left out there.`}
    </Notice>
  );
}

function Today({ value }) {
  return <><Amount value={value} commodity="USD" /> today</>;
}

// Breakdown is everything below the hero that comes from the net worth report.
function Breakdown({ breakdown, interval, since, labelOf }) {
  const { assets, liabilities, liquid, assetRows, debtRows, unpriced } = breakdown;
  const hasKinds = [...assetRows, ...debtRows].some((r) => r.kind);
  return (
    <>
      <UnpricedNotice unpriced={unpriced} />
      <NetWorthTiles breakdown={breakdown} interval={interval} />

      {hasKinds ? (
        <>
          <Section title="Assets over time" description={`By account type, ${since}`}>
            {assetRows.length > 0 ? (
              <AssetsChart breakdown={breakdown} interval={interval} labelOf={labelOf} />
            ) : (
              <p className="text-body text-muted-foreground">No assets in this period.</p>
            )}
          </Section>

          <div className="grid gap-x-12 gap-y-8 lg:grid-cols-2">
            <Section title="Where your assets are" description={<Today value={assets.current} />}>
              {assetRows.length > 0 ? (
                <BreakdownList rows={assetRows} labelOf={labelOf} of="assets" rising="good" since={since} />
              ) : (
                <p className="text-body text-muted-foreground">No assets in this period.</p>
              )}
            </Section>
            <Section title="What you owe" description={<Today value={liabilities.current} />}>
              {debtRows.length > 0 ? (
                <BreakdownList rows={debtRows} labelOf={labelOf} of="debts" rising="bad" since={since} />
              ) : (
                <p className="text-body text-muted-foreground">No debts in this period.</p>
              )}
              <CreditUtilization className="mt-1 flex flex-col gap-5 border-t border-border pt-4" />
            </Section>
          </div>
        </>
      ) : (
        <>
          <Section title="Assets and debts by type">
            <EmptyState
              icon={Shapes}
              title="See what your net worth is made of"
              description="Give your accounts a type, such as cash, retirement or mortgage, to see where your assets are, what you owe and how much of it is liquid."
              action={(
                <Link to="/accounts" search={{ setTypes: true }} className={buttonVariants()}>
                  Set account types
                </Link>
              )}
            />
          </Section>
          <CreditUtilization className="flex max-w-xl flex-col gap-5" />
        </>
      )}

      {liquid && (
        <Section
          title="Liquid net worth"
          description={`Accounts marked liquid, minus liquid debts like credit cards, ${since}`}
        >
          <LiquidChart breakdown={breakdown} interval={interval} />
        </Section>
      )}
    </>
  );
}

function SpendingByCategory({ begin }) {
  const params = useMemo(() => ({
    query: begin ? ["type:X", `date:${begin}..`] : ["type:X"],
    depth: 2,
  }), [begin]);
  const { data, isPending, error } = useQuery({
    queryKey: queryKeys.balances(params),
    queryFn: () => ledgerClient.getBalances(params),
    placeholderData: keepPreviousData,
  });
  if (error) return <ErrorBanner error={error} />;
  if (isPending) {
    return (
      <div className="flex h-52 items-center justify-center">
        <Loading />
      </div>
    );
  }
  return <ExpenseDonutChart expenseRows={data.report?.rows || []} />;
}

function ExpenseDonutChart({ expenseRows }) {
  const categories = useMemo(() => {
    const all = (expenseRows || [])
      .filter((r) => r.fullName && r.fullName.includes(":"))
      .map((r) => ({ name: r.fullName.split(":").slice(1).join(":"), amount: parseFloat(r.amounts?.[0]?.quantity || 0) }))
      .filter((c) => c.amount > 0)
      .sort((a, b) => b.amount - a.amount);
    return foldToOther(all).map((c, i) => ({ ...c, color: SERIES_COLORS[i] }));
  }, [expenseRows]);

  const total = useMemo(() => categories.reduce((sum, c) => sum + c.amount, 0), [categories]);

  if (categories.length === 0) {
    return <p className="text-body text-muted-foreground">No expense data for this period.</p>;
  }

  const donutConfig = Object.fromEntries(
    categories.map((c) => [c.name, { label: c.name, color: c.color }])
  );

  return (
    <div className="flex flex-col gap-4">
      <ChartContainer config={donutConfig} className="mx-auto aspect-square h-48 flex-shrink-0">
        <PieChart>
          <ChartTooltip
            content={
              <ChartTooltipContent
                hideLabel
                formatter={(value, name) => {
                  const pct = total > 0 ? ((value / total) * 100).toFixed(1) : "0";
                  return (
                    <ChartTooltipRow color={donutConfig[name]?.color} label={name}>
                      <Amount value={value} commodity="USD" />
                      <span className="ml-1.5 font-normal text-faint">{pct}%</span>
                    </ChartTooltipRow>
                  );
                }}
              />
            }
          />
          <Pie
            data={categories}
            dataKey="amount"
            nameKey="name"
            innerRadius="60%"
            outerRadius="80%"
            strokeWidth={2}
            stroke="var(--background)"
            paddingAngle={0}
            isAnimationActive={false}
          >
            {categories.map((c) => (
              <Cell key={c.name} fill={c.color} />
            ))}
          </Pie>
        </PieChart>
      </ChartContainer>
      <div className="flex min-w-0 flex-col gap-1.5">
        {categories.map((c) => (
          <div key={c.name} className="flex items-center gap-2">
            <div
              className="h-2.5 w-2.5 flex-shrink-0 rounded-sm"
              style={{ backgroundColor: c.color }}
            />
            <span className="min-w-0 flex-1 truncate" title={c.name}>{c.name}</span>
            <Amount value={c.amount} commodity="USD" />
            <span className="w-10 text-right text-[12px] text-faint">
              {total > 0 ? `${((c.amount / total) * 100).toFixed(0)}%` : ""}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}

export function TrendsPage() {
  const [rangeId, setRangeId] = useState("1Y");
  const range = NET_WORTH_RANGES.find((r) => r.id === rangeId);

  const { data, isPending, isPlaceholderData, error } = useQuery(netWorthBreakdownQuery(range));
  const { data: kindsData, isPending: kindsPending } = useQuery(accountKindsQuery());

  const breakdown = useMemo(() => (data ? readBreakdown(data.report) : null), [data]);
  // While another range loads, the page still shows (and describes) this one.
  const interval = data?.range.interval;
  const since = data?.range.since
    ?? (breakdown?.periods.length > 0 ? `since ${periodLabel(breakdown.periods[0], interval)}` : "all history");
  const isEmpty = breakdown && breakdown.assetRows.length === 0 && breakdown.debtRows.length === 0;
  const kinds = kindsData?.kinds ?? [];
  const labelOf = (slug) => (slug ? kindLabel(kinds, slug) : "Unclassified");

  return (
    <Page>
      <PageHeader>
        <Segmented
          label="Range"
          options={NET_WORTH_RANGES.map((r) => ({ value: r.id, label: r.id }))}
          value={rangeId}
          onChange={setRangeId}
        />
      </PageHeader>

      <NetWorthHero breakdown={breakdown} since={since} />

      {error && <ErrorBanner error={error} />}
      {(isPending || (breakdown && kindsPending)) && <Loading />}
      {breakdown && !kindsPending && (
        <div
          data-slot="breakdown"
          aria-busy={isPlaceholderData}
          className={cn("flex flex-col gap-8 transition-opacity", isPlaceholderData && "opacity-60")}
        >
          {isEmpty ? (
            <EmptyState
              icon={ChartLine}
              title="Nothing to chart yet"
              description="Assets and debts show up here once they have transactions in this period."
            />
          ) : (
            <Breakdown breakdown={breakdown} interval={interval} since={since} labelOf={labelOf} />
          )}
        </div>
      )}

      <div className="grid gap-x-12 gap-y-8 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        {breakdown && !isEmpty && (
          <Section title="Net worth over time" description={since[0].toUpperCase() + since.slice(1)} aria-busy={isPlaceholderData}>
            <NetWorthChart breakdown={breakdown} interval={interval} />
          </Section>
        )}
        <Section title="Spending by category">
          <SpendingByCategory begin={breakdownRequest(range).begin} />
        </Section>
      </div>
    </Page>
  );
}
