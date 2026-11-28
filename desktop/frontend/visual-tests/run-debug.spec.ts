/**
 * Run and Debug (docs/desktop-2.0/module-4-debug/DESIGN.md §3, slice D4-2a): the IDE side bar's
 * program debugger, hosted by a conversation. Runs the real App over the in-memory Core in
 * src/visual/app-stub.ts; ?debug=paused adds src/visual/debug-fixture.ts, a program paused at a
 * breakpoint (FIXTURE DATA: layout only, launching and stepping still fail there).
 */
import { expect, test, type Page } from "@playwright/test";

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
  await expect(view(page).getByRole("button", { name: "Provider settings refactor" })).toBeVisible();
  await expect(view(page).getByRole("status")).toContainText("Paused · breakpoint");
  await expect(view(page).getByRole("status")).toContainText("Controlled by you");
});

test("a paused program: the top frame is selected, frames outside the checkout are greyed, values stay readable", async ({ page }) => {
  await open(page, "&debug=paused");
  await page.keyboard.press("Shift+Meta+D");
  await page.locator(".agent-panel").getByText("Provider settings refactor").click();
  const stack = view(page).locator(".rd-section").filter({ has: page.getByRole("button", { name: /^Call Stack/ }) });
  await expect(stack.locator(".rd-frame.is-selected")).toContainText("runtime.go:132");
  await expect(stack.locator(".rd-frame.is-outside")).toContainText("asm_arm64.s:1700");

  const variables = view(page).getByRole("tree", { name: "Variables" });
  const path = variables.getByRole("button", { name: /^path/ });
  await expect(path).toBeEnabled();
  await expect(path).toHaveAttribute("title", /= "\/Users\/demo\/Projects\/payments-api"$/);
  // An expandable value opens its children in place.
  await variables.getByRole("button", { name: /^engine/ }).click();
  await expect(variables.getByRole("button", { name: /^sessions:\s*6$/ })).toBeVisible();
  // The side bar never scrolls sideways, at its narrowest width too.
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
    await page.screenshot({ path: `../docs/desktop-2.0/module-4-debug/screenshots/d4-2a-paused-1024-${theme}.png` });
  });
}
