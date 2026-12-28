import { test, expect } from "./fixtures.js";
import { mockLedgerApi, mockStripeImportCandidates } from "./mock-api.js";
import { HOUSEHOLD } from "./mock-net-worth.js";

test.beforeEach(async ({ page }) => {
  await mockLedgerApi(page);
});

test("home page", async ({ page }) => {
  await page.goto("/#/");
  // Wait for data to load (balance summary or account list)
  await page.waitForSelector(".balance-summary, article, table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/home.png", fullPage: true });
});

test("transactions page", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions.png", fullPage: true });
});

test("transactions page - delete confirmation", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Open the first row's editor with its Edit button
  await page.locator("tbody tr[data-slot=transaction-row]").first().getByRole("button", { name: /^Edit / }).click();
  await page.waitForTimeout(200);
  await page.click("button:has-text('Delete')");
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-delete.png", fullPage: true });
});

test("transactions page - expanded edit row", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.locator("tbody tr[data-slot=transaction-row]").first().getByRole("button", { name: /^Edit / }).click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-expanded-edit.png", fullPage: true });
});

test("balance assertions page", async ({ page }) => {
  await page.goto("/#/assertions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/balance-assertions.png", fullPage: true });
});

test("balance assertions page - expanded editor", async ({ page }) => {
  await page.goto("/#/assertions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.click("tbody tr:first-child");
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/balance-assertions-expanded.png", fullPage: true });
});

test("transactions page - from cell inline edit", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Activate the inline "From" cell on the first row (a normal 2-posting
  // transaction). Grouped by day, the From column is the 4th cell: select,
  // status, description (with tags), from.
  await page.click("tbody tr[data-slot=transaction-row] >> nth=0 >> td:nth-child(4) > span");
  await page.waitForTimeout(200);
  // Open the typeahead popover
  await page.click("tbody tr[data-slot=transaction-row] >> nth=0 >> td:nth-child(4) button[role='combobox']");
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-from-edit.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 600 } });
});

