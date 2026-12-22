/**
 * Captures the Agents home page for docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the
 * production App over the in-memory Core in src/visual/app-stub.ts (fixture data, labelled as such in
 * the screenshots' README). Not a behaviour test (src/components/home/*.test.* and the packaged-app probe
 * m2-a2 are). Chromium, not WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/home-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function open(page: Page, width: number, theme: Theme, extra = "", height = 900) {
  await page.setViewportSize({ width, height });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset${extra}`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  await expect(page.locator(".new-thread .composer")).toBeVisible();
}

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 600);
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of THEMES) {
  for (const width of [1440, 768, 560]) {
    test(`home · sections · ${width} · ${theme}`, async ({ page }) => {
      await open(page, width, theme);
      await expect(page.locator(".home-section").first()).toBeVisible();
      await shot(page, `home-${width}-${theme}`);
    });
  }

  test(`home · new project · 1440 · ${theme}`, async ({ page }) => {
    // No sessions yet: no sections, the composer stays centred as before.
    await open(page, 1440, theme, "&sessions=none");
    await expect(page.locator(".home-section")).toHaveCount(0);
    await shot(page, `home-empty-1440-${theme}`);
  });
}

test("home · keyboard focus on a row · 1440 · dark", async ({ page }) => {
  await open(page, 1440, "dark");
  await page.locator(".home-rows .brief-row").nth(1).focus();
  await page.keyboard.press("ArrowDown");
  await shot(page, "home-focus-1440-dark");
});
