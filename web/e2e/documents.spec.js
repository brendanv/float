// Documents page (#/documents) against a real floatd: uploads land in
// documents.json and documents/<id><ext> (and in a git snapshot), the server
// sniffs and refuses unsupported bytes, metadata edits and deletes are
// written to disk, undo removes an upload, and deleting a linked document
// unlinks its transactions in the journal.
import { test, expect, settle } from "./fixtures.js";
import { createHash } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");

// A text PDF (one page) built by internal/documents/pdf_fixtures_test.go.
const PDF = { name: "statement-2026-02.pdf", mimeType: "application/pdf", buffer: readFileSync(path.join(repoRoot, "internal/documents/testdata/statement.pdf")) };
// A 1×1 PNG.
const PNG = {
  name: "receipt.png",
  mimeType: "image/png",
  buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64"),
};

const EXT = { "application/pdf": ".pdf", "image/png": ".png" };

const sha256 = (buf) => createHash("sha256").update(buf).digest("hex");

// docsOnDisk is documents.json ([] before the first upload or after undoing it).
function docsOnDisk(floatd) {
  const file = path.join(floatd.dataDir, "documents.json");
  return existsSync(file) ? JSON.parse(readFileSync(file, "utf8")) : [];
}

function blobPath(floatd, doc) {
  return path.join(floatd.dataDir, "documents", doc.id + EXT[doc.content_type]);
}

// upload stores a file through the RPC (for tests about something else).
async function upload(floatd, file) {
  const res = await floatd.rpc("UploadDocument", { filename: file.name, content: file.buffer.toString("base64") });
  return res.document;
}

// fidOf returns the code of the fixture transaction whose header contains `text`.
function fidOf(floatd, text) {
  const block = floatd.readFile("2026/02.journal").split(/\n\s*\n/).find((b) => b.split("\n")[0].includes(text));
  return block.match(/\(([0-9a-f]{8})\)/)[1];
}

const rows = (page) => page.locator("[data-slot=document-row]");
const row = (page, name) => rows(page).filter({ hasText: name });
const uploadItem = (page, name) => page.locator("[data-slot=document-upload]").filter({ hasText: name });
const toast = (page) => page.locator("[data-slot=undo-toast]");

test("uploads a PDF and a PNG to disk and a snapshot, and dedupes a re-upload", async ({ page, floatd }) => {
  await page.goto("/#/documents");
  await expect(page.getByText("No documents yet")).toBeVisible();

  await page.getByLabel("Upload documents").setInputFiles([PDF, PNG]);
  await expect(uploadItem(page, PDF.name)).toHaveAttribute("data-status", "done");
  await expect(uploadItem(page, PNG.name)).toHaveAttribute("data-status", "done");
  await expect(rows(page)).toHaveCount(2);
  await expect(row(page, PDF.name)).toContainText("Unlinked");
  await expect(row(page, PNG.name).locator("[data-slot=document-thumbnail] img")).toHaveAttribute("src", /^blob:/);
  await expect(toast(page)).toContainText("Document uploaded");

  const docs = docsOnDisk(floatd);
  expect(docs).toHaveLength(2);
  for (const file of [PDF, PNG]) {
    const doc = docs.find((d) => d.filename === file.name);
    expect(doc).toMatchObject({ content_type: file.mimeType, size: file.buffer.length, sha256: sha256(file.buffer) });
    expect(doc.id).toMatch(/^[0-9a-f]{8}$/);
    expect(readFileSync(blobPath(floatd, doc)).equals(file.buffer)).toBe(true);
  }

  // Each upload is its own snapshot, and the blob is committed with it.
  const snapshots = (await floatd.rpc("ListSnapshots", {})).snapshots;
  expect(snapshots[0].message.trim()).toBe(`upload document ${PNG.name}`);
  expect(snapshots[1].message.trim()).toBe(`upload document ${PDF.name}`);
  const png = docs.find((d) => d.filename === PNG.name);
  const diff = await floatd.rpc("GetSnapshotDiff", { hash: snapshots[0].hash });
  expect(diff.files).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ path: `documents/${png.id}.png`, changeType: "added", isBinary: true }),
      expect.objectContaining({ path: "documents.json" }),
    ]),
  );

  // The same PNG again (under another name): the stored document, nothing written.
  const before = readFileSync(path.join(floatd.dataDir, "documents.json"), "utf8");
  await page.getByLabel("Upload documents").setInputFiles({ ...PNG, name: "receipt-copy.png" });
  const again = page.locator("[data-slot=document-upload]").first();
  await expect(again).toHaveAttribute("data-status", "existing");
  await expect(again).toContainText("Already uploaded");
  // It is shown under the stored document's name.
  await expect(again).toContainText(PNG.name);
  await settle(page);
  expect(readFileSync(path.join(floatd.dataDir, "documents.json"), "utf8")).toBe(before);
  expect((await floatd.rpc("ListSnapshots", {})).snapshots[0].hash).toBe(snapshots[0].hash);
  await expect(rows(page)).toHaveCount(2);
});

