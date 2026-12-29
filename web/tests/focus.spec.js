// The review page (/focus): one unreviewed transaction at a time. Checks what
// it sends to floatd, in which order, and that keys and swipes only act when
// they should.
import { test, expect } from "./fixtures.js";
import { mockLedgerApi, mockSnapshotHash, mockTransactions } from "./mock-api.js";
import {
  charge,
  coffee,
  focusSuggestions,
  focusTransactions,
  grocer,
  history,
  power,
  rule,
  split,
  unsure,
  usd,
} from "./mock-focus.js";

const SERVICE = "**/float.v1.LedgerService/";

// approval and reversal are the BulkEditTransactions bodies the page sends
// (proto JSON leaves out `reviewed: false`).
function edit(fid, account, reviewed) {
  const operations = account ? [{ setCategoryAccount: { account } }] : [];
  return { fids: [fid], operations: [...operations, { markReviewed: reviewed ? { reviewed } : {} }] };
}
const approval = (tx, account) => edit(tx.fid, account, true);
const reversal = (tx, account) => edit(tx.fid, account, false);

function captureRpc(page, method) {
  const bodies = [];
  page.on("request", (req) => {
    if (req.url().endsWith(`/float.v1.LedgerService/${method}`)) bodies.push(JSON.parse(req.postData() || "{}"));
  });
  return bodies;
}

// holdRpc keeps an RPC's calls waiting until release().
async function holdRpc(page, method) {
  let release;
  const released = new Promise((resolve) => { release = resolve; });
  await page.route(SERVICE + method, async (route) => {
    await released;
    await route.fallback();
  });
  return release;
}

// failRpc answers an RPC's first `times` calls with an error.
async function failRpc(page, method, message, times = Infinity) {
  let failed = 0;
  await page.route(SERVICE + method, async (route) => {
    if (failed++ >= times) return route.fallback();
    await route.fulfill({
      status: 400,
      contentType: "application/json",
      body: JSON.stringify({ code: "failed_precondition", message }),
    });
  });
}

const card = (page) => page.locator("[data-slot=focus-card]");
const row = (page, account) => card(page).locator("[data-slot=category-row]").filter({ has: page.getByTitle(account, { exact: true }) });
const position = (page, text) => page.locator("header").getByText(text, { exact: true });

async function expectCard(page, tx) {
  await expect(card(page)).toHaveCount(1);
  await expect(card(page)).toContainText(tx.payee ?? tx.description);
}

// openFocus opens the page and waits for the first card's suggestions.
async function openFocus(page, options = {}) {
  await mockLedgerApi(page, {
    transactions: focusTransactions,
    suggestions: focusSuggestions,
    applyEdits: true,
    ...options,
  });
  const calls = {
    writes: captureRpc(page, "BulkEditTransactions"),
    updates: captureRpc(page, "UpdateTransaction"),
    undos: captureRpc(page, "UndoSnapshot"),
    lists: captureRpc(page, "ListTransactions"),
    suggests: captureRpc(page, "SuggestCategories"),
  };
  await page.goto("/#/focus");
  await expect(card(page)).toBeVisible();
  await expect(card(page).getByText("Looking for suggestions…")).toHaveCount(0);
  return calls;
}

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-03-28T12:00:00"));
});

