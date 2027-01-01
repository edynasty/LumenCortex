/**
 * Module 1 S4 in real layout (docs/desktop-2.0/module-1-shell/DESIGN.md §8): the command palette with
 * Go to File, the F6 region cycle, Reset Layout, the All Tabs filter and the close-time width lock.
 * jsdom has no layout, so the geometry (the next × under a still pointer, a scrolled strip that does
 * not shift, the region order on screen) is checked here. Captures go to test-results/shell-s4.
 */
import { mkdirSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";

const SHOTS = "test-results/shell-s4";
const SESSIONS = ["Provider settings refactor", "Provider settings in tasks", "Upgrade SQLite driver", "Session tags migration", "Improve review diff rendering", "Migration notes"];

async function open(page: Page, width: number, query = "") {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=en&chrome=mac-inset&${query}`);
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150);
}

async function openSession(page: Page, title: string) {
  const row = page.locator(".sidebar .side-row.is-thread", { hasText: title }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await row.click();
  await expect(page.locator('.lc-window > .toolbar [role="tab"][aria-selected="true"]')).toContainText(title);
  // A closing drawer keeps its rows mounted during exit. Wait before the next visibility check.
  await expect(page.locator(".drawer.drawer-start")).toBeHidden();
}

const palette = (page: Page, name: string | RegExp = "Command palette") => page.getByRole("dialog", { name });
const groupRows = (page: Page, group: string) =>
  palette(page).getByRole("group", { name: group }).getByRole("option").evaluateAll((rows) => rows.map((row) => row.querySelector(".palette-label")?.textContent ?? ""));

/** The tab whose close glyph is under (x, y), or null. */
function closeGlyphAt(page: Page, x: number, y: number) {
  return page.evaluate(([px, py]) => {
    const glyph = document.elementFromPoint(px, py)?.closest(".tab-close");
    return glyph ? glyph.closest('[role="tab"]')!.id : null;
  }, [x, y] as const);
}

function stripState(page: Page) {
  return page.evaluate(() => {
    const list = document.querySelector<HTMLElement>(".lc-window > .toolbar .tabstrip-list")!;
    const plus = document.querySelector<HTMLElement>(".lc-window > .toolbar .tabstrip-new, .lc-window > .toolbar .tabstrip > .icon-btn")!;
    return {
      tabs: list.querySelectorAll('[role="tab"]').length,
      inline: Array.from(list.querySelectorAll<HTMLElement>('[role="tab"]')).filter((tab) => tab.style.width !== "").length + (list.style.width ? 1 : 0),
      locked: list.classList.contains("is-width-locked"),
      scrollLeft: list.scrollLeft,
      overflow: list.scrollWidth - list.clientWidth,
      plusX: plus.getBoundingClientRect().left,
    };
  });
}

test.describe("command palette (DESIGN §8.2)", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`${theme}: opens on recently used and commands, with the prefixes at the foot`, async ({ page }) => {
      await open(page, 1440, `theme=${theme}`);
      await page.keyboard.press("ControlOrMeta+k");
      await expect(palette(page)).toBeVisible();
      await page.keyboard.type("toggle sidebar");
      await page.keyboard.press("Enter");
      await expect(palette(page)).toBeHidden();
      await page.keyboard.press("ControlOrMeta+k");
      expect(await groupRows(page, "Recently used")).toEqual(["Toggle sidebar"]);
      await expect(palette(page).locator(".palette-hints")).toContainText("/");
      mkdirSync(SHOTS, { recursive: true });
      await page.screenshot({ path: `${SHOTS}/palette-empty-${theme}.png` });

      // A Chinese query in the English interface finds the command and the setting by their other title.
      await page.keyboard.type("布局");
      expect(await groupRows(page, "Commands")).toContain("Reset Layout");
      await page.keyboard.press("ControlOrMeta+a");
      await page.keyboard.type("language");
      await expect(palette(page).getByRole("group", { name: "Settings" }).getByRole("option", { name: /^Language/ })).toContainText("General");
      await page.screenshot({ path: `${SHOTS}/palette-query-${theme}.png` });
    });
  }

  test("a setting row opens Settings on its pane and puts the focus on it", async ({ page }) => {
    await open(page, 1440);
    await page.keyboard.press("ControlOrMeta+k");
    await page.keyboard.type("language");
    await palette(page).getByRole("group", { name: "Settings" }).getByRole("option", { name: /^Language/ }).click();
    const settings = page.getByRole("region", { name: "Settings" });
    await expect(settings).toBeVisible();
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Settings");
    await expect.poll(() => page.evaluate(() => document.activeElement?.closest("[data-setting-id], [id]")?.textContent ?? "")).toMatch(/Language/);
  });

  test("Go to File: ⌘P searches files with no prefix, `>` turns it into commands, ⌘K over it does the same", async ({ page }) => {
    await open(page, 1440);
    await page.keyboard.press("ControlOrMeta+p");
    const files = palette(page, "Go to File");
    await expect(files).toBeVisible();
    await page.keyboard.type("worktree");
    await expect(files.getByRole("option", { name: /worktree\.go/ })).toBeVisible();
    mkdirSync(SHOTS, { recursive: true });
    await page.screenshot({ path: `${SHOTS}/go-to-file-light.png` });
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type(">");
    await expect(palette(page)).toBeVisible();
    await page.keyboard.press("Escape");
    await page.keyboard.press("ControlOrMeta+p");
    await expect(files).toBeVisible();
    await page.keyboard.press("ControlOrMeta+k");
    await expect(palette(page)).toBeVisible();
    await expect(files).toHaveCount(0);
  });
});

test.describe("All Tabs (DESIGN §8.5)", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`${theme} @820: filters by title, Enter activates, Escape gives the focus back`, async ({ page }) => {
      await open(page, 820, `theme=${theme}`);
      for (const title of SESSIONS) await openSession(page, title);
      const button = page.getByRole("button", { name: "All tabs" });
      await button.click();
      const popover = page.getByRole("dialog", { name: "All tabs" });
      await expect(popover.getByRole("combobox", { name: "Filter tabs" })).toBeFocused();
      mkdirSync(SHOTS, { recursive: true });
      await page.screenshot({ path: `${SHOTS}/all-tabs-${theme}-820.png` });
      await page.keyboard.type("sqlite");
      await expect(popover.getByRole("option")).toHaveCount(1);
      await page.screenshot({ path: `${SHOTS}/all-tabs-filtered-${theme}-820.png` });
      await page.keyboard.press("Enter");
      await expect(popover).toBeHidden();
      await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Upgrade SQLite driver");
      await expect(page.locator('[role="tab"][aria-selected="true"]')).toBeFocused();
      await button.click();
      await page.keyboard.press("Escape");
      await expect(button).toBeFocused();
    });
  }
});

test.describe("close-time width lock (DESIGN §8.6)", () => {
  /**
   * Opens `sessions`, rests the pointer on the × of `target` and closes `closes` tabs without moving it.
   * `atEnd` scrolls the strip to its end first: the case where a shrinking strip would clamp the scroll.
   */
  async function closeInARow(page: Page, width: number, sessions: string[], target: string, closes: number, atEnd = false) {
    await open(page, width);
    for (const title of sessions) await openSession(page, title);
    if (atEnd) {
      await page.evaluate(() => {
        const list = document.querySelector<HTMLElement>(".lc-window > .toolbar .tabstrip-list")!;
        list.scrollLeft = list.scrollWidth;
      });
    }
    const first = page.locator('[role="tab"]', { hasText: target });
    if (!atEnd) await first.scrollIntoViewIfNeeded();
    await first.hover();
    const box = (await first.locator(".tab-close").boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    const before = await stripState(page);
    for (let n = 0; n < closes; n += 1) {
      const under = await closeGlyphAt(page, x, y);
      expect(under, `close ${n + 1}: a × under the pointer`).not.toBeNull();
      await page.mouse.click(x, y);
      await expect.poll(async () => (await stripState(page)).tabs).toBe(before.tabs - n - 1);
      const after = await stripState(page);
      expect(after.plusX, `close ${n + 1}: the + stays put`).toBeCloseTo(before.plusX, 0);
      expect(after.scrollLeft, `close ${n + 1}: a scrolled strip does not shift`).toBeCloseTo(before.scrollLeft, 0);
      expect(after.locked).toBe(true);
      const next = await closeGlyphAt(page, x, y);
      expect(next, `close ${n + 1}: the next tab's × came under the pointer`).not.toBeNull();
      expect(next).not.toBe(under);
    }
    // Leaving the strip lets go: no inline widths, no spacer.
    await page.mouse.move(x, 500);
    await expect.poll(async () => (await stripState(page)).inline).toBe(0);
    expect((await stripState(page)).locked).toBe(false);
    return before;
  }

  test("@1440, tabs shrunk to fit: three closes at one pointer position", async ({ page }) => {
    const before = await closeInARow(page, 1440, SESSIONS.slice(0, 5), SESSIONS[1], 3);
    expect(before.overflow).toBeLessThanOrEqual(0);
  });

  test("@820, a scrolled strip: closes near the start keep the scroll position", async ({ page }) => {
    const before = await closeInARow(page, 820, SESSIONS, SESSIONS[1], 2);
    expect(before.overflow).toBeGreaterThan(0);
  });

  test("@820, scrolled to the end: a close does not clamp the scroll and shift the tabs", async ({ page }) => {
    const before = await closeInARow(page, 820, SESSIONS, SESSIONS[4], 1, true);
    expect(before.scrollLeft).toBeGreaterThan(0);
    expect(before.scrollLeft).toBeCloseTo(before.overflow, 0);
  });
});

