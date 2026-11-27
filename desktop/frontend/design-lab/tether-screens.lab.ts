/**
 * Captures the active worktree tether (module-3-ide/DESIGN.md §4) for
 * docs/desktop-2.0/module-3-ide/screenshots/: visual.html, the production App over the in-memory Core in
 * src/visual/app-stub.ts (fixture data, labelled as such in the screenshots' README). Not a behaviour test
 * (visual-tests/workspace-modes.spec.ts is). Chromium, not WKWebView: the packaged-app probe m3-tether
 * covers the window with the real Core.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/tether-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-3-ide/screenshots");

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

/** Opens the worktree session in Agents (the fixture's "Provider settings refactor", lumencortex/demo), then the IDE. */
async function open(page: Page, width: number, theme: "dark" | "light", options: { failRuntime?: boolean } = {}) {
  // The session is picked from the docked sidebar at 1440; a narrower plate resizes afterwards.
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  if (options.failRuntime) {
    // The session's runtime cannot be read (deleted under the app, Core error): the IDE keeps the checkout
    // in front and says why (DESIGN §4.4).
    await page.evaluate(() => {
      const app = (window as unknown as { go: { main: { App: Record<string, unknown> } } }).go.main.App;
      app.GetSessionRuntime = async () => { throw new Error("session not found: session-demo"); };
    });
  }
  await page.getByRole("button", { name: /^Provider settings refactor · / }).first().click();
  await page.keyboard.press("Control+Meta+2");
  await expect(page.locator(".lc-window > .toolbar [role='radio'][data-mode='ide']")).toHaveAttribute("aria-checked", "true");
  if (width !== 1440) await page.setViewportSize({ width, height: 900 });
  await page.waitForTimeout(200);
}

const shot = (page: Page, name: string) => page.screenshot({ path: `${OUT}/${name}.png` });
const segment = (page: Page) => page.locator(".command-center-checkout");

async function terminal(page: Page) {
  await page.keyboard.press("Control+Backquote");
  await expect(page.locator(".terminal-head")).toContainText("lumencortex/demo");
}

for (const theme of ["dark", "light"] as const) {
  test(`tether · following a worktree session, terminal there · 1440 · ${theme}`, async ({ page }) => {
    await open(page, 1440, theme);
    await expect(segment(page)).toHaveAttribute("aria-label", /lumencortex\/demo\. 跟随会话/);
    await terminal(page);
    await page.mouse.move(700, 400);
    await page.waitForTimeout(150);
    await shot(page, `tether-follow-1440-${theme}`);
  });
}

test("tether · checkout menu · 1440 · light", async ({ page }) => {
  await open(page, 1440, "light");
  await segment(page).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitemradio", { name: /^lumencortex\/demo/ })).toHaveAttribute("aria-checked", "true");
  await menu.getByRole("menuitemradio", { name: /^项目检出/ }).hover();
  await page.waitForTimeout(150);
  await shot(page, "tether-menu-1440-light");
});

test("tether · pinned on the project, running shell marked ≠ IDE · 1440 · dark", async ({ page }) => {
  await open(page, 1440, "dark");
  await terminal(page);
  await segment(page).click();
  await page.getByRole("menu").getByRole("menuitemradio", { name: /^项目检出/ }).click();
  await expect(segment(page)).toHaveAttribute("aria-label", /项目检出\. 已固定$/);
  await expect(page.locator(".terminal-head")).toContainText("≠ IDE");
  await page.mouse.move(700, 400);
  await page.waitForTimeout(150);
  await shot(page, "tether-pinned-1440-dark");
});

test("tether · the session's runtime cannot be read · 1440 · dark", async ({ page }) => {
  await open(page, 1440, "dark", { failRuntime: true });
  await expect(segment(page).locator(".command-center-warning, [data-icon='warning'], svg").first()).toBeVisible();
  await segment(page).hover();
  await page.waitForTimeout(150);
  await shot(page, "tether-failed-1440-dark");
});

for (const [width, theme] of [[560, "dark"], [820, "light"]] as const) {
  test(`tether · narrow window, the segment stays · ${width} · ${theme}`, async ({ page }) => {
    await open(page, width, theme);
    await expect(segment(page)).toBeVisible();
    await page.mouse.move(width / 2, 600);
    await page.waitForTimeout(150);
    await shot(page, `tether-${width}-${theme}`);
  });
}
