// Reports › Net worth: figures, breakdown by account type, ranges and empty
// states, against the household in mock-net-worth.js.
import { test, expect } from "./fixtures.js";
import { mockLedgerApi } from "./mock-api.js";
import { HOUSEHOLD, mockNetWorthBreakdown } from "./mock-net-worth.js";

const NOW = "2026-03-28T12:00:00";

const usd = (quantity) => ({ commodity: "USD", quantity });
const row = (kind, balance) => [["credit-card", "mortgage", "auto-loan"].includes(kind) ? "LIABILITIES" : "ASSETS", kind, balance];

function captureRequests(page, method) {
  const requests = [];
  page.on("request", (req) => {
    if (req.url().endsWith(`/${method}`)) requests.push(JSON.parse(req.postData() || "{}"));
  });
  return requests;
}

async function open(page, options, { now = NOW } = {}) {
  await page.clock.setFixedTime(new Date(now));
  await mockLedgerApi(page, options);
  await page.goto("/#/trends");
  await expect(range(page, "1Y")).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator('[data-slot="breakdown"]')).toBeVisible();
  await page.waitForLoadState("networkidle");
}

const range = (page, name) => page.getByRole("group", { name: "Range" }).getByRole("button", { name, exact: true });
const tile = (page, label) => page.getByRole("group", { name: label, exact: true });
const section = (page, title) => page.getByRole("region", { name: title, exact: true });
const kindRow = (page, title, kind) => section(page, title).locator(`[data-slot="breakdown-row"][data-kind="${kind}"]`);
const chip = (locator) => locator.locator('[data-slot="delta-chip"]');

test("tiles, breakdown and hero agree", async ({ page }) => {
  await open(page, { netWorth: HOUSEHOLD });

  // 865,400 - 419,660
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$445,740.00");
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("past year");
  await expect(tile(page, "Assets")).toContainText("$865,400");
  await expect(tile(page, "Liabilities")).toContainText("$419,660");
  await expect(tile(page, "Liquid net worth")).toContainText("$83,940"); // 23,400 + 64,000 - 3,460
  await expect(tile(page, "Debt to assets")).toContainText("48%");
  await expect(chip(tile(page, "Debt to assets"))).toHaveText(/^-\d\.\d pts$/);
  await expect(tile(page, "Assets").getByRole("img", { name: "Assets, Mar 29, 2025 to today" })).toBeVisible();

  await expect(section(page, "Where your assets are")).toContainText("$865,400.00 today");
  await expect(section(page, "Where your assets are").locator('[data-slot="breakdown-row"]')).toHaveText([
    /^Real estate64%\$550,000\.00/,
    /^Retirement24%\$210,000\.00/,
    /^Investments7%\$64,000\.00/,
    /^Cash3%\$23,400\.00/,
    /^Vehicle2%\$18,000\.00/,
  ]);
  await expect(section(page, "What you owe").locator('[data-slot="breakdown-row"]')).toHaveText([
    /^Mortgage98%\$410,000\.00/,
    /^Auto loan1%\$6,200\.00/,
    /^Credit card1%\$3,460\.00/,
  ]);
  await expect(section(page, "Where your assets are").getByRole("img", { name: "Real estate: 64% of assets" })).toBeVisible();

  const used = page.getByRole("meter", { name: "Credit utilization" });
  await expect(used).toHaveAttribute("aria-valuenow", "6");
  await expect(section(page, "What you owe")).toContainText("$3,460.00 of $55,000 limit");

  for (const name of ["Assets over time by account type", "Real estate, mortgage and home equity over time", "Liquid net worth over time", "Net worth, assets and liabilities over time"]) {
    await expect(page.getByRole("application", { name })).toBeVisible();
  }
  await expect(page.getByRole("list", { name: "Account types" }).getByRole("listitem")).toHaveText([
    "Cash", "Investments", "Retirement", "Real estate", "Vehicle", "Total",
  ]);
});