test.describe("picking and approving", () => {
  test("shows the card, its guesses and where they come from", async ({ page }) => {
    await openFocus(page);
    await expectCard(page, coffee);
    await expect(position(page, "1 of 5")).toBeVisible();
    await expect(card(page)).toContainText("Fri, Mar 27");
    await expect(card(page)).toContainText("-$4.75");
    await expect(card(page)).toContainText("New merchant");
    await expect(row(page, "expenses:dining")).toContainText("Model · 94%");
    await expect(row(page, "expenses:dining")).toHaveAttribute("aria-pressed", "true");
    // A guess that would read as 0% is left out.
    await expect(card(page).locator("[data-slot=category-row]")).toHaveCount(2);

    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await expect(position(page, "2 of 5")).toBeVisible();
    await expect(page.getByRole("progressbar", { name: "Reviewed" })).toHaveAttribute("aria-valuenow", "1");
    await expect(card(page)).toContainText("Seen before");
    await expect(row(page, "expenses:groceries")).toContainText("12 past transactions");
    await expect(row(page, "expenses:dining")).toContainText(/dining1 past transaction$/);
  });

  test("Enter approves the preselected guess, a number key its own", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.keyboard.press("2");
    await expectCard(page, unsure);
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:dining"),
      approval(grocer, "expenses:dining"),
    ]);
  });

  test("clicking a guess approves it", async ({ page }) => {
    const { writes } = await openFocus(page);
    await row(page, "expenses:groceries").click();
    await expectCard(page, grocer);
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:groceries")]);
    // Enter now belongs to the new card, not to the button clicked before.
    await page.keyboard.press("Enter");
    await expectCard(page, unsure);
    await expect.poll(() => writes.at(-1)).toEqual(approval(grocer, "expenses:groceries"));
  });

  test("Enter does nothing when nothing is preselected", async ({ page }) => {
    const { writes } = await openFocus(page, { transactions: [unsure, power] });
    await expect(card(page)).toContainText("Not sure. Pick one");
    await expect(card(page).locator("[aria-pressed=true]")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Approve" })).toBeDisabled();
    await page.keyboard.press("Enter");
    await page.keyboard.press("9");
    await page.waitForTimeout(150);
    await expectCard(page, unsure);
    expect(writes).toEqual([]);
  });

  test("holding Enter approves one card", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.down("Enter");
    await page.keyboard.down("Enter");
    await page.keyboard.down("Enter");
    await page.keyboard.up("Enter");
    await expect.poll(() => writes.length).toBe(1);
    await page.waitForTimeout(150);
    await expectCard(page, grocer);
    expect(writes).toHaveLength(1);
  });

  test("Enter on a focused button only presses that button", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.getByRole("button", { name: "Later" }).focus();
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.waitForTimeout(150);
    expect(writes).toEqual([]);
  });

  test("a real category is listed first, once, and preselected", async ({ page }) => {
    const { writes } = await openFocus(page, { transactions: [power] });
    await expect(card(page)).toContainText("Current category");
    const rows = card(page).locator("[data-slot=category-row]");
    await expect(rows).toHaveCount(2);
    await expect(rows.first()).toContainText("expenses:utilities");
    await expect(rows.first()).toContainText("Current");
    await expect(rows.first()).toHaveAttribute("aria-pressed", "true");
    await page.keyboard.press("Enter");
    await expect.poll(() => writes).toEqual([approval(power, "expenses:utilities")]);
  });

  test("search approves the account picked, by keyboard", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.press("/");
    const input = page.getByPlaceholder("Search accounts…");
    await expect(input).toBeFocused();
    await expect(page.getByRole("option", { name: "assets:checking" })).toHaveCount(0);
    // Digits are typed, not picked.
    await page.keyboard.type("1");
    await expect(page.getByText("To use an asset or liability account, edit the transaction.")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(input).toHaveCount(0);
    await expectCard(page, coffee);
    await expect(card(page)).toBeFocused();

    await page.getByRole("button", { name: "Search all accounts" }).click();
    await page.getByPlaceholder("Search accounts…").fill("salary");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await expect.poll(() => writes).toEqual([approval(coffee, "income:salary")]);
    // The keys work on the next card right away.
    await expect(page.getByPlaceholder("Search accounts…")).toHaveCount(0);
    await page.keyboard.press("1");
    await expectCard(page, unsure);
  });

  test("Later sends a card to the back, except the last one", async ({ page }) => {
    const { writes } = await openFocus(page, { transactions: [coffee, grocer] });
    await page.keyboard.press("ArrowRight");
    await expectCard(page, grocer);
    await expect(position(page, "1 of 2")).toBeVisible();
    await page.keyboard.press("Enter");
    await expectCard(page, coffee);
    await expect(page.getByRole("button", { name: "Later" })).toBeDisabled();
    await page.keyboard.press("ArrowRight");
    await expectCard(page, coffee);
    await page.keyboard.press("Enter");
    await expect(page.getByText("2 transactions approved.")).toBeVisible();
    await expect.poll(() => writes.map((w) => w.fids[0])).toEqual([grocer.fid, coffee.fid]);
  });
});