test.describe("F6 region cycle (DESIGN §8.3)", () => {
  test("F6 and ⇧F6 move through the regions on screen in DOM order, and come back to where focus was", async ({ page }) => {
    await open(page, 1440);
    await openSession(page, SESSIONS[0]);
    const regions = await page.evaluate(() =>
      Array.from(document.querySelectorAll<HTMLElement>("[data-region]"))
        .filter((element) => !element.closest('[hidden], [inert], [aria-hidden="true"]') && element.getBoundingClientRect().width > 0)
        .map((element) => element.dataset.region));
    expect(regions).toEqual(expect.arrayContaining(["titlebar", "sidebar", "main"]));
    const current = () => page.evaluate(() => document.activeElement?.closest<HTMLElement>("[data-region]")?.dataset.region ?? null);
    await page.getByRole("textbox").first().focus();
    const start = regions.indexOf((await current())!);
    expect(start).toBeGreaterThanOrEqual(0);
    for (let n = 1; n <= regions.length; n += 1) {
      await page.keyboard.press("F6");
      expect(await current()).toBe(regions[(start + n) % regions.length]);
    }
    await page.keyboard.press("Shift+F6");
    expect(await current()).toBe(regions[(start - 1 + regions.length) % regions.length]);
    // Back in the main pane, the composer has the focus again.
    await page.keyboard.press("F6");
    await expect(page.getByRole("textbox").first()).toBeFocused();
  });
});

test.describe("Reset Layout (DESIGN §8.4)", () => {
  test("puts the panes back to their defaults and leaves what is open open", async ({ page }) => {
    await open(page, 1440);
    await openSession(page, SESSIONS[0]);
    const handle = page.getByRole("separator", { name: "Resize sidebar" });
    await handle.focus();
    for (let n = 0; n < 6; n += 1) await page.keyboard.press("ArrowLeft");
    const sidebarWidth = () => page.locator(".sidebar-slot").evaluate((element) => Math.round(element.getBoundingClientRect().width));
    expect(await sidebarWidth()).toBeLessThan(288);
    await page.keyboard.press("ControlOrMeta+j");
    const panel = page.locator(".bottom-dock");
    await expect(panel).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Terminal input" })).toBeFocused();
    // The conversation's composer, not the first text field on the page (the sidebar filter) (CP-F10).
    const composer = page.locator(".composer textarea").first();
    await composer.fill("draft kept across the reset");

    await page.keyboard.press("ControlOrMeta+k");
    await page.keyboard.type("reset layout");
    await page.keyboard.press("Enter");
    await expect.poll(sidebarWidth).toBe(288);
    await expect(panel).toBeVisible();
    await expect(composer).toHaveValue("draft kept across the reset");
  });
});