test("a type has the same color in the chart, its legend and its row, over every range", async ({ page }) => {
  // Without investments, so that positions shift.
  await open(page, { netWorth: { ...HOUSEHOLD, rows: HOUSEHOLD.rows.filter(([, kind]) => kind !== "investments") } });
  const colors = () => page.evaluate(() => {
    const css = (el, prop) => getComputedStyle(el)[prop];
    const row = document.querySelector('[data-slot="breakdown-row"][data-kind="retirement"]');
    const legend = [...document.querySelectorAll('ul[aria-label="Account types"] li')].find((li) => li.textContent === "Retirement");
    return [
      css(row.querySelector("span"), "backgroundColor"),
      css(row.querySelector('[role="img"] > div'), "backgroundColor"),
      css(legend.querySelector("span"), "backgroundColor"),
      css(document.querySelectorAll(".assets-chart .recharts-area-area")[1], "fill"),
    ];
  });
  const yearly = await colors();
  expect(new Set(yearly).size).toBe(1);
  await range(page, "3M").click();
  await expect(section(page, "Assets over time")).toContainText("past 3 months");
  expect(await colors()).toEqual(yearly);
});

test("falling debt is good news, rising debt is not", async ({ page }) => {
  await open(page, { netWorth: {
    rows: [
      row("cash", () => 10000),
      row("credit-card", ({ day }) => 2000 + day),
      row("mortgage", ({ day }) => 5000 - 10 * day),
    ],
  } });
  await expect(chip(tile(page, "Assets"))).toHaveText("$0");
  await expect(chip(tile(page, "Assets"))).toHaveClass(/bg-muted/);
  await expect(chip(tile(page, "Liabilities"))).toHaveText("-$3,276");
  await expect(chip(tile(page, "Liabilities"))).toHaveClass(/text-inflow/);
  await expect(chip(tile(page, "Debt to assets"))).toHaveText("-32.8 pts");
  await expect(chip(tile(page, "Debt to assets"))).toHaveClass(/text-inflow/);
  await expect(kindRow(page, "What you owe", "mortgage").locator(".text-inflow")).toHaveText("-$3,640.00 past year");
  await expect(kindRow(page, "What you owe", "credit-card").locator(".text-below")).toHaveText("+$364.00 past year");
  await expect(kindRow(page, "Where your assets are", "cash")).toContainText("No change");
});

test("each range asks for its own periods and keeps the old report meanwhile", async ({ page }) => {
  const requests = captureRequests(page, "GetNetWorthBreakdown");
  const spending = captureRequests(page, "GetBalances");
  await open(page, { netWorth: HOUSEHOLD });
  const WEEK = { begin: "2025-03-23", end: "2026-03-29", interval: "REPORT_INTERVAL_WEEK" };
  expect(requests).toEqual([WEEK]);

  // While the next report loads, the page still shows, and describes, this one.
  let release;
  const held = new Promise((resolve) => (release = resolve));
  await page.route("**/GetNetWorthBreakdown", async (route) => {
    await held;
    await route.fallback();
  });
  await range(page, "3M").click();
  const breakdown = page.locator('[data-slot="breakdown"]');
  await expect(breakdown).toHaveAttribute("aria-busy", "true");
  await expect(section(page, "Assets over time")).toContainText("past year");
  await expect(page.getByRole("status", { name: "Loading" })).toHaveCount(0);
  release();
  await expect(section(page, "Assets over time")).toContainText("past 3 months");
  await expect(breakdown).toHaveAttribute("aria-busy", "false");
  await expect(tile(page, "Assets")).toContainText("Dec 29, 2025");
  await expect(tile(page, "Assets")).toContainText("$865,400");

  await range(page, "2Y").click();
  await expect(section(page, "Assets over time")).toContainText("past 2 years");
  await range(page, "5Y").click();
  await expect(section(page, "Assets over time")).toContainText("past 5 years");
  await range(page, "All").click();
  await expect(section(page, "Assets over time")).toContainText("since Apr 2025");
  const months = { end: "2026-04-01", interval: "REPORT_INTERVAL_MONTH" };
  expect(requests).toEqual([
    WEEK,
    { begin: "2025-12-29", end: "2026-03-29", interval: "REPORT_INTERVAL_DAY" },
    { begin: "2024-03-01", ...months },
    { begin: "2021-03-01", ...months },
    months,
  ]);
  expect(spending.filter((r) => r.query?.includes("type:X")).map((r) => r.query[1])).toEqual([
    "date:2025-03-23..", "date:2025-12-29..", "date:2024-03-01..", "date:2021-03-01..", undefined,
  ]);

  // Back to a range that was already loaded: no new request.
  await range(page, "1Y").click();
  await expect(section(page, "Assets over time")).toContainText("past year");
  expect(requests).toHaveLength(5);
});

