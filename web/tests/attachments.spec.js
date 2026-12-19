// Transaction attachments: the paperclip on rows (desktop button, phone
// glyph), the editor's Attachments section (open, detach, attach existing,
// upload & attach), the bulk "Attach document" action and their undo toasts.
import { test, expect } from "./fixtures.js";
import {
  mockAccountRegisterRows,
  mockDocumentContent,
  mockLedgerApi,
  MOCK_IMPORT_CSV_FIDS,
  MOCK_RECEIPT_ID,
  MOCK_STATEMENT_FIDS,
  MOCK_STATEMENT_ID,
  receiptPng,
} from "./mock-api.js";

const STATEMENT = "Chase Sapphire, March 2026";
const RECEIPT = "IMG_4021.png";
const WHOLE_FOODS = MOCK_STATEMENT_FIDS[0]; // a1b2c3d4, linked to the statement
const COSTCO = "a1b2c3e0"; // no documents
const ACME = "b2c3d4e5"; // no documents

function captureRpc(page, method) {
  const bodies = [];
  page.on("request", (req) => {
    if (req.url().endsWith(`/float.v1.LedgerService/${method}`)) {
      bodies.push(JSON.parse(req.postData() || "{}"));
    }
  });
  return bodies;
}

function row(page, fid) {
  return page.locator(`tbody tr[data-slot=transaction-row][data-fid=${fid}]`);
}

function clip(scope) {
  return scope.locator("[data-slot=attachment-indicator]");
}

function toast(page) {
  return page.locator("[data-slot=undo-toast]");
}

// openEditor expands a desktop row's inline editor and returns its
// Attachments section.
async function openEditor(page, fid) {
  await row(page, fid).hover();
  await row(page, fid).getByRole("button", { name: /^Edit / }).click();
  const section = page.getByRole("region", { name: "Attachments" });
  await expect(section).toBeVisible();
  return section;
}

