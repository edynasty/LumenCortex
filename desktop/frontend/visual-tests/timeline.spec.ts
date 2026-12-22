/**
 * A session tab's Timeline view (module-2-agents DESIGN §14, A2-7) in the production App over the
 * in-memory Core (src/visual/app-stub.ts: the running "Provider settings refactor" has an ended run, a
 * run in progress with a failed test and a tool still running, and a reviewer subagent; its Hub view has
 * both agents and a three-task DAG). The real Core run of the same view is the packaged-app probe m2-a7.
 */
import { expect, test, type Page } from "@playwright/test";

const THREAD = "Provider settings refactor";

async function openTimeline(page: Page, width = 1440) {
  await page.setViewportSize({ width, height: 900 });
  await page.goto("/visual.html?locale=en");
  await page.locator(".lc-window").waitFor();
  const row = page.locator(".sidebar").getByText(THREAD, { exact: true }).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await row.click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(THREAD);
  await expect(page.locator(".drawer.drawer-start")).toBeHidden();
  await page.getByRole("radiogroup", { name: "Thread view" }).getByRole("radio", { name: "Timeline" }).click();
  await expect(page.locator(".timeline .tl-row").first()).toBeVisible();
}

const list = (page: Page) => page.getByRole("listbox");
const option = (page: Page, text: string | RegExp) => list(page).getByRole("option").filter({ hasText: text });
const details = (page: Page) => page.getByRole("region", { name: "Details" });
// Core stores a tool call's name and step, not its arguments (they are in the detail, from the transcript).
const failedTest = /shell\s*step 2/;
const runningTest = /shell\s*step 4/;

test("groups by run, pairs the tool call and says how each ended in words", async ({ page }) => {
  await openTimeline(page);
  await expect(page.locator(".timeline")).toHaveAttribute("data-layout", "wide");
  const heads = page.locator(".tl-group-head");
  await expect(heads).toHaveCount(2);
  await expect(heads.nth(0)).toContainText("Ended");
  await expect(heads.nth(1)).toContainText("In progress");
  // One row per tool call: start and end paired, the span and the outcome written out.
  await expect(option(page, failedTest)).toHaveCount(1);
  await expect(option(page, failedTest)).toContainText("42 s · Failed");
  await expect(option(page, runningTest)).toContainText("Running");
  await expect(page.locator(".tl-count")).toHaveText("16 events");

  await page.getByRole("radiogroup", { name: "Event category" }).getByRole("radio", { name: "Problems" }).click();
  await expect(list(page).getByRole("option")).toHaveCount(1);
  await expect(page.locator(".tl-count")).toHaveText("1 of 16 events");
});

test("the keyboard moves the selection and the detail follows; the view is a step of the tab's history", async ({ page }) => {
  await openTimeline(page);
  await option(page, failedTest).click();
  await expect(details(page)).toContainText("tool.start → tool.end");
  await expect(details(page)).toContainText("call_2");
  // The arguments and result Core reads from the transcript for this call.
  await expect(details(page).getByRole("region", { name: "Arguments" })).toContainText("npm test -- provider");
  await expect(details(page).getByRole("region", { name: "Result" })).toContainText("expected 3 providers, received 2");
  await page.keyboard.press("ArrowDown");
  await expect(option(page, "Model request · step 3")).toHaveAttribute("aria-selected", "true");
  await expect(details(page)).toContainText("Model request · step 3");
  await expect(details(page)).not.toContainText("call_2");

  // Back returns the tab to its conversation view, Forward to the timeline.
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await expect(page.locator(".timeline")).toHaveCount(0);
  await page.getByRole("button", { name: "Forward", exact: true }).click();
  await expect(page.locator(".timeline")).toBeVisible();
});

test("choosing the reviewer reads that subagent's own events, and a task opens its detail", async ({ page }) => {
  await openTimeline(page);
  const agents = page.getByRole("navigation", { name: "Agents" });
  await agents.getByRole("button", { name: /^reviewer/ }).click();
  await expect(option(page, /read_file\s*step 1/)).toBeVisible();
  await expect(option(page, failedTest)).toHaveCount(0);
  await expect(list(page)).toHaveAccessibleName(/reviewer/);

  await agents.getByRole("button", { name: /^Review the provider tests/ }).click();
  await expect(details(page)).toContainText("review-tests");
  await expect(details(page)).toContainText("map-scopes");
});

