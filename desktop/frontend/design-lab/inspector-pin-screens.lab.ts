/**
 * Captures the Agents inspector's subject strip and pin (module-2-agents DESIGN §8) for
 * docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the production App over the in-memory Core
 * in src/visual/app-stub.ts (fixture data, labelled as such in the screenshots' README). Not a behaviour
 * test (visual-tests/inspector-pin.spec.ts, src/components/inspector/Inspector.test.tsx and the
 * packaged-app probe m2-a4 are). Chromium, not WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/inspector-pin-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];
const A = "Provider settings refactor";
const B = "Provider settings in tasks";

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function openThread(page: Page, title: string) {
  const row = page.locator(".sidebar").getByText(title, { exact: true }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: "切换侧边栏" }).click();
  await row.click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
}

/** A in front with the inspector on Run; `pinElsewhere` pins A and brings B forward. */
async function setUp(page: Page, width: number, theme: Theme, pinElsewhere: boolean) {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  await openThread(page, A);
  await page.keyboard.press("ControlOrMeta+i");
  const inspector = page.locator(".inspector");
  await expect(inspector).toBeVisible();
  await inspector.getByRole("radio", { name: "运行" }).click();
  if (pinElsewhere) {
    await inspector.locator(".inspector-subject .icon-btn").click();
    // In a narrow window the inspector is a drawer over the tabs: close it, switch, open it again.
    if (width < 1024) await page.keyboard.press("Escape");
    await openThread(page, B);
    if (!(await inspector.isVisible())) await page.keyboard.press("ControlOrMeta+i");
    await expect(page.locator(".inspector-subject-tag")).toBeVisible();
  }
}

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 600);
  await (page.locator(".inspector .inspector-body")).evaluate((body) => { body.scrollTop = 0; });
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of THEMES) {
  test(`inspector · following · 1440 · ${theme}`, async ({ page }) => {
    await setUp(page, 1440, theme, false);
    await shot(page, `inspector-following-1440-${theme}`);
  });
  test(`inspector · pinned elsewhere · 1440 · ${theme}`, async ({ page }) => {
    await setUp(page, 1440, theme, true);
    await shot(page, `inspector-pinned-1440-${theme}`);
  });
}

test("inspector · pinned elsewhere · 768 drawer · light", async ({ page }) => {
  await setUp(page, 768, "light", true);
  await shot(page, "inspector-pinned-768-light");
});
