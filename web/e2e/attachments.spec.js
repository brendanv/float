// Transaction attachments against a real floatd: upload & attach from the
// editor, detach, and bulk attach, asserting on the journal's float-docs tags
// and the stored file.
import { existsSync } from "node:fs";
import path from "node:path";
import { test, expect, settle } from "./fixtures.js";

// A valid 1×1 PNG (floatd sniffs the bytes).
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC",
  "base64",
);

function rowFor(page, text) {
  return page.locator("tbody tr[data-slot=transaction-row]").filter({ hasText: text }).first();
}

// transactionBlock returns the journal entry whose header line contains
// `text` (through to the next blank line), or null.
function transactionBlock(journal, text) {
  return journal.split(/\n\s*\n/).find((b) => b.split("\n")[0].includes(text)) ?? null;
}

function codeOf(floatd, text) {
  return transactionBlock(floatd.readFile("2026/02.journal"), text).match(/\(([0-9a-f]{8})\)/)[1];
}

test("upload & attach from the editor, then detach", async ({ page, floatd }) => {
  const code = codeOf(floatd, "Latte");
  await page.goto("/#/transactions");
  await rowFor(page, "Latte").getByRole("button", { name: /^Edit / }).click();
  const section = page.getByRole("region", { name: "Attachments" });
  await expect(section.getByText("No documents attached.")).toBeVisible();
  await section.getByRole("button", { name: "Upload & attach" }).click();
  await section.getByLabel("Upload documents").setInputFiles({ name: "latte-receipt.png", mimeType: "image/png", buffer: PNG });
  await expect(section.locator("[data-slot=document-upload]").first()).toHaveAttribute("data-status", "done");

  const attachment = section.locator("[data-slot=attachment]");
  await expect(attachment).toHaveCount(1);
  const id = await attachment.getAttribute("data-id");
  expect(id).toMatch(/^[0-9a-f]{8}$/);
  await expect(rowFor(page, "Latte").locator("[data-slot=attachment-indicator]")).toHaveAccessibleName("1 document attached");

  // The link is the hidden float-docs tag; the bytes are in documents/.
  expect(transactionBlock(floatd.readFile("2026/02.journal"), `(${code})`)).toContain(`float-docs:${id}`);
  expect(existsSync(path.join(floatd.dataDir, "documents", `${id}.png`))).toBe(true);
  const { documents } = await floatd.rpc("ListDocuments", {});
  expect(documents.map((d) => [d.id, d.filename, d.linkedFids])).toEqual([[id, "latte-receipt.png", [code]]]);

  await section.getByRole("button", { name: "Detach latte-receipt.png" }).click();
  await expect(attachment).toHaveCount(0);
  await expect(section.getByText("No documents attached.")).toBeVisible();
  await settle(page);
  await expect(rowFor(page, "Latte").locator("[data-slot=attachment-indicator]")).toHaveCount(0);
  expect(transactionBlock(floatd.readFile("2026/02.journal"), `(${code})`)).not.toContain("float-docs");
  // Detaching keeps the document.
  expect(existsSync(path.join(floatd.dataDir, "documents", `${id}.png`))).toBe(true);
  await expect(page.locator("[data-slot=undo-toast]")).toContainText("Document detached");
});

test("bulk attach links a document to every selected transaction", async ({ page, floatd }) => {
  const { document } = await floatd.rpc("UploadDocument", {
    filename: "february-statement.png",
    content: PNG.toString("base64"),
    title: "February statement",
  });
  const codes = ["Latte", "Mystery Merchant"].map((t) => codeOf(floatd, t));

  await page.goto("/#/transactions");
  for (const text of ["Latte", "Mystery Merchant"]) {
    await rowFor(page, text).getByRole("checkbox", { name: "Select transaction" }).click();
  }
  const bar = page.locator("[data-slot=bulk-action-bar]");
  await expect(bar).toContainText("2 selected");
  await bar.getByRole("button", { name: "Attach document" }).click();
  const dialog = page.getByRole("dialog", { name: "Attach a document" });
  await dialog.locator("[data-slot=document-row]").filter({ hasText: "February statement" }).click();
  await expect(dialog).toBeHidden();
  await settle(page);

  const journal = floatd.readFile("2026/02.journal");
  for (const code of codes) {
    expect(transactionBlock(journal, `(${code})`)).toContain(`float-docs:${document.id}`);
  }
  expect(journal.match(/float-docs:/g)).toHaveLength(2);
  for (const text of ["Latte", "Mystery Merchant"]) {
    await expect(rowFor(page, text).locator("[data-slot=attachment-indicator]")).toHaveAccessibleName("1 document attached");
  }
  await expect(page.locator("[data-slot=undo-toast]")).toContainText("Document attached to 2 transactions");
});