test("add transaction page", async ({ page }) => {
  await page.goto("/#/add");
  await page.waitForSelector("form", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/add-transaction.png", fullPage: true });
});

test("add transaction modal", async ({ page }) => {
  await page.goto("/#/");
  await page.waitForTimeout(400);
  await page.click('button:has-text("New transaction")');
  await page.waitForSelector('[role="dialog"]', { timeout: 5000 });
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/add-transaction-modal.png", fullPage: true });
});

test("add transaction modal with template selected", async ({ page }) => {
  await page.goto("/#/");
  await page.waitForTimeout(400);
  await page.click('button:has-text("New transaction")');
  await page.waitForSelector('[role="dialog"]', { timeout: 5000 });
  await page.waitForTimeout(400);
  await page.click('[role="dialog"] button:has-text("Mortgage Payment")');
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/add-transaction-modal-template.png", fullPage: true });
});

test("trends page", async ({ page }) => {
  await mockLedgerApi(page, { netWorth: HOUSEHOLD });
  await page.goto("/#/trends");
  // Charts are SVG with entry animations off: wait for the drawn net worth
  // line and the spending donut.
  await page.locator(".trends-chart .recharts-area-curve").waitFor();
  await page.locator(".recharts-pie-sector").first().waitFor();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/trends.png", fullPage: true });
});

test("monthly dashboard page", async ({ page }) => {
  await page.goto("/#/monthly");
  await page.locator('[data-slot="matrix-kept"]').waitFor();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/monthly-dashboard.png", fullPage: true });
});

test("monthly dashboard precision toggle", async ({ page }) => {
  await page.goto("/#/monthly");
  const matrix = page.locator('[data-slot="report-matrix"]');
  const firstSalary = matrix.locator('[data-slot="matrix-row"]').first().locator('[data-slot="amount"]').first();
  await expect(firstSalary).toHaveText("$5,200");
  const precision = page.getByRole("group", { name: "Precision" });
  await expect(precision.getByRole("button", { name: "$1,234", exact: true })).toHaveAttribute("aria-pressed", "true");
  await precision.getByRole("button", { name: "$1,234.56" }).click();
  await expect(firstSalary).toHaveText("$5,200.00");
  await expect(matrix.locator('[data-slot="matrix-kept"]')).toContainText("+$2,867.69");
});

test("prices page", async ({ page }) => {
  await page.goto("/#/prices");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/prices.png", fullPage: true });
});

test("accounts page", async ({ page }) => {
  await page.goto("/#/accounts");
  await page.waitForSelector("h2, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(600);
  await page.screenshot({ path: "test-results/accounts.png", fullPage: true });
});

test("accounts page - rename dialog input", async ({ page }) => {
  await page.goto("/#/accounts");
  await page.waitForSelector("h2, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(600);
  await page.getByRole("button", { name: "Rename assets:checking" }).click();
  await page.waitForSelector('[data-slot="dialog-content"]');
  await page.waitForTimeout(200);
  await expect(page.locator('[data-slot="dialog-content"] [role="combobox"]')).toContainText("assets:checking");
  const newNameInput = page.locator('#rename-new');
  await expect(newNameInput).toHaveValue("assets:checking");
  await newNameInput.click();
  await newNameInput.fill("assets:bank:checking");
  await page.waitForTimeout(150);
  await page.screenshot({ path: "test-results/accounts-rename-input.png", fullPage: false });
});

test("accounts page - rename dialog typeahead open", async ({ page }) => {
  await page.goto("/#/accounts");
  await page.waitForSelector("h2, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(600);
  await page.getByRole("button", { name: "Rename assets:checking" }).click();
  await page.waitForSelector('[data-slot="dialog-content"]');
  await page.waitForTimeout(200);
  await expect(page.locator('[data-slot="dialog-content"] [role="combobox"]')).toContainText("assets:checking");
  await page.locator('[data-slot="dialog-content"] [role="combobox"]').click();
  await page.waitForSelector('[role="option"]');
  await page.waitForTimeout(150);
  await page.screenshot({ path: "test-results/accounts-rename-typeahead.png", fullPage: false });
});

test("accounts page - rename dialog confirm", async ({ page }) => {
  await page.goto("/#/accounts");
  await page.waitForSelector("h2, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(600);
  await page.getByRole("button", { name: "Rename assets:checking" }).click();
  await page.waitForSelector('[data-slot="dialog-content"]');
  await expect(page.locator('[data-slot="dialog-content"] [role="combobox"]')).toContainText("assets:checking");
  const newNameInput = page.locator('#rename-new');
  await expect(newNameInput).toHaveValue("assets:checking");
  await newNameInput.click();
  await newNameInput.fill("assets:bank:checking");
  await page.locator('[data-slot="dialog-content"]').locator("button", { hasText: "Continue" }).click();
  await page.waitForSelector('button:has-text("Confirm Rename")');
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/accounts-rename-confirm.png", fullPage: false });
});

test("transactions page - needs review chip", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  const chip = page.getByRole("button", { name: /Needs review/ });
  await expect(chip).toHaveAttribute("aria-pressed", "false");
  await chip.click();
  await expect(chip).toHaveAttribute("aria-pressed", "true");
  await page.waitForTimeout(150);
  await page.screenshot({ path: "test-results/transactions-filter-open.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 300 } });
});

test("transactions page - mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/transactions");
  await page.waitForSelector("[data-slot=transaction-card]", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-mobile.png", fullPage: true });
});

test("transactions page - payee filter", async ({ page }) => {
  await page.goto("/#/transactions?payee=Whole+Foods+Market");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-payee-filter.png", fullPage: true });
});

test("transactions page - account register view", async ({ page }) => {
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-account-register.png", fullPage: true });
});

test("transactions page - account register bulk edit toolbar", async ({ page }) => {
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  const checkboxes = await page.locator("tbody [data-slot='checkbox']").all();
  for (const cb of checkboxes.slice(0, 3)) {
    await cb.click();
  }
  await expect(page.getByText("Mark reviewed")).toBeVisible();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-account-register-bulk-edit.png", fullPage: true });
});

test("transactions page - account register edit account", async ({ page }) => {
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Click the first editable other-account cell
  await page.locator('[title$="— click to change"]').first().click();
  await page.waitForSelector("button[role='combobox']", { timeout: 5000 });
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-account-register-edit-account.png", fullPage: true });
});

test("transactions page - account register edit account dropdown open", async ({ page }) => {
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Click the first editable other-account cell to open the editor
  await page.locator('[title$="— click to change"]').first().click();
  await page.waitForSelector("button[role='combobox']", { timeout: 5000 });
  await page.waitForTimeout(200);
  // Open the AccountInput dropdown (it's inside the table, unlike the pagination select)
  await page.locator("table button[role='combobox']").click();
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-account-register-edit-account-open.png", fullPage: true });
});

test("transactions page - account register mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("[data-slot=transaction-card]", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/transactions-account-register-mobile.png", fullPage: true });
});

test("transactions page - account register mobile edit account", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/transactions?account=assets%3Achecking");
  await page.waitForSelector("[data-slot=transaction-card]", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Target visible elements only — the desktop table is display:none on mobile viewports
  await page.locator('[title$="— click to change"]:visible').first().click();
  await page.locator("button[role='combobox']:visible").first().waitFor({ timeout: 5000 });
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-account-register-mobile-edit.png", fullPage: true });
});

test("transactions page - mobile bulk edit toolbar", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/transactions");
  await page.waitForSelector("[data-slot=transaction-card]", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.getByRole("button", { name: "Select", exact: true }).click();
  const checkboxes = await page.locator("[data-slot=transaction-card] [data-slot=checkbox]").all();
  for (const cb of checkboxes.slice(0, 3)) {
    await cb.click();
  }
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-mobile-bulk-edit.png", fullPage: true });
});

test("transactions page - bulk edit toolbar", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Check the first three transaction checkboxes (base-ui renders button[data-slot="checkbox"], not input)
  const checkboxes = await page.locator("tbody [data-slot='checkbox']").all();
  for (const cb of checkboxes.slice(0, 3)) {
    await cb.click();
  }
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/transactions-bulk-edit.png", fullPage: true });
});

test("transactions page - bulk add-tag mode", async ({ page }) => {
  await page.goto("/#/transactions");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  const checkboxes = await page.locator("tbody [data-slot='checkbox']").all();
  for (const cb of checkboxes.slice(0, 2)) {
    await cb.click();
  }
  await page.waitForTimeout(150);
  await page.click("button:has-text('Add tag')");
  await page.waitForTimeout(150);
  await page.screenshot({ path: "test-results/transactions-bulk-add-tag.png", fullPage: true });
});

test("import page", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import.png", fullPage: true });
});

