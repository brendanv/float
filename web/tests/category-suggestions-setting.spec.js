import { test, expect } from "./fixtures.js";
import { mockLedgerApi } from "./mock-api.js";

const DEFAULT_MODEL = "typesafe/jev-1.14";

// openSetting returns the Category suggestions row and the models saved so far.
async function openSetting(page, options) {
  await mockLedgerApi(page, options);
  const saved = [];
  page.on("request", (req) => {
    if (req.url().endsWith("/SetAIDecisionModel")) saved.push(req.postDataJSON().model ?? "");
  });
  await page.goto("/#/settings");
  // The AI section starts collapsed without an API key.
  if (options?.aiEnabled === false) await page.getByRole("button", { name: "AI", exact: true }).click();
  const setting = page
    .locator("[data-slot=setting]")
    .filter({ has: page.getByRole("heading", { name: "Category suggestions" }) });
  await expect(setting).toBeVisible();
  return { setting, saved };
}

async function expectDisclosure(setting) {
  await expect(setting).toContainText("only if no rule matches it and you have no reviewed transactions from the same merchant");
  await expect(setting).toContainText("only providers that don't collect data");
  await expect(setting.getByRole("listitem")).toHaveText([
    "the transaction's description, payee, amount, date and source account",
    "the names of your open income and expense accounts, with example merchants for each",
    "up to 8 similar past transactions and their categories",
  ]);
}

test("is off by default, says what is sent, and turns on with the default model", async ({ page }) => {
  const { setting, saved } = await openSetting(page);
  await expect(setting).toContainText("Off. No transactions are sent");
  await expect(setting.getByLabel("Replace decision model")).toHaveCount(0);
  await expectDisclosure(setting);

  await setting.getByRole("button", { name: "Turn on" }).click();
  await expect(setting.getByText(`On, using ${DEFAULT_MODEL}`)).toBeVisible();
  await expectDisclosure(setting);
  expect(saved).toEqual([DEFAULT_MODEL]);
});

test("replaces the model and turns off", async ({ page }) => {
  const { setting, saved } = await openSetting(page, { decisionModel: DEFAULT_MODEL });
  const save = setting.getByRole("button", { name: "Save" });
  await expect(save).toBeDisabled();
  await setting.getByLabel("Replace decision model").fill("  example/decider-2 ");
  await save.click();
  await expect(setting.getByText("On, using example/decider-2")).toBeVisible();
  await expect(setting.getByRole("status")).toHaveText("Decision model saved.");
  await expect(setting.getByLabel("Replace decision model")).toHaveValue("");

  await setting.getByRole("button", { name: "Turn off" }).click();
  await expect(setting).toContainText("Off. No transactions are sent");
  await expect(setting.getByRole("button", { name: "Turn on" })).toBeEnabled();
  expect(saved).toEqual(["example/decider-2", ""]);
});

test("can't be turned on without an API key", async ({ page }) => {
  const { setting } = await openSetting(page, { aiEnabled: false });
  await expect(setting).toContainText("needs OPENROUTER_API_KEY");
  await expect(setting).toContainText("rules and past transactions work without it");
  await expect(setting.getByRole("button", { name: "Turn on" })).toBeDisabled();
  await expectDisclosure(setting);
});

test("can be turned off without an API key", async ({ page }) => {
  const { setting, saved } = await openSetting(page, { aiEnabled: false, decisionModel: DEFAULT_MODEL });
  await expect(setting).toContainText(`Not in use. Turned on with ${DEFAULT_MODEL}`);
  await expect(setting.getByLabel("Replace decision model")).toHaveCount(0);
  await setting.getByRole("button", { name: "Turn off" }).click();
  await expect(setting).toContainText("Off. No transactions are sent");
  expect(saved).toEqual([""]);
});
