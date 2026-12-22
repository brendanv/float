import { test, expect, settle } from "./fixtures.js";

test("auto-update interval is saved in config.toml", async ({ page, floatd }) => {
  await page.goto("/#/prices");
  await page.getByLabel("Auto-update AAPL").selectOption("Weekly");
  await expect(page.getByText("Automatic updates need an Alpha Vantage API key")).toBeVisible();
  await settle(page);
  expect(floatd.readFile("config.toml")).toMatch(/commodity = "AAPL"\s+interval = "weekly"/);

  await page.reload();
  await expect(page.getByLabel("Auto-update AAPL")).toHaveValue("2");
  await page.getByLabel("Auto-update AAPL").selectOption("Off");
  await settle(page);
  expect(floatd.readFile("config.toml")).not.toContain("AAPL");
});
