// Import history (#/imports): a CSV batch whose original file is a document
// opens it in the document dialog; older CSV batches (file in the legacy
// uploads/ directory) still open the GetImportFile dialog.
import { test, expect } from "./fixtures.js";
import {
  mockLedgerApi,
  MOCK_IMPORT_BATCH_ID,
  MOCK_IMPORT_CSV,
  MOCK_IMPORT_CSV_FIDS,
  MOCK_IMPORT_CSV_ID,
} from "./mock-api.js";

const LEGACY_BATCH = "2026-03-28-a1b2c3d4";
const STRIPE_BATCH = "2026-03-15-b2c3d4e5";

function captureRpc(page, method) {
  const bodies = [];
  page.on("request", (req) => {
    if (req.url().endsWith(`/float.v1.LedgerService/${method}`)) {
      bodies.push(JSON.parse(req.postData() || "{}"));
    }
  });
  return bodies;
}

function batchRow(page, batchId) {
  return page.locator("tbody tr[data-slot=import-row]", { hasText: batchId });
}

test.beforeEach(async ({ page }) => {
  await mockLedgerApi(page);
});

test("a batch with a document opens the document dialog", async ({ page }) => {
  const importFiles = captureRpc(page, "GetImportFile");
  const gets = captureRpc(page, "GetDocument");
  await page.goto("/#/imports");
  await batchRow(page, MOCK_IMPORT_BATCH_ID).getByRole("button", { name: "View file" }).click();

  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("[data-slot=document-detail]")).toBeVisible();
  await expect(dialog.locator("pre[data-slot=document-text]")).toHaveText(MOCK_IMPORT_CSV.toString("utf8"));
  await expect(dialog.locator("[data-slot=document-import]")).toContainText(MOCK_IMPORT_BATCH_ID);
  await expect(dialog.locator("[data-slot=linked-transaction]")).toHaveCount(MOCK_IMPORT_CSV_FIDS.length);
  expect(gets).toContainEqual({ id: MOCK_IMPORT_CSV_ID });
  expect(importFiles).toEqual([]);
  // The click opened the dialog without following the row to /transactions.
  await expect(page).toHaveURL(/#\/imports/);

  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
});

test("a CSV batch without a document still opens the legacy file dialog", async ({ page }) => {
  const importFiles = captureRpc(page, "GetImportFile");
  await page.goto("/#/imports");
  await batchRow(page, LEGACY_BATCH).getByRole("button", { name: "View file" }).click();

  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: `${LEGACY_BATCH}.csv` })).toBeVisible();
  await expect(dialog.locator("pre")).toContainText("AMAZON.COM PURCHASE");
  await expect(dialog.getByRole("button", { name: "Download CSV" })).toBeVisible();
  await expect(dialog.locator("[data-slot=document-detail]")).toHaveCount(0);
  expect(importFiles).toEqual([{ importBatchId: LEGACY_BATCH }]);
});

test("batches without a file offer none", async ({ page }) => {
  await page.goto("/#/imports");
  await expect(batchRow(page, STRIPE_BATCH)).toContainText("Stripe");
  await expect(batchRow(page, STRIPE_BATCH).getByRole("button", { name: "View file" })).toHaveCount(0);
});