test.describe("range bounds are local calendar dates", () => {
  test.use({ timezoneId: "America/New_York" });

  for (const [now, day, week] of [
    // Late in the evening it is already tomorrow in UTC; clocks change that night.
    ["2026-03-07T23:30:00-05:00", ["2025-12-08", "2026-03-08"], ["2025-03-02", "2026-03-08"]],
    ["2026-10-31T23:30:00-04:00", ["2026-08-01", "2026-11-01"], ["2025-10-26", "2026-11-01"]],
    // Three months before May 31 is the last day of February.
    ["2026-05-30T08:00:00-04:00", ["2026-02-28", "2026-05-31"], ["2025-05-25", "2026-05-31"]],
    ["2026-12-31T12:00:00-05:00", ["2026-10-01", "2027-01-01"], ["2025-12-26", "2027-01-01"]],
  ]) {
    test(`on ${now}`, async ({ page }) => {
      const requests = captureRequests(page, "GetNetWorthBreakdown");
      await open(page, { netWorth: HOUSEHOLD }, { now });
      await range(page, "3M").click();
      await expect(section(page, "Assets over time")).toContainText("past 3 months");
      expect(requests.map((r) => [r.begin, r.end])).toEqual([week, day]);
    });
  }
});

test("the chart tooltip lists the stack from the top and follows the arrow keys", async ({ page }) => {
  await open(page, { netWorth: HOUSEHOLD });
  const chart = page.getByRole("application", { name: "Assets over time by account type" });
  await chart.focus();
  await page.keyboard.press("ArrowRight");
  const tooltip = page.locator(".assets-chart .recharts-tooltip-wrapper");
  await expect(tooltip).toContainText("Apr 5, 2025");
  await expect(tooltip).toHaveText(/Total.*Vehicle.*Real estate.*Retirement.*Investments.*Cash/);
});

const homeEquity = (page) => section(page, "Home equity");
const equityTooltip = (page) => page.locator(".home-equity-chart .recharts-tooltip-wrapper");

const equityChart = (page) => page.getByRole("application", { name: "Real estate, mortgage and home equity over time" });

// equityBands counts the grid points inside the positive ("above") and negative
// ("under") equity band, after checking that every coordinate is a number.
async function equityBands(page) {
  return page.locator(".home-equity-chart").evaluate((chart) => {
    const paths = [...chart.querySelectorAll(".recharts-area-area, .recharts-line-curve")];
    if (paths.some((p) => /NaN|Infinity/.test(p.getAttribute("d")))) throw new Error("a path has a point that is no number");
    const inside = (path) => {
      const box = path.getBBox();
      let count = 0;
      for (let x = box.x + 1; x < box.x + box.width; x += 5) {
        for (let y = box.y + 1; y < box.y + box.height; y += 5) {
          if (path.isPointInFill(new DOMPoint(x, y))) count++;
        }
      }
      return count;
    };
    const [above, under] = [...chart.querySelectorAll(".recharts-area-area")].map(inside);
    return { above, under };
  });
}

