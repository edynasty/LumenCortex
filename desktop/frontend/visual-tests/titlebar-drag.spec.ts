/**
 * The title row must always keep a place to grab the window. Wails starts a native window drag on a
 * mousedown whose target computes `--wails-draggable: drag`; this samples the row's centre line the
 * way a pointer would (elementFromPoint) with every tab open, and measures the longest run of
 * draggable pixels to the right of the tab strip: the reserved drag zone, which must hold whatever
 * the sidebar does (the lead's own empty space exists only while the sidebar is docked). The thin
 * bands above and below the 28px controls are draggable too, but too thin to count as a place to grab.
 * The row's geometry (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-01, LC-D02) is checked here too:
 * every control on one centre line, and the workspace's row (Back, Forward, then the tabs) starting
 * over the main pane while the sidebar is docked, at any sidebar width.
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

async function openSession(page: Page, title: string) {
  const row = page.locator(".sidebar .side-row.is-thread", { hasText: title }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await row.click();
  await expect(page.locator('.lc-window > .toolbar [role="tab"][aria-selected="true"]')).toContainText(title);
  // A closing drawer keeps its rows mounted during exit. Wait before the next visibility check.
  await expect(page.locator(".drawer.drawer-start")).toBeHidden();
}

async function openEverySession(page: Page) {
  for (const title of SESSIONS) await openSession(page, title);
  // Settings adds one more tab, the way a working window collects them.
  await emitMenuCommand(page, "settings");
  await page.waitForTimeout(100);
}
/** Longest contiguous run of draggable pixels on the title row's centre line, right of `from` (the tab strip by default). */
function longestDragRun(page: Page, from = ".tabstrip") {
  return page.evaluate((selector) => {
    const row = document.querySelector<HTMLElement>(".lc-window > .toolbar")!;
    const box = row.getBoundingClientRect();
    const strip = row.querySelector<HTMLElement>(selector)!.getBoundingClientRect();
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
  }, from);
}

/**
 * The title row's height, how far each visible control's centre is from the row's centre, and the
 * heights of the row's own controls. The workspace switch is one control, its 28pt groove; the 24pt
 * segments inside it count for the centre line only.
 */
function centreOffsets(page: Page) {
  return page.evaluate(() => {
    const toolbar = ".lc-window > .toolbar";
    const row = document.querySelector<HTMLElement>(toolbar)!.getBoundingClientRect();
    const centre = row.top + row.height / 2;
    const visible = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)]
      .map((element) => element.getBoundingClientRect())
      .filter((rect) => rect.width > 0 && rect.height > 0);
    const controls = visible(`${toolbar} button:not([role='radio']), ${toolbar} [role='tab'], ${toolbar} [role='radiogroup']`);
    const all = [...controls, ...visible(`${toolbar} [role='radio']`)];
    return { height: row.height, offsets: all.map((rect) => Math.abs(rect.top + rect.height / 2 - centre)), heights: controls.map((rect) => rect.height) };
  });
}

/**
 * The row with whatever tab is active: the drag zone, one centre line, 28px controls, tabs that
 * shrink before the list scrolls, and the active tab whole with its icon and close glyph clear of the
 * fade at an edge that has more tabs beyond it.
 */
async function expectRow(page: Page, width: number, state: string) {
  const tabs = await page.locator('[role="tab"]').count();
  expect(tabs).toBeGreaterThanOrEqual(5);
  const minimum = width >= 880 ? 96 : 48;
  const run = await longestDragRun(page);
  expect(run, `${state}: longest draggable run right of the tab strip with ${tabs} tabs`).toBeGreaterThanOrEqual(minimum);

  const { height, offsets, heights } = await centreOffsets(page);
  expect(height).toBe(40);
  expect(Math.max(...offsets), `${state}: every title-row control on the row's centre line`).toBeLessThanOrEqual(0.5);
  expect(new Set(heights), `${state}: every title-row control 28px tall`).toEqual(new Set([28]));

  const strip = await page.evaluate(() => {
    const list = document.querySelector<HTMLElement>(".tabstrip-list")!;
    const style = getComputedStyle(list);
    const minimum = parseFloat(style.getPropertyValue("--tab-min-w"));
    const fade = parseFloat(style.getPropertyValue("--tab-fade"));
    const wide = [...list.querySelectorAll<HTMLElement>(".tab:not(.is-pinned):not(.is-active)")]
      .map((tab) => tab.getBoundingClientRect().width)
      .filter((w) => w > minimum + 0.5);
    const box = list.getBoundingClientRect();
    const active = list.querySelector<HTMLElement>(".tab.is-active")!;
    const tab = active.getBoundingClientRect();
    const icon = active.querySelector<HTMLElement>(".tab-icon")!.getBoundingClientRect();
    const end = active.querySelector<SVGElement>(".tab-close svg, .tab-pin")?.getBoundingClientRect() ?? tab;
    return {
      scrolls: list.scrollWidth > list.clientWidth + 1, minimum, wide,
      list: [box.left, box.right], tab: [tab.left, tab.right],
      startClear: !list.classList.contains("is-clipped-start") || icon.left >= box.left + fade - 0.5,
      endClear: !list.classList.contains("is-clipped-end") || end.right <= box.right - fade + 0.5,
    };
  });
  // Tabs shrink before the list scrolls: once it scrolls, no inactive tab is still above the minimum
  // (the active one may keep a little more of its title).
  if (strip.scrolls) expect(strip.wide, `${state}: inactive tabs wider than ${strip.minimum}px while the list scrolls`).toEqual([]);
  // However narrow the window, the active tab is shown whole, and the fade never covers its icon or close glyph.
  expect(strip.tab[0], `${state}: active tab ${strip.tab} inside the list ${strip.list}`).toBeGreaterThanOrEqual(strip.list[0] - 0.5);
  expect(strip.tab[1], `${state}: active tab ${strip.tab} inside the list ${strip.list}`).toBeLessThanOrEqual(strip.list[1] + 0.5);
  expect({ start: strip.startClear, end: strip.endClear }, `${state}: active tab's glyphs clear of the edge fade`).toEqual({ start: true, end: true });
}

