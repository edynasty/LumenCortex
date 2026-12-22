/**
 * Captures the IDE's Agent panel for docs/desktop-2.0/module-3-ide/screenshots/: visual.html, the
 * production App over the in-memory Core in src/visual/app-stub.ts (fixture data, labelled as such in
 * the screenshots' README). Not a behaviour test (visual-tests/ide-agent-panel.spec.ts is). Chromium,
 * not WKWebView: the packaged-app probe (docs/desktop-2.0/verification/UI_PROBE.md) covers the window.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/ide-panel-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-3-ide/screenshots");

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function open(page: Page, width: number, theme: "dark" | "light", height = 900) {
  await page.setViewportSize({ width, height });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  await page.keyboard.press("Control+Meta+2");
  await expect(page.locator(".lc-window > .toolbar [role='radio'][data-mode='ide']")).toHaveAttribute("aria-checked", "true");
  await page.waitForTimeout(200);
}

const shot = (page: Page, name: string) => page.screenshot({ path: `${OUT}/${name}.png` });
const panel = (page: Page) => page.locator(".agent-panel");

async function openInPanel(page: Page, title: string) {
  await panel(page).getByRole("button", { name: "最近的对话" }).click();
  await page.getByRole("menuitemradio", { name: new RegExp(title) }).click();
  await expect(panel(page).getByRole("tab", { name: new RegExp(title) })).toHaveAttribute("aria-selected", "true");
}

async function previewReadme(page: Page) {
  await page.locator(".ide-tree").getByRole("treeitem", { name: "README.md", exact: true }).click();
}

test("panel · new conversation · 1440 · light", async ({ page }) => {
  await open(page, 1440, "light");
  await previewReadme(page);
  await page.mouse.move(700, 600);
  await shot(page, "ide-panel-new-1440-light");
});

for (const theme of ["dark", "light"] as const) {
  test(`panel · two conversations, one running · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await previewReadme(page);
    await openInPanel(page, "Session tags migration");
    await openInPanel(page, "Provider settings refactor");
    await page.keyboard.press("Control+Backquote");
    await expect(page.locator(".bottom-dock")).toBeVisible();
    await page.mouse.move(700, 300);
    await page.waitForTimeout(150);
    await shot(page, `ide-panel-thread-1440-${theme}`);
  });
}

test("panel · at the docking minimum · 1024 · light", async ({ page }) => {
  await open(page, 1024, "light");
  await previewReadme(page);
  await openInPanel(page, "Provider settings refactor");
  await page.mouse.move(400, 600);
  await shot(page, "ide-panel-1024-light");
});

test("panel · drawer in a narrow window · 768 · dark", async ({ page }) => {
  await open(page, 768, "dark");
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("ControlOrMeta+l");
  await expect(page.locator(".drawer .agent-panel")).toBeVisible();
  await page.waitForTimeout(150);
  await shot(page, "ide-panel-drawer-768-dark");
});

test("panel · drawer in the narrowest window · 560 · light", async ({ page }) => {
  await open(page, 560, "light");
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("ControlOrMeta+l");
  await expect(page.locator(".drawer .agent-panel")).toBeVisible();
  await page.waitForTimeout(150);
  await shot(page, "ide-panel-drawer-560-light");
});

test("panel · wide window · 1920 · dark", async ({ page }) => {
  await open(page, 1920, "dark", 1080);
  await previewReadme(page);
  await openInPanel(page, "Provider settings refactor");
  await page.mouse.move(900, 700);
  await page.waitForTimeout(150);
  await shot(page, "ide-panel-thread-1920-dark");
});