test.describe("suggestions", () => {
  test("are asked for ahead, in batches, without splits", async ({ page }) => {
    const many = Array.from({ length: 16 }, (_, i) =>
      charge(`ba7c0${String(i).padStart(3, "0")}`, `2026-03-${28 - i}`, `SHOP ${i}`, "1.00"));
    many.splice(1, 0, split);
    many.sort((a, b) => b.date.localeCompare(a.date));
    const askable = many.filter((tx) => tx !== split).map((tx) => tx.fid);
    const { suggests } = await openFocus(page, { transactions: many, suggestions: undefined });
    expect(suggests).toEqual([{ fids: askable.slice(0, 10) }]);
    // The next batch goes out once fewer than five cards are ready.
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press("Enter");
      await expect(position(page, `${i + 2} of 17`)).toBeVisible();
    }
    await expect.poll(() => suggests).toEqual([{ fids: askable.slice(0, 10) }, { fids: askable.slice(10) }]);
  });

  test("a card is usable before they arrive, and they are added below", async ({ page }) => {
    await mockLedgerApi(page, { transactions: [power, unsure], suggestions: focusSuggestions, applyEdits: true });
    const release = await holdRpc(page, "SuggestCategories");
    const writes = captureRpc(page, "BulkEditTransactions");
    await page.goto("/#/focus");
    await expectCard(page, unsure);
    await expect(card(page)).toContainText("Looking for suggestions…");
    await page.keyboard.press("Enter");
    await page.keyboard.press("ArrowRight");
    await expectCard(page, power);
    await expect(card(page).locator("[data-slot=category-row]")).toHaveCount(1);
    release();
    await expect(card(page).locator("[data-slot=category-row]")).toHaveCount(2);
    await expect(card(page).locator("[data-slot=category-row]").first()).toContainText("expenses:utilities");
    expect(writes).toEqual([]);
  });

  test("history and rules work without a model", async ({ page }) => {
    await openFocus(page, {
      suggestions: {
        [grocer.fid]: focusSuggestions[grocer.fid],
        [unsure.fid]: { confident: true, candidates: [rule("expenses:utilities"), history("expenses:dining", 2)] },
      },
    });
    // A new merchant: nothing to go on, and nothing wrong either.
    await expect(card(page)).toContainText("No suggestions. Search for an account.");
    await expect(card(page)).not.toContainText("no reviewed transactions");
    await expect(page.getByRole("button", { name: "Approve" })).toBeDisabled();
    await page.keyboard.press("ArrowRight");
    await expect(row(page, "expenses:groceries")).toHaveAttribute("aria-pressed", "true");
    await page.keyboard.press("ArrowRight");
    await expect(card(page)).toContainText("Matches a rule");
    await expect(row(page, "expenses:utilities")).toContainText("Rule");
  });

  test.describe("failing", () => {
    test.use({ allowedErrors: [/status of 400/] });

    test("leave the card usable and are retried once", async ({ page }) => {
      await mockLedgerApi(page, { transactions: [coffee, power], applyEdits: true });
      await failRpc(page, "SuggestCategories", "ledger is busy");
      const suggests = captureRpc(page, "SuggestCategories");
      const writes = captureRpc(page, "BulkEditTransactions");
      await page.goto("/#/focus");
      await expect(card(page)).toContainText("No suggestions. Search for an account.");
      await expect(card(page)).toContainText("ledger is busy");
      await expect.poll(() => suggests).toEqual([{ fids: [coffee.fid, power.fid] }, { fids: [coffee.fid] }]);
      await page.keyboard.press("/");
      await page.getByPlaceholder("Search accounts…").fill("dining");
      await page.keyboard.press("Enter");
      await expectCard(page, power);
      await page.keyboard.press("Enter");
      await expect.poll(() => writes).toEqual([
        approval(coffee, "expenses:dining"),
        approval(power, "expenses:utilities"),
      ]);
      expect(suggests).toEqual([{ fids: [coffee.fid, power.fid] }, { fids: [coffee.fid] }, { fids: [power.fid] }]);
    });
  });
});