for (const width of [1440, 1180, 820, 560]) {
  test(`@${width}: with every tab open the title row keeps a window drag zone and shows the active tab whole`, async ({ page }) => {
    await open(page, width);
    await openEverySession(page);
    await expectRow(page, width, "settings active");
    // A thread in the middle of the list: a thread tab brings the most title-row controls with it.
    await openSession(page, "Upgrade SQLite driver");
    await expectRow(page, width, "thread active");
  });
}

test("in a compact window the terminal and activity-panel toggles fold into More, and still toggle", async ({ page }) => {
  await open(page, 560);
  const row = page.locator(".lc-window > .toolbar");
  await expect(row.getByRole("button", { name: /^Terminal/ })).toHaveCount(0);
  await row.getByRole("button", { name: "More" }).click();
  const terminal = page.getByRole("menuitemcheckbox", { name: /Terminal/ });
  await expect(terminal).toHaveAttribute("aria-checked", "false");
  await terminal.click();
  await expect(page.locator(".bottom-dock")).toBeVisible();
  await row.getByRole("button", { name: "More" }).click();
  await expect(page.getByRole("menuitemcheckbox", { name: /Terminal/ })).toHaveAttribute("aria-checked", "true");
  await page.keyboard.press("Escape");
  // Wider than compact, the toggles are buttons again and the menu is gone.
  await page.setViewportSize({ width: 820, height: 900 });
  await expect(row.getByRole("button", { name: /^Terminal/ })).toHaveAttribute("aria-pressed", "true");
  await expect(row.getByRole("button", { name: "More" })).toHaveCount(0);
});

test("with the sidebar docked Back and Forward start over the main pane and the tabs follow; collapsed they follow the lead", async ({ page }) => {
  await open(page, 1440);
  const edges = () => page.evaluate(() => {
    const rect = (selector: string) => document.querySelector<HTMLElement>(selector)!.getBoundingClientRect();
    const nav = rect(".toolbar-nav");
    return { nav: nav.left, navEnd: nav.right, tab: rect('[role="tab"]').left, pane: rect(".main-pane").left, lead: rect(".toolbar-lead").right };
  });
  const docked = await edges();
  expect(Math.abs(docked.nav - docked.pane), "Back over the pane's left edge").toBeLessThanOrEqual(1);
  expect(docked.tab - docked.navEnd, "first tab right after Forward").toBeLessThanOrEqual(8);

  // The narrowest docked sidebar still leaves the lead (toggle and workspace switch) room.
  await page.getByRole("separator", { name: "Resize sidebar" }).focus();
  await page.keyboard.press("Shift+ArrowLeft");
  await page.waitForTimeout(100);
  const narrow = await edges();
  expect(narrow.pane).toBeLessThan(docked.pane);
  expect(Math.abs(narrow.nav - narrow.pane), "Back over the pane's left edge beside the narrowest sidebar").toBeLessThanOrEqual(1);

  await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await expect(page.locator(".lc-window")).toHaveClass(/no-sidebar/);
  await page.waitForTimeout(100);
  const collapsed = await edges();
  expect(Math.abs(collapsed.nav - collapsed.lead), "Back right after the lead").toBeLessThanOrEqual(1);
  expect(collapsed.tab - collapsed.navEnd, "first tab right after Forward").toBeLessThanOrEqual(8);
  expect(collapsed.nav, "collapsed, the lead is only as wide as its controls").toBeLessThan(docked.nav);
});

for (const width of [1440, 820, 560]) {
  test(`@${width}: with the IDE in front the title row keeps a drag zone beside the command center, on one centre line`, async ({ page }) => {
    await open(page, width);
    await page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^IDE/ }).click();
    await expect(page.getByRole("button", { name: /^Go to File/ })).toBeVisible();
    await expect(page.locator(".lc-window > .toolbar .tabstrip")).toHaveCount(0);
    const run = await longestDragRun(page, ".toolbar-lead");
    expect(run, "longest draggable run right of the lead").toBeGreaterThanOrEqual(width >= 880 ? 96 : 48);

    const { height, offsets, heights } = await centreOffsets(page);
    expect(height).toBe(40);
    expect(Math.max(...offsets), "every title-row control on the row's centre line").toBeLessThanOrEqual(0.5);
    expect(new Set(heights), "every title-row control 28px tall").toEqual(new Set([28]));
  });
}
