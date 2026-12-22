// Error notifications against a real floatd and a stand-in ntfy server.
import http from "node:http";
import { test as base, expect } from "./fixtures.js";

const test = base.extend({
  // ntfy records every publish; `status` is what it answers with.
  ntfy: async ({}, use) => {
    const ntfy = { published: [], status: 200 };
    const server = http.createServer((req, res) => {
      let body = "";
      req.on("data", (chunk) => (body += chunk));
      req.on("end", () => {
        ntfy.published.push({ ...JSON.parse(body), auth: req.headers.authorization });
        res.writeHead(ntfy.status, { "Content-Type": "application/json" });
        res.end(JSON.stringify(ntfy.status === 200 ? {} : { error: "forbidden" }));
      });
    });
    await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
    ntfy.url = `http://127.0.0.1:${server.address().port}`;
    await use(ntfy);
    server.closeAllConnections();
    server.close();
  },
});

test("set up ntfy, send a test and get notified about an error", async ({ page, floatd, ntfy }) => {
  await page.goto("/#/settings");
  await expect(page.getByText("Notifications are off")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Server" })).toHaveValue("https://ntfy.sh");
  await expect(page.getByRole("button", { name: "Send test" })).toBeDisabled();

  await page.getByRole("textbox", { name: "Topic" }).fill("float-e2e");
  await page.getByRole("textbox", { name: "Server" }).fill(ntfy.url);
  await page.getByLabel("Access token (optional)").fill("tk_secret");
  await page.getByLabel("Priority").selectOption("High");
  await page.getByRole("checkbox", { name: "Include error details" }).click();
  await page.getByRole("checkbox", { name: "Also notify about failed requests" }).click();
  await page.getByRole("button", { name: "Save notifications" }).click();
  await expect(page.getByText("Notification settings saved.")).toBeVisible();
  await expect(page.getByText("Notifications are on")).toBeVisible();
  expect(floatd.readFile("config.toml")).toContain('topic = "float-e2e"');

  await page.getByRole("button", { name: "Send test" }).click();
  await expect(page.getByText("Test notification sent.")).toBeVisible();
  expect(ntfy.published).toEqual([
    expect.objectContaining({ topic: "float-e2e", title: "float: test notification", priority: 4, auth: "Bearer tk_secret" }),
  ]);

  // An unbalanced transaction fails hledger's check, a server-side error.
  await expect(
    floatd.rpc("AddTransaction", {
      date: "2026-02-14",
      description: "Unbalanced",
      postings: [
        { account: "expenses:misc", amount: { quantity: "5", commodity: "USD" } },
        { account: "assets:checking", amount: { quantity: "-4", commodity: "USD" } },
      ],
    }),
  ).rejects.toThrow();
  await expect.poll(() => ntfy.published.length, { timeout: 15_000 }).toBe(2);
  expect(ntfy.published[1].message).toMatch(/^request failed \(AddTransaction\): .*unbalanced/is);

  // Saving other settings keeps the token, which is never sent back.
  expect(JSON.stringify(await floatd.rpc("GetNotificationConfig"))).not.toContain("tk_secret");
  await page.getByLabel("Priority").selectOption("Low");
  await page.getByRole("button", { name: "Save notifications" }).click();
  await expect(page.getByText("Notification settings saved.")).toBeVisible();
  expect(floatd.readFile("config.toml")).toContain('access_token = "tk_secret"');
});

test.describe("rejected test notification", () => {
  test.use({ allowedErrors: [[/SendTestNotification/, /status of 503/]] });

  test("shows the ntfy server's error", async ({ page, floatd, ntfy }) => {
    ntfy.status = 403;
    await floatd.rpc("UpdateNotificationConfig", { topic: "float-e2e", serverUrl: ntfy.url });
    await page.goto("/#/settings");
    await page.getByRole("button", { name: "Send test" }).click();
    await expect(page.getByText(/403 Forbidden: forbidden/)).toBeVisible();
  });
});
