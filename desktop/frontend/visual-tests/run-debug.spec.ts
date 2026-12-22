/**
 * Run and Debug (docs/desktop-2.0/module-4-debug/DESIGN.md §3, slice D4-2a): the IDE side bar's
 * program debugger, hosted by a conversation. Runs the real App over the in-memory Core in
 * src/visual/app-stub.ts; ?debug=paused adds src/visual/debug-fixture.ts, a program paused at a
 * breakpoint (FIXTURE DATA: layout only, launching and stepping still fail there).
 */
import { expect, test, type Page } from "@playwright/test";
import { platePath } from "./plates";

async function open(page: Page, query = "", width = 1440) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=en${query}`);
  await page.locator(".lc-window").waitFor();
  await page.keyboard.press("Control+Meta+2");
  await expect(page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^IDE\b/ })).toHaveAttribute("aria-checked", "true");
}

const view = (page: Page) => page.locator(".rd-view");
const calls = (page: Page) => page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.splice(0));

test("⇧⌘D opens Run and Debug; without a configured debugger it says so and asks Core for no debug state", async ({ page }) => {
  await open(page);
  await calls(page);
  await page.keyboard.press("Shift+Meta+D");
  await expect(page.getByRole("button", { name: /^Run and Debug/ })).toHaveAttribute("aria-current", "page");
  await expect(view(page).getByRole("heading", { level: 3 })).toBeVisible();
  await expect(view(page).getByRole("button", { name: "Open Settings" })).toBeVisible();
  expect(await calls(page)).not.toContain("GetProgramDebugState");
});

// DESIGN §3.2: the host is the Agent panel's conversation; with none chosen nothing is created by itself.
test("the host follows the Agent panel's conversation", async ({ page }) => {
  await open(page, "&debug=paused");
  await page.keyboard.press("Shift+Meta+D");
  await expect(view(page).getByRole("heading", { name: "No conversation to debug in" })).toBeVisible();
  await page.locator(".agent-panel").getByText("Provider settings refactor").click();
  await expect(view(page).getByRole("button", { name: "Provider settings refactor", exact: true })).toBeVisible();
  await expect(view(page).getByRole("status")).toContainText("Paused · breakpoint");
  await expect(view(page).getByRole("status")).toContainText("Controlled by you");
});

test("a paused program: the top frame is selected, frames outside the checkout are greyed, values stay readable", async ({ page }) => {
  await open(page, "&debug=paused");
  await page.keyboard.press("Shift+Meta+D");
  await page.locator(".agent-panel").getByText("Provider settings refactor").click();
  const stack = view(page).locator(".rd-section").filter({ has: page.getByRole("button", { name: /^Call Stack/ }) });
  await expect(stack.locator(".rd-frame.is-selected")).toContainText("runtime.go:34");
  await expect(stack.locator(".rd-frame.is-outside")).toContainText("asm_arm64.s:1700");

  const variables = view(page).getByRole("tree", { name: "Variables" });
  const path = variables.getByRole("button", { name: /^path/ });
  await expect(path).toBeEnabled();
  await expect(path).toHaveAttribute("title", /= "\/Users\/demo\/Projects\/payments-api"$/);
  // An expandable value opens its children in place.
  await variables.getByRole("button", { name: /^engine/ }).click();
  await expect(variables.getByRole("button", { name: /^sessions:\s*6$/ })).toBeVisible();
  // The side bar never scrolls sideways, at its narrowest width too - with the Launch form open, whose
  // debugger select carries lldb-dap's long version (M4-L17: the packaged app scrolled 28 px).
  await view(page).getByRole("button", { name: /^Launch/ }).click();
  await expect(view(page).locator(".rd-launch .desktop-select-trigger")).toContainText("lldb-dap: LLVM");
  const overflow = await view(page).locator(".rd-body").evaluate((element) => element.scrollWidth - element.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
});

// AC-D-09's dialog in layout: three choices, cancel keeps the session.
test("Stop asks how: terminate, detach or cancel", async ({ page }) => {
  await open(page, "&debug=paused");
  await page.keyboard.press("Shift+Meta+D");
  await page.locator(".agent-panel").getByText("Provider settings refactor").click();
  await view(page).getByRole("button", { name: /^Stop/ }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: /Terminate/ })).toBeVisible();
  await expect(dialog.getByRole("button", { name: /Detach/ })).toBeVisible();
  await calls(page);
  await dialog.locator(".btn").getByText("Cancel", { exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(await calls(page)).not.toContain("StopProgramDebug");
  await expect(view(page).getByRole("status")).toContainText("Paused · breakpoint");
});

for (const theme of ["light", "dark"] as const) {
  test(`plate: paused at 1024 (${theme})`, async ({ page }) => {
    await open(page, `&debug=paused&theme=${theme}`, 1024);
    await page.keyboard.press("Shift+Meta+D");
    await page.locator(".agent-panel").getByText("Provider settings refactor").click();
    await expect(view(page).locator(".rd-frame.is-selected")).toBeVisible();
    // A frame's file:line is never cut at this width; the function name gives way instead.
    const cut = await view(page).locator(".rd-frame-where").evaluateAll((items) => items.filter((item) => item.scrollWidth > item.clientWidth).map((item) => item.textContent));
    expect(cut).toEqual([]);
    // The stop opened its file (D4-2b): the plate waits for the paused line, not the editor's loading state.
    await expect(page.locator(".ide-editor-area .code-view-host .lc-frame-line.is-top")).toHaveCount(1);
    await settled(page);
    await page.screenshot({ path: platePath(`../docs/desktop-2.0/module-4-debug/screenshots/d4-2a-paused-1024-${theme}.png`) });
  });
}

// D4-2b (DESIGN §3.9–§3.11): the paused line in the editor, the gutter, the debug toolbar, the keys.
const code = (page: Page) => page.locator(".ide-editor-area .code-view-host");
const lineNumber = (page: Page, line: number) => code(page).locator(".line-numbers", { hasText: new RegExp(`^${line}$`) });
const breakpoints = (page: Page) => view(page).locator(".rd-section").filter({ has: page.getByRole("button", { name: /^Breakpoints/ }) });

/**
 * A plate waits for the editor to settle. VS Code tokenizes in a worker, so a file's first paint is
 * one colour (the default token, mtk1) for a frame or two before its tokens arrive; revealing the
 * paused line scrolls, which shows the scrollbar for a moment before it fades out over 800 ms; and
 * the overview ruler (a canvas at the editor's right edge) paints its marks a little later, so the
 * plate waits until two reads of that canvas 400 ms apart agree (at most 5 s).
 */
async function settled(page: Page) {
  // A token span with a colour class other than the default one: an empty line's bare <span></span> is
  // not a token, and has no box to be visible (CP-F10).
  await expect(code(page).locator('.view-line span span[class*="mtk"]:not(.mtk1)').first()).toBeVisible();
  await page.mouse.move(0, 0);
  await expect
    .poll(() => code(page).locator(".scrollbar").evaluateAll((bars) => Math.max(0, ...bars.map((bar) => Number(getComputedStyle(bar).opacity)))))
    .toBe(0);
  const ruler = () => code(page).locator("canvas.decorationsOverviewRuler").evaluateAll((canvases) => canvases.map((canvas) => {
    const element = canvas as HTMLCanvasElement;
    const data = element.getContext("2d")?.getImageData(0, 0, element.width, element.height).data ?? [];
    let painted = 0;
    for (let index = 3; index < data.length; index += 4) if (data[index]) painted++;
    return painted;
  }).join());
  await expect.poll(async () => {
    const before = await ruler();
    await page.waitForTimeout(400);
    return before === (await ruler());
  }, { timeout: 5_000 }).toBe(true);
}

async function paused(page: Page, query = "", width = 1440) {
  await open(page, `&debug=paused${query}`, width);
  await page.keyboard.press("Shift+Meta+D");
  await page.locator(".agent-panel").getByText("Provider settings refactor").click();
  // The first editor starts VS Code's services and workers; under a loaded machine that takes longer
  // than the default wait (as in workspace-modes.spec.ts).
  await expect(code(page).locator(".lc-frame.is-top")).toHaveCount(1, { timeout: 20_000 });
}

/** Clicks the glyph margin, left of the line numbers, on a line. */
async function clickGutter(page: Page, line: number) {
  const number = await lineNumber(page, line).boundingBox();
  const margin = await code(page).locator(".glyph-margin").first().boundingBox();
  if (!number || !margin) throw new Error("no gutter");
  await page.mouse.click(margin.x + margin.width / 2, number.y + number.height / 2);
}

test("a stop opens its file as a preview at the paused line: the arrow and the shaded line are on line 34", async ({ page }) => {
  await paused(page);
  await expect(page.locator(".ide-tabs").getByRole("tab", { name: /runtime\.go/ })).toBeVisible();
  const arrow = await code(page).locator(".lc-frame.is-top").boundingBox();
  const number = await lineNumber(page, 34).boundingBox();
  expect(arrow && number && Math.abs(arrow.y - number.y)).toBeLessThan(2);
  await expect(code(page).locator(".lc-frame-line.is-top")).toHaveCount(1);
  // The toolbar is in the editors' tab row: state as a word, never the dot alone.
  const toolbar = page.locator(".ide-tabs").getByRole("toolbar", { name: "Debug controls" });
  await expect(toolbar).toContainText("Paused");
  await expect(toolbar.getByRole("button", { name: /^Continue/ })).toBeEnabled();
  // It covers none of the editor's own row: breadcrumbs, scope, buttons (measured at 1024 it did, M4-L07).
  for (const width of [1440, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    const box = (await toolbar.boundingBox())!;
    const covered = await page.locator(".ide-editor-head").evaluate((head, t) =>
      [...head.querySelectorAll("button, nav, .ide-editor-scope")].filter((element) => {
        const b = element.getBoundingClientRect();
        return b.right > t.x && b.left < t.x + t.width && b.bottom > t.y && b.top < t.y + t.height;
      }).length, box);
    expect(covered, `width ${width}`).toBe(0);
  }
  // Another frame picked in the call stack gets its own mark; the stop's line keeps its arrow.
  await view(page).locator(".rd-frame").filter({ hasText: "app.go:88" }).click();
  await expect(page.locator(".ide-tabs").getByRole("tab", { name: /app\.go/ })).toBeVisible();
});

test("the gutter and F9 add and remove a breakpoint, and Run and Debug lists it", async ({ page }) => {
  await paused(page);
  await calls(page);
  await clickGutter(page, 38);
  const row = breakpoints(page).locator(".rd-bp").filter({ hasText: "runtime.go:38" });
  await expect(row).toBeVisible();
  await expect(code(page).locator(".lc-bp.is-set")).toHaveCount(1);
  // The fixture's session was not launched by this window, so it keeps the breakpoints it was given
  // (an Agent's session keeps the Agent's): nothing is sent, and the mark claims no verification.
  await page.waitForTimeout(200);
  expect(await calls(page)).not.toContain("SetProgramBreakpoints");
  // F9 on the cursor's line takes it away again.
  // Monaco draws spaces as U+00A0, which \s matches.
  await code(page).locator(".view-line").filter({ hasText: /b\.runtime,\sb\.root/ }).click();
  await page.keyboard.press("F9");
  await expect(row).toHaveCount(0);
  await expect(breakpoints(page)).toContainText("No breakpoints");
  await expect(code(page).locator(".lc-bp:not(.is-hint)")).toHaveCount(0);
});

test("F10 and ⇧F5 drive the session only while the IDE is in front", async ({ page }) => {
  await paused(page);
  await calls(page);
  await page.keyboard.press("F10");
  await expect.poll(() => calls(page)).toContain("ControlAndWaitProgramDebug");
  await page.keyboard.press("Shift+F5");
  await expect(page.getByRole("dialog")).toContainText("Stop");
  await page.getByRole("dialog").locator(".btn").getByText("Cancel", { exact: true }).click();
  await page.keyboard.press("Control+Meta+1");
  await calls(page);
  await page.keyboard.press("F5");
  await page.keyboard.press("F10");
  await page.waitForTimeout(200);
  expect(await calls(page)).not.toContain("ControlAndWaitProgramDebug");
});

// Remembered per debugger across launches: DebugView.test.tsx (the visual harness starts every load
// with clean preferences).
test("exception filters come from the adapter and are sent when ticked", async ({ page }) => {
  await paused(page);
  const box = breakpoints(page).getByRole("group", { name: "Break on Exceptions" }).getByRole("checkbox", { name: "cpp_throw" });
  await calls(page);
  await box.check();
  await expect(box).toBeChecked();
  await expect.poll(() => calls(page)).toContain("SetProgramExceptionBreakpoints");
});

for (const theme of ["light", "dark"] as const) {
  test(`plate: paused in the editor at 1440 (${theme})`, async ({ page }) => {
    await paused(page, `&theme=${theme}`);
    await clickGutter(page, 38);
    await expect(breakpoints(page).locator(".rd-bp")).toHaveCount(1);
    await settled(page);
    await page.screenshot({ path: platePath(`../docs/desktop-2.0/module-4-debug/screenshots/d4-2b-paused-editor-1440-${theme}.png`) });
  });
}

// The Debug Console (DESIGN §3.12, slice D4-2c): the IDE panel's second view. The fixture evaluates as
// Core does without side effects: a name is looked up, anything else is refused.
const panel = (page: Page) => page.locator(".bottom-dock");
const consoleInput = (page: Page) => panel(page).getByRole("textbox", { name: "Evaluate" });

test("⇧⌘Y opens the Debug Console without starting a shell; a name is looked up, an expression is refused with the reason", async ({ page }) => {
  await paused(page);
  await calls(page);
  await page.keyboard.press("Shift+Meta+Y");
  await expect(panel(page).getByRole("tab", { name: "Debug Console" })).toHaveAttribute("aria-selected", "true");
  await expect(consoleInput(page)).toBeFocused();
  await page.keyboard.type("path");
  await page.keyboard.press("Enter");
  const log = panel(page).getByRole("log", { name: "Debug Console output" });
  await expect(log).toContainText("\"/Users/demo/Projects/payments-api\"");
  await page.keyboard.type("path + 1");
  await page.keyboard.press("Enter");
  await expect(log).toContainText("only a variable name can be looked up");
  // ↑ brings the last expression back.
  await page.keyboard.press("ArrowUp");
  await expect(consoleInput(page)).toHaveValue("path + 1");
  // "Run code" needs the conversation's grant, which the fixture's conversation does not have.
  await expect(panel(page).getByRole("checkbox", { name: /Run code/ })).toBeDisabled();
  expect(await calls(page)).not.toContain("StartTerminal");
});

test("⌃` switches the panel to the terminal and back closes it; ⇧⌘Y on the console closes it", async ({ page }) => {
  await paused(page);
  await page.keyboard.press("Shift+Meta+Y");
  await expect(consoleInput(page)).toBeFocused();
  await page.keyboard.press("Shift+Meta+Y");
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("Control+Backquote");
  await expect(panel(page).getByRole("tab", { name: "Terminal" })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Control+Backquote");
  await expect(panel(page)).toBeHidden();
  // ⌘J opens the panel on the view it last showed.
  await page.keyboard.press("Meta+J");
  await expect(panel(page).getByRole("tab", { name: "Terminal" })).toHaveAttribute("aria-selected", "true");
});