test("at 560 the detail covers the list; Escape closes it and gives focus back to the list", async ({ page }) => {
  await openTimeline(page, 560);
  await expect(page.locator(".timeline")).toHaveAttribute("data-layout", "narrow");
  await list(page).focus();
  await page.keyboard.press("End");
  await expect(option(page, runningTest)).toHaveAttribute("aria-selected", "true");
  // Moving the selection does not cover the list; Enter does.
  await expect(page.locator(".tl-overlay")).toHaveCount(0);
  await page.keyboard.press("Enter");
  await expect(page.locator(".tl-overlay")).toBeVisible();
  await expect(page.locator(".tl-overlay")).toContainText("call_4");
  await page.keyboard.press("Escape");
  await expect(page.locator(".tl-overlay")).toHaveCount(0);
  await expect(list(page)).toBeFocused();
  await expect(option(page, runningTest)).toHaveAttribute("aria-selected", "true");
});

// Agent execution debugging (module-4-debug DESIGN §2): the fixture's reviewer is held by a pause point
// saved on this machine; its run's debug table already holds that point.
test("a paused agent's detail says where and why it stopped, with continue and the steps", async ({ page }) => {
  await openTimeline(page);
  // The visual entry starts every load from clean storage; the plan is saved once the app is up.
  await page.evaluate(() => localStorage.setItem("lcx-agent-debug", JSON.stringify({
    "subagent-1": { points: [{ id: "pp-review", event: "BeforeToolCall", tool: "read_file", enabled: true }], pauseNext: false, usedAt: 1 },
  })));
  await page.getByRole("navigation", { name: "Agents" }).getByRole("button", { name: /^reviewer/ }).click();
  const bar = details(page).getByRole("group", { name: "Where the agent stopped" });
  await expect(bar).toContainText("Stopped: Before a tool call · read_file · step 2");
  await expect(bar).toContainText("Reason: Pause point “Before a tool call · only read_file”");
  for (const name of ["Continue", "Next boundary", "Step to"]) {
    await expect(bar.getByRole("button", { name })).toBeEnabled();
  }
  // The three that run on to a kind of boundary are in the menu, each saying where it stops.
  await bar.getByRole("button", { name: "Step to" }).click();
  const menu = page.getByRole("menu", { name: "Step to" });
  await expect(menu.getByRole("menuitem")).toHaveText([/^Model reply/, /^Tool end/, /^Next request/]);
  await page.keyboard.press("Escape");
  await expect(menu).toHaveCount(0);
  await expect(details(page).getByRole("button", { name: "Pause", exact: true })).toHaveCount(0);
  // The saved point is the run's: no apply offer, and the point is listed checked.
  await expect(details(page).getByRole("checkbox", { name: "Before a tool call · only read_file" })).toBeChecked();
  await expect(details(page)).not.toContainText("did not start with these pause points");
});

// At the window's minimum height there is no room for the step menu under the split button: it opens
// above it, never over it, so a second press on the chevron cannot land on a step (D41-IR-F01).
test("the step menu opens above the split button when there is no room under it", async ({ page }) => {
  await openTimeline(page);
  await page.getByRole("navigation", { name: "Agents" }).getByRole("button", { name: /^reviewer/ }).click();
  await page.setViewportSize({ width: 1440, height: 540 });
  const chevron = details(page).getByRole("group", { name: "Where the agent stopped" }).getByRole("button", { name: "Step to" });
  await chevron.click();
  const menu = page.getByRole("menu", { name: "Step to" });
  await expect(menu).toBeVisible();
  const split = (await chevron.locator("..").boundingBox())!;
  const box = (await menu.boundingBox())!;
  expect(box.y + box.height).toBeLessThanOrEqual(split.y);
  expect(box.y).toBeGreaterThanOrEqual(0);
});
