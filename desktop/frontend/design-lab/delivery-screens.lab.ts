/**
 * Captures the delivery checklist (module-2-agents DESIGN §7) at the top of a session's Changes view for
 * docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the production App over the in-memory Core
 * in src/visual/app-stub.ts (fixture data, labelled as such in the screenshots' README). Not a behaviour
 * test (src/components/review/delivery-model.test.ts and DeliveryChecklist.test.tsx are). Chromium, not
 * WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/delivery-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THREAD = "Provider settings refactor";

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function openChanges(page: Page, width: number, theme: "dark" | "light", locale: "zh-CN" | "en") {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/visual.html?locale=${locale}&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  const row = page.locator(".sidebar").getByText(THREAD, { exact: true }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /切换侧边栏|Toggle sidebar/ }).click();
  await row.click();
  await page.getByRole("radio", { name: /^(变更|Changes)/ }).click();
  const delivery = page.locator(".delivery");
  await expect(delivery).toBeVisible();
  // Every read answered: no row is still "reading".
  await expect(delivery.locator(".delivery-row.is-loading")).toHaveCount(0);
  await page.mouse.move(2, 880);
  await page.waitForTimeout(200);
}

const CASES = [
  { width: 1440, theme: "dark", locale: "zh-CN" },
  { width: 1440, theme: "light", locale: "zh-CN" },
  { width: 1440, theme: "light", locale: "en" },
  { width: 768, theme: "light", locale: "zh-CN" },
  { width: 560, theme: "dark", locale: "zh-CN" },
] as const;

for (const { width, theme, locale } of CASES) {
  const name = `delivery-${width}-${theme}${locale === "en" ? "-en" : ""}`;
  test(name, async ({ page }) => {
    await openChanges(page, width, theme, locale);
    await page.screenshot({ path: `${OUT}/${name}.png` });
  });
}
