/**
 * Captures a session tab's Timeline view (module-2-agents DESIGN §14) for
 * docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the production App over the in-memory Core
 * in src/visual/app-stub.ts (fixture events and Hub view, labelled as such in the screenshots' README).
 * Not a behaviour test (visual-tests/timeline.spec.ts, src/components/timeline/*.test.ts(x) and the
 * packaged-app probe m2-a7 are). Chromium, not WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/timeline-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];
const THREAD = "Provider settings refactor";

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

/** The running demo thread in front, on its Timeline view. `fold` folds the docked sidebar afterwards. */
async function setUp(page: Page, width: number, theme: Theme, locale = "zh-CN", fold = false) {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/visual.html?locale=${locale}&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  const row = page.locator(".sidebar").getByText(THREAD, { exact: true }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: locale === "en" ? /Toggle sidebar/ : "切换侧边栏" }).click();
  await row.click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(THREAD);
  await expect(page.locator(".drawer.drawer-start")).toBeHidden();
  if (fold) await page.getByRole("button", { name: locale === "en" ? /Toggle sidebar/ : "切换侧边栏" }).click();
  await page.getByRole("radiogroup", { name: locale === "en" ? "Thread view" : "对话视图" }).getByRole("radio", { name: locale === "en" ? "Timeline" : "时间线" }).click();
  await expect(page.locator(".timeline .tl-row").first()).toBeVisible();
}

/** The failed test run: a paired tool call whose end Core recorded as not ok. */
const failedTest = (page: Page) => page.locator(".timeline .tl-row", { hasText: /shell\s*(step 2|第 2 步)/ });

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 880);
  await page.waitForTimeout(250);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of THEMES) {
  // 1440: three columns. 1024 with the sidebar folded: the view is 760–1079 wide, two columns with the
  // agent menu in the toolbar. 768: under 760, one column with the detail over it.
  for (const [width, fold] of [[1440, false], [1024, true], [768, false]] as const) {
    test(`timeline · failed tool selected · ${width} · ${theme}`, async ({ page }) => {
      await setUp(page, width, theme, "zh-CN", fold);
      await failedTest(page).click();
      await expect(page.locator(".timeline .tl-detail .tl-detail-bar")).toBeVisible();
      await shot(page, `timeline-${width}-${theme}`);
    });
  }
  test(`timeline · list · 560 · ${theme}`, async ({ page }) => {
    await setUp(page, 560, theme);
    await shot(page, `timeline-560-${theme}`);
  });
  test(`timeline · detail over the list · 560 · ${theme}`, async ({ page }) => {
    await setUp(page, 560, theme);
    await failedTest(page).click();
    await expect(page.locator(".timeline .tl-overlay")).toBeVisible();
    await shot(page, `timeline-560-detail-${theme}`);
  });
}

test("timeline · the reviewer subagent's events · 1440 · dark", async ({ page }) => {
  await setUp(page, 1440, "dark");
  await page.locator(".timeline .tl-side .tl-agent", { hasText: "reviewer" }).click();
  await expect(page.locator(".timeline .tl-row", { hasText: /read_file/ })).toBeVisible();
  await shot(page, "timeline-subagent-1440-dark");
});

test("timeline · a task of the DAG · 1440 · light · en", async ({ page }) => {
  await setUp(page, 1440, "light", "en");
  await page.locator(".timeline .tl-tasks .tl-side-row", { hasText: "Review the provider tests" }).click();
  await shot(page, "timeline-task-1440-light-en");
});