test.describe("refused uploads", () => {
  test.use({ allowedErrors: [[/status of 400/, /UploadDocument → 400/]] });

  test("the server sniffs the bytes and refuses unsupported files", async ({ page, floatd }) => {
    await page.goto("/#/documents");
    await page.getByLabel("Upload documents").setInputFiles([
      { name: "notes.docx", mimeType: "application/octet-stream", buffer: Buffer.from("not a document\n") },
      // HTML claiming to be a PNG by name and type: the bytes decide.
      { name: "fake.png", mimeType: "image/png", buffer: Buffer.from("<!DOCTYPE html><html><body>hi</body></html>") },
    ]);
    for (const name of ["notes.docx", "fake.png"]) {
      await expect(uploadItem(page, name)).toHaveAttribute("data-status", "error");
      await expect(uploadItem(page, name)).toContainText("unsupported document type");
    }
    await expect(uploadItem(page, "fake.png")).toContainText("text/html");
    await settle(page);
    await expect(page.getByText("No documents yet")).toBeVisible();

    expect(existsSync(path.join(floatd.dataDir, "documents.json"))).toBe(false);
    expect(existsSync(path.join(floatd.dataDir, "documents"))).toBe(false);
    const messages = (await floatd.rpc("ListSnapshots", {})).snapshots.map((s) => s.message);
    expect(messages.filter((m) => m.includes("document"))).toEqual([]);
  });
});

test("opens a PDF inline and saves title, date and labels", async ({ page, floatd }) => {
  const pdf = await upload(floatd, PDF);
  await upload(floatd, PNG);

  await page.goto("/#/documents");
  await row(page, PDF.name).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("object[type='application/pdf'][data-slot=document-pdf]")).toHaveAttribute("data", /^blob:/);
  await expect(dialog).toContainText("PDF ·");
  await expect(dialog).toContainText("Not linked to any transaction.");

  await dialog.getByLabel("Title").fill("Checking, February 2026");
  await dialog.getByLabel("Date").fill("2026-02-28");
  await dialog.getByLabel("Labels", { exact: true }).fill("statement");
  await dialog.getByLabel("Labels", { exact: true }).press("Enter");
  await dialog.getByLabel("Labels", { exact: true }).fill("checking");
  await dialog.getByRole("button", { name: "Add label" }).click();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("heading", { name: "Checking, February 2026" })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();
  await expect(toast(page)).toContainText("Document updated");

  expect(docsOnDisk(floatd).find((d) => d.id === pdf.id)).toMatchObject({
    filename: PDF.name,
    title: "Checking, February 2026",
    date: "2026-02-28",
    labels: ["checking", "statement"],
  });
  expect((await floatd.rpc("ListSnapshots", {})).snapshots[0].message.trim()).toBe(`update document ${PDF.name}`);

  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  const edited = row(page, "Checking, February 2026");
  await expect(edited).toContainText("2026-02-28");
  await expect(edited).toContainText(PDF.name);
  await expect(edited).toContainText("statement");

  // The label filter lists only the labelled document.
  await expect(rows(page)).toHaveCount(2);
  await page.getByLabel("Label").selectOption("statement");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toHaveAttribute("data-id", pdf.id);
  await page.getByLabel("Label").selectOption("");
  await expect(rows(page)).toHaveCount(2);
});