test.describe("home equity", () => {
  const equity = (page) => homeEquity(page).getByRole("group", { name: "Equity", exact: true });
  const ltv = (page) => homeEquity(page).getByRole("group", { name: "Loan to value", exact: true });
  const home = (home, mortgage) => ({ netWorth: { rows: [
    row("cash", () => 10000),
    row("real-estate", home),
    row("mortgage", mortgage),
  ] } });

  test("is all real estate minus all mortgages, for every range", async ({ page }) => {
    await open(page, { netWorth: HOUSEHOLD });
    await expect(homeEquity(page)).toContainText("All real estate minus all mortgages, past year");
    await expect(equity(page)).toContainText("$140,000"); // 550,000 - 410,000
    await expect(chip(equity(page))).toHaveText("+$20,264"); // from 539,200 - 419,464
    await expect(chip(equity(page))).toHaveClass(/text-inflow/);
    await expect(ltv(page)).toContainText("75%");
    await expect(chip(ltv(page))).toHaveText("-3.2 pts"); // from 77.8%
    await expect(chip(ltv(page))).toHaveClass(/text-inflow/);

    // It sits between the lists it is made of and the next chart.
    const titles = await page.locator('[data-slot="breakdown"] h2').allTextContents();
    expect(titles).toEqual(["Assets over time", "Where your assets are", "What you owe", "Home equity", "Liquid net worth"]);

    await equityChart(page).focus();
    await expect(equityTooltip(page)).toHaveText(
      "Mar 29, 2025Real estate$539,200.00Mortgage$419,464.00Equity$119,736.00Loan to value77.8%",
    );

    await range(page, "3M").click();
    await expect(homeEquity(page)).toContainText("past 3 months");
    await expect(equity(page)).toContainText("$140,000");
    await expect(chip(equity(page))).toHaveText("+$4,114"); // from 548,200 - 412,314 on day -89
    await expect(chip(ltv(page))).toHaveText("-0.7 pts");
    await range(page, "All").click();
    await expect(homeEquity(page)).toContainText("since Apr 2025");
    await expect(equity(page)).toContainText("$140,000");
  });

  test("real estate and mortgage share a color, so names and line style tell them apart", async ({ page }) => {
    await open(page, { netWorth: HOUSEHOLD });
    const lines = page.locator(".home-equity-chart .recharts-line-curve");
    await expect(lines).toHaveCount(2);
    expect(await lines.nth(0).getAttribute("stroke")).toBe(await lines.nth(1).getAttribute("stroke"));
    await expect(lines.nth(0)).not.toHaveAttribute("stroke-dasharray", /./);
    await expect(lines.nth(1)).toHaveAttribute("stroke-dasharray", "5 4");
    // Named from top to bottom, with the equity between them.
    await expect(page.locator('.home-equity-chart [data-slot="chart-end-labels"] text')).toHaveText(["Real estate", "Equity", "Mortgage"]);
    const [band, value, owed] = await Promise.all(
      [page.locator(".home-equity-chart .recharts-area-area").first(), lines.nth(0), lines.nth(1)].map((l) => l.boundingBox()),
    );
    // The boxes of the lines include their stroke.
    expect(Math.abs(band.y - value.y)).toBeLessThan(6);
    expect(Math.abs(band.y + band.height - (owed.y + owed.height))).toBeLessThan(6);
    const { above, under } = await equityBands(page);
    expect(above).toBeGreaterThan(1000);
    expect(under).toBe(0);
  });

  test("a mortgage paid off during the range", async ({ page }) => {
    await open(page, home(() => 400000, ({ day }) => (day < -100 ? 20000 : 0)));
    await expect(equity(page)).toContainText("$400,000");
    await expect(chip(equity(page))).toHaveText("+$20,000");
    await expect(ltv(page)).toContainText("0%");
    await expect(chip(ltv(page))).toHaveText("-5.0 pts");
    expect((await equityBands(page)).under).toBe(0);
  });

  test("a home bought during the range, with the loan booked first", async ({ page }) => {
    // Weeks end on days -364, -357, ...: the loan is there from the fifth on, the
    // house from the seventh.
    await open(page, home(({ day }) => (day < -322 ? 0 : 500000), ({ day }) => (day < -336 ? 0 : 400000)));
    await expect(equity(page)).toContainText("$100,000");
    await expect(chip(equity(page))).toHaveText("+$100,000");
    await expect(ltv(page)).toContainText("80%");
    await expect(chip(ltv(page))).toHaveCount(0); // nothing to compare with

    await equityChart(page).focus();
    await expect(equityTooltip(page)).toHaveText("Mar 29, 2025Real estate$0.00Mortgage$0.00Equity$0.00");
    for (let i = 0; i < 5; i++) await page.keyboard.press("ArrowRight");
    await expect(equityTooltip(page)).toHaveText("May 3, 2025Real estate$0.00Mortgage$400,000.00");
    await page.keyboard.press("ArrowRight");
    await expect(equityTooltip(page)).toHaveText("May 10, 2025Real estate$500,000.00Mortgage$400,000.00Equity$100,000.00Loan to value80.0%");
    // The loan alone is not negative equity.
    expect((await equityBands(page)).under).toBe(0);
  });

  test("a home sold during the range", async ({ page }) => {
    await open(page, home(({ day }) => (day < -50 ? 500000 : 0), ({ day }) => (day < -50 ? 300000 : 0)));
    await expect(equity(page)).toContainText("$0");
    await expect(chip(equity(page))).toHaveText("-$200,000");
    await expect(ltv(page)).toContainText("—");
    await expect(chip(ltv(page))).toHaveCount(0);
    await expect(page.locator('.home-equity-chart [data-slot="chart-end-labels"] text')).toHaveText(["Real estate", "Mortgage"]);
    expect((await equityBands(page)).under).toBe(0);
  });

  test("owing more than the home is worth", async ({ page }) => {
    await open(page, home(({ day }) => (day < -182 ? 420000 : 350000), () => 400000));
    await expect(equity(page)).toContainText("-$50,000");
    await expect(equity(page).locator(".text-below").first()).toBeVisible();
    await expect(chip(equity(page))).toHaveText("-$70,000");
    await expect(chip(equity(page))).toHaveClass(/text-below/);
    await expect(ltv(page)).toContainText("114%");
    await expect(chip(ltv(page))).toHaveText("+19.0 pts");
    await expect(chip(ltv(page))).toHaveClass(/text-below/);
    await expect(page.locator('.home-equity-chart [data-slot="chart-end-labels"] text')).toHaveText(["Mortgage", "Equity", "Real estate"]);
    const { above, under } = await equityBands(page);
    expect(above).toBeGreaterThan(50);
    expect(under).toBeGreaterThan(50);
  });

  test("an overpaid mortgage counts as 0%", async ({ page }) => {
    await open(page, home(() => 300000, ({ day }) => (day < -30 ? 3000 : -500)));
    await expect(equity(page)).toContainText("$300,500");
    await expect(ltv(page)).toContainText("0%");
    await expect(ltv(page)).not.toContainText("-0%");
    await expect(chip(ltv(page))).toHaveText("-1.0 pts");
    expect((await equityBands(page)).under).toBe(0);
  });

  test("a single period has figures but no change", async ({ page }) => {
    await mockLedgerApi(page, home(() => 500000, () => 400000));
    await page.route("**/GetNetWorthBreakdown", async (route) => {
      const { interval } = JSON.parse(route.request().postData());
      if (interval !== "REPORT_INTERVAL_MONTH") return route.fallback();
      const report = mockNetWorthBreakdown({ begin: "2026-03-01", end: "2026-04-01", interval }, home(() => 500000, () => 400000).netWorth);
      await route.fulfill({ json: report });
    });
    await page.clock.setFixedTime(new Date(NOW));
    await page.goto("/#/trends");
    await range(page, "All").click();
    await expect(homeEquity(page)).toContainText("since Mar 2026");
    await expect(equity(page)).toContainText("$100,000");
    await expect(ltv(page)).toContainText("80%");
    await expect(chip(homeEquity(page))).toHaveCount(0);
    await expect(page.locator('.home-equity-chart [data-slot="chart-end-labels"] text')).toHaveCount(3);
    await expect(equityChart(page)).toBeVisible();
  });

  test("a home or mortgage without a USD price is unknown, not zero", async ({ page }) => {
    const HOUSE = [{ commodity: "HOUSE", quantity: "1" }];
    await open(page, home(({ day }) => (day < -100 ? HOUSE : 500000), () => 400000));
    await expect(homeEquity(page)).toContainText("HOUSE has no USD price for the start of this range and is left out there.");
    await expect(equity(page)).toContainText("$100,000");
    await expect(chip(homeEquity(page))).toHaveCount(0);
    await equityChart(page).focus();
    await expect(equityTooltip(page)).toHaveText("Mar 29, 2025Mortgage$400,000.00");

    await open(page, home(() => 500000, () => [{ commodity: "EUR", quantity: "300000" }]));
    await page.reload();
    await expect(homeEquity(page)).toContainText("EUR has no USD price and is left out of these figures.");
    await expect(equity(page)).toContainText("—");
    await expect(ltv(page)).toContainText("—");
  });

  test("an unpriced part is named, and the rest still counts", async ({ page }) => {
    await open(page, home(({ day }) => [
      { commodity: "CABIN", quantity: "1" },
      ...(day < -100 ? [{ commodity: "LOT", quantity: "1" }] : []),
      usd("500000"),
    ], () => 400000));
    await expect(homeEquity(page)).toContainText(
      "CABIN has no USD price and is left out of these figures. LOT has no USD price for the start of this range and is left out there.",
    );
    await expect(equity(page)).toContainText("$100,000");
    await expect(ltv(page)).toContainText("80%");
  });

  for (const [name, rows] of [
    ["a home owned outright", [row("cash", () => 1000), row("real-estate", () => 300000), row("credit-card", () => 50)]],
    ["a mortgage without a home", [row("cash", () => 1000), row("mortgage", () => 200000)]],
    ["types under the other section", [["LIABILITIES", "real-estate", () => 1000], ["ASSETS", "mortgage", () => 300]]],
  ]) {
    test(`is left out for ${name}`, async ({ page }) => {
      await open(page, { netWorth: { rows } });
      await expect(section(page, "What you owe")).toBeVisible();
      await expect(homeEquity(page)).toHaveCount(0);
    });
  }
});

