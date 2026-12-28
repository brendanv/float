import { test, expect } from "./fixtures.js";
import { mockLedgerApi, mockAccountDeclarations } from "./mock-api.js";

function captureUpdates(page) {
  const calls = [];
  page.on("request", (req) => {
    if (req.url().endsWith("/UpdateAccountMetadata")) calls.push(JSON.parse(req.postData() || "{}").updates);
  });
  return calls;
}

// ledger builds the ListAccounts and ListAccountDeclarations mocks from
// [name, { kind, liquid, limit, inherits, unused, undeclared }] entries.
function ledger(entries) {
  const accounts = [];
  const accountDeclarations = [];
  for (const [fullName, o = {}] of entries) {
    const creditLimit = o.limit && { commodity: "USD", quantity: o.limit };
    accounts.push({
      name: fullName.split(":").at(-1),
      fullName,
      type: { assets: "A", liabilities: "L", expenses: "X" }[fullName.split(":")[0]] ?? o.type,
      kind: o.kind,
      liquid: o.liquid,
      creditLimit,
      closed: o.closed,
    });
    if (o.undeclared) continue;
    const own = !o.inherits;
    accountDeclarations.push({
      name: fullName,
      hasPostings: !o.unused,
      closed: o.closed,
      ...(own && o.kind && { kind: o.kind }),
      ...(o.liquid !== undefined && (own || o.ownLiquid) && { liquidity: o.liquid ? "LIQUIDITY_LIQUID" : "LIQUIDITY_NOT_LIQUID" }),
      ...(own && creditLimit && { creditLimit }),
    });
  }
  return { accounts, accountDeclarations };
}

const UNCLASSIFIED = ledger([
  ["assets:bank:checking"],
  ["assets:bank:savings"],
  ["assets:investments:brokerage:AAPL", { undeclared: true }],
  ["assets:investments:brokerage:VTI", { undeclared: true }],
  ["assets:investments:RothIRA:VTI"],
  ["assets:house"],
  ["assets:receivable"],
  ["assets:old bank", { closed: true }],
  ["wallet", { type: "C" }],
  ["liabilities:loans", { unused: true }],
  ["liabilities:loans:car"],
  ["liabilities:loans:mortgage"],
  ["liabilities:amex"],
  ["liabilities:store-card"],
  ["expenses:car"],
]);

const row = (page, name) => page.locator('[data-slot="account-row"]', { has: page.getByRole("button", { name: `Rename ${name}`, exact: true }) });

test("rows show the account type, faint when it comes from the parent", async ({ page }) => {
  await mockLedgerApi(page, ledger([
    ["assets:bank", { kind: "cash", liquid: true }],
    ["assets:bank:cd", { kind: "cash", liquid: false, inherits: true, ownLiquid: true }],
    ["assets:receivable"],
    ["assets:art", { kind: "collectible" }],
    ["expenses:food"],
  ]));
  await page.goto("/#/accounts");

  const own = row(page, "assets:bank").getByRole("button", { name: "Type of assets:bank: Cash" });
  await expect(own).toBeVisible();
  await expect(own).not.toHaveAttribute("data-inherited");
  await expect(row(page, "assets:bank:cd").getByRole("button", { name: "Type of assets:bank:cd: Cash" })).toHaveAttribute("data-inherited", "true");
  // A slug from a hand-edited journal that isn't in the catalog.
  await expect(row(page, "assets:art").getByText("collectible")).toBeVisible();
  await expect(page.getByRole("button", { name: "Set type of assets:receivable" })).toHaveCount(1);
  await expect(page.getByRole("button", { name: /type of expenses/i })).toHaveCount(0);
});

