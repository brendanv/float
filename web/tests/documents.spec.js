// Documents page (#/documents): list and filters, uploads (new, already
// stored, refused), the detail dialog (viewer, metadata edits, linked
// transactions, delete with unlink confirm) and undo toasts.
import { test, expect } from "./fixtures.js";
import {
  mockLedgerApi,
  mockDocumentContent,
  MOCK_RECEIPT_ID,
  MOCK_STATEMENT_FIDS,
  MOCK_STATEMENT_ID,
  receiptPng,
} from "./mock-api.js";

function captureRpc(page, method) {
  const bodies = [];
  page.on("request", (req) => {
    if (req.url().endsWith(`/float.v1.LedgerService/${method}`)) {
      bodies.push(JSON.parse(req.postData() || "{}"));
    }
  });
  return bodies;
}

function rows(page) {
  return page.locator("[data-slot=document-row]");
}

function row(page, name) {
  return rows(page).filter({ hasText: name });
}

function toast(page) {
  return page.locator("[data-slot=undo-toast]");
}

const STATEMENT = "Chase Sapphire, March 2026";
const RECEIPT = "IMG_4021.png";

test.beforeEach(async ({ page }) => {
  await mockLedgerApi(page);
});

test("lists documents with date, labels, size and link count", async ({ page }) => {
  await page.goto("/#/documents");
  await expect(page.getByRole("heading", { name: "Documents", level: 1 })).toBeVisible();
  await expect(rows(page)).toHaveCount(2);
  // Newest first by document date.
  await expect(rows(page).nth(0)).toContainText(STATEMENT);
  await expect(rows(page).nth(1)).toContainText(RECEIPT);

  const statement = row(page, STATEMENT);
  await expect(statement).toContainText("2026-03-31");
  await expect(statement).toContainText("chase-statement-2026-03.pdf");
  await expect(statement).toContainText("statement");
  await expect(statement).toContainText("2 linked");
  await expect(row(page, RECEIPT)).toContainText("Unlinked");
  await expect(row(page, RECEIPT)).toContainText("receipt");

  // The small PNG gets a real thumbnail; the PDF an icon.
  await expect(row(page, RECEIPT).locator("[data-slot=document-thumbnail] img")).toHaveAttribute("src", /^blob:/);
  await expect(statement.locator("[data-slot=document-thumbnail] img")).toHaveCount(0);

  // The nav links here.
  await expect(page.getByRole("link", { name: "Documents" }).first()).toHaveAttribute("aria-current", "page");
});

test("filters by link status, label and search", async ({ page }) => {
  const lists = captureRpc(page, "ListDocuments");
  await page.goto("/#/documents");
  await expect(rows(page)).toHaveCount(2);

  await page.getByRole("group", { name: "Link status" }).getByRole("button", { name: "Unlinked" }).click();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText(RECEIPT);
  expect(lists.some((b) => b.linkFilter === "DOCUMENT_LINK_FILTER_UNLINKED")).toBe(true);

  await page.getByRole("group", { name: "Link status" }).getByRole("button", { name: "Linked", exact: true }).click();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText(STATEMENT);

  await page.getByRole("group", { name: "Link status" }).getByRole("button", { name: "All" }).click();
  await page.getByLabel("Label").selectOption("receipt");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText(RECEIPT);
  expect(lists.some((b) => b.labels?.includes("receipt"))).toBe(true);

  await page.getByLabel("Label").selectOption("");
  await page.getByRole("searchbox", { name: "Search documents" }).fill("monthly");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText(STATEMENT);

  await page.getByRole("searchbox", { name: "Search documents" }).fill("nothing like this");
  await expect(page.getByText("No matching documents")).toBeVisible();
});

test("a label filter clears itself when its label is no longer used", async ({ page }) => {
  const lists = captureRpc(page, "ListDocuments");
  await page.goto("/#/documents");
  const labelFilter = page.getByLabel("Label");
  await labelFilter.selectOption("receipt");
  await expect(rows(page)).toHaveCount(1);

  // Remove the label from the only document that has it.
  await row(page, RECEIPT).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Remove label receipt" }).click();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(toast(page)).toContainText("Document updated");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  // The filter is back to all labels, listing everything.
  await expect(labelFilter).toHaveValue("");
  await expect(labelFilter.locator("option")).toHaveText(["All labels", "statement"]);
  await expect(rows(page)).toHaveCount(2);
  expect(lists.at(-1).labels ?? []).toEqual([]);
});

