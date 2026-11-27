/**
 * Captures the inbox (the Focus Pulse badge's waiting list, module-2-agents DESIGN §5) for
 * docs/desktop-2.0/module-2-agents/screenshots/: visual.html, the production App over the in-memory Core
 * in src/visual/app-stub.ts (fixture data, labelled as such in the screenshots' README). Not a behaviour
 * test (src/components/sessions/PulseInbox.test.tsx and the packaged-app probe m2-a3 are). Chromium, not
 * WKWebView.
 *
 *   npx playwright test -c playwright.lab.config.ts design-lab/inbox-screens.lab.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/module-2-agents/screenshots");
const THEMES = ["dark", "light"] as const;
type Theme = (typeof THEMES)[number];

test.use({ deviceScaleFactor: 1 });
test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

async function openInbox(page: Page, width: number, theme: Theme) {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/visual.html?locale=zh-CN&theme=${theme}&chrome=mac-inset`);
  await page.locator(".lc-window").waitFor();
  await page.evaluate(() => document.fonts.ready);
  await page.locator('.mode-switch [role="radio"][data-mode="ide"]').click();
  await page.locator(".mode-pulse-hit").click();
  await expect(page.getByRole("dialog", { name: "需要你" })).toBeVisible();
  await expect(page.locator(".pulse-inbox .btn")).toBeVisible();
}

async function shot(page: Page, name: string) {
  await page.mouse.move(2, 600);
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

for (const theme of THEMES) {
  for (const width of [1440, 560]) {
    test(`inbox · open · ${width} · ${theme}`, async ({ page }) => {
      await openInbox(page, width, theme);
      await shot(page, `inbox-${width}-${theme}`);
    });
  }
}

test("inbox · badge hover · 1440 · dark", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/visual.html?locale=zh-CN&theme=dark&chrome=mac-inset");
  await page.locator(".lc-window").waitFor();
  await page.locator('.mode-switch [role="radio"][data-mode="ide"]').click();
  await page.locator(".mode-pulse-hit").hover();
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${OUT}/inbox-badge-hover-1440-dark.png`, clip: { x: 0, y: 0, width: 720, height: 120 } });
});

test("inbox · approving · 1440 · light", async ({ page }) => {
  await openInbox(page, 1440, "light");
  // The stub's Core answers at once; hold its approval so the busy state can be seen.
  await page.evaluate(() => {
    const api = (window as unknown as { go: { main: { App: Record<string, (...args: unknown[]) => Promise<unknown>> } } }).go.main.App;
    api.ApproveWorkflowGate = () => new Promise(() => undefined);
  });
  await page.locator(".pulse-inbox .btn").click();
  await expect(page.locator(".pulse-inbox .btn")).toHaveAttribute("aria-disabled", "true");
  await shot(page, "inbox-approving-1440-light");
});