test("unclassified accounts link to setting their type", async ({ page }) => {
  await open(page); // the default ledger: savings and investments have no type
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$11,220.00");
  await expect(tile(page, "Assets")).toContainText("$12,450");
  const unclassified = kindRow(page, "Where your assets are", "");
  await expect(unclassified).toContainText("Unclassified");
  await expect(unclassified).toContainText("$5,750.00");
  await expect(section(page, "Where your assets are").locator('[data-slot="breakdown-row"]').last()).toContainText("Unclassified");

  await unclassified.getByRole("link", { name: "Set account types" }).click();
  const dialog = page.getByRole("dialog", { name: "Set account types" });
  await expect(dialog.getByLabel("Type of assets:savings")).toHaveValue("cash");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page).toHaveURL(/#\/accounts$/);
  await page.goBack();
  await expect(tile(page, "Assets")).toBeVisible();
});

test("without any types, a prompt replaces the breakdown", async ({ page }) => {
  await open(page, { netWorth: { rows: [row("", () => 12000), ["LIABILITIES", "", () => 300]] }, accounts: [
    { name: "checking", fullName: "assets:checking", type: "A" },
    { name: "card", fullName: "liabilities:card", type: "L" },
  ], accountDeclarations: [] });
  await expect(tile(page, "Assets")).toContainText("$12,000");
  await expect(tile(page, "Debt to assets")).toContainText("3%");
  await expect(tile(page, "Liquid net worth")).toHaveCount(0);
  for (const title of ["Assets over time", "Where your assets are", "What you owe", "Liquid net worth"]) {
    await expect(section(page, title)).toHaveCount(0);
  }
  await expect(page.getByRole("meter")).toHaveCount(0);
  await expect(section(page, "Net worth over time")).toBeVisible();
  await page.getByRole("link", { name: "Set account types" }).click();
  await expect(page.getByRole("dialog", { name: "Set account types" }).getByLabel("Type of assets:checking")).toHaveValue("cash");
});

