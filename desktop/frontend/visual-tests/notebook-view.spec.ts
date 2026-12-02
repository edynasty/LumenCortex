/**
 * A session tab's Notebook view (module-2-agents DESIGN §15, LC-D17) in the production App over the
 * in-memory Core (src/visual/app-stub.ts). FIXTURE DATA: the notebook "Load profile" with a Markdown
 * cell, two Python cells (one with an image and a warning) and a failed JavaScript cell; a cell edit
 * is kept with Core's compare-and-set version, everything else is a visual no-op. Execution is off
 * unless the page is opened with ?notebook=on, as a host without LCX_EVAL_ENABLED=1. The real Core
 * run of the same view is the packaged-app probe m2-a8.
 */
import { expect, test, type Page } from "@playwright/test";
import { platePath } from "./plates";

const THREAD = "Provider settings refactor";
const PLATES = "../docs/desktop-2.0/module-2-agents/screenshots";

async function openThread(page: Page, { execution, theme = "light" }: { execution: boolean; theme?: "light" | "dark" }) {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/visual.html?locale=en&theme=${theme}${execution ? "&notebook=on" : ""}`);
  await page.locator(".lc-window").waitFor();
  await page.locator(".sidebar").getByText(THREAD, { exact: true }).first().click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(THREAD);
}

const views = (page: Page) => page.getByRole("radiogroup", { name: "Thread view" });
const notebook = (page: Page) => page.locator(".notebook-view");
const cellEditor = (page: Page, index: number) => notebook(page).locator(".nb-cell").nth(index).locator("textarea");

async function openNotebook(page: Page) {
  await views(page).getByRole("radio", { name: "Notebook" }).click();
  await expect(notebook(page).locator(".nb-cell")).toHaveCount(4);
}

test("without execution the tab has no Notebook view and the palette offers none", async ({ page }) => {
  await openThread(page, { execution: false });
  await expect(views(page).getByRole("radio")).toHaveText(["Conversation", "Changes", "Timeline"]);
  await page.keyboard.press("ControlOrMeta+k");
  await page.keyboard.type("Notebook");
  await expect(page.getByRole("option", { name: /Show Notebook/ })).toHaveCount(0);
});

test("with execution the Notebook is a view of the tab: a palette command and a step of its history", async ({ page }) => {
  await openThread(page, { execution: true });
  await page.keyboard.press("ControlOrMeta+k");
  await page.keyboard.type("Show Notebook");
  await page.getByRole("option", { name: /Show Notebook/ }).click();
  await expect(views(page).getByRole("radio", { name: "Notebook" })).toHaveAttribute("aria-checked", "true");
  await expect(notebook(page)).toContainText("Load profile");
  // The image output keeps its own size (64 px), not the cell's width.
  await expect.poll(() => notebook(page).locator(".nb-output-image").evaluate((img) => Math.round(img.getBoundingClientRect().width))).toBe(64);
  await page.keyboard.press("ControlOrMeta+[");
  await expect(views(page).getByRole("radio", { name: "Conversation" })).toHaveAttribute("aria-checked", "true");
  await expect(notebook(page)).toHaveCount(0);
});

test("unsaved cell text survives leaving the view by keyboard and is not written", async ({ page }) => {
  await openThread(page, { execution: true, theme: "dark" });
  await openNotebook(page);
  const editor = cellEditor(page, 1);
  await editor.click();
  await page.keyboard.press("ControlOrMeta+End");
  await page.keyboard.type("\n# not saved yet");
  // ⌘[ leaves without a blur, so nothing is saved; the view comes back with the text and says so.
  await page.keyboard.press("ControlOrMeta+[");
  await expect(notebook(page)).toHaveCount(0);
  await page.keyboard.press("ControlOrMeta+]");
  await expect(cellEditor(page, 1)).toHaveValue(/# not saved yet$/);
  await expect(notebook(page).locator(".nb-cell").nth(1)).toContainText("Unsaved");
  const writes = await page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.filter((call) => call === "UpdateExecutionCell"));
  expect(writes).toEqual([]);
});

test("a saved edit is Core's: back on the view the cell shows it without an Unsaved mark", async ({ page }) => {
  await openThread(page, { execution: true });
  await openNotebook(page);
  const editor = cellEditor(page, 2);
  await editor.fill("chart(rows, bins=20)");
  // Leaving with the mouse blurs the cell, which saves it with the version it read.
  await views(page).getByRole("radio", { name: "Timeline" }).click();
  await expect(notebook(page)).toHaveCount(0);
  await openNotebook(page);
  await expect(cellEditor(page, 2)).toHaveValue("chart(rows, bins=20)");
  await expect(notebook(page).locator(".nb-cell").nth(2)).not.toContainText("Unsaved");
  await expect(notebook(page)).toContainText("v8");
});

// DESIGN §15.4 names two keyboard ways out, ⌘[ and the command palette, and says neither saves: the
// focus stays in the cell. The palette takes the focus into its own field, so the cell blurs - and the
// blur saves. This is what the view does today, so a later change to the claim has evidence either way.
test("leaving through the command palette blurs the cell, which saves its text", async ({ page }) => {
  await openThread(page, { execution: true });
  await openNotebook(page);
  const editor = cellEditor(page, 1);
  await editor.click();
  await page.keyboard.press("ControlOrMeta+End");
  await page.keyboard.type("\n# left through the palette");
  await expect(notebook(page).locator(".nb-cell").nth(1)).toContainText("Unsaved");
  await page.keyboard.press("ControlOrMeta+k");
  await page.keyboard.type("Show Conversation");
  await page.getByRole("option", { name: /Show Conversation/ }).click();
  await expect(notebook(page)).toHaveCount(0);
  const writes = await page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.filter((call) => call === "UpdateExecutionCell"));
  expect(writes).toEqual(["UpdateExecutionCell"]);
});

// A tab left on the Notebook while Core's execution runtimes are off shows the conversation (DESIGN
// §15.1). It must keep its position - so the Notebook comes back when execution is on - and the page in
// front must be a conversation in every way: the inspector's toggle and ⌘I are its, not only the
// content's.
test("a tab left on the Notebook shows the conversation while execution is off, and keeps its position", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await openThread(page, { execution: true });
  await openNotebook(page);
  // The workbench saves the tab's position after its debounce.
  await page.waitForTimeout(900);
  // The next process opens the same project without LCX_EVAL_ENABLED=1.
  await page.goto("/visual.html?locale=en&theme=light&tabs=keep");
  await expect(page.locator(".lc-window")).toBeVisible();
  await expect(views(page).getByRole("radio", { name: "Conversation" })).toHaveAttribute("aria-checked", "true");
  await expect(notebook(page)).toHaveCount(0);
  // The position is untouched: the saved tab still says notebook.
  const saved = await page.evaluate(() => localStorage.getItem(Object.keys(localStorage).find((key) => key.startsWith("lcx-workbench:v2:"))!));
  expect(saved).toContain('"view":"notebook"');
  // The conversation in front has its inspector: the toggle, as on any other conversation.
  await expect(page.getByRole("button", { name: /Activity panel/ })).toHaveCount(1);
});

for (const theme of ["light", "dark"] as const) {
  test(`plate: the Notebook view at 1440 (${theme})`, async ({ page }) => {
    // The side bar shows relative times; a fixed clock keeps the plate the same from day to day.
    await page.clock.setFixedTime(new Date("2026-11-28T10:00:00Z"));
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openThread(page, { execution: true, theme });
    await openNotebook(page);
    await page.mouse.move(0, 0);
    await page.screenshot({ path: platePath(`${PLATES}/notebook-view-1440-${theme}.png`) });
  });
}

test("plate: the Notebook view at 560 (dark)", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-28T10:00:00Z"));
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openThread(page, { execution: true, theme: "dark" });
  await openNotebook(page);
  await page.setViewportSize({ width: 560, height: 900 });
  // Narrow: the view switch is icons only, the toolbar's actions drop their words, nothing scrolls sideways.
  await expect(views(page).getByRole("radio", { name: "Notebook" })).toHaveText("");
  await expect.poll(() => notebook(page).evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
  await page.mouse.move(0, 0);
  await page.screenshot({ path: platePath(`${PLATES}/notebook-view-560-dark.png`) });
});
