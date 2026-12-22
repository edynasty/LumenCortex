/**
 * Captures All Sessions for docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the production App
 * over the in-memory Core in src/visual/app-stub.ts (fixture data, labelled as such in the screenshots'
 * README). Not a behaviour test (src/components/sessions/*.test.* and the packaged-app probe m2-a1 are).
 * Chromium, not WKWebView: the probe's WebKit snapshots are the record of the real window.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/sessions-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function open(page: Page, width: number, theme: Theme, height = 900) {
  await page.setViewportSize({ width, height });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  // Below the sidebar's dock width the rail is in the drawer; picking a page there closes it.
  if (!(await page.locator('.lc-window .rail .rail-btn[data-page="sessions"]').isVisible())) {
    await page.getByRole("button", { name: /切换侧边栏/ }).click();
  }
  await page.locator('.rail .rail-btn[data-page="sessions"]').click();
  await expect(page.locator(".sessions-row").first()).toBeVisible();
  await expect(page.locator(".drawer:visible")).toHaveCount(0);
  // Chromium focuses a button on a mouse click and the rail's tooltip shows on :focus-within; WKWebView
  // (the app) does not focus buttons on a click, so the bubble would be an artefact of this browser.
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.closest(".rail") && (document.activeElement as HTMLElement).blur());
}

async function board(page: Page) {
  await page.locator('.sessions-page .page-bar-actions [role="radio"]').nth(1).click();
  await expect(page.locator(".sessions-card").first()).toBeVisible();
}

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 600);
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of THEMES) {
  for (const width of [1440, 768, 560]) {
    test(`all sessions · list · ${width} · ${theme}`, async ({ page }) => {
      await open(page, width, theme);
      await shot(page, `sessions-list-${width}-${theme}`);
    });
  }

  test(`all sessions · board · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await board(page);
    await shot(page, `sessions-board-1440-${theme}`);
  });
}

test("all sessions · board · 560 · dark", async ({ page }) => {
  // Columns keep their 232 minimum and the board scrolls sideways instead of squeezing the cards.
  await open(page, 560, "dark");
  await board(page);
  await shot(page, "sessions-board-560-dark");
});

test("all sessions · no match · 1440 · light", async ({ page }) => {
  await open(page, 1440, "light");
  await page.getByRole("textbox", { name: "搜索标题与目标" }).fill("不存在的会话");
  await expect(page.locator(".sessions-page .desktop-empty-state")).toBeVisible();
  await shot(page, "sessions-no-match-1440-light");
});

for (const theme of THEMES) {
  test(`all sessions · list · session menu · 1440 · ${theme}`, async ({ page }) => {
    // A right-click on the second row: the shared session menu at the pointer, the row marked.
    await open(page, 1440, theme);
    const row = page.locator(".sessions-row").nth(1);
    const box = (await row.locator(".sessions-title").boundingBox())!;
    await page.mouse.click(box.x + 40, box.y + box.height / 2, { button: "right" });
    await expect(page.getByRole("menu")).toBeVisible();
    await page.waitForTimeout(200);
    await page.screenshot({ path: `${OUT}/sessions-menu-1440-${theme}.png` });
  });
}

/** Selects the first three rows the way a mouse user does: a box, then ⇧ and the third row's box. */
async function selectThree(page: Page) {
  const boxes = page.locator(".sessions-row-check .sessions-check");
  await page.locator(".sessions-row-wrap").first().hover();
  await boxes.nth(0).click();
  await boxes.nth(2).click({ modifiers: ["Shift"] });
  await expect(page.locator(".sessions-batch-count")).toHaveText("已选 3 项");
}

for (const theme of THEMES) {
  for (const width of [1440, 560]) {
    test(`all sessions · batch bar · ${width} · ${theme}`, async ({ page }) => {
      // DESIGN §3.8: three rows selected; every row's box shows, the bar replaces the page bar.
      await open(page, width, theme);
      await selectThree(page);
      await shot(page, `sessions-batch-${width}-${theme}`);
    });
  }

  test(`all sessions · batch archived, notice · 1440 · ${theme}`, async ({ page }) => {
    // ⌘A over the six fixture sessions, one running here: five archived, one skipped, the notice with Undo.
    await open(page, 1440, theme);
    await page.locator(".sessions-row").first().focus();
    await page.keyboard.press("Meta+A");
    await page.locator(".sessions-batch").getByRole("button", { name: "归档" }).click();
    await expect(page.locator(".notice-toast")).toContainText("跳过 1 项运行中的会话");
    await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
    await shot(page, `sessions-batch-notice-1440-${theme}`);
  });
}