test("blocks without data are left out", async ({ page }) => {
  await open(page, { netWorth: { rows: [row("real-estate", () => 300000)] } });
  await expect(tile(page, "Assets")).toContainText("$300,000");
  await expect(tile(page, "Liabilities")).toContainText("$0");
  await expect(tile(page, "Debt to assets")).toContainText("0%");
  await expect(tile(page, "Liquid net worth")).toHaveCount(0);
  await expect(section(page, "Liquid net worth")).toHaveCount(0);
  await expect(section(page, "What you owe")).toContainText("No debts in this period.");
  await expect(page.getByRole("meter")).toHaveCount(0);
});

test("debts without assets have no ratio", async ({ page }) => {
  await open(page, { netWorth: { rows: [row("credit-card", () => 900)] } });
  await expect(tile(page, "Debt to assets")).toContainText("—");
  await expect(chip(tile(page, "Debt to assets"))).toHaveCount(0);
  await expect(section(page, "Where your assets are")).toContainText("No assets in this period.");
  await expect(kindRow(page, "What you owe", "credit-card")).toContainText("100%");
});

test("an empty journal", async ({ page }) => {
  await open(page, { netWorth: { rows: [] } });
  await expect(page.getByText("Nothing to chart yet")).toBeVisible();
  await expect(page.locator('[data-slot="metric-tile"]')).toHaveCount(0);
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("—");
  await range(page, "All").click();
  await expect(page.getByText("Nothing to chart yet")).toBeVisible();
});