test.describe("desktop", () => {
  test.beforeEach(async ({ page }) => {
    await mockLedgerApi(page);
  });

  test("a paperclip marks rows with documents only", async ({ page }) => {
    await page.goto("/#/transactions");
    await expect(row(page, WHOLE_FOODS)).toBeVisible();
    for (const fid of MOCK_STATEMENT_FIDS) {
      await expect(clip(row(page, fid))).toHaveAccessibleName("1 document attached");
      await expect(clip(row(page, fid))).toBeVisible();
    }
    // The statement's transactions, and the imported ones linked to their CSV.
    for (const fid of MOCK_IMPORT_CSV_FIDS) {
      await expect(clip(row(page, fid))).toHaveAccessibleName("1 document attached");
    }
    await expect(page.locator("tbody [data-slot=attachment-indicator]")).toHaveCount(
      MOCK_STATEMENT_FIDS.length + MOCK_IMPORT_CSV_FIDS.length,
    );
    await expect(clip(row(page, COSTCO))).toHaveCount(0);
  });

  test("the paperclip opens the document without expanding the row", async ({ page }) => {
    await page.goto("/#/transactions");
    await clip(row(page, WHOLE_FOODS)).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: STATEMENT })).toBeVisible();
    await expect(dialog.locator("[data-slot=document-detail]")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    // The click stayed on the paperclip: no editor opened.
    await expect(page.getByRole("region", { name: "Attachments" })).toHaveCount(0);
    await expect(row(page, WHOLE_FOODS).getByRole("button", { name: /^Edit / })).toHaveAttribute("aria-expanded", "false");
  });

  test("the editor lists attachments and opens one", async ({ page }) => {
    await page.goto("/#/transactions");
    const section = await openEditor(page, WHOLE_FOODS);
    const items = section.locator("[data-slot=attachment]");
    await expect(items).toHaveCount(1);
    await expect(items.first()).toContainText(STATEMENT);
    await items.first().locator("[data-slot=document-row]").click();
    await expect(page.getByRole("dialog").getByRole("heading", { name: STATEMENT })).toBeVisible();
  });

  test("detaching the last document removes the paperclip and offers undo", async ({ page }) => {
    const edits = captureRpc(page, "BulkEditTransactions");
    await page.goto("/#/transactions");
    const section = await openEditor(page, WHOLE_FOODS);
    await section.getByRole("button", { name: `Detach ${STATEMENT}` }).click();

    await expect.poll(() => edits.length).toBe(1);
    expect(edits[0]).toEqual({ fids: [WHOLE_FOODS], operations: [{ detachDocument: { documentId: MOCK_STATEMENT_ID } }] });
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await expect(clip(row(page, WHOLE_FOODS))).toHaveCount(0);
    // The other linked transaction keeps its link.
    await expect(clip(row(page, MOCK_STATEMENT_FIDS[1]))).toHaveCount(1);
    await expect(toast(page)).toContainText("Document detached");
    await expect(toast(page).getByRole("button", { name: "Undo" })).toBeVisible();
  });

  test("attaches an existing document from the picker", async ({ page }) => {
    const edits = captureRpc(page, "BulkEditTransactions");
    await page.goto("/#/transactions");
    const section = await openEditor(page, WHOLE_FOODS);
    await section.getByRole("button", { name: "Attach existing" }).click();

    const dialog = page.getByRole("dialog", { name: "Attach a document" });
    const picker = dialog.locator("[data-slot=document-picker]");
    // Already attached documents aren't offered (the receipt and the CSV are).
    await expect(picker.locator("[data-slot=document-row]")).toHaveCount(2);
    await picker.locator("[data-slot=document-row]").filter({ hasText: RECEIPT }).click();

    await expect(dialog).toBeHidden();
    expect(edits).toEqual([{ fids: [WHOLE_FOODS], operations: [{ attachDocument: { documentId: MOCK_RECEIPT_ID } }] }]);
    await expect(section.locator("[data-slot=attachment]")).toHaveCount(2);
    await expect(section.locator(`[data-slot=attachment][data-id=${MOCK_RECEIPT_ID}]`)).toContainText(RECEIPT);
    await expect(toast(page)).toContainText("Document attached");

    // With two documents the paperclip shows the count and offers a menu.
    const paperclip = clip(row(page, WHOLE_FOODS));
    await expect(paperclip).toHaveAccessibleName("2 documents attached");
    await expect(paperclip).toContainText("2");
    await paperclip.click();
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem")).toHaveText([STATEMENT, RECEIPT]);
    await menu.getByRole("menuitem", { name: RECEIPT }).click();
    await expect(page.getByRole("dialog").getByRole("heading", { name: RECEIPT })).toBeVisible();
  });

  test("uploads and attaches, also a file that was already stored", async ({ page }) => {
    const uploads = captureRpc(page, "UploadDocument");
    await page.goto("/#/transactions");
    await expect(clip(row(page, COSTCO))).toHaveCount(0);
    const section = await openEditor(page, COSTCO);
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await section.getByRole("button", { name: "Upload & attach" }).click();

    await section.getByLabel("Upload documents").setInputFiles({
      name: "costco-receipt.png",
      mimeType: "image/png",
      buffer: receiptPng(7),
    });
    await expect(section.locator("[data-slot=document-upload]").first()).toHaveAttribute("data-status", "done");
    expect(uploads.map((u) => [u.filename, u.attachFids])).toEqual([["costco-receipt.png", [COSTCO]]]);
    await expect(section.locator("[data-slot=attachment]")).toHaveCount(1);
    await expect(section.locator("[data-slot=attachment]").first()).toContainText("costco-receipt.png");
    await expect(clip(row(page, COSTCO))).toHaveAccessibleName("1 document attached");
    await expect(toast(page)).toContainText("Document uploaded and attached");

    // Identical bytes: the stored document is reused and attached too.
    await section.getByLabel("Upload documents").setInputFiles({
      name: "again.png",
      mimeType: "image/png",
      buffer: mockDocumentContent[MOCK_RECEIPT_ID],
    });
    await expect(section.locator("[data-slot=document-upload]").first()).toHaveAttribute("data-status", "existing");
    await expect(section.locator("[data-slot=attachment]")).toHaveCount(2);
    await expect(section.locator(`[data-slot=attachment][data-id=${MOCK_RECEIPT_ID}]`)).toContainText(RECEIPT);
    await expect(clip(row(page, COSTCO))).toHaveAccessibleName("2 documents attached");
    // Nothing was uploaded this time, only a link added.
    await expect(toast(page)).toHaveText(/^Document attached/);
  });

  test("Enter in the description saves the transaction, not an attachment", async ({ page }) => {
    const updates = captureRpc(page, "UpdateTransaction");
    const edits = captureRpc(page, "BulkEditTransactions");
    const uploads = captureRpc(page, "UploadDocument");
    await page.goto("/#/transactions");
    await openEditor(page, WHOLE_FOODS);
    const description = page.getByLabel("Description", { exact: true });
    await description.fill("Whole Foods Market | weekly shop");
    await description.press("Enter");

    await expect.poll(() => updates.length).toBe(1);
    expect(updates[0]).toMatchObject({ fid: WHOLE_FOODS, description: "Whole Foods Market | weekly shop" });
    await expect(toast(page)).toContainText("Transaction saved");
    expect(edits).toEqual([]);
    expect(uploads).toEqual([]);
  });

  test("undo and redo of a detach and an attach restore the links", async ({ page }) => {
    const undos = captureRpc(page, "UndoSnapshot");
    await page.goto("/#/transactions");
    const section = await openEditor(page, WHOLE_FOODS);
    const attachments = section.locator("[data-slot=attachment]");

    await section.getByRole("button", { name: `Detach ${STATEMENT}` }).click();
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await expect(clip(row(page, WHOLE_FOODS))).toHaveCount(0);

    // Undo puts the link back, on the row and in the editor.
    await toast(page).getByRole("button", { name: "Undo" }).click();
    await expect(toast(page)).toContainText("Change undone");
    await expect(attachments).toHaveCount(1);
    await expect(attachments.first()).toContainText(STATEMENT);
    await expect(clip(row(page, WHOLE_FOODS))).toHaveAccessibleName("1 document attached");
    expect(undos).toHaveLength(1);

    // Redo detaches again.
    await toast(page).getByRole("button", { name: "Redo" }).click();
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await expect(clip(row(page, WHOLE_FOODS))).toHaveCount(0);

    // Attaching, then undoing, leaves it unattached.
    await section.getByRole("button", { name: "Attach existing" }).click();
    const dialog = page.getByRole("dialog", { name: "Attach a document" });
    await dialog.locator("[data-slot=document-row]").filter({ hasText: RECEIPT }).click();
    await expect(dialog).toBeHidden();
    await expect(attachments).toHaveCount(1);
    await expect(toast(page)).toContainText("Document attached");
    await toast(page).getByRole("button", { name: "Undo" }).click();
    await expect(toast(page)).toContainText("Change undone");
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await expect(clip(row(page, WHOLE_FOODS))).toHaveCount(0);
  });

  test("bulk attaches a document to the selected transactions", async ({ page }) => {
    const edits = captureRpc(page, "BulkEditTransactions");
    await page.goto("/#/transactions");
    for (const fid of [COSTCO, ACME]) {
      await row(page, fid).getByRole("checkbox", { name: "Select transaction" }).click();
    }
    const bar = page.locator("[data-slot=bulk-action-bar]");
    await expect(bar).toContainText("2 selected");
    await bar.getByRole("button", { name: "Attach document" }).click();

    const dialog = page.getByRole("dialog", { name: "Attach a document" });
    await expect(dialog).toContainText("to 2 transactions");
    await dialog.locator("[data-slot=document-row]").filter({ hasText: RECEIPT }).click();

    await expect(dialog).toBeHidden();
    await expect.poll(() => edits.length).toBe(1);
    expect(edits[0].fids.sort()).toEqual([COSTCO, ACME].sort());
    expect(edits[0].operations).toEqual([{ attachDocument: { documentId: MOCK_RECEIPT_ID } }]);
    await expect(bar).toBeHidden();
    for (const fid of [COSTCO, ACME]) {
      await expect(clip(row(page, fid))).toHaveAccessibleName("1 document attached");
    }
    await expect(toast(page)).toContainText("Document attached to 2 transactions");
  });
});

