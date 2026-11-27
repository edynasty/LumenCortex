/**
 * Captures the shipped workbench for docs/desktop-2.0/module-1-shell/screenshots/: visual.html, the
 * production App over the in-memory Core in src/visual/app-stub.ts (fixture data, labelled as such in
 * the screenshots' README). Not a behaviour test (visual-tests/ is); it records what the Agents and IDE
 * workspaces look like at the widths and in the themes the acceptance matrix names. Chromium, not
 * WKWebView: the packaged-app probe (docs/desktop-2.0/verification/UI_PROBE.md) covers the real window.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-1-shell/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];

// Full windows at 1x keep the images small enough for the repository; the plates are the 2x close-ups.
test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function open(page: Page, width: number, theme: Theme, query = "", height = 900) {
  await page.setViewportSize({ width, height });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset${query}`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(200);
}

const shot = (page: Page, name: string) => page.screenshot({ path: `${OUT}/${name}.png` });
const modeSegment = (page: Page, index: 0 | 1) => page.locator(".lc-window > .toolbar [role='radiogroup'] [role='radio']").nth(index);

async function toIde(page: Page) {
  await modeSegment(page, 1).click();
  await expect(modeSegment(page, 1)).toHaveAttribute("aria-checked", "true");
}

async function openThreads(page: Page, titles: string[]) {
  for (const title of titles) {
    await page.locator(".sidebar").getByText(title, { exact: true }).first().click();
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
  }
}

for (const theme of THEMES) {
  test(`welcome · 1280 · ${theme}`, async ({ page }) => {
    // No project open; the recent list's first entry has been removed, so its row is greyed.
    await open(page, 1280, theme, "&project=none", 760);
    await expect(page.locator(".welcome-card")).toBeVisible();
    await page.mouse.move(1000, 700);
    await shot(page, `welcome-zh-${theme}-1280`);
  });

  test(`agents · thread · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await openThreads(page, ["Upgrade SQLite driver", "Session tags migration", "Provider settings refactor"]);
    await page.mouse.move(700, 600);
    await shot(page, `agents-thread-1440-${theme}`);
  });

  test(`ide · explorer and terminal · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await toIde(page);
    const tree = page.locator(".ide-tree");
    await tree.getByRole("treeitem", { name: "internal", exact: true }).click();
    await tree.getByRole("treeitem", { name: "backend", exact: true }).click();
    await tree.getByRole("treeitem", { name: "runtime.go", exact: true }).dblclick();
    await tree.getByRole("treeitem", { name: "README.md", exact: true }).click();
    await page.keyboard.press("Control+Backquote");
    await expect(page.locator(".bottom-dock")).toBeVisible();
    await page.mouse.move(700, 300);
    await page.waitForTimeout(150);
    await shot(page, `ide-explorer-terminal-1440-${theme}`);
  });

  test(`ide · source control diff · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await toIde(page);
    await page.keyboard.press("Control+Shift+g");
    await page.locator(".ide-scm-section").getByTitle("docs/architecture.md").click();
    await expect(page.locator(".ide-group").getByText("new line").first()).toBeVisible();
    await page.mouse.move(700, 600);
    await shot(page, `ide-scm-diff-1440-${theme}`);
  });

  test(`settings · general · 1440 · ${theme}`, async ({ page }) => {
    // The Settings tab (⌘,): grouped navigation, the search field in the header, scope tags beside the
    // section titles, the concurrency editor's save bar at rest.
    await open(page, 1440, theme);
    await page.keyboard.press("Meta+Comma");
    await expect(page.locator(".settings-page .settings-search-input")).toBeVisible();
    await page.mouse.move(700, 600);
    await shot(page, `settings-general-1440-${theme}`);
  });
}

test("ide · explorer · 560 · light", async ({ page }) => {
  await open(page, 560, "light");
  await toIde(page);
  // Narrow windows keep the sidebar in a drawer; the title row's sidebar toggle opens it.
  await page.locator(".lc-window > .toolbar .toolbar-lead .icon-btn").first().click();
  await page.locator(".drawer .ide-tree").getByRole("treeitem", { name: "README.md", exact: true }).click();
  await page.mouse.move(400, 600);
  await shot(page, "ide-explorer-560-light");
});

test("agents · home · 560 · dark", async ({ page }) => {
  await open(page, 560, "dark");
  await page.mouse.move(400, 600);
  await shot(page, "agents-home-560-dark");
});

test("agents · home · 1440 · light", async ({ page }) => {
  // The input-first home at full width: the question at the page-title size above the composer.
  await open(page, 1440, "light");
  await page.mouse.move(700, 700);
  await shot(page, "agents-home-1440-light");
});

test("settings · search · 1440 · dark", async ({ page }) => {
  // A query replaces the pane with ranked results, each with its pane and scope.
  await open(page, 1440, "dark");
  await page.keyboard.press("Meta+Comma");
  await page.locator(".settings-page .settings-search-input").fill("智能体");
  await expect(page.locator('.settings-page [role="option"]').first()).toBeVisible();
  await page.mouse.move(700, 700);
  await shot(page, "settings-search-1440-dark");
});
