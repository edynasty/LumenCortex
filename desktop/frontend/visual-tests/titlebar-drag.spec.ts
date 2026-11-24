/**
 * The title row must always keep a place to grab the window. Wails starts a native window drag on a
 * mousedown whose target computes `--wails-draggable: drag`; this samples the row's centre line the
 * way a pointer would (elementFromPoint) with every tab open, and measures the longest run of
 * draggable pixels to the right of the tab strip: the reserved drag zone, which must hold whatever
 * the sidebar does (the lead's own empty space exists only while the sidebar is docked). The thin
 * bands above and below the 28px controls are draggable too, but too thin to count as a place to grab.
 * The row's geometry (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-01, LC-D02) is checked here too:
 * every control on one centre line, and the tabs starting over the main pane while the sidebar is docked.
 */
import { expect, test, type Page } from "@playwright/test";

const SESSIONS = ["Provider settings refactor", "Provider settings in tasks", "Upgrade SQLite driver", "Session tags migration", "Improve review diff rendering", "Migration notes"];

async function open(page: Page, width: number) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/visual.html?locale=en&chrome=mac-inset");
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150);
}
/** Sends a native menu command the way Go's EventsEmit does (visual-main installs the hook). */
function emitMenuCommand(page: Page, command: string) {
  return page.evaluate((name) => {
    const emit: unknown = Reflect.get(window, "__lcxEmit");
    if (typeof emit !== "function") throw new Error("the visual stub installs no __lcxEmit");
    emit("menu:command", name);
  }, command);
}

async function openEverySession(page: Page) {
  for (const title of SESSIONS) {
    const row = page.locator(".sidebar").getByText(title, { exact: true }).first();
    if (!(await row.isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
    await row.click();
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
  }
  // Settings adds one more tab, the way a working window collects them.
  await emitMenuCommand(page, "settings");
  await page.waitForTimeout(100);
}
/** Longest contiguous run of draggable pixels on the title row's centre line, right of the tab strip. */
function longestDragRun(page: Page) {
  return page.evaluate(() => {
    const row = document.querySelector<HTMLElement>(".lc-window > .toolbar")!;
    const box = row.getBoundingClientRect();
    const strip = row.querySelector<HTMLElement>(".tabstrip")!.getBoundingClientRect();
    const y = box.top + box.height / 2;
    let best = 0;
    let run = 0;
    for (let x = Math.ceil(strip.right); x < box.right; x += 1) {
      const target = document.elementFromPoint(x, y);
      const drag = target instanceof HTMLElement && getComputedStyle(target).getPropertyValue("--wails-draggable").trim() === "drag";
      run = drag ? run + 1 : 0;
      best = Math.max(best, run);
    }
    return best;
  });
}

/** The title row's height and how far each visible control's centre is from the row's centre. */
function centreOffsets(page: Page) {
  return page.evaluate(() => {
    const row = document.querySelector<HTMLElement>(".lc-window > .toolbar")!.getBoundingClientRect();
    const centre = row.top + row.height / 2;
    const controls = [...document.querySelectorAll<HTMLElement>(".lc-window > .toolbar button, .lc-window > .toolbar [role='tab']")]
      .map((element) => element.getBoundingClientRect())
      .filter((rect) => rect.width > 0 && rect.height > 0);
    return { height: row.height, offsets: controls.map((rect) => Math.abs(rect.top + rect.height / 2 - centre)), heights: controls.map((rect) => rect.height) };
  });
}

for (const width of [1440, 1180, 820, 560]) {
  test(`@${width}: with every tab open the title row keeps a window drag zone`, async ({ page }) => {
    await open(page, width);
    await openEverySession(page);
    const tabs = await page.locator('[role="tab"]').count();
    expect(tabs).toBeGreaterThanOrEqual(5);
    const minimum = width >= 880 ? 96 : 48;
    const run = await longestDragRun(page);
    expect(run, `longest draggable run right of the tab strip with ${tabs} tabs`).toBeGreaterThanOrEqual(minimum);

    const { height, offsets, heights } = await centreOffsets(page);
    expect(height).toBe(40);
    expect(Math.max(...offsets), "every title-row control on the row's centre line").toBeLessThanOrEqual(0.5);
    expect(new Set(heights), "every title-row control 28px tall").toEqual(new Set([28]));
  });
}

test("with the sidebar docked the tabs start over the main pane; collapsed they follow Back and Forward", async ({ page }) => {
  await open(page, 1440);
  const leftEdges = () => page.evaluate(() => {
    const left = (selector: string) => document.querySelector<HTMLElement>(selector)!.getBoundingClientRect();
    return { tab: left('[role="tab"]').left, pane: left(".main-pane").left, nav: left(".toolbar-nav").right };
  });
  const docked = await leftEdges();
  expect(Math.abs(docked.tab - docked.pane), "first tab over the pane's left edge").toBeLessThanOrEqual(1);
  await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await expect(page.locator(".lc-window")).toHaveClass(/no-sidebar/);
  await page.waitForTimeout(100);
  const collapsed = await leftEdges();
  expect(collapsed.tab - collapsed.nav, "first tab right after Forward").toBeLessThanOrEqual(8);
  expect(collapsed.tab).toBeLessThan(docked.tab);
});