test.describe("uploads", () => {
  test.use({ allowedErrors: [/status of 400/] });

  test("uploads files, reports duplicates and refusals per file, and offers undo", async ({ page }) => {
    const uploads = captureRpc(page, "UploadDocument");
    await page.goto("/#/documents");
    await expect(rows(page)).toHaveCount(2);

    await page.getByLabel("Upload documents").setInputFiles([
      { name: "receipt-cafe.png", mimeType: "image/png", buffer: receiptPng(3) },
      { name: "again.png", mimeType: "image/png", buffer: mockDocumentContent[MOCK_RECEIPT_ID] },
      { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("not a document") },
      { name: "huge.pdf", mimeType: "application/pdf", buffer: Buffer.alloc(25 * 1024 * 1024 + 1, 0x25) },
    ]);

    const item = (name) => page.locator("[data-slot=document-upload]").filter({ hasText: name });
    await expect(item("receipt-cafe.png")).toHaveAttribute("data-status", "done");
    await expect(item("receipt-cafe.png")).toContainText("Uploaded");
    // The duplicate shows the stored document's name, not an error.
    await expect(item(RECEIPT)).toHaveAttribute("data-status", "existing");
    await expect(item(RECEIPT)).toContainText("Already uploaded");
    await expect(item("notes.txt")).toHaveAttribute("data-status", "error");
    await expect(item("notes.txt")).toContainText("unsupported document type");
    await expect(item("huge.pdf")).toHaveAttribute("data-status", "error");
    await expect(item("huge.pdf")).toContainText("Larger than 25 MB");

    // The oversized file was never sent.
    expect(uploads.map((u) => u.filename)).toEqual(["receipt-cafe.png", "again.png", "notes.txt"]);
    expect(uploads[0].attachFids ?? []).toEqual([]);

    // The list refreshed with the new document.
    await expect(rows(page)).toHaveCount(3);
    await expect(row(page, "receipt-cafe.png")).toBeVisible();

    // The new upload is the undoable change (the duplicate saved nothing).
    await expect(toast(page)).toContainText("Document uploaded");
    await expect(toast(page).getByRole("button", { name: "Undo" })).toBeVisible();

    // An uploaded file's name opens its detail.
    await item(RECEIPT).getByRole("button", { name: RECEIPT }).click();
    await expect(page.getByRole("dialog")).toContainText("PNG image");
  });

  test("shows the server's HEIC refusal on the file", async ({ page }) => {
    await page.goto("/#/documents");
    const heic = Buffer.concat([Buffer.from([0, 0, 0, 0x18]), Buffer.from("ftypheic"), Buffer.alloc(32)]);
    await page.getByLabel("Upload documents").setInputFiles({ name: "IMG_0001.HEIC", mimeType: "image/heic", buffer: heic });
    const item = page.locator("[data-slot=document-upload]").filter({ hasText: "IMG_0001.HEIC" });
    await expect(item).toHaveAttribute("data-status", "error");
    await expect(item).toContainText("HEIC/HEIF is not supported; export the image as JPEG");
  });
});

test("detail shows a PDF inline, its linked transactions and facts", async ({ page }) => {
  await page.goto("/#/documents");
  await row(page, STATEMENT).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: STATEMENT })).toBeVisible();
  await expect(dialog.locator("object[data-slot=document-pdf]")).toHaveAttribute("type", "application/pdf");
  await expect(dialog.locator("object[data-slot=document-pdf]")).toHaveAttribute("data", /^blob:/);
  await expect(dialog).toContainText("chase-statement-2026-03.pdf");
  await expect(dialog).toContainText("PDF ·");

  const linked = dialog.locator("[data-slot=linked-transaction]");
  await expect(linked).toHaveCount(2);
  await expect(linked.filter({ hasText: "Whole Foods Market" })).toBeVisible();
  await expect(linked.filter({ hasText: "Amazon" })).toBeVisible();
  await expect(linked.getByRole("link", { name: "Whole Foods Market" })).toHaveAttribute(
    "href",
    new RegExp(`search=code%3A${MOCK_STATEMENT_FIDS[0]}`),
  );

  // Following a link closes the dialog and opens the transaction.
  await linked.getByRole("link", { name: "Whole Foods Market" }).click();
  await expect(page).toHaveURL(/#\/transactions\?search=code%3Aa1b2c3d4/);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("detail shows an image inline and downloads it", async ({ page }) => {
  await page.goto("/#/documents");
  await row(page, RECEIPT).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("img[data-slot=document-image]")).toHaveAttribute("src", /^blob:/);
  await expect(dialog).toContainText("Not linked to any transaction.");

  const download = page.waitForEvent("download");
  await dialog.getByRole("button", { name: "Download" }).click();
  expect((await download).suggestedFilename()).toBe(RECEIPT);
});

