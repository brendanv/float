// The review page (/focus) against a real floatd: what approving, deferring
// and undoing do to the journal, the snapshots and the balances. No model is
// configured here, so guesses come from reviewed history only.
import { test, expect, settle } from "./fixtures.js";

const FEB = "2026/02.journal";

const card = (page) => page.locator("[data-slot=focus-card]");
const guess = (page, account) =>
  card(page).locator("[data-slot=category-row]").filter({ has: page.getByTitle(account, { exact: true }) });

async function expectCard(page, text, position) {
  await expect(card(page)).toHaveCount(1);
  await expect(card(page)).toContainText(text);
  await expect(page.locator("header").getByText(position, { exact: true })).toBeVisible();
}

// addUnreviewed adds an Unmarked charge to the credit card and returns its fid.
// Its category is the second posting; the fixture's is always the first.
async function addUnreviewed(floatd, { date, description, amount, category }) {
  const { transaction } = await floatd.rpc("AddTransaction", {
    date,
    description,
    status: "",
    postings: [
      { account: "liabilities:credit-card", commodity: "USD", quantity: `-${amount}` },
      { account: category, commodity: "USD", quantity: amount },
    ],
  });
  return transaction.fid;
}

// block returns the journal entry whose header line contains `text`. Entries
// start at a date; they aren't always separated by a blank line.
const block = (floatd, text) =>
  floatd.readFile(FEB).split(/^(?=\d{4}-)/m).find((b) => b.split("\n")[0].includes(text)).trimEnd();
const fidOf = (floatd, text) => block(floatd, text).match(/\(([0-9a-f]{8})\)/)[1];

// entry reads a two-posting transaction from the journal file, without its
// comments (float-updated-at is one): { status, header, postings }, where
// postings maps accounts to amounts. An edit writes out an amount that was
// left for hledger to infer, so a missing one is filled in here.
function entry(floatd, fid) {
  const [first, ...lines] = block(floatd, `(${fid})`)
    .split("\n")
    .map((line) => line.replace(/\s*;.*/, ""))
    .filter(Boolean);
  const [, date, status = "", rest] = first.match(/^(\S+) (?:([*!]) )?(.*)$/);
  const [a, b] = lines.map((line) => line.trim().split(/\s{2,}/));
  return { status, header: `${date} ${rest}`, postings: { [a[0]]: a[1], [b[0]]: b[1] ?? `-${a[1]}` } };
}

// approvedAs is what approving should make of an entry: only the status and
// the category's account change.
function approvedAs(e, from, to) {
  const { [from]: amount, ...source } = e.postings;
  return { ...e, status: "*", postings: { ...source, [to]: amount } };
}

async function snapshotMessages(floatd) {
  return (await floatd.rpc("ListSnapshots", {})).snapshots.map((s) => s.message.trim());
}