test.describe("undo", () => {
  test("steps back through several cards with the inverse edits", async ({ page }) => {
    const { writes, undos } = await openFocus(page, { transactions: [coffee, split, power] });
    await page.keyboard.press("2"); // coffee
    await expectCard(page, split);
    await page.keyboard.press("Enter"); // split
    await expectCard(page, power);
    await page.keyboard.press("2"); // power
    await expect(page.getByText("3 transactions approved.")).toBeVisible();
    await expect.poll(() => writes.length).toBe(3);

    await page.keyboard.press("ArrowLeft");
    await expectCard(page, power);
    await expect(row(page, "expenses:utilities")).toContainText("Current");
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, split);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    await expect(position(page, "1 of 3")).toBeVisible();
    await page.keyboard.press("ArrowLeft"); // nothing left
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:groceries"),
      approval(split),
      approval(power, "expenses:groceries"),
      reversal(power, "expenses:utilities"),
      reversal(split),
      reversal(coffee, "expenses:unknown"),
    ]);
    expect(undos).toEqual([]);
  });

  test("takes Later back, and is a button too", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.press("ArrowRight");
    await expectCard(page, grocer);
    await page.locator("[data-slot=focus-keys]").getByRole("button", { name: "undo" }).click();
    await expectCard(page, coffee);
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:dining")]);
  });

  test("drops an approval that wasn't sent yet, and the last action wins", async ({ page }) => {
    const { writes } = await openFocus(page);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter"); // coffee, in flight
    await expectCard(page, grocer);
    await page.keyboard.press("Enter"); // grocer, waiting
    await expectCard(page, unsure);
    await page.keyboard.press("ArrowLeft"); // drops grocer
    await expectCard(page, grocer);
    await page.keyboard.press("ArrowLeft"); // coffee is out already
    await expectCard(page, coffee);
    await page.keyboard.press("2"); // and approved again
    await expectCard(page, grocer);
    expect(writes).toHaveLength(1);
    release();
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:dining"),
      reversal(coffee, "expenses:unknown"),
      approval(coffee, "expenses:groceries"),
    ]);
  });

  test("every write of a visit carries its session, and no other call does", async ({ page }) => {
    const sessions = {};
    page.on("request", (req) => {
      const method = req.url().split("/float.v1.LedgerService/")[1];
      if (method) (sessions[method] ??= []).push(req.headers()["float-review-session"]);
    });
    await openFocus(page);
    await page.keyboard.press("Enter");
    await page.keyboard.press("ArrowLeft");
    await expect.poll(() => sessions.BulkEditTransactions?.length).toBe(2);
    const [first, undo] = sessions.BulkEditTransactions;
    expect(first).toMatch(/^[0-9a-f]{32}$/);
    expect(undo).toBe(first);

    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page).toHaveURL(/#\/transactions/);
    await page.goto("/#/rules");
    await page.locator("tbody").getByRole("button", { name: "Delete" }).first().click();
    await expect.poll(() => sessions.DeleteRule).toEqual([undefined]);

    await page.goto("/#/focus");
    await expect(row(page, "expenses:dining")).toBeVisible();
    await page.keyboard.press("2");
    await expect.poll(() => sessions.BulkEditTransactions.length).toBe(3);
    expect(sessions.BulkEditTransactions[2]).toMatch(/^[0-9a-f]{32}$/);
    expect(sessions.BulkEditTransactions[2]).not.toBe(first);
  });

  test("leaving offers to undo the visit", async ({ page }) => {
    const { writes, undos } = await openFocus(page);
    const toast = page.locator("[data-slot=undo-toast]");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.keyboard.press("Enter");
    await expectCard(page, unsure);
    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page).toHaveURL(/#\/transactions/);
    await expect(toast).toContainText("2 transactions reviewed");
    expect(writes).toHaveLength(2);
    await toast.getByRole("button", { name: "Undo" }).click();
    await expect(toast).toContainText("Change undone");
    await expect(toast.getByRole("button", { name: "Redo" })).toBeVisible();
    // The snapshot of the last write is the whole visit's.
    expect(undos).toEqual([{ hash: mockSnapshotHash(2) }]);
  });

  test("leaving offers nothing when every approval was taken back", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.press("Enter");
    await expect.poll(() => writes.length).toBe(1);
    await page.keyboard.press("ArrowLeft");
    await expect.poll(() => writes.length).toBe(2);
    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page).toHaveURL(/#\/transactions/);
    await page.waitForTimeout(200);
    await expect(page.locator("[data-slot=undo-toast]")).toHaveCount(0);
  });

  test("the undo toast stays away here and comes back elsewhere", async ({ page }) => {
    const { writes } = await openFocus(page);
    const toast = page.locator("[data-slot=undo-toast]");
    await page.keyboard.press("Enter");
    await expect.poll(() => writes.length).toBe(1);
    await page.waitForTimeout(200);
    await expect(toast).toHaveCount(0);

    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page).toHaveURL(/#\/transactions/);
    await expect(toast).toContainText("1 transaction reviewed");
    await page.goto("/#/rules");
    await page.locator("tbody").getByRole("button", { name: "Delete" }).first().click();
    await expect(toast).toContainText("Rule deleted");
    // Coming here dismisses one that is showing.
    await page.goto("/#/focus");
    await expect(card(page)).toBeVisible();
    await expect(toast).toHaveCount(0);
  });
});