test("import page - paste CSV mode", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Click the "Paste CSV instead" toggle
  await page.locator("button", { hasText: "Paste CSV instead" }).click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/import-paste-csv.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 600 } });
});

test("import page - profile selected with edit delete buttons", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Pick the first bank profile from the native select
  await page.locator("select").first().selectOption({ index: 1 });
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/import-profile-selected.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 320 } });
});

test("import page - edit profile modal", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Pick the first bank profile from the native select
  await page.locator("select").first().selectOption({ index: 1 });
  await page.waitForTimeout(300);
  // Click edit button
  await page.locator(".lucide-pencil").click();
  await page.waitForSelector('[role="dialog"]', { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(600);
  await page.screenshot({ path: "test-results/import-edit-profile-modal.png", fullPage: true });
});

test("import page - delete profile dialog", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Pick the first bank profile from the native select
  await page.locator("select").first().selectOption({ index: 1 });
  await page.waitForTimeout(300);
  // Use JS click to bypass the file input that overlaps this button at some viewport sizes
  await page.locator(".lucide-trash-2").click();
  await page.waitForSelector('[role="dialog"]', { timeout: 5000 });
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import-delete-profile-dialog.png", fullPage: true });
});

test("import page - create profile modal", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Click the "+" (Plus) button to open the create profile modal
  await page.getByRole("button", { name: "Create new bank profile" }).click();
  await page.waitForSelector('[role="dialog"]', { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import-create-profile-modal.png", fullPage: true });
});

test("import page - create profile modal with CSV wizard", async ({ page }) => {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.getByRole("button", { name: "Create new bank profile" }).click();
  await page.waitForSelector('[role="dialog"]', { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Fill in profile name (Bank Account is now a Combobox — skip filling it
  // here; we just want to see the CSV mapping UI appear).
  await page.fill('input[placeholder="e.g. Chase Checking"]', "Chase Checking");
  // Paste a sample CSV to trigger column mapping UI
  await page.fill('textarea[placeholder*="Date,Description,Amount"]',
    "Date,Description,Amount\n2026-04-01,AMAZON.COM,-45.00\n2026-04-02,PAYROLL DIRECT DEPOSIT,2000.00"
  );
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import-create-profile-modal-wizard.png", fullPage: true });
});

async function loadImportPreview(page) {
  await page.goto("/#/import");
  await page.waitForSelector("select", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  // Pick the first bank profile from the native select
  await page.locator("select").first().selectOption({ index: 1 });
  await page.waitForTimeout(200);
  await page.locator('#csv-file').setInputFiles({
    name: "bank.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("date,amount,description\n2026-03-28,-42.99,AMAZON"),
  });
  await page.waitForTimeout(200);
  await page.locator('button[type="submit"]').click();
  await page.waitForSelector("table", { timeout: 5000 });
  await page.waitForTimeout(400);
}

test("import page - preview loaded", async ({ page }) => {
  await loadImportPreview(page);
  await page.screenshot({ path: "test-results/import-preview.png", fullPage: true });
});

test("import page - preview sorted by description", async ({ page }) => {
  await loadImportPreview(page);
  await page.locator("th button").filter({ hasText: "Description" }).click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/import-preview-sorted.png", fullPage: true });
});

test("import page - preview filtered by rule match", async ({ page }) => {
  await loadImportPreview(page);
  await page.locator("button", { hasText: "Rule matched" }).click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/import-preview-filtered-matched.png", fullPage: true });
});

test("import history page", async ({ page }) => {
  await page.goto("/#/imports");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import-history.png", fullPage: true });
});

test("import history page - file viewer dialog", async ({ page }) => {
  await page.goto("/#/imports");
  await page.waitForSelector("table", { timeout: 5000 });
  await page.waitForTimeout(400);
  await page.getByRole("button", { name: "View file" }).first().click();
  await page.waitForSelector("pre", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/import-history-file-viewer.png", fullPage: true });
});

test("import detail page", async ({ page }) => {
  // Import history opens a batch as the transactions list filtered to it.
  await page.goto("/#/imports");
  const batchQuery = page.waitForRequest(
    (req) => req.url().endsWith("/ListTransactions") && (req.postData() || "").includes("float-import"),
  );
  await page.locator("tbody tr", { hasText: "2026-03-28-a1b2c3d4" }).locator("td").first().click();
  await batchQuery;

  await expect(page).toHaveURL(/importBatchId=2026-03-28-a1b2c3d4/);
  await expect(page.getByRole("button", { name: "Import History" })).toBeVisible();
  await expect(page.getByText("2026-03-28-a1b2c3d4", { exact: true })).toBeVisible();
  await expect(page.locator("tr[data-slot=transaction-row]").first()).toBeVisible();
  await page.screenshot({ path: "test-results/import-detail.png", fullPage: true });
});

test("rules page", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/rules.png", fullPage: true });
});

test("rules page - account typeahead", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // AccountInput renders as button[role="combobox"]; click the first one
  // (Set Category Account)
  await page.locator('button[role="combobox"]').first().click();
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/rules-account-typeahead.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 360 } });
});

test("rules page - account typeahead filtered", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Open the first popover then type into the CommandInput inside it
  await page.locator('button[role="combobox"]').first().click();
  await page.waitForTimeout(200);
  await page.fill('input[placeholder="Search expenses:shopping..."]', "exp");
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/rules-account-typeahead-filtered.png", fullPage: false, clip: { x: 0, y: 0, width: 1280, height: 360 } });
});

