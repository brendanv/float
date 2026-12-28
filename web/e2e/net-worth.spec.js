import { test, expect, settle } from "./fixtures.js";

// Balances of the fixture ledger on Feb 27 (FIXTURE_NOW):
//   assets:checking        6,135.90
//   assets:savings        10,000.00
//   assets:brokerage       2,100.00   10 AAPL at 210
//   liabilities:credit-card  671.20
// and at the end of January: 4,700, 10,000, 10 AAPL at 200, and 623.45.
const tile = (page, label) => page.getByRole("group", { name: label, exact: true });
const section = (page, title) => page.getByRole("region", { name: title, exact: true });
const kindRow = (page, kind) => page.locator(`[data-slot="breakdown-row"][data-kind="${kind}"]`);

test("types and a credit limit set in the UI show up in the net worth report", async ({ page, floatd }) => {
  await page.goto("/#/trends");
  await settle(page);
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$17,564.70");
  await expect(tile(page, "Assets")).toContainText("$18,236");
  await expect(tile(page, "Liquid net worth")).toHaveCount(0);

  // The prompt opens the dialog on Accounts.
  await page.getByRole("link", { name: "Set account types" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Type of assets:brokerage").selectOption("Retirement");
  await dialog.getByLabel("Type of assets:savings").selectOption("Not set");
  await dialog.getByRole("button", { name: "Save 3 types" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page).toHaveURL(/#\/accounts$/);

  await page.getByRole("button", { name: "Type of liabilities:credit-card: Credit card" }).click();
  await dialog.getByLabel("Credit limit", { exact: true }).fill("2000");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);

  await page.getByRole("link", { name: "Reports" }).first().click();
  await settle(page);
  await expect(section(page, "Where your assets are")).toContainText("$18,235.90 today");
  await expect(kindRow(page, "cash")).toHaveText(/^Cash34%\$6,135\.90/);
  await expect(kindRow(page, "retirement")).toHaveText(/^Retirement12%\$2,100\.00/);
  await expect(kindRow(page, "credit-card")).toHaveText(/^Credit card100%\$671\.20/);
  await expect(tile(page, "Liquid net worth")).toContainText("$5,465"); // 6,135.90 - 671.20
  await expect(tile(page, "Debt to assets")).toContainText("4%");
  await expect(page.getByRole("meter", { name: "Credit utilization" })).toHaveAttribute("aria-valuenow", "34");
  await expect(section(page, "What you owe")).toContainText("$671.20 of $2,000 limit");

  // The rest of the assets still has no type: finish from here.
  await expect(kindRow(page, "")).toHaveText(/^Unclassified55%\$10,000\.00/);
  await kindRow(page, "").getByRole("link", { name: "Set account types" }).click();
  await dialog.getByRole("button", { name: "Save 1 type" }).click();
  await expect(dialog).toHaveCount(0);
  await page.goBack();
  await expect(kindRow(page, "cash")).toHaveText(/^Cash88%\$16,135\.90/);
  await expect(kindRow(page, "")).toHaveCount(0);
  await expect(tile(page, "Liquid net worth")).toContainText("$15,465");

  // Every range ends in the same balances; months compare January's end with
  // February's.
  for (const range of ["3M", "2Y", "5Y", "All"]) {
    await page.getByRole("button", { name: range, exact: true }).click();
    await settle(page);
    await expect(kindRow(page, "cash")).toHaveText(/^Cash88%\$16,135\.90/);
    await expect(tile(page, "Assets")).toContainText("$18,236");
  }
  await expect(section(page, "Assets over time")).toContainText("since Jan 2026");
  await expect(kindRow(page, "cash").locator(".text-inflow")).toContainText("+$1,435.90");
  await expect(kindRow(page, "retirement").locator(".text-inflow")).toContainText("+$100.00");
  await expect(kindRow(page, "credit-card").locator(".text-below")).toContainText("+$47.75");

  // hledger's own numbers, from the tags that were written.
  const bs = await floatd.rpc("RunHledgerQuery", {
    args: "bs --pivot float-kind -e 2026-02-28 --infer-market-prices --value=end,USD",
  });
  for (const line of [/cash +\|\| +16,135\.90 USD/, /retirement +\|\| +2,100\.00 USD/, /credit-card +\|\| +671\.20 USD/, /Net: +\|\| +17,564\.70 USD/]) {
    expect(bs.stdout).toMatch(line);
  }
});

test("an unpriced commodity is named instead of silently missing", async ({ page, floatd }) => {
  await floatd.rpc("AddTransaction", {
    description: "Gift",
    date: "2026-02-10",
    postings: [
      { account: "assets:brokerage", quantity: "3", commodity: "ACME" },
      { account: "equity:gifts", quantity: "-3", commodity: "ACME" },
    ],
  });
  await floatd.rpc("UpdateAccountMetadata", { updates: [{ account: "assets:brokerage", kind: "investments" }] });
  await page.goto("/#/trends");
  await expect(page.getByText("ACME has no USD price and is left out of these figures.")).toBeVisible();
  await expect(page.locator('[data-slot="metric-hero"]')).toContainText("$17,564.70");
  await expect(kindRow(page, "investments")).toContainText("$2,100.00");
  await expect(kindRow(page, "investments")).toContainText("Not counted: 3 ACME");
});

test("home equity and loan to value follow hledger's balances of all real estate and mortgages", async ({ page, floatd }) => {
  const post = (date, description, ...postings) => floatd.rpc("AddTransaction", {
    date,
    description,
    postings: postings.map(([account, quantity, commodity = "USD"]) => ({ account, quantity, commodity })),
  });
  await post("2026-01-10", "Buy house", ["assets:house", "400000"], ["liabilities:mortgage", "-400000"]);
  await post("2026-01-12", "Inherit cabin", ["assets:cabin", "1", "CABIN"], ["equity:gifts", "-1", "CABIN"]);
  await floatd.rpc("AddPrice", { date: "2026-01-12", commodity: "CABIN", quantity: "100000", currency: "USD" });
  await post("2026-02-05", "Mortgage payment", ["liabilities:mortgage", "1500"], ["assets:savings", "-1500"]);
  await post("2026-02-10", "New estimate", ["assets:house", "2000"], ["equity:revaluation", "-2000"]);
  await floatd.rpc("AddPrice", { date: "2026-02-20", commodity: "CABIN", quantity: "104000", currency: "USD" });
  await floatd.rpc("UpdateAccountMetadata", { updates: [{ account: "assets:house", kind: "real-estate" }] });

  const homeEquity = section(page, "Home equity");
  const chip = (label) => homeEquity.getByRole("group", { name: label, exact: true }).locator('[data-slot="delta-chip"]');
  await page.goto("/#/trends");
  await settle(page);
  await expect(section(page, "Where your assets are")).toBeVisible();
  await expect(homeEquity).toHaveCount(0); // no mortgage yet

  await floatd.rpc("UpdateAccountMetadata", { updates: [
    { account: "assets:cabin", kind: "real-estate" },
    { account: "liabilities:mortgage", kind: "mortgage" },
  ] });
  await page.reload();
  await settle(page);
  await expect(tile(page, "Equity")).toContainText("$107,500"); // 402,000 + 104,000 - 398,500
  await expect(tile(page, "Loan to value")).toContainText("79%");
  await expect(chip("Equity")).toHaveText("+$107,500"); // nothing a year ago
  await expect(chip("Loan to value")).toHaveCount(0);

  // Months compare January's end, 500,000 - 400,000, with February's.
  await page.getByRole("button", { name: "All", exact: true }).click();
  await settle(page);
  await expect(homeEquity).toContainText("All real estate minus all mortgages, since Jan 2026");
  await expect(tile(page, "Equity")).toContainText("$107,500");
  await expect(chip("Equity")).toHaveText("+$7,500");
  await expect(chip("Loan to value")).toHaveText("-1.2 pts"); // from 80% to 78.8%

  const bs = await floatd.rpc("RunHledgerQuery", {
    args: "bs --pivot float-kind -e 2026-02-28 --infer-market-prices --value=end,USD",
  });
  for (const line of [/real-estate +\|\| +506,000\.00 USD/, /mortgage +\|\| +398,500\.00 USD/]) {
    expect(bs.stdout).toMatch(line);
  }
  await page.getByRole("application", { name: "Real estate, mortgage and home equity over time" }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.locator(".home-equity-chart .recharts-tooltip-wrapper")).toHaveText(
    "Feb 2026Real estate$506,000.00Mortgage$398,500.00Equity$107,500.00Loan to value78.8%",
  );
});