test.describe("failed writes", () => {
  test.use({ allowedErrors: [/status of 400/] });

  test("bring the card back with its error, once, and later writes go on", async ({ page }) => {
    const { writes } = await openFocus(page);
    await failRpc(page, "BulkEditTransactions", "account is not declared", 1);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter"); // coffee, will fail
    await expectCard(page, grocer);
    await page.keyboard.press("Enter"); // grocer
    await expectCard(page, unsure);
    release();
    await expectCard(page, coffee);
    await expect(card(page).getByRole("alert")).toHaveText("account is not declared");
    await expect(position(page, "2 of 5")).toBeVisible();
    // A key meant for the card it replaced is ignored for a moment.
    await page.waitForTimeout(450);
    await page.keyboard.press("2");
    await expectCard(page, unsure);
    await expect(card(page).getByRole("alert")).toHaveCount(0);
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:dining"),
      approval(grocer, "expenses:groceries"),
      approval(coffee, "expenses:groceries"),
    ]);
    // Its first approval has no undo entry: two undos, then none.
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, grocer);
    await expect(page.locator("[data-slot=focus-keys]").getByRole("button", { name: "undo" })).toBeDisabled();
  });

  test("an approval that fails after being undone leaves one clean card", async ({ page }) => {
    const { writes } = await openFocus(page, { transactions: [coffee, grocer] });
    await failRpc(page, "BulkEditTransactions", "account is not declared", 1);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    release();
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:dining"),
      reversal(coffee, "expenses:unknown"),
    ]);
    await page.waitForTimeout(150);
    await expectCard(page, coffee);
    await expect(card(page).getByRole("alert")).toHaveCount(0);
    await expect(position(page, "1 of 2")).toBeVisible();
  });

  test("a failed undo shows on the card", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.keyboard.press("Enter");
    await expect.poll(() => writes.length).toBe(1);
    await failRpc(page, "BulkEditTransactions", "ledger is locked", 1);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    await expect(card(page).getByRole("alert")).toHaveText("Couldn't undo: ledger is locked");
  });

  test("while leaving keep the page open; the next try leaves", async ({ page }) => {
    await openFocus(page);
    await failRpc(page, "BulkEditTransactions", "account is not declared", 1);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page.getByRole("button", { name: "Saving…" })).toBeVisible();
    release();
    await expect(card(page).getByRole("alert")).toHaveText("account is not declared");
    await expectCard(page, coffee);
    await expect(page).toHaveURL(/#\/focus$/);
    await page.getByRole("button", { name: "Exit" }).click();
    await expect(page).toHaveURL(/#\/transactions/);
  });
});

