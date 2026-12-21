import { test, expect } from "./fixtures.js";
import { mockLedgerApi } from "./mock-api.js";

test("settings page", async ({ page }) => {
  await mockLedgerApi(page);
  await page.goto("/#/settings");
  await page.waitForTimeout(600);
  await page.screenshot({ path: "test-results/settings.png", fullPage: true });
});

test("settings page shows the server version", async ({ page }) => {
  await mockLedgerApi(page);
  await page.goto("/#/settings");
  await expect(page.getByTestId("app-version")).toHaveText("v1.2.3");
});