test("an overdrawn type hangs below zero and has no share", async ({ page }) => {
  await open(page, { netWorth: {
    rows: [row("cash", () => -1000), row("investments", () => 6000), row("collectible", () => 2000)],
    liquid: { cash: 1 },
  } });
  await expect(tile(page, "Assets")).toContainText("$7,000");
  await expect(tile(page, "Liquid net worth")).toContainText("-$1,000");
  // The others are shares of the 8,000 that is there.
  await expect(kindRow(page, "Where your assets are", "investments")).toContainText("75%");
  await expect(kindRow(page, "Where your assets are", "collectible")).toContainText("25%");
  const cash = kindRow(page, "Where your assets are", "cash");
  await expect(cash).toHaveText(/^Cash—-\$1,000\.00/);
  await expect(cash.getByRole("img", { name: "Cash: not part of assets" }).locator("div")).toHaveCount(0);

  const [cashBox, investmentsBox] = await Promise.all(
    [0, 1].map((i) => page.locator(".assets-chart .recharts-area-area").nth(i).boundingBox()),
  );
  expect(cashBox.y).toBeGreaterThanOrEqual(investmentsBox.y + investmentsBox.height - 1);
});

test("commodities without a USD price are named, not counted", async ({ page }) => {
  await open(page, { netWorth: {
    rows: [row("cash", () => 5000), row("investments", ({ day }) => [
      { commodity: "BTC", quantity: day > -200 ? "0" : "2" },
      { commodity: "VTI", quantity: "10" },
      usd(1000),
    ])],
    liquid: { cash: 1 },
  } });
  await expect(page.getByText("VTI has no USD price and is left out of these figures.")).toBeVisible();
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$6,000.00");
  await expect(tile(page, "Assets")).toContainText("$6,000");
  const investments = kindRow(page, "Where your assets are", "investments");
  await expect(investments).toContainText("$1,000.00");
  await expect(investments).toContainText("Not counted: 10 VTI");
  await page.getByRole("link", { name: "Add prices" }).click();
  await expect(page).toHaveURL(/#\/prices/);
});

test("a price that starts within the range is mentioned too", async ({ page }) => {
  await open(page, { netWorth: { rows: [
    row("investments", ({ day }) => (day < -100 ? [{ commodity: "VTI", quantity: "10" }] : 3000)),
  ] } });
  await expect(page.getByText("VTI has no USD price for the start of this range and is left out there.")).toBeVisible();
});

test("credit limits in several currencies get a block each", async ({ page }) => {
  const line = (limit) => ({ account: `liabilities:${limit.commodity}`, limit, accounts: [] });
  const eur = { commodity: "EUR", quantity: "3000" };
  await open(page, { netWorth: HOUSEHOLD, creditUtilization: { utilization: [
    { limit: usd("20000"), used: [{ commodity: "GBP", quantity: "50" }, usd("9460")], lines: [line(usd("20000"))] },
    { limit: eur, used: [{ commodity: "EUR", quantity: "3400" }], lines: [line(eur)] },
  ] } });
  const blocks = page.locator('[data-slot="credit-utilization"]');
  await expect(blocks).toHaveCount(2);
  await expect(blocks.first()).toHaveText(/Credit utilization, USD47%.*\$9,460\.00 of \$20,000 limit.*Above the 30% mark.*Not counted: £50\.00/);
  await expect(blocks.last()).toHaveText(/Credit utilization, EUR113%.*€3,400\.00 of €3,000 limit.*Over the limit/);
  await expect(page.getByRole("meter", { name: "Credit utilization, EUR" })).toHaveAttribute("aria-valuenow", "100");
});

test.describe("when a report fails", () => {
  test.use({ allowedErrors: [/status of 500/] });

  test("the hero and spending stay, and another range recovers", async ({ page }) => {
    await page.clock.setFixedTime(new Date(NOW));
    await mockLedgerApi(page, { netWorth: HOUSEHOLD });
    await page.route("**/GetNetWorthBreakdown", async (route) => {
      if (!route.request().postData().includes("WEEK")) return route.fallback();
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ code: "internal", message: "hledger failed" }) });
    });
    await page.goto("/#/trends");
    await expect(page.getByRole("alert")).toContainText("hledger failed");
    await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$445,740.00");
    await expect(section(page, "Spending by category")).toContainText("groceries");
    await range(page, "3M").click();
    await expect(tile(page, "Assets")).toContainText("$865,400");
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("sections stack without sideways scrolling and links are large enough to tap", async ({ page }) => {
    await open(page, { netWorth: {
      ...HOUSEHOLD,
      rows: [
        ...HOUSEHOLD.rows.slice(0, 5),
        row("a-rather-long-hand-edited-account-type", () => 1234567.89),
        row("", () => [{ commodity: "VTI", quantity: "10" }, { commodity: "VXUS", quantity: "12.3456" }, usd(5000)]),
        ...HOUSEHOLD.rows.slice(5),
      ],
    } });
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow).toBeLessThanOrEqual(0);

    const [assets, debts] = await Promise.all(
      ["Where your assets are", "What you owe"].map((title) => section(page, title).boundingBox()),
    );
    expect(debts.x).toBe(assets.x);
    expect(debts.y).toBeGreaterThanOrEqual(assets.y + assets.height);
    const figures = page.locator('[data-slot="metric-tile"] .text-figure > *');
    await expect(figures).toHaveCount(4); // the ratios are plain text
    for (const figure of await figures.all()) {
      const box = await figure.boundingBox();
      expect(box.x + box.width).toBeLessThanOrEqual(390 - 16 + 1);
    }

    const chart = await page.locator(".home-equity-chart").boundingBox();
    for (const label of await page.locator('.home-equity-chart [data-slot="chart-end-labels"] text').all()) {
      const box = await label.boundingBox();
      expect(box.x + box.width).toBeLessThanOrEqual(chart.x + chart.width);
    }

    // The tap areas reach 20px up and down from the middle of each link.
    for (const link of [page.getByRole("link", { name: "Set account types" }), page.getByRole("link", { name: "Add prices" })]) {
      await link.scrollIntoViewIfNeeded();
      const hits = await link.evaluate((el) => {
        const box = el.getBoundingClientRect();
        const [x, y] = [box.left + box.width / 2, box.top + box.height / 2];
        return [-18, 18].map((dy) => el.contains(document.elementFromPoint(x, y + dy)));
      });
      expect(hits).toEqual([true, true]);
    }
  });
});