test.describe("splits and transfers", () => {
  const transfer = {
    ...charge("f0c00006", "2026-03-22", "Card payment", "50.00", "assets:checking"),
    postings: [
      { account: "liabilities:creditcard", amounts: usd("50.00") },
      { account: "assets:checking", amounts: usd("-50.00") },
    ],
  };

  test("are only approved as they are", async ({ page }) => {
    const { writes, suggests } = await openFocus(page, { transactions: [split, transfer] });
    await expectCard(page, split);
    await expect(card(page).getByRole("group", { name: "Postings" })).toContainText("expenses:household");
    await expect(card(page).locator("[data-slot=category-row]")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Search all accounts" })).toHaveCount(0);
    await page.keyboard.press("1");
    await page.keyboard.press("/");
    await expectCard(page, split);
    await page.keyboard.press("Enter");
    await expectCard(page, transfer);
    await expect(card(page)).toContainText("Transfer");
    await page.keyboard.press("Enter");
    await expect.poll(() => writes).toEqual([approval(split), approval(transfer)]);
    expect(suggests).toEqual([]);
  });

  test("need an edit first when an account is unknown", async ({ page }) => {
    const unknown = { ...split, postings: [{ ...split.postings[0], account: "expenses:unknown" }, ...split.postings.slice(1)] };
    const { writes } = await openFocus(page, { transactions: [unknown] });
    await expect(page.getByRole("button", { name: "Approve" })).toBeDisabled();
    await page.keyboard.press("Enter");
    await page.waitForTimeout(150);
    await expectCard(page, unknown);
    expect(writes).toEqual([]);
  });
});

test.describe("the full editor", () => {
  const dialog = (page) => page.getByRole("dialog");
  const real = { type: "POSTING_TYPE_REAL", status: "" };
  const powerUpdate = {
    fid: power.fid,
    description: "CITY POWER AND LIGHT",
    date: "2026-03-23",
    postings: [
      { account: "expenses:utilities", commodity: "USD", quantity: "88.10", comment: "march, estimated", ...real },
      { account: "liabilities:creditcard", commodity: "USD", quantity: "-88.10", ...real },
    ],
    tags: { home: "main" },
    replaceTags: true,
  };

  test("a save that reviews the transaction is done, and undone in full", async ({ page }) => {
    const { writes, updates, undos } = await openFocus(page, { transactions: [power, grocer] });
    await page.keyboard.press("ArrowRight");
    await expectCard(page, power);
    await page.keyboard.press("e");
    // Shortcuts belong to the dialog now.
    await dialog(page).getByLabel("Description").fill("Power 12");
    await dialog(page).getByLabel("Description").blur();
    await page.keyboard.press("1");
    await page.keyboard.press("ArrowLeft");
    await expect(dialog(page)).toBeVisible();
    await dialog(page).getByRole("button", { name: "Save" }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expectCard(page, grocer);
    await expect(position(page, "2 of 2")).toBeVisible();
    expect(writes).toEqual([]);

    await page.keyboard.press("ArrowLeft");
    await expectCard(page, power);
    await expect(position(page, "1 of 2")).toBeVisible();
    await expect.poll(() => writes).toEqual([reversal(power)]);
    expect(updates).toEqual([
      { ...powerUpdate, description: "Power 12", status: "Cleared" },
      powerUpdate,
    ]);
    expect(undos).toEqual([]);
  });

  test("a save that leaves it unreviewed refreshes the card in place", async ({ page }) => {
    const { writes, lists } = await openFocus(page, { transactions: [coffee, grocer] });
    await page.getByRole("button", { name: "Edit" }).click();
    await dialog(page).getByLabel("Description").fill("Corner Coffee | beans");
    await dialog(page).getByRole("button", { name: "Save" }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(card(page)).toContainText("Corner Coffee");
    await expect(card(page)).toContainText("beans");
    await expect(position(page, "1 of 2")).toBeVisible();
    // The editor's read, then the one after its save.
    expect(lists.slice(1).map((l) => l.query)).toEqual([[`code:${coffee.fid}`], [`code:${coffee.fid}`]]);
    await page.keyboard.press("Enter");
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:dining")]);
  });

  test("cancelling changes nothing", async ({ page }) => {
    const { writes, updates } = await openFocus(page);
    await page.keyboard.press("e");
    await dialog(page).getByLabel("Description").fill("something else");
    await dialog(page).getByRole("button", { name: "Cancel" }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expectCard(page, coffee);
    // Focus is back on the card, not on a button Enter would press.
    await expect(card(page)).toBeFocused();
    await page.keyboard.press("2");
    await expectCard(page, grocer);
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:groceries")]);
    expect(updates).toEqual([]);
  });

  test("waits for this card's undo before it opens", async ({ page }) => {
    const { writes } = await openFocus(page);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    await page.keyboard.press("e");
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByLabel("Description")).toHaveCount(0);
    release();
    await expect(dialog(page).getByLabel("Description")).toBeVisible();
    await expect(dialog(page).getByRole("combobox", { name: "Posting 1 account" })).toHaveText("expenses:unknown");
    expect(writes).toHaveLength(2);
  });

  test("a delete leaves the queue and points undo at Snapshots", async ({ page }) => {
    const { writes, undos } = await openFocus(page);
    await page.keyboard.press("Enter"); // coffee
    await expectCard(page, grocer);
    await page.keyboard.press("e");
    await dialog(page).getByRole("button", { name: "Delete" }).click();
    await expectCard(page, unsure);
    await expect(position(page, "2 of 4")).toBeVisible();
    await page.keyboard.press("ArrowLeft");
    await expect(page.getByText(/deleted transaction can’t be brought back/)).toBeVisible();
    await expect(page.getByRole("link", { name: "Snapshots" })).toHaveAttribute("href", /#\/snapshots$/);
    await expectCard(page, unsure);
    await page.keyboard.press("ArrowLeft");
    await expectCard(page, coffee);
    await expect(page.getByText(/deleted transaction can’t/)).toHaveCount(0);
    await expect.poll(() => writes).toEqual([
      approval(coffee, "expenses:dining"),
      reversal(coffee, "expenses:unknown"),
    ]);
    expect(undos).toEqual([]);
  });
});

test("shortcuts are ignored in dialogs, fields and with modifiers", async ({ page }) => {
  const { writes } = await openFocus(page, { transactions: [unsure] });
  await page.keyboard.press("Control+1");
  await page.keyboard.press("Alt+Enter");
  await page.keyboard.press("n"); // the shell's own shortcut still works
  await expect(page.getByRole("dialog").getByText("Add Transaction").first()).toBeVisible();
  await page.getByRole("dialog").getByLabel("Description").first().fill("1");
  await page.keyboard.press("2");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.keyboard.press("Control+k");
  await expect(page.getByPlaceholder(/Jump to/)).toBeFocused();
  await page.keyboard.press("1");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  // Closing it must not leave focus on the first guess.
  await page.keyboard.press("Enter");
  await page.waitForTimeout(150);
  await expectCard(page, unsure);
  expect(writes).toEqual([]);
});

test.describe("leaving", () => {
  const unloadBlocked = (page) =>
    page.evaluate(() => !window.dispatchEvent(new Event("beforeunload", { cancelable: true })));

  test("waits for the writes, then refreshes the ledger once", async ({ page }) => {
    const { lists } = await openFocus(page);
    expect(await unloadBlocked(page)).toBe(false);
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.keyboard.press("Enter");
    await expectCard(page, unsure);
    expect(await unloadBlocked(page)).toBe(true);
    // Nothing was read again for the approvals.
    expect(lists).toEqual([{ query: ["not:status:*"] }]);

    await page.locator("[data-slot=sidebar]").getByRole("link", { name: "Overview" }).click();
    await expect(page.getByRole("button", { name: "Saving…" })).toBeDisabled();
    await page.keyboard.press("1"); // too late to approve more
    await expectCard(page, unsure);
    await expect(page).toHaveURL(/#\/focus$/);
    release();
    await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
    await expect(page.getByRole("status").filter({ hasText: "need review" })).toContainText("3 transactions");
  });

  test("the back button waits too", async ({ page }) => {
    await mockLedgerApi(page, { transactions: focusTransactions, suggestions: focusSuggestions, applyEdits: true });
    await page.goto("/#/");
    await page.getByRole("status").filter({ hasText: "need review" }).getByRole("link", { name: "Review" }).click();
    await expect(row(page, "expenses:dining")).toBeVisible();
    const release = await holdRpc(page, "BulkEditTransactions");
    await page.keyboard.press("Enter");
    await expectCard(page, grocer);
    await page.goBack();
    await expect(page.getByRole("button", { name: "Saving…" })).toBeVisible();
    await expectCard(page, grocer);
    release();
    await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
    // Cached before, refreshed after.
    await expect(page.getByRole("status").filter({ hasText: "need review" })).toContainText("4 transactions");
  });
});

test("ends with a summary that can still be undone", async ({ page }) => {
  await openFocus(page, { transactions: [coffee] });
  await page.keyboard.press("Enter");
  await expect(page.getByText("1 transaction approved.")).toBeVisible();
  await expect(page.getByRole("main").getByRole("link", { name: "Overview" })).toBeVisible();
  await expect(page.getByRole("main").getByRole("link", { name: "Transactions" })).toBeVisible();
  await page.getByRole("button", { name: "Undo" }).click();
  await expectCard(page, coffee);
});

test("says so when there is nothing to review", async ({ page }) => {
  await mockLedgerApi(page, { transactions: mockTransactions.filter((tx) => tx.status === "Cleared") });
  await page.goto("/#/focus");
  await expect(page.getByText("Nothing to review")).toBeVisible();
  await expect(page.locator('[data-slot="sidebar"] [aria-current="page"]')).toHaveText("Transactions");
});

test("Transactions links here from its review view only", async ({ page }) => {
  await mockLedgerApi(page);
  await page.goto("/#/transactions");
  const link = page.getByRole("link", { name: "Review one by one" });
  const chip = page.getByRole("button", { name: /Needs review/ });
  await expect(chip).toContainText("·");
  await expect(link).toHaveCount(0);
  await chip.click();
  await link.click();
  await expect(page).toHaveURL(/#\/focus$/);
  await expect(card(page)).toBeVisible();
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  // swipe drags a finger across the card with real touch input, so the
  // browser's own gesture handling takes part.
  async function swipe(page, dx, { dy = 0, from = card(page) } = {}) {
    const box = await from.boundingBox();
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    const cdp = await page.context().newCDPSession(page);
    const touch = (type, touchPoints) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints });
    await touch("touchStart", [{ x, y }]);
    for (let i = 1; i <= 8; i++) await touch("touchMove", [{ x: x + (dx * i) / 8, y: y + (dy * i) / 8 }]);
    // Let go at rest: Chromium drops a tap that quickly follows a fling.
    await page.waitForTimeout(150);
    await touch("touchEnd", []);
    await cdp.detach();
  }

  test("swiping right approves, left defers, and Undo takes it back", async ({ page }) => {
    const { writes } = await openFocus(page);
    await expect(page.locator("[data-slot=focus-keys]")).toBeHidden();
    await expect(page.getByText("Swipe to approve →")).toBeVisible();
    // Starting on a guess must not pick that guess.
    await swipe(page, 150, { from: row(page, "expenses:groceries") });
    await expectCard(page, grocer);
    await swipe(page, -150);
    await expectCard(page, unsure);
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:dining")]);
    await page.getByRole("button", { name: "Undo" }).tap();
    await expectCard(page, grocer);
    await page.getByRole("button", { name: "Undo" }).tap();
    await expectCard(page, coffee);
    await expect.poll(() => writes.at(-1)).toEqual(reversal(coffee, "expenses:unknown"));
    await row(page, "expenses:groceries").tap();
    await expectCard(page, grocer);
    await expect.poll(() => writes.at(-1)).toEqual(approval(coffee, "expenses:groceries"));
  });

  test("a short or vertical swipe does nothing", async ({ page }) => {
    const { writes } = await openFocus(page);
    await swipe(page, 60, { from: row(page, "expenses:groceries") });
    await swipe(page, -60);
    await swipe(page, 40, { dy: -120 });
    await page.waitForTimeout(250);
    await expectCard(page, coffee);
    expect(await card(page).evaluate((el) => el.parentElement.style.transform)).toBe("");
    expect(writes).toEqual([]);
  });

  test("swiping right springs back when there is nothing to approve", async ({ page }) => {
    const { writes } = await openFocus(page, { transactions: [unsure, power] });
    await swipe(page, 200);
    await page.waitForTimeout(250);
    await expectCard(page, unsure);
    expect(await card(page).evaluate((el) => el.parentElement.style.transform)).toBe("");
    expect(writes).toEqual([]);
  });

  test("scrolling the account list doesn't swipe the card", async ({ page }) => {
    const { writes } = await openFocus(page);
    await page.getByRole("button", { name: "Search all accounts" }).tap();
    const list = page.getByRole("listbox");
    await expect(list).toBeVisible();
    await swipe(page, 150, { from: list });
    await page.waitForTimeout(150);
    await expectCard(page, coffee);
    await page.getByRole("option", { name: "expenses:utilities" }).tap();
    await expectCard(page, grocer);
    await expect.poll(() => writes).toEqual([approval(coffee, "expenses:utilities")]);
  });

  test("the editor opens in a drawer", async ({ page }) => {
    await openFocus(page);
    await page.getByRole("button", { name: "Edit" }).tap();
    await expect(page.locator("[data-slot=drawer-content]").getByLabel("Description")).toBeVisible();
  });
});
