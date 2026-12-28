import { test, expect, settle } from "./fixtures.js";

// Account types set in the UI end up as tags in accounts.journal, and hledger
// can group balances by them.
test("set account types for the whole ledger, then refine and undo", async ({ page, floatd }) => {
  await page.goto("/#/accounts");
  await settle(page);
  const before = floatd.readFile("accounts.journal");

  await page.getByRole("button", { name: "Set account types" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Type of assets:checking")).toHaveValue("cash");
  await expect(dialog.getByLabel("Type of assets:savings")).toHaveValue("cash");
  await expect(dialog.getByLabel("Type of assets:brokerage")).toHaveValue("investments");
  await expect(dialog.getByLabel("Type of liabilities:credit-card")).toHaveValue("credit-card");
  await dialog.getByLabel("Type of assets:brokerage").selectOption("Retirement");
  expect(floatd.readFile("accounts.journal")).toBe(before);
  await dialog.getByRole("button", { name: "Save 4 types" }).click();
  await expect(dialog).toHaveCount(0);

  const classified = before
    .replace("account assets:checking\n", "account assets:checking  ; float-kind: cash, float-liquid: yes\n")
    .replace("account assets:savings\n", "account assets:savings  ; float-kind: cash, float-liquid: yes\n")
    .replace("account assets:brokerage\n", "account assets:brokerage  ; float-kind: retirement, float-liquid: no\n")
    .replace("account liabilities:credit-card\n", "account liabilities:credit-card  ; float-kind: credit-card, float-liquid: yes\n");
  expect(floatd.readFile("accounts.journal")).toBe(classified);
  await expect(page.getByRole("button", { name: "Type of assets:brokerage: Retirement" })).toBeVisible();
  await settle(page);
  await expect(page.getByRole("button", { name: "Set account types" })).toHaveCount(0);

  // The credit limit is normalized: a comma would end the tag.
  await page.getByRole("button", { name: "Type of liabilities:credit-card: Credit card" }).click();
  await dialog.getByLabel("Credit limit", { exact: true }).fill("15,000");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  expect(floatd.readFile("accounts.journal")).toMatch(
    /^account liabilities:credit-card {2}; float-kind: credit-card, float-liquid: yes, float-credit-limit: 15000 USD$/m,
  );

  const pivot = await floatd.rpc("RunHledgerQuery", { args: "bal -N --pivot float-kind type:AL" });
  const kinds = pivot.stdout.trim().split("\n").map((line) => line.trim().split(/\s{2,}/).at(-1));
  expect([...new Set(kinds)].sort()).toEqual(expect.arrayContaining(["cash", "credit-card", "retirement"]));
  expect(kinds).not.toContain('""');

  await page.getByRole("button", { name: "Undo" }).click();
  await expect.poll(() => floatd.readFile("accounts.journal")).toBe(classified);
});

test.describe("invalid input", () => {
  test.use({ allowedErrors: [[/status of 400/, /UpdateAccountMetadata → 400/]] });

  test("a rejected credit limit is explained and changes nothing", async ({ page, floatd }) => {
    await floatd.rpc("UpdateAccountMetadata", { updates: [{ account: "liabilities:credit-card", kind: "credit-card" }] });
    const before = floatd.readFile("accounts.journal");
    await page.goto("/#/accounts");
    await page.getByRole("button", { name: "Type of liabilities:credit-card: Credit card" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Credit limit", { exact: true }).fill("lots");
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(dialog.getByText("must be a positive number")).toBeVisible();
    expect(floatd.readFile("accounts.journal")).toBe(before);
  });
});