test("edits title, date, notes and labels with one UpdateDocument", async ({ page }) => {
  const updates = captureRpc(page, "UpdateDocument");
  await page.goto("/#/documents");
  await row(page, RECEIPT).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "Save" });
  await expect(save).toBeDisabled();

  await dialog.getByLabel("Title").fill("Blue Bottle receipt");
  await dialog.getByLabel("Notes").fill("Team coffee");
  await dialog.getByLabel("Labels", { exact: true }).fill("reimbursable");
  await dialog.getByLabel("Labels", { exact: true }).press("Enter");
  await dialog.getByRole("button", { name: "Remove label receipt" }).click();
  await save.click();

  await expect.poll(() => updates).toEqual([
    {
      id: MOCK_RECEIPT_ID,
      title: "Blue Bottle receipt",
      notes: "Team coffee",
      addLabels: ["reimbursable"],
      removeLabels: ["receipt"],
    },
  ]);
  await expect(dialog.getByRole("heading", { name: "Blue Bottle receipt" })).toBeVisible();
  await expect(save).toBeDisabled();
  await expect(toast(page)).toContainText("Document updated");

  await page.keyboard.press("Escape");
  await expect(row(page, "Blue Bottle receipt")).toContainText("reimbursable");
  await expect(row(page, "Blue Bottle receipt")).toContainText(RECEIPT);
});

test("deleting a linked document asks first, then unlinks", async ({ page }) => {
  const deletes = captureRpc(page, "DeleteDocument");
  await page.goto("/#/documents");
  await row(page, STATEMENT).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Delete" }).click();

  const confirm = dialog.locator("[data-slot=delete-document-confirm]");
  await expect(confirm).toContainText("Linked to 2 transactions");
  expect(deletes).toEqual([]);
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await expect(confirm).toHaveCount(0);

  await dialog.getByRole("button", { name: "Delete" }).click();
  await confirm.getByRole("button", { name: "Delete and unlink" }).click();
  await expect.poll(() => deletes).toEqual([{ id: MOCK_STATEMENT_ID, unlink: true }]);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(rows(page)).toHaveCount(1);
  await expect(toast(page)).toContainText("Document deleted");
});

test("deleting an unlinked document needs no confirmation", async ({ page }) => {
  const deletes = captureRpc(page, "DeleteDocument");
  await page.goto("/#/documents");
  await row(page, RECEIPT).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
  await expect.poll(() => deletes).toEqual([{ id: MOCK_RECEIPT_ID }]);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(rows(page)).toHaveCount(1);
  await expect(toast(page)).toContainText("Document deleted");
});

test.describe("detail of a document that goes away", () => {
  // The dialog's one GetDocument for the gone document is a 404.
  test.use({ allowedErrors: [/status of 404/] });

  test("undoing an upload closes its open detail", async ({ page }) => {
    const gets = [];
    page.on("response", (res) => {
      if (res.url().endsWith("/GetDocument")) gets.push(res.status());
    });
    await page.goto("/#/documents");
    await page.getByLabel("Upload documents").setInputFiles({
      name: "receipt-cafe.png",
      mimeType: "image/png",
      buffer: receiptPng(3),
    });
    const item = page.locator("[data-slot=document-upload]").filter({ hasText: "receipt-cafe.png" });
    await expect(item).toHaveAttribute("data-status", "done");
    await expect(rows(page)).toHaveCount(3);

    await item.getByRole("button", { name: "receipt-cafe.png" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.locator("[data-slot=document-detail]")).toBeVisible();

    await toast(page).getByRole("button", { name: "Undo" }).click();
    await expect(toast(page)).toContainText("Change undone");
    // The upload is gone: the dialog closes instead of showing an error.
    await expect(dialog).toBeHidden();
    await expect(page.locator("[data-slot=alert]")).toHaveCount(0);
    await expect(rows(page)).toHaveCount(2);
    // A NotFound isn't retried.
    await page.waitForTimeout(1500);
    expect(gets.filter((s) => s === 404)).toEqual([404]);

    // Redo brings it back, and it opens again.
    await toast(page).getByRole("button", { name: "Redo" }).click();
    await expect(rows(page)).toHaveCount(3);
    await item.getByRole("button", { name: "receipt-cafe.png" }).click();
    await expect(page.getByRole("dialog").locator("[data-slot=document-detail]")).toBeVisible();
  });
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("the detail drawer is usable on a phone", async ({ page }) => {
    const updates = captureRpc(page, "UpdateDocument");
    await page.goto("/#/documents");
    // Date and size move under the name.
    await expect(row(page, RECEIPT)).toContainText("2026-03-25");
    await row(page, RECEIPT).click();

    const drawer = page.locator("[data-slot=drawer-content]");
    await expect(drawer).toBeVisible();
    await expect(drawer.locator("img[data-slot=document-image]")).toBeVisible();

    const title = drawer.getByLabel("Title");
    await title.scrollIntoViewIfNeeded();
    await title.fill("Lunch receipt");
    const save = drawer.getByRole("button", { name: "Save" });
    await save.scrollIntoViewIfNeeded();
    await expect(save).toBeInViewport();
    await save.click();
    await expect.poll(() => updates.length).toBe(1);

    // Nothing in the drawer is wider than the screen.
    const overflow = await drawer.evaluate((el) => {
      const width = window.innerWidth;
      return [...el.querySelectorAll("*")]
        .filter((n) => n.getBoundingClientRect().right > width + 1)
        .map((n) => n.getAttribute("data-slot") || n.tagName);
    });
    expect(overflow).toEqual([]);
  });
});