test("the Debug Console is the IDE's: in Agents the panel is the terminal alone, and ⇧⌘Y brings the IDE forward", async ({ page }) => {
  await paused(page);
  await page.keyboard.press("Control+Meta+1");
  await page.keyboard.press("Control+Backquote");
  await expect(panel(page).getByRole("tablist")).toHaveCount(0);
  await page.keyboard.press("Shift+Meta+Y");
  await expect(page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^IDE\b/ })).toHaveAttribute("aria-checked", "true");
  await expect(panel(page).getByRole("tab", { name: "Debug Console" })).toHaveAttribute("aria-selected", "true");
});

for (const [width, theme] of [[1440, "light"], [1440, "dark"], [560, "dark"]] as const) {
  test(`plate: the Debug Console at ${width} (${theme})`, async ({ page }) => {
    // The console stamps each line with the wall clock; a fixed clock keeps the plate the same from
    // run to run (timers still run). The conversation is chosen in the docked Agent panel; a narrow
    // window then shows the result.
    await page.clock.setFixedTime(new Date("2026-11-28T10:00:00Z"));
    await paused(page, `&theme=${theme}`);
    if (width !== 1440) await page.setViewportSize({ width, height: 900 });
    await page.keyboard.press("Shift+Meta+Y");
    // The console takes the keyboard in the next frame (D42c-IR-F03): typing before it loses the keys.
    await expect(consoleInput(page)).toBeFocused();
    const results = panel(page).locator(".dc-line.is-value, .dc-line.is-refused, .dc-line.is-error");
    for (const [index, expression] of ["path", "engine", "path + 1", "missing"].entries()) {
      await page.keyboard.type(expression);
      await page.keyboard.press("Enter");
      await expect(results).toHaveCount(index + 1);
    }
    await expect(panel(page).locator(".dc-line.is-refused")).toHaveCount(2);
    // Nothing in the panel scrolls sideways.
    const overflow = await panel(page).locator(".dc-pane").evaluate((element) => element.scrollWidth - element.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
    await settled(page);
    await page.screenshot({ path: platePath(`../docs/desktop-2.0/module-4-debug/screenshots/d4-2c-console-${width}-${theme}.png`) });
  });
}

// Run and Debug's Agents part (DESIGN §3.13, D4-2c): the fixture's run in progress has its reviewer
// sub-agent held before a tool call. The part lists it under the program debugger; choosing it brings
// Agents forward on the run's conversation, timeline in front.
test("Run and Debug lists the Agent held at a boundary and opens its run on the timeline in Agents", async ({ page }) => {
  await paused(page);
  const part = view(page).locator(".rd-section").filter({ has: page.getByRole("button", { name: /^Agents/ }) });
  const row = part.getByRole("button", { name: /^reviewer/ });
  await expect(row).toContainText("in Provider settings refactor");
  await expect(row).toContainText("Before a tool call · read_file · step 2");
  // Who, where and why are separate words: an inline span's margin is not a space for a screen reader.
  await expect(row).toHaveAccessibleName(/^reviewer in Provider settings refactor · Paused · Before a tool call/);
  // The part is the view's last.
  await expect(view(page).locator(".rd-section").last()).toContainText("reviewer");
  // Opening the timeline starts nothing and asks Core for no run.
  await calls(page);
  await row.click();
  await expect(page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^Agents\b/ })).toHaveAttribute("aria-checked", "true");
  await expect(page.locator(".timeline")).toBeVisible();
  await expect(page.getByRole("tab", { name: /Provider settings refactor/, selected: true })).toBeVisible();
  expect(await calls(page)).not.toContain("StartAgent");
});

