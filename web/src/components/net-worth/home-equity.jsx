import { Section } from "@/components/page.jsx";
import { unpricedText } from "@/lib/net-worth.js";
import { HomeEquityChart } from "./charts.jsx";
import { MONEY, RATIO, Tile } from "./tiles.jsx";

// HomeEquity shows real estate minus mortgages, and their ratio, as one total.
// Without both in the report there is nothing to compare: a home owned outright
// is all equity, which its account type already says.
export function HomeEquity({ breakdown, interval, since, labelOf }) {
  if (!breakdown.homeEquity) return null;
  const { equity, ltv, unpriced } = breakdown.homeEquity;
  return (
    <Section title="Home equity" description={`All real estate minus all mortgages, ${since}`}>
      <div className="grid grid-cols-2 gap-x-6 sm:flex sm:gap-x-12">
        <Tile label="Equity" figure={equity} {...MONEY} />
        <Tile label="Loan to value" figure={ltv} rising="bad" {...RATIO} />
      </div>
      {(unpriced.now.length > 0 || unpriced.earlier.length > 0) && (
        <p className="text-control text-muted-foreground">
          {unpriced.now.length > 0 && unpricedText({ now: unpriced.now, earlier: [] })}
          {" "}
          {unpriced.earlier.length > 0 && unpricedText({ now: [], earlier: unpriced.earlier })}
        </p>
      )}
      <HomeEquityChart breakdown={breakdown} interval={interval} labelOf={labelOf} />
    </Section>
  );
}
