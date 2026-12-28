// Visual regression baselines for a few key pages (mocked data, pinned clock).
// Unlike the other screenshot specs, these compare against committed images in
// test-snapshots/ and fail on a visible change (a single changed word is ~200
// pixels; the tolerance below only absorbs rendering noise).
//
// Baselines are rendered by Playwright's bundled Chromium, which is what CI
// uses. Another Chromium build lays out glyphs a pixel differently, so the
// spec skips itself when PW_CHROMIUM_PATH points at a different browser
// (e.g. Claude Code on the web). To update baselines after an intended UI
// change: run `bun run test:update-snapshots` with the bundled browser, or take
// the `*-actual.png` files from the failing CI run's playwright-screenshots
// artifact. Review the image diff in the commit either way.
import { test, expect } from "./fixtures.js";
import { mockLedgerApi } from "./mock-api.js";
import { focusSuggestions, focusTransactions } from "./mock-focus.js";
import { HOUSEHOLD } from "./mock-net-worth.js";

const SCREENSHOT = { fullPage: true, maxDiffPixels: 50, threshold: 0.3 };

test.skip(
  !!process.env.PW_CHROMIUM_PATH,
  "visual baselines are rendered by Playwright's bundled Chromium; PW_CHROMIUM_PATH selects a different build",
);

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-03-28T12:00:00"));
  await mockLedgerApi(page);
});

// `ready` is text from the page's own content: grouped routes draw their h1 in
// the shell, so without it a capture can catch the lazy page before it renders
// (--update-snapshots would then save an empty page as the baseline).
async function open(page, path, ready) {
  await page.goto(`/#${path}`);
  await expect(page.locator("h1").first()).toBeVisible();
  await expect(page.getByText(ready, { exact: true }).filter({ visible: true }).first()).toBeVisible();
  await page.waitForLoadState("networkidle");
  await expect(page.locator('[role="status"][aria-label="Loading"]')).toHaveCount(0);
  // Fonts load asynchronously; a fallback-font frame would be a false diff.
  await page.evaluate(() => document.fonts.ready);
}

const pages = [
  ["overview", "/", "March spending"],
  ["transactions", "/transactions", "Acme Corp"],
  ["add-transaction", "/add", "Add posting"],
  ["monthly", "/monthly", "Total income"],
  ["accounts", "/accounts", "Account tree"],
  ["portfolio", "/portfolio", "Value over time"],
];

for (const [name, path, ready] of pages) {
  test(`visual: ${name}`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await open(page, path, ready);
    await expect(page).toHaveScreenshot(`${name}.png`, SCREENSHOT);
  });
}

test("visual: net worth", async ({ page }) => {
  await mockLedgerApi(page, { netWorth: HOUSEHOLD });
  await page.setViewportSize({ width: 1280, height: 800 });
  await open(page, "/trends", "Where your assets are");
  await expect(page).toHaveScreenshot("net-worth.png", SCREENSHOT);
});

test("visual: focus", async ({ page }) => {
  await mockLedgerApi(page, { transactions: focusTransactions, suggestions: focusSuggestions });
  await page.setViewportSize({ width: 1280, height: 800 });
  await open(page, "/focus", "Model · 94%");
  await expect(page).toHaveScreenshot("focus.png", SCREENSHOT);
});

test("visual: overview dark", async ({ page }) => {
  // The theme is a stored preference (app-shell.jsx), not the OS setting.
  await page.addInitScript(() => localStorage.setItem("float-theme", "dark"));
  await page.setViewportSize({ width: 1280, height: 800 });
  await open(page, "/", "March spending");
  await expect(page).toHaveScreenshot("overview-dark.png", SCREENSHOT);
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("visual: transactions phone", async ({ page }) => {
    await open(page, "/transactions", "Acme Corp");
    // Viewport only: a fullPage capture drops touch emulation in Chromium.
    await expect(page).toHaveScreenshot("transactions-phone.png", { ...SCREENSHOT, fullPage: false });
  });
});