test("editing an account sends only what changed", async ({ page }) => {
  await mockLedgerApi(page, ledger([
    ["assets:bank", { kind: "cash", liquid: true }],
    ["assets:bank:cd", { kind: "cash", liquid: true, inherits: true }],
    ["liabilities:amex", { kind: "credit-card", liquid: true, limit: "15000" }],
  ]));
  const calls = captureUpdates(page);
  await page.goto("/#/accounts");
  const dialog = page.getByRole("dialog");
  const open = (name) => page.getByRole("button", { name: new RegExp(`^Type of ${name}: `) }).click();
  const save = async () => {
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(dialog).toHaveCount(0);
  };

  // Only liquidity: the type stays inherited.
  await open("assets:bank:cd");
  await expect(dialog.getByLabel("Type")).toHaveValue("");
  await expect(dialog.getByLabel("Type").locator("option").first()).toHaveText("Same as bank (Cash)");
  await expect(dialog.getByLabel("Credit limit", { exact: true })).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: /^Liquid/ }).click();
  await save();
  await expect(page.getByText("Account type saved")).toBeVisible();
  expect(calls.pop()).toEqual([{ account: "assets:bank:cd", liquidity: "LIQUIDITY_NOT_LIQUID" }]);

  // A new type brings its default liquidity.
  await open("assets:bank");
  await expect(dialog.getByRole("checkbox", { name: /^Liquid/ })).toBeChecked();
  await dialog.getByLabel("Type").selectOption("Retirement");
  await expect(dialog.getByRole("checkbox", { name: /^Liquid/ })).not.toBeChecked();
  await save();
  expect(calls.pop()).toEqual([{ account: "assets:bank", kind: "retirement", liquidity: "LIQUIDITY_NOT_LIQUID" }]);

  // Clearing the type clears its liquidity too.
  await open("assets:bank");
  await dialog.getByLabel("Type").selectOption("Not set");
  await save();
  expect(calls.pop()).toEqual([{ account: "assets:bank", kind: "", liquidity: "LIQUIDITY_UNSPECIFIED" }]);

  await open("liabilities:amex");
  await expect(dialog.getByLabel("Credit limit", { exact: true })).toHaveValue("15000");
  await dialog.getByLabel("Credit limit", { exact: true }).fill("20,000");
  await save();
  expect(calls.pop()).toEqual([{ account: "liabilities:amex", creditLimit: { quantity: "20,000", commodity: "USD" } }]);

  // Another type has no limit.
  await open("liabilities:amex");
  await dialog.getByLabel("Type").selectOption("Other debt");
  await expect(dialog.getByLabel("Credit limit", { exact: true })).toHaveCount(0);
  await save();
  expect(calls.pop()).toEqual([{ account: "liabilities:amex", kind: "other-debt", liquidity: "LIQUIDITY_NOT_LIQUID", creditLimit: {} }]);

  // Nothing changed: no call.
  await open("liabilities:amex");
  await save();
  expect(calls).toEqual([]);
});

test("set account types suggests types and saves them in one call", async ({ page }) => {
  await mockLedgerApi(page, UNCLASSIFIED);
  const calls = captureUpdates(page);
  await page.goto("/#/accounts");
  await page.getByRole("button", { name: "Set account types" }).click();
  const dialog = page.getByRole("dialog");
  const rows = dialog.locator('[data-slot="account-type-row"]');
  const shown = () => rows.evaluateAll((els) => els.map((el) => {
    const select = el.querySelector("select");
    return [select.getAttribute("aria-label").replace("Type of ", ""), select.selectedOptions[0].text].join(" = ");
  }));

  // One row per suggestion that something would use, plus accounts whose name
  // says nothing. Sub-accounts that would inherit the same type are counted,
  // not listed, and `loans` isn't tagged just to be overridden.
  expect(await shown()).toEqual([
    "assets:bank = Cash",
    "assets:house = Real estate",
    "assets:investments = Investments",
    "assets:investments:RothIRA = Retirement",
    "assets:old bank = Cash",
    "assets:receivable = Not set",
    "wallet = Cash",
    "liabilities:amex = Credit card",
    "liabilities:loans:car = Auto loan",
    "liabilities:loans:mortgage = Mortgage",
    "liabilities:store-card = Credit card",
  ]);
  await expect(rows.first()).toContainText("and 2 sub-accounts");
  await page.screenshot({ path: "test-results/account-types-bulk.png" });

  // Without a type on the parent, its sub-accounts are offered one by one.
  await dialog.getByLabel("Type of assets:bank", { exact: true }).selectOption("Not set");
  await expect(dialog.getByLabel("Type of assets:bank:checking")).toHaveValue("cash");
  await dialog.getByLabel("Type of assets:bank:savings").selectOption("Not set");
  // A row that goes back to its parent's type stays, to be able to undo it.
  await dialog.getByLabel("Type of assets:investments:RothIRA").selectOption("Same as investments");
  await expect(dialog.getByLabel("Type of assets:investments:RothIRA")).toBeVisible();
  await dialog.getByLabel("Type of assets:receivable").selectOption("Other asset");

  expect(calls).toEqual([]);
  await dialog.getByRole("button", { name: "Save 10 types" }).click();
  await expect(dialog).toHaveCount(0);
  expect(calls).toEqual([[
    { account: "assets:bank:checking", kind: "cash" },
    { account: "assets:house", kind: "real-estate" },
    { account: "assets:investments", kind: "investments" },
    { account: "assets:old bank", kind: "cash" },
    { account: "assets:receivable", kind: "other-asset" },
    { account: "liabilities:amex", kind: "credit-card" },
    { account: "liabilities:loans:car", kind: "auto-loan" },
    { account: "liabilities:loans:mortgage", kind: "mortgage" },
    { account: "liabilities:store-card", kind: "credit-card" },
    { account: "wallet", kind: "cash" },
  ]]);
  await expect(page.getByText("10 account types saved")).toBeVisible();
});