test("approvals, a deferral and their undo reach the journal", async ({ page, floatd }) => {
  const groceries = "expenses:food:groceries";
  const rent = "expenses:housing:rent";
  // Newest first, so these come before the fixture's Mystery Merchant and
  // Latte. Both merchants have reviewed history in the fixture: Landlord twice
  // (enough to preselect the guess), Corner Grocer once.
  const unknown = await addUnreviewed(floatd, {
    date: "2026-02-27", description: "Landlord | March rent", amount: "1525.00", category: "expenses:unknown",
  });
  const misfiled = await addUnreviewed(floatd, {
    date: "2026-02-26", description: "Corner Grocer | Party snacks", amount: "31.40", category: "expenses:misc",
  });
  const mystery = fidOf(floatd, "Mystery Merchant");
  const latte = fidOf(floatd, "Latte"); // Pending

  const approved = [unknown, misfiled, latte];
  const entries = () => approved.map((fid) => entry(floatd, fid));
  const before = entries();
  const mysteryBefore = block(floatd, `(${mystery})`);
  const balances = await floatd.rpc("GetBalances", {});
  const snapshots = await snapshotMessages(floatd);
  const newSnapshots = async () => {
    const now = await snapshotMessages(floatd);
    return now.slice(0, now.length - snapshots.length);
  };

  await page.goto("/#/");
  await page.getByRole("status").filter({ hasText: "need review" }).getByRole("link", { name: "Review" }).click();
  await expect(page).toHaveURL(/#\/focus$/);

  await expectCard(page, "March rent", "1 of 4");
  await expect(guess(page, rent)).toContainText("2 past transactions");
  await expect(guess(page, rent)).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Enter");

  await expectCard(page, "Party snacks", "2 of 4");
  await expect(guess(page, "expenses:misc")).toContainText("Current");
  await expect(guess(page, groceries)).toContainText("1 past transaction");
  await expect(guess(page, groceries)).toHaveAttribute("aria-keyshortcuts", "2");
  await page.keyboard.press("2");

  await expectCard(page, "Mystery Merchant", "3 of 4");
  await page.keyboard.press("ArrowRight");

  await expectCard(page, "Latte", "3 of 4");
  await page.keyboard.press("Enter");
  await expectCard(page, "Mystery Merchant", "4 of 4"); // deferred, so last

  await expect.poll(entries).toEqual([
    approvedAs(before[0], "expenses:unknown", rent),
    approvedAs(before[1], "expenses:misc", groceries),
    { ...before[2], status: "*" },
  ]);
  // The snapshot follows the file, so it is polled for too.
  await expect.poll(newSnapshots).toEqual(["review 3 transactions"]);
  expect(block(floatd, `(${mystery})`)).toBe(mysteryBefore);

  await page.keyboard.press("ArrowLeft");
  await expectCard(page, "Latte", "3 of 4");
  await page.keyboard.press("ArrowLeft"); // the deferral
  await expectCard(page, "Mystery Merchant", "3 of 4");
  await page.keyboard.press("ArrowLeft");
  await expectCard(page, "Party snacks", "2 of 4");
  await page.keyboard.press("ArrowLeft");
  await expectCard(page, "March rent", "1 of 4");

  // Latte was Pending; undo makes it Unmarked, which is unreviewed as well.
  await expect.poll(entries).toEqual(before.map((e) => ({ ...e, status: "" })));
  expect(block(floatd, `(${mystery})`)).toBe(mysteryBefore);
  await expect.poll(newSnapshots).toEqual(["review 3 transactions"]);

  await page.getByRole("button", { name: "Exit" }).click();
  await expect(page).toHaveURL(/#\/transactions/);
  await settle(page);
  await expect(page.getByRole("button", { name: /Needs review · 4/ })).toBeVisible();
  for (const [text, account] of [
    ["March rent", "expenses:unknown"],
    ["Party snacks", "expenses:misc"],
    ["Mystery Merchant", "expenses:misc"],
    ["Latte", "expenses:food:restaurants"],
  ]) {
    const row = page.locator("tbody tr[data-slot=transaction-row]").filter({ hasText: text });
    await expect(row.getByTitle(account, { exact: true })).toBeVisible();
    await expect(row.locator("button[data-slot=status-mark]")).toHaveAccessibleName("Unreviewed — click to mark reviewed");
  }
  expect(await floatd.rpc("GetBalances", {})).toEqual(balances);
});

test("a visit makes one snapshot, edits included, and restoring takes it all back", async ({ page, floatd }) => {
  const before = floatd.readFile(FEB);
  const { snapshots: old } = await floatd.rpc("ListSnapshots", {});
  const newSnapshots = async () => {
    const now = await snapshotMessages(floatd);
    return now.slice(0, now.length - old.length);
  };

  await page.goto("/#/focus");
  await expectCard(page, "Mystery Merchant", "1 of 2");
  await page.keyboard.press("e");
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Description").fill("Solved Merchant");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  // Saving with a known category reviews it.
  await expectCard(page, "Latte", "2 of 2");
  await page.keyboard.press("Enter");
  await expect(page.getByText("2 transactions approved.")).toBeVisible();
  await expect.poll(newSnapshots).toEqual(["review 2 transactions"]);

  // The next visit has a snapshot of its own.
  await page.getByRole("link", { name: "Overview" }).last().click();
  await expect(page.getByText("Net worth").first()).toBeVisible();
  await settle(page);
  await addUnreviewed(floatd, { date: "2026-02-27", description: "Kiosk", amount: "2.00", category: "expenses:misc" });
  await page.goto("/#/focus");
  await expectCard(page, "Kiosk", "1 of 1");
  await page.keyboard.press("Enter");
  await expect.poll(newSnapshots).toHaveLength(3);
  expect((await newSnapshots())[2]).toBe("review 2 transactions");

  await floatd.rpc("RestoreSnapshot", { hash: old[0].hash });
  expect(floatd.readFile(FEB)).toBe(before);
});

test("the toast after leaving undoes the whole visit, and redoes it", async ({ page, floatd }) => {
  const before = floatd.readFile(FEB);
  await page.goto("/#/focus");
  await expectCard(page, "Mystery Merchant", "1 of 2");
  await page.keyboard.press("Enter");
  await expectCard(page, "Latte", "2 of 2");
  await page.keyboard.press("Enter");
  await page.getByRole("link", { name: "Transactions" }).last().click();

  const toast = page.locator("[data-slot=undo-toast]");
  await expect(toast).toContainText("2 transactions reviewed");
  const after = floatd.readFile(FEB);
  expect(after).not.toBe(before);
  await toast.getByRole("button", { name: "Undo" }).click();
  await expect(toast).toContainText("Change undone");
  expect(floatd.readFile(FEB)).toBe(before);
  await expect(page.getByRole("button", { name: /Needs review · 2/ })).toBeVisible();
  await toast.getByRole("button", { name: "Redo" }).click();
  await expect(toast).toContainText("2 transactions reviewed");
  expect(floatd.readFile(FEB)).toBe(after);
});

test("a deleted transaction stays deleted when the rest of the visit is undone", async ({ page, floatd }) => {
  await addUnreviewed(floatd, { date: "2026-02-27", description: "Kiosk", amount: "2.00", category: "expenses:misc" });
  await page.goto("/#/focus");
  await expectCard(page, "Kiosk", "1 of 3");
  await page.keyboard.press("Enter");
  await expectCard(page, "Mystery Merchant", "2 of 3");
  await page.keyboard.press("e");
  await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
  await expectCard(page, "Latte", "2 of 2");
  await page.keyboard.press("Enter");
  await page.getByRole("link", { name: "Transactions" }).last().click();

  // Only what came after the delete.
  const toast = page.locator("[data-slot=undo-toast]");
  await expect(toast).toContainText("1 transaction reviewed");
  await toast.getByRole("button", { name: "Undo" }).click();
  await expect(toast).toContainText("Change undone");
  expect(floatd.readFile(FEB)).not.toContain("Mystery Merchant");
  expect(entry(floatd, fidOf(floatd, "Kiosk")).status).toBe("*");
  expect(entry(floatd, fidOf(floatd, "Latte")).status).toBe("!");
});

test("a raw bank line gets its guess from a past payee, not preselected", async ({ page, floatd }) => {
  // The fixture has "Landlord | January rent" and "Landlord | February rent".
  await addUnreviewed(floatd, {
    date: "2026-02-27", description: "LANDLORD #0042", amount: "1525.00", category: "expenses:unknown",
  });

  await page.goto("/#/focus");
  await expectCard(page, "LANDLORD #0042", "1 of 3");
  await expect(guess(page, "expenses:housing:rent")).toContainText("2 past transactions");
  await expect(card(page).locator("[data-slot=category-row][aria-pressed=true]")).toHaveCount(0);
});

test("leaving right after an approval from the account search still saves it", async ({ page, floatd }) => {
  const mystery = fidOf(floatd, "Mystery Merchant");
  const before = entry(floatd, mystery);

  await page.goto("/#/focus");
  await expectCard(page, "Mystery Merchant", "1 of 2");
  await page.getByRole("button", { name: "Search all accounts" }).click();
  await page.getByPlaceholder("Search accounts…").fill("housing:rent");
  await page.getByRole("option", { name: "expenses:housing:rent" }).click();
  await page.getByRole("button", { name: "Exit" }).click();

  // Not polled: the page only changes once the write is through.
  await expect(page.getByRole("heading", { name: "Transactions" })).toBeVisible();
  expect(entry(floatd, mystery)).toEqual(approvedAs(before, "expenses:misc", "expenses:housing:rent"));
  await expect(page.getByRole("button", { name: /Needs review · 1/ })).toBeVisible();
});