test("Undo after an upload removes the document and its file", async ({ page, floatd }) => {
  await page.goto("/#/documents");
  await page.getByLabel("Upload documents").setInputFiles(PNG);
  await expect(uploadItem(page, PNG.name)).toHaveAttribute("data-status", "done");
  await expect(rows(page)).toHaveCount(1);
  const [doc] = docsOnDisk(floatd);
  expect(existsSync(blobPath(floatd, doc))).toBe(true);

  await expect(toast(page)).toContainText("Document uploaded");
  await toast(page).getByRole("button", { name: "Undo" }).click();
  await expect(toast(page)).toContainText("Change undone");
  await expect(rows(page)).toHaveCount(0);
  await expect(page.getByText("No documents yet")).toBeVisible();

  expect(docsOnDisk(floatd)).toEqual([]);
  expect(existsSync(blobPath(floatd, doc))).toBe(false);
  expect((await floatd.rpc("ListDocuments", {})).documents ?? []).toEqual([]);
});

test("a linked document shows its transaction, and deleting it unlinks the journal", async ({ page, floatd }) => {
  const png = await upload(floatd, PNG);
  const fid = fidOf(floatd, "Latte");
  await floatd.rpc("BulkEditTransactions", { fids: [fid], operations: [{ attachDocument: { documentId: png.id } }] });
  expect(floatd.readFile("2026/02.journal")).toContain(`float-docs:${png.id}`);

  await page.goto("/#/documents");
  await expect(row(page, PNG.name)).toContainText("1 linked");
  await row(page, PNG.name).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("img[data-slot=document-image]")).toHaveAttribute("src", /^blob:/);
  const linked = dialog.locator("[data-slot=linked-transaction]");
  await expect(linked).toHaveCount(1);
  await expect(linked).toHaveAttribute("data-fid", fid);
  await expect(linked).toContainText("Coffee Shop");
  await expect(linked).toContainText("2026-02-12");

  await dialog.getByRole("button", { name: "Delete" }).click();
  const confirm = dialog.locator("[data-slot=delete-document-confirm]");
  await expect(confirm).toContainText("Linked to 1 transaction");
  await confirm.getByRole("button", { name: "Delete and unlink" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(rows(page)).toHaveCount(0);
  await expect(toast(page)).toContainText("Document deleted");

  const journal = floatd.readFile("2026/02.journal");
  expect(journal).not.toContain("float-docs");
  expect(journal).toContain(`(${fid}) Coffee Shop | Latte`);
  expect(docsOnDisk(floatd)).toEqual([]);
  expect(existsSync(blobPath(floatd, { id: png.id, content_type: "image/png" }))).toBe(false);
  const tx = await floatd.rpc("ListTransactions", { query: [`code:${fid}`] });
  expect(tx.transactions[0].documentIds ?? []).toEqual([]);
});

test("the link status filter separates unlinked from linked documents", async ({ page, floatd }) => {
  const pdf = await upload(floatd, PDF);
  const png = await upload(floatd, PNG);
  await floatd.rpc("BulkEditTransactions", {
    fids: [fidOf(floatd, "Latte")],
    operations: [{ attachDocument: { documentId: png.id } }],
  });

  await page.goto("/#/documents");
  await expect(rows(page)).toHaveCount(2);
  const status = page.getByRole("group", { name: "Link status" });

  await status.getByRole("button", { name: "Unlinked" }).click();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toHaveAttribute("data-id", pdf.id);
  await expect(rows(page).first()).toContainText("Unlinked");

  await status.getByRole("button", { name: "Linked", exact: true }).click();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toHaveAttribute("data-id", png.id);

  await status.getByRole("button", { name: "All" }).click();
  await expect(rows(page)).toHaveCount(2);
});