for (const theme of ["light", "dark"] as const) {
  test(`plate: Run and Debug with an Agent held at a boundary at 1440 (${theme})`, async ({ page }) => {
    await paused(page, `&theme=${theme}`);
    // Variables and Call Stack fold so the Agents part is in view under Breakpoints.
    for (const name of [/^Variables/, /^Call Stack/]) await view(page).getByRole("button", { name }).click();
    await expect(view(page).getByRole("button", { name: /^reviewer/ })).toBeVisible();
    await settled(page);
    await page.screenshot({ path: platePath(`../docs/desktop-2.0/module-4-debug/screenshots/d4-2c-agents-1440-${theme}.png`) });
  });
}

// D42c-IR-F02 (module-1-shell DESIGN §6.11): closing the panel gives the keyboard back to where it was
// in that workspace. ⇧⌘Y from Agents opens the IDE's panel while focus is still in Agents, which turns
// inert behind the IDE: closing must land in the IDE, not on the window's body.
test("⇧⌘Y from Agents and ⇧⌘Y again: the keyboard stays in the IDE", async ({ page }) => {
  await paused(page);
  await page.keyboard.press("Control+Meta+1");
  const composer = page.getByRole("textbox", { name: /Describe a coding task/ });
  await composer.focus();
  await page.keyboard.press("Shift+Meta+Y");
  await expect(consoleInput(page)).toBeFocused();
  await page.keyboard.press("Shift+Meta+Y");
  await expect(panel(page)).toBeHidden();
  await expect.poll(() => page.evaluate(() => {
    const active = document.activeElement;
    if (!active || active === document.body) return "body";
    return active.closest("[inert], [hidden]") ? "hidden" : "shown";
  })).toBe("shown");
});
