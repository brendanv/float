// CSV imports against a real floatd: the original file becomes a document
// (labelled csv/import, linked to every imported transaction, nothing under
// the legacy uploads/ directory), and Import history opens it in the
// document dialog as text.
//
// The startup migration of legacy uploads/ files is not covered here: the
// floatd fixture starts on a plain copy of e2e/data with no way to seed extra
// files first (it is covered by cmd/floatd/main_test.go).
import { test, expect, settle, filesDir } from "./fixtures.js";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";

const CSV_FILE = path.join(filesDir, "checking-2026-03.csv");

test("a CSV import stores its file as a linked document shown in import history", async ({ page, floatd }) => {
  await page.goto("/#/import");
  await page.getByLabel("Bank profile", { exact: true }).selectOption("E2E Checking");
  await page.locator('input[type="file"]').setInputFiles(CSV_FILE);
  await page.getByRole("button", { name: "Preview" }).click();
  await page.getByRole("button", { name: "Import 3 selected" }).click();
  await expect(page.getByText("Imported 3 transactions")).toBeVisible();

  // The batch reports its document.
  const { imports } = await floatd.rpc("ListImports", {});
  const batch = imports.find((imp) => imp.source === "csv");
  expect(batch, "the CSV batch").toBeTruthy();
  expect(batch.documentId).toMatch(/^[0-9a-f]{8}$/);

  // The document: the CSV's bytes, labelled, tied to the batch and linked to
  // each of its transactions.
  const { documents } = await floatd.rpc("ListDocuments", {});
  const doc = documents.find((d) => d.id === batch.documentId);
  expect(doc).toMatchObject({ contentType: "text/csv", importBatchId: batch.importBatchId });
  expect(doc.labels).toEqual(expect.arrayContaining(["csv", "import"]));
  expect(doc.filename).toMatch(/\.csv$/);
  const content = await floatd.rpc("GetDocumentContent", { id: doc.id });
  expect(Buffer.from(content.content, "base64").toString("utf8")).toBe(readFileSync(CSV_FILE, "utf8"));
  const imported = await floatd.rpc("GetImportedTransactions", { importBatchId: batch.importBatchId });
  expect(imported.transactions).toHaveLength(3);
  expect([...doc.linkedFids].sort()).toEqual(imported.transactions.map((tx) => tx.fid).sort());

  // GetImportFile reads the document too.
  const file = await floatd.rpc("GetImportFile", { importBatchId: batch.importBatchId });
  expect(file.documentId).toBe(doc.id);

  // Nothing is written to the legacy uploads directory.
  expect(existsSync(path.join(floatd.dataDir, "uploads"))).toBe(false);

  // Import history opens the document dialog with the CSV as text.
  await page.goto("/#/imports");
  await settle(page);
  const row = page.locator("tbody tr[data-slot=import-row]").filter({ hasText: batch.importBatchId });
  await row.getByRole("button", { name: "View file" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("[data-slot=document-detail]")).toBeVisible();
  await expect(dialog.locator("pre[data-slot=document-text]")).toContainText("PAYROLL DIRECT DEPOSIT");
  await expect(dialog.locator("[data-slot=document-import]")).toContainText(batch.importBatchId);
  await expect(dialog.locator("[data-slot=linked-transaction]")).toHaveCount(3);
  await expect(dialog).toContainText("CSV file");

  // It is listed on the Documents page under the import label.
  await page.keyboard.press("Escape");
  await page.goto("/#/documents");
  await settle(page);
  await page.getByLabel("Label").selectOption("import");
  await expect(page.locator("[data-slot=document-row]")).toHaveCount(1);
  await expect(page.locator("[data-slot=document-row]")).toContainText(batch.importBatchId);
});