test.describe("errors", () => {
  test.use({ allowedErrors: [/status of 404/] });

  test("an attach that fails shows the error in the picker", async ({ page }) => {
    await mockLedgerApi(page);
    // The document disappears between listing and attaching.
    await page.route("**/float.v1.LedgerService/BulkEditTransactions", (route) =>
      route.fulfill({
        status: 404,
        contentType: "application/json",
        body: JSON.stringify({ code: "not_found", message: `document "${MOCK_RECEIPT_ID}": document not found` }),
      }),
    );
    await page.goto("/#/transactions");
    const section = await openEditor(page, COSTCO);
    await section.getByRole("button", { name: "Attach existing" }).click();
    const dialog = page.getByRole("dialog", { name: "Attach a document" });
    await dialog.locator("[data-slot=document-row]").filter({ hasText: RECEIPT }).click();
    await expect(dialog).toContainText("document not found");
    await expect(dialog).toBeVisible();
  });
});

test.describe("undoing an upload & attach", () => {
  // The open detail's one GetDocument for the gone document is a 404.
  test.use({ allowedErrors: [/status of 404/] });

  test("closes the document opened from the editor's upload list", async ({ page }) => {
    await mockLedgerApi(page);
    await page.goto("/#/transactions");
    const section = await openEditor(page, COSTCO);
    await section.getByRole("button", { name: "Upload & attach" }).click();
    await section.getByLabel("Upload documents").setInputFiles({
      name: "costco-receipt.png",
      mimeType: "image/png",
      buffer: receiptPng(7),
    });
    const item = section.locator("[data-slot=document-upload]").first();
    await expect(item).toHaveAttribute("data-status", "done");
    await expect(clip(row(page, COSTCO))).toHaveAccessibleName("1 document attached");

    await item.getByRole("button", { name: "costco-receipt.png" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.locator("[data-slot=document-detail]")).toBeVisible();
    await toast(page).getByRole("button", { name: "Undo" }).click();
    await expect(dialog).toBeHidden();
    await expect(section.getByText("No documents attached.")).toBeVisible();
    await expect(clip(row(page, COSTCO))).toHaveCount(0);
    await expect(page.locator("[data-slot=alert]")).toHaveCount(0);
  });
});

test.describe("account register", () => {
  test("register rows show the paperclip and open the document", async ({ page }) => {
    // A register row for the statement-linked transaction.
    await mockLedgerApi(page, {
      accountRegisterRows: [
        { ...mockAccountRegisterRows[0], fid: WHOLE_FOODS, description: "Whole Foods Market", payee: undefined, note: undefined },
        ...mockAccountRegisterRows.slice(1),
      ],
    });
    await page.goto("/#/transactions?account=liabilities:creditcard");
    const paperclip = clip(row(page, WHOLE_FOODS));
    await expect(paperclip).toHaveAccessibleName("1 document attached");
    // That row, and the imported row linked to its CSV (c3d4e5f8).
    await expect(page.locator("tbody [data-slot=attachment-indicator]")).toHaveCount(2);
    await paperclip.click();
    await expect(page.getByRole("dialog").getByRole("heading", { name: STATEMENT })).toBeVisible();
  });
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  function card(page, fid) {
    return page.locator(`[data-slot=transaction-card][data-fid=${fid}]`);
  }

  test("the paperclip shows on cards and the editor's attachments work", async ({ page }) => {
    await mockLedgerApi(page);
    const edits = captureRpc(page, "BulkEditTransactions");
    await page.goto("/#/transactions");

    // A labelled glyph on the card; tapping the card opens the editor.
    const glyph = clip(card(page, WHOLE_FOODS));
    await expect(glyph).toBeVisible();
    await expect(glyph).toHaveAccessibleName("1 document attached");
    await expect(glyph).toHaveAttribute("role", "img");
    await expect(clip(card(page, COSTCO))).toHaveCount(0);
    await card(page, WHOLE_FOODS).click();

    const editor = page.locator("[data-slot=drawer-content]").filter({ hasText: "Edit Transaction" });
    const section = editor.getByRole("region", { name: "Attachments" });
    await section.scrollIntoViewIfNeeded();
    await expect(section.locator("[data-slot=attachment]")).toHaveCount(1);

    // Attach existing from a nested drawer.
    const attach = section.getByRole("button", { name: "Attach existing" });
    const box = await attach.boundingBox();
    expect(box.height).toBeGreaterThanOrEqual(40);
    await attach.click();
    const picker = page.locator("[data-slot=drawer-content]").filter({ hasText: "Attach a document" });
    await expect(picker).toBeVisible();
    await picker.locator("[data-slot=document-row]").filter({ hasText: RECEIPT }).click();
    await expect(picker).toBeHidden();
    await expect.poll(() => edits.length).toBe(1);
    await expect(section.locator("[data-slot=attachment]")).toHaveCount(2);
    await expect(toast(page)).toContainText("Document attached");

    // Detach is always shown on touch.
    const detach = section.getByRole("button", { name: `Detach ${RECEIPT}` });
    await expect(detach).toHaveCSS("opacity", "1");

    // Nothing in the editor is wider than the screen.
    const overflow = await editor.evaluate((el) => {
      const width = window.innerWidth;
      return [...el.querySelectorAll("*")]
        .filter((n) => n.getBoundingClientRect().right > width + 1)
        .map((n) => n.getAttribute("data-slot") || n.tagName);
    });
    expect(overflow).toEqual([]);
  });

  test("closing a document opened from the editor leaves the editor usable", async ({ page }) => {
    await mockLedgerApi(page);
    const updates = captureRpc(page, "UpdateTransaction");
    await page.goto("/#/transactions");
    await card(page, WHOLE_FOODS).click();
    const editor = page.locator("[data-slot=drawer-content]").filter({ hasText: "Edit Transaction" });
    const section = editor.getByRole("region", { name: "Attachments" });
    await section.scrollIntoViewIfNeeded();

    // Open the attached statement in a nested drawer, then close it.
    await section.locator("[data-slot=attachment] [data-slot=document-row]").first().click();
    const viewer = page.locator("[data-slot=drawer-content]").filter({ has: page.locator("[data-slot=document-detail]") });
    await expect(viewer).toBeVisible();
    await expect(viewer.getByRole("heading", { name: STATEMENT })).toBeVisible();
    await viewer.getByRole("button", { name: "Close" }).click();
    await expect(viewer).toBeHidden();

    // The editor still scrolls, takes focus and typing, and saves on tap.
    await expect(editor).toBeVisible();
    const description = editor.getByLabel("Description", { exact: true });
    await description.scrollIntoViewIfNeeded();
    await description.tap();
    await expect(description).toBeFocused();
    await description.fill("Whole Foods Market | groceries");
    const save = editor.getByRole("button", { name: "Save" });
    await save.scrollIntoViewIfNeeded();
    await expect(save).toBeInViewport();
    await save.tap();
    await expect.poll(() => updates.length).toBe(1);
    expect(updates[0]).toMatchObject({ fid: WHOLE_FOODS, description: "Whole Foods Market | groceries" });
  });
});