test("set account types isn't offered when every account has one", async ({ page }) => {
  await mockLedgerApi(page, ledger([
    ["assets:bank", { kind: "cash", liquid: true }],
    ["assets:bank:checking", { kind: "cash", liquid: true, inherits: true }],
    ["expenses:food"],
  ]));
  await page.goto("/#/accounts");
  await expect(page.getByRole("button", { name: "Type of assets:bank:checking: Cash" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Set account types" })).toHaveCount(0);
});

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("the account tree and both dialogs fit", async ({ page }) => {
    await mockLedgerApi(page, {
      accountDeclarations: [...mockAccountDeclarations, { name: "assets:a-rather-long-account-name-for-a-phone", hasPostings: false }],
    });
    await page.goto("/#/accounts");
    await page.getByRole("button", { name: "Type of assets:checking: Cash" }).waitFor();
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth);
    expect(await overflow()).toBeLessThanOrEqual(390);

    const drawer = page.locator('[data-slot="drawer-content"]');
    await page.getByRole("button", { name: "Type of liabilities:creditcard: Credit card" }).tap();
    await expect(drawer.getByRole("button", { name: "Save" })).toBeInViewport();
    for (const control of [drawer.getByLabel("Type"), drawer.getByLabel("Credit limit", { exact: true }), drawer.getByRole("button", { name: "Save" })]) {
      expect((await control.boundingBox()).height).toBeGreaterThanOrEqual(40);
    }
    await drawer.getByRole("button", { name: "Cancel" }).tap();
    await expect(drawer).toHaveCount(0);

    // Row actions are in a menu here.
    await page.getByRole("button", { name: "Actions for assets:savings" }).tap();
    await expect(page.getByRole("menuitem")).toHaveText(["Set type", "Rename", "Close"]);
    await page.screenshot({ path: "test-results/account-types-mobile-menu.png" });
    await page.getByRole("menuitem", { name: "Set type" }).tap();
    await expect(drawer.getByText("assets:savings")).toBeVisible();
    await drawer.getByRole("button", { name: "Cancel" }).tap();
    await expect(drawer).toHaveCount(0);

    await page.getByRole("button", { name: "Set account types" }).tap();
    const select = drawer.getByLabel("Type of assets:a-rather-long-account-name-for-a-phone");
    await expect(select).toBeVisible();
    const box = await select.boundingBox();
    expect(box.height).toBeGreaterThanOrEqual(40);
    expect(box.x + box.width).toBeLessThanOrEqual(390 - 16);
    expect(await overflow()).toBeLessThanOrEqual(390);
  });
});
