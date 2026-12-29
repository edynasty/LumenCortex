/**
 * Width coverage (Owner brief §15: 560, 768, 1024, 1440 and a wide screen, both themes;
 * docs/desktop-2.0/IMPLEMENTATION_ROADMAP.md §2.1). Each width runs both workspaces in both themes over
 * the visual stub, in the state with the most columns: Agents with a running thread (and its inspector),
 * the IDE with a file open beside the Agent panel. What every width must keep: no page scroll; a 40px
 * title row with every control on one centre line and its drag zone; the columns side by side inside
 * the window without overlapping; the main pane no narrower than its minimum; the right-hand column
 * docked exactly from its threshold up. A screenshot of each state goes to test-results/responsive/.
 */
import { mkdirSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";

const WIDTHS = [560, 768, 1024, 1240, 1440, 1920, 2560] as const;
/**
 * AppShell's thresholds and minimums: the inspector docks from 1240, the IDE's Agent panel from 1024, the
 * sidebar from 880; the main pane keeps 460 in Agents and 400 in the IDE (the editors give way first, as
 * in VS Code). 1024 and 1240 are the worst cases: a column just docked beside the narrowest sidebar.
 */
const DOCK_MIN = { agents: 1240, ide: 1024 } as const;
const MAIN_MIN = { agents: 460, ide: 400 } as const;
const SIDEBAR_DOCK_MIN = 880;
const SHOTS = "test-results/responsive";

async function open(page: Page, width: number, theme: "light" | "dark") {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce", colorScheme: theme });
  await page.goto(`/visual.html?locale=en&chrome=mac-inset&theme=${theme}`);
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150);
}

/** A running thread with its activity panel asked for: the Agents state with the most columns. */
async function agentsThread(page: Page) {
  const row = page.locator(".sidebar .side-row.is-thread", { hasText: "Provider settings refactor" });
  if (!(await row.isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await row.click();
  await expect(page.locator('.lc-window > .toolbar [role="tab"][aria-selected="true"]')).toContainText("Provider settings refactor");
  // A sidebar drawer closes on its own once a thread is chosen (it stays mounted, hidden); the docked one stays.
  await expect(page.locator(".drawer.drawer-start")).toBeHidden();
  // The panel is closed until asked for; ⌘I asks. Below its threshold it opens as a drawer, closed again here.
  await page.keyboard.press("ControlOrMeta+i");
  if (page.viewportSize()!.width < DOCK_MIN.agents) {
    await expect(page.locator(".drawer.drawer-end")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator(".drawer:visible")).toHaveCount(0);
  }
}
/** A file open in the editor beside the Agent panel (open by default): the IDE state with the most columns. */
async function ideFile(page: Page) {
  await page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^IDE/ }).click();
  await page.keyboard.press("ControlOrMeta+p");
  const dialog = page.getByRole("dialog", { name: "Go to File" });
  await dialog.getByRole("combobox").fill("README");
  // Enter acts on the row the list shows, so wait for the search to answer first.
  await expect(dialog.getByRole("option", { name: /README\.md/ })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("tablist", { name: "Open editors" }).getByRole("tab", { name: /README\.md/ })).toBeVisible();
}