test("rules page - apply preview drawer", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Click "Preview Changes" button — opens a bottom drawer
  await page.click('button:has-text("Preview Changes")');
  // Wait for drawer content to appear
  await page.waitForSelector('[data-slot="drawer-content"]', { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/rules-apply-preview.png", fullPage: false });
});

test("rules page - apply preview drawer mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/rules");
  await page.waitForSelector("table tbody tr", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Click Preview Changes — opens drawer
  await page.click('button:has-text("Preview Changes")');
  await page.waitForSelector('[data-slot="drawer-content"]', { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/rules-apply-preview-zoomed.png", fullPage: false });
});

test("rules page - mobile form", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/rules");
  await page.waitForSelector("input[placeholder*='AMAZON']", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/rules-mobile-form.png", fullPage: true });
});

test("rules page - suggest rules wizard source step", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.click('button:has-text("Suggest Rules")');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/rules-ai-wizard-source.png", fullPage: false });
});

test("rules page - suggest rules wizard suggestions step", async ({ page }) => {
  await page.goto("/#/rules");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.click('button:has-text("Suggest Rules")');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.click('button:has-text("Analyze")');
  await page.waitForSelector('text=Suggested Rules', { timeout: 8000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/rules-ai-wizard-suggestions.png", fullPage: false });
});

test("portfolio page", async ({ page }) => {
  await page.goto("/#/portfolio");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.locator(".portfolio-chart .recharts-area-curve").waitFor();
  await page.waitForTimeout(800);
  await page.screenshot({ path: "test-results/portfolio.png", fullPage: true });
});

test("payees page", async ({ page }) => {
  await page.goto("/#/payees");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/payees.png", fullPage: true });
});

test("payees page - set payee inline form open", async ({ page }) => {
  await page.goto("/#/payees");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  // Click "Set payee" on the first description row
  await page.locator("button:has-text('Set payee')").first().click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/payees-set-payee.png", fullPage: true });
});

test("payees page - suggest rules wizard source step", async ({ page }) => {
  await page.goto("/#/payees");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.locator("button:has-text('Suggest Rules')").click();
  await page.waitForSelector("[role='dialog']", { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/payees-suggest-rules-source.png", fullPage: true });
});

test("payees page - suggest rules wizard suggestions step", async ({ page }) => {
  await page.goto("/#/payees");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.locator("button:has-text('Suggest Rules')").click();
  await page.waitForSelector("[role='dialog']", { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(200);
  await page.locator("[role='dialog'] button:has-text('Analyze')").click();
  await page.waitForTimeout(800);
  await page.screenshot({ path: "test-results/payees-suggest-rules-suggestions.png", fullPage: true });
});

test("payees page - uncategorized filter active", async ({ page }) => {
  await page.goto("/#/payees");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  // Enable the "Uncategorized only" checkbox
  await page.locator("[data-slot='checkbox']").click();
  await page.waitForTimeout(200);
  await page.screenshot({ path: "test-results/payees-uncategorized-filter.png", fullPage: true });
});

test("payees page - mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/payees");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/payees-mobile.png", fullPage: true });
});

test("mobile tab bar", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/");
  const tabBar = page.locator('[data-slot="mobile-tab-bar"]');
  await expect(tabBar.getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/mobile-tab-bar.png", clip: { x: 0, y: 764, width: 390, height: 80 } });
});

test("mobile More opens the sidebar", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/");
  await page.getByRole("button", { name: "More" }).click();
  const sheet = page.locator('[data-mobile="true"][data-sidebar="sidebar"]');
  await expect(sheet.getByRole("link", { name: "Accounts" })).toBeVisible();
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/mobile-more-open.png" });
  await sheet.getByRole("link", { name: "Accounts" }).click();
  await expect(sheet).toHaveCount(0);
  await expect(page).toHaveURL(/#\/accounts$/);
});

test("snapshots page", async ({ page }) => {
  await page.goto("/#/snapshots");
  await page.waitForSelector("table, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/snapshots.png", fullPage: true });
});

test("snapshots page - diff dialog (modified)", async ({ page }) => {
  await page.goto("/#/snapshots");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Click the first "View diff" button (most recent snapshot — modified file)
  await page.getByRole("button", { name: "View diff" }).first().click();
  await page.waitForSelector("[role='dialog']", { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/snapshots-diff.png", fullPage: true });
});

test("snapshots page - diff dialog (added + modified)", async ({ page }) => {
  await page.goto("/#/snapshots");
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Click the third "View diff" button — the import snapshot has both an added file and a modified file
  await page.getByRole("button", { name: "View diff" }).nth(2).click();
  await page.waitForSelector("[role='dialog']", { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/snapshots-diff-multi.png", fullPage: true });
});

test("settings page", async ({ page }) => {
  await page.goto("/#/settings");
  await page.waitForSelector("h2", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/settings.png", fullPage: true });
});

test("settings page - collapsed cards", async ({ page }) => {
  await page.goto("/#/settings");
  await page.waitForSelector("h2", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  // Collapse Stripe and AI cards by clicking their triggers
  const triggers = page.locator("[data-slot='collapsible-trigger']");
  await triggers.nth(0).click();
  await triggers.nth(1).click();
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/settings-collapsed.png", fullPage: true });
});

test("settings page - features disabled", async ({ page }) => {
  await mockLedgerApi(page, { stripeEnabled: false, aiEnabled: false });
  await page.goto("/#/settings");
  await page.waitForSelector("h2", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/settings-disabled.png", fullPage: true });
});

test("query page - hledger tab", async ({ page }) => {
  await page.goto("/#/hledger-query");
  await page.waitForSelector("textarea", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/query-hledger.png", fullPage: true });
});

test("query page - natural language tab", async ({ page }) => {
  await page.goto("/#/hledger-query");
  await page.waitForSelector("[role='tablist']", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.click("[role='tab']:has-text('Natural language')");
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/query-natural-language.png", fullPage: true });
});

test("query page - natural language with answer", async ({ page }) => {
  await page.goto("/#/hledger-query");
  await page.waitForSelector("[role='tablist']", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.click("[role='tab']:has-text('Natural language')");
  await page.waitForTimeout(300);
  await page.fill("textarea", "How much did I spend on groceries last month?");
  await page.click("button:has-text('Run')");
  await page.waitForSelector("text=You spent", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/query-natural-language-answer.png", fullPage: true });
});

test("query page - natural language with details open", async ({ page }) => {
  await page.goto("/#/hledger-query");
  await page.waitForSelector("[role='tablist']", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.click("[role='tab']:has-text('Natural language')");
  await page.waitForTimeout(300);
  await page.fill("textarea", "How much did I spend on groceries last month?");
  await page.click("button:has-text('Run')");
  await page.waitForSelector("text=You spent", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.click("button:has-text('Query details')");
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/query-natural-language-details.png", fullPage: true });
});

test("connections page - with linked accounts", async ({ page }) => {
  await page.goto("/#/connections");
  await page.waitForSelector("h1, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  await page.screenshot({ path: "test-results/connections.png", fullPage: true });
});

test("connections page - disabled (no env var)", async ({ page }) => {
  await mockLedgerApi(page, {
    stripeEnabled: false,
  });
  await page.goto("/#/connections");
  await page.waitForSelector("h1, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/connections-disabled.png", fullPage: true });
});

test("connections page - fetch transactions panel", async ({ page }) => {
  await page.goto("/#/connections");
  await page.waitForSelector("h1, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  const fetchBtn = page.locator("button:has-text('Fetch Transactions')").first();
  await fetchBtn.click();
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/connections-fetch-panel.png", fullPage: true });
});

test("connections page - fetch all panel", async ({ page }) => {
  await page.goto("/#/connections");
  await page.waitForSelector("h1, .loading", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(500);
  const fetchAllBtn = page.getByRole("button", { name: "Fetch All", exact: true }).first();
  await fetchAllBtn.click();
  await page.waitForSelector("table", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(400);
  await page.screenshot({ path: "test-results/connections-fetch-all.png", fullPage: true });
});

test("logs page", async ({ page }) => {
  await page.goto("/#/logs?demoLogs=1");
  await page.waitForSelector("h2", { timeout: 5000 }).catch(() => {});
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/logs.png", fullPage: true });
});

test("accounts page - closed accounts", async ({ page }) => {
  const closedCalls = [];
  page.on("request", (req) => {
    if (req.url().includes("/SetAccountClosed")) closedCalls.push(JSON.parse(req.postData() || "{}"));
  });
  await page.goto("/#/accounts");
  await page.getByRole("button", { name: "Rename assets:oldbank", exact: true }).waitFor();
  // Directly closed account shows a "closed" tag and a Reopen action; its inherited
  // sub-account gets neither (it reopens with its parent).
  const oldbankRow = page.locator("[class~=\"group/row\"]", { has: page.getByRole("button", { name: "Rename assets:oldbank", exact: true }) });
  await expect(oldbankRow.getByText("closed", { exact: true })).toBeVisible();
  await expect(oldbankRow.getByRole("button", { name: "Reopen" })).toBeVisible();
  const childRow = page.locator("[class~=\"group/row\"]", { has: page.getByRole("button", { name: "Rename assets:oldbank:checking" }) });
  await expect(childRow.getByRole("button", { name: /Reopen|Close/ })).toHaveCount(0);

  const savingsRow = page.locator("[class~=\"group/row\"]", { has: page.getByRole("button", { name: "Rename assets:savings" }) });
  await savingsRow.hover();
  await savingsRow.getByRole("button", { name: "Close" }).click();
  await expect.poll(() => closedCalls).toContainEqual({ name: "assets:savings", closed: true });
  await page.screenshot({ path: "test-results/accounts-closed.png", fullPage: true });
});

test("closed accounts are hidden from home list and typeaheads", async ({ page }) => {
  await page.goto("/#/");
  // The home account list is an hledger tree: links show the leaf name.
  await page.getByRole("link", { name: "checking", exact: true }).waitFor();
  await expect(page.getByRole("link", { name: /oldbank/ })).toHaveCount(0);

  await page.goto("/#/accounts");
  await page.getByRole("button", { name: "Rename assets:checking" }).click();
  // Rename typeahead deliberately includes closed accounts.
  await page.locator('[data-slot="dialog-content"] [role="combobox"]').click();
  await expect(page.getByRole("option", { name: "assets:oldbank", exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");

  await page.goto("/#/add");
  const combobox = page.locator('[role="combobox"]').first();
  await combobox.click();
  await page.waitForSelector('[role="option"]');
  await expect(page.getByRole("option", { name: "assets:checking", exact: true })).toBeVisible();
  await expect(page.getByRole("option", { name: /oldbank/ })).toHaveCount(0);
});
