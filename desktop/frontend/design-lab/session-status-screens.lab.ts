/**
 * Captures the session page's status surfaces after the DESIGN §6 alignment (module-2-agents DESIGN §2,
 * §6) for docs/desktop-2.0/module-2-agents/screenshots/: the header's status chip, the execution task
 * cards (needs-you first) and the Inspector's child tree, all in the sidebar's words, glyphs and tones.
 * visual.html is the production App over the in-memory Core in src/visual/app-stub.ts (fixture data,
 * labelled as such in the screenshots' README). Not a behaviour test (src/lib/execution-tasks.test.ts,
 * src/components/inspector/SubagentTreePanel.test.tsx are). Chromium, not WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/session-status-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const TASKS = "Provider settings in tasks";
const GATE = "Session tags migration";

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function open(page: Page, width: number, theme: "dark" | "light", locale: "zh-CN" | "en") {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/visual.html?locale=${locale}&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
}

async function openThread(page: Page, title: string) {
  const row = page.locator(".sidebar").getByText(title, { exact: true }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /切换侧边栏|Toggle sidebar/ }).click();
  await row.click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
}

/** The task cards at the top of the ledger and, where the window has room, the inspector's child tree. */
async function tasksScene(page: Page, inspector: boolean, run: string) {
  await openThread(page, TASKS);
  await expect(page.locator(".execution-tasks .task-block")).toHaveCount(5);
  await page.locator(".execution-tasks").evaluate((tasks) => tasks.scrollIntoView({ block: "start" }));
  if (inspector) {
    await page.keyboard.press("ControlOrMeta+i");
    const panel = page.locator(".inspector");
    await expect(panel).toBeVisible();
    await panel.getByRole("radio", { name: run }).click();
    await page.locator(".subagent-tree").evaluate((tree) => tree.scrollIntoView({ block: "center" }));
  }
}

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 600);
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of ["dark", "light"] as const) {
  test(`session status · tasks · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme, "zh-CN");
    await tasksScene(page, true, "运行");
    await shot(page, `session-status-tasks-1440-${theme}`);
  });

  test(`session status · gate header · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme, "zh-CN");
    await openThread(page, GATE);
    await expect(page.locator(".status-pill")).toContainText("等待确认");
    await shot(page, `session-status-gate-1440-${theme}`);
  });
}

test("session status · tasks · 1440 · light · en", async ({ page }) => {
  await open(page, 1440, "light", "en");
  await tasksScene(page, true, "Run");
  await shot(page, "session-status-tasks-1440-light-en");
});

test("session status · tasks · 560 · dark", async ({ page }) => {
  await open(page, 560, "dark", "zh-CN");
  await tasksScene(page, false, "运行");
  await shot(page, "session-status-tasks-560-dark");
});