/** Where everything is, measured the way the eye sees it: bounding boxes of the visible regions. */
function measure(page: Page) {
  return page.evaluate(() => {
    const box = (element: Element | null) => {
      if (!(element instanceof HTMLElement)) return null;
      const rect = element.getBoundingClientRect();
      return rect.width > 0 && rect.height > 0 ? { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom, width: rect.width } : null;
    };
    const row = document.querySelector<HTMLElement>(".lc-window > .toolbar")!;
    const rowBox = row.getBoundingClientRect();
    const y = rowBox.top + rowBox.height / 2;
    const visible = (selector: string) => Array.from(row.querySelectorAll(selector)).map((el) => el.getBoundingClientRect()).filter((r) => r.width > 0 && r.height > 0);
    const controls = visible("button:not([role='radio']), [role='tab'], [role='radiogroup']");
    const centred = [...controls, ...visible("[role='radio']")];
    const from = (row.querySelector(".tabstrip") ?? row.querySelector(".toolbar-lead"))!.getBoundingClientRect();
    let drag = 0;
    let run = 0;
    for (let x = Math.ceil(from.right); x < rowBox.right; x += 1) {
      const target = document.elementFromPoint(x, y);
      run = target instanceof HTMLElement && getComputedStyle(target).getPropertyValue("--wails-draggable").trim() === "drag" ? run + 1 : 0;
      drag = Math.max(drag, run);
    }
    // Text cut off without an ellipsis inside the title row or the main pane's own chrome.
    const clipped = Array.from(document.querySelectorAll<HTMLElement>(".lc-window > .toolbar *, .page-bar *, .ide-tabs *, .ide-crumbs *"))
      .filter((el) => el.children.length === 0 && el.textContent?.trim() && el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).textOverflow !== "ellipsis" && getComputedStyle(el).overflow !== "visible")
      .map((el) => el.textContent!.trim().slice(0, 40));
    const main = document.querySelector(".main-pane");
    return {
      viewport: innerWidth,
      pageScroll: Math.max(document.documentElement.scrollWidth, document.body.scrollWidth),
      rowHeight: rowBox.height,
      centreOffset: Math.max(...centred.map((r) => Math.abs(r.top + r.height / 2 - y))),
      controlHeights: [...new Set(controls.map((r) => r.height))],
      drag,
      rail: box(document.querySelector(".window-body > .rail")),
      sidebar: box(document.querySelector(".sidebar-slot")),
      main: box(main),
      mainScroll: main instanceof HTMLElement ? { content: main.querySelector<HTMLElement>(".main-content")!.scrollWidth, width: main.querySelector<HTMLElement>(".main-content")!.clientWidth } : null,
      right: box(document.querySelector(".inspector-slot")),
      // A closed sidebar drawer keeps its contents, hidden; only an open drawer counts.
      drawers: document.querySelectorAll(".drawer:not([hidden])").length,
      clipped,
    };
  });
}

for (const workspace of ["agents", "ide"] as const) {
  for (const theme of ["light", "dark"] as const) {
    for (const width of WIDTHS) {
      test(`@${width} ${workspace} ${theme}: one row, columns side by side, the main pane at its minimum or wider`, async ({ page }) => {
        await open(page, width, theme);
        if (workspace === "agents") await agentsThread(page);
        else await ideFile(page);
        await page.waitForTimeout(150);
        const m = await measure(page);
        mkdirSync(SHOTS, { recursive: true });
        await page.screenshot({ path: `${SHOTS}/${workspace}-${width}-${theme}.png` });
        console.log(JSON.stringify({ workspace, theme, width, ...m }));

        expect(m.pageScroll, "no page-level horizontal scroll").toBeLessThanOrEqual(m.viewport);
        expect(m.rowHeight).toBe(40);
        expect(m.centreOffset, "every title-row control on the row's centre line").toBeLessThanOrEqual(0.5);
        expect(m.controlHeights, "every title-row control 28px tall").toEqual([28]);
        expect(m.drag, "the title row's drag zone").toBeGreaterThanOrEqual(width >= 880 ? 96 : 48);
        expect(m.drawers, "no drawer left open").toBe(0);
        expect(m.clipped, "no text cut off without an ellipsis in the window's chrome").toEqual([]);

        // The columns: rail, sidebar, main pane, right-hand column, left to right, inside the window.
        const columns = [m.rail, m.sidebar, m.main, m.right].filter((c): c is NonNullable<typeof c> => c !== null);
        for (const [a, b] of columns.slice(1).map((c, i) => [columns[i], c] as const)) expect(b.left, "columns do not overlap").toBeGreaterThanOrEqual(a.right - 0.5);
        expect(columns[0].left).toBeGreaterThanOrEqual(0);
        expect(columns[columns.length - 1].right).toBeLessThanOrEqual(width);
        expect(m.sidebar !== null, "sidebar docked from its threshold up").toBe(width >= SIDEBAR_DOCK_MIN);
        expect(m.right !== null, "right-hand column docked from its threshold up").toBe(width >= DOCK_MIN[workspace]);
        expect(m.main!.width, "the main pane keeps its minimum").toBeGreaterThanOrEqual(Math.min(MAIN_MIN[workspace], width - (m.rail?.width ?? 0) - 12));
        expect(m.mainScroll!.content, "the main pane's content fits its width").toBeLessThanOrEqual(m.mainScroll!.width + 1);
      });
    }
  }
}
