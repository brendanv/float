import { test, expect } from "./fixtures.js";
import { mockLedgerApi, receiptPng } from "./mock-api.js";

// On touch devices every interactive control must offer at least a 40px hit
// area (WCAG 2.5.8 recommends 24px minimum; 40px+ is the platform norm). The
// shadcn primitives grow via `pointer-coarse:min-h-10`; small inline controls
// use the `touch-target` utility from style.css, which extends the hit area
// with an absolutely-positioned ::after, so that is counted here too.
//
// Note: measure before any fullPage screenshot — in Chromium a fullPage
// screenshot resets touch emulation, so (pointer: coarse) stops matching.
test.use({ viewport: { width: 375, height: 740 }, hasTouch: true, isMobile: true });

test.beforeEach(async ({ page }) => {
  await mockLedgerApi(page);
});

const MIN = 40;

const routes = [
  "/", "/transactions", "/focus", "/add", "/trends", "/monthly", "/prices", "/accounts",
  "/assertions", "/transfers", "/snapshots", "/import", "/rules", "/imports", "/payees",
  "/portfolio", "/lots", "/settings", "/hledger-query", "/connections", "/templates", "/documents",
];

for (const route of routes) {
  test(`tap targets are at least ${MIN}px on ${route}`, async ({ page }) => {
    await page.goto(`/#${route}`);
    await page.waitForLoadState("networkidle");
    await page.locator("[data-slot=sidebar-inset] main, [data-slot=sidebar-inset]").first().waitFor();
    await page.waitForTimeout(300);

    expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);

    const tooSmall = await page.evaluate((min) => {
      const selector = [
        "button", "a[href]", "input:not([type=hidden])", "select", "textarea",
        "[role=button]", "[role=checkbox]", "[role=combobox]", "[role=tab]",
      ].join(",");
      const out = [];
      for (const el of document.querySelectorAll(selector)) {
        const box = el.getBoundingClientRect();
        if (box.width <= 1 || box.height <= 1) continue; // hidden / sr-only
        // Links inside running text are exempt (WCAG 2.5.8 "inline" exception):
        // an <a> whose parent also holds non-whitespace text nodes.
        if (
          el.tagName === "A" &&
          [...(el.parentElement?.childNodes ?? [])].some(
            (n) => n.nodeType === Node.TEXT_NODE && n.textContent.trim(),
          )
        ) continue;
        let { width, height } = box;
        const after = getComputedStyle(el, "::after");
        if (after.content !== "none" && after.position === "absolute") {
          width = Math.max(width, parseFloat(after.width) || 0);
          height = Math.max(height, parseFloat(after.height) || 0);
        }
        if (width < min - 0.5 || height < min - 0.5) {
          const label = (el.getAttribute("aria-label") || el.textContent || el.getAttribute("placeholder") || "").trim().slice(0, 40);
          out.push(`${el.tagName.toLowerCase()} ${Math.round(width)}x${Math.round(height)} "${label}"`);
        }
      }
      return out;
    }, MIN);

    expect(tooSmall, `controls smaller than ${MIN}px on ${route}`).toEqual([]);
  });
}

// hitAreaClipped returns, for each element, whether the top of its 40px
// touch-target area fails to hit it: a ::after hit area is clipped when the
// element (or an ancestor right around it) has overflow hidden, e.g. from
// `truncate` on the same element. The size check above can't see that.
async function clippedHitAreas(locator) {
  const out = [];
  for (const target of await locator.all()) {
    await target.scrollIntoViewIfNeeded(); // also waits for it to be stable
    const clipped = await target.evaluate((el, min) => {
      const box = el.getBoundingClientRect();
      const x = box.left + Math.min(box.width / 2, 8);
      const y = box.top + box.height / 2 - (min / 2 - 2);
      const hit = document.elementFromPoint(x, y);
      return el.contains(hit) ? null : `${(el.textContent || "").trim().slice(0, 40)} (hit ${hit?.tagName ?? "nothing"})`;
    }, MIN);
    if (clipped) out.push(clipped);
  }
  return out;
}

test("document name and linked-transaction links keep their full hit area", async ({ page }) => {
  await page.goto("/#/documents");
  await page.getByLabel("Upload documents").setInputFiles({
    name: "a-receipt-with-a-rather-long-file-name-from-the-phone-camera.png",
    mimeType: "image/png",
    buffer: receiptPng(5),
  });
  const uploaded = page.locator("[data-slot=document-upload] button.touch-target");
  await expect(uploaded).toHaveCount(1);
  expect(await clippedHitAreas(uploaded)).toEqual([]);

  await page.locator("[data-slot=document-row]").filter({ hasText: "Chase Sapphire" }).click();
  const links = page.locator("[data-slot=drawer-content] [data-slot=linked-transaction] a");
  await expect(links).toHaveCount(2);
  expect(await clippedHitAreas(links)).toEqual([]);
});
