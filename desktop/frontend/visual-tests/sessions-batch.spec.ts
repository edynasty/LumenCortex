/**
 * All Sessions multi-select and batch actions (module-2-agents DESIGN §3.8, A2-1b) in the production App
 * over the in-memory Core (src/visual/app-stub.ts: six sessions, "Provider settings refactor" running in
 * this process). The real Core run of the same flow is the packaged-app probe m2-a1b.
 */
import { expect, test, type Page } from "@playwright/test";

const RUNNING = "Provider settings refactor";

async function openSessions(page: Page, width = 1440) {
  await page.setViewportSize({ width, height: 900 });
  await page.goto("/visual.html?locale=en");
  await page.locator(".lc-window").waitFor();
  if (!(await page.locator('.sidebar [data-page="sessions"]').isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await page.locator('.sidebar [data-page="sessions"]').click();
  await expect(page.locator(".sessions-row")).toHaveCount(6);
}

const row = (page: Page, title: string) => page.locator(".sessions-row-wrap").filter({ has: page.locator(`.sessions-row[title="${title}"]`) });
const bar = (page: Page) => page.getByRole("group", { name: "Actions for the selected sessions" });
const titles = (page: Page) => page.locator(".sessions-row").evaluateAll((rows) => rows.map((el) => el.getAttribute("title")));

test("AC-A-07: five selected, one running here: Archive archives four, says it skipped one, Undo brings the four back", async ({ page }) => {
  await openSessions(page);
  const all = await titles(page);
  const left = all.find((title) => title !== RUNNING)!;

  await page.locator(".sessions-row").first().focus();
  await page.keyboard.press("Meta+A");
  await expect(bar(page)).toContainText("6 selected");
  // ⌘-click flips a row without opening the session.
  await page.locator(`.sessions-row[title="${left}"]`).click({ modifiers: ["Meta"] });
  await expect(bar(page)).toContainText("5 selected");
  await expect(page.locator('.lc-window > .toolbar [role="tab"][aria-selected="true"]')).toHaveText("All sessions");
  await expect(row(page, RUNNING)).toHaveClass(/is-selected/);

  await bar(page).getByRole("button", { name: "Archive" }).click();
  const toast = page.locator(".notice-toast");
  await expect(toast).toContainText("Archived 4 sessions, skipped 1 running session");
  await expect.poll(() => titles(page)).toEqual(all.filter((title) => title === RUNNING || title === left));
  await expect(bar(page)).toHaveCount(0);
  const archived = page.locator(".filter-row").getByRole("button", { name: /^Archived/ });
  await expect(archived.locator(".filter-count")).toHaveText("4");

  // The notice belongs to the app: it is still there, with its Undo, on another page.
  await page.locator('.sidebar [data-page="new"]').click();
  await expect(toast).toBeVisible();
  await page.locator('.sidebar [data-page="sessions"]').click();
  await toast.getByRole("button", { name: "Undo" }).click();
  await expect(toast).toContainText("Restored 4 sessions");
  await expect(toast.getByRole("button", { name: "Undo" })).toHaveCount(0);
  await expect.poll(async () => (await titles(page)).length).toBe(6);
  await expect(archived).toHaveText("Archived");
});

test("the batch bar floats below the rows without moving the titles or their checkboxes", async ({ page }) => {
  await openSessions(page);
  const firstTitle = page.locator(".sessions-row .sessions-title").first();
  const before = await firstTitle.boundingBox();
  const rowsTop = (await page.locator(".sessions-rows").boundingBox())!.y;
  await row(page, (await titles(page))[1]!).hover();
  await row(page, (await titles(page))[1]!).getByRole("checkbox").click();
  await expect(bar(page)).toBeVisible();
  await expect(page.locator(".sessions-page .page-tools")).toBeVisible();
  await expect(bar(page)).toBeInViewport({ ratio: 1 });
  expect((await page.locator(".sessions-rows").boundingBox())!.y).toBe(rowsTop);
  expect(await firstTitle.boundingBox()).toEqual(before);
  const boxes = page.locator(".sessions-row-check .sessions-check");
  await expect(boxes.first()).toHaveCSS("opacity", "1");
  await expect(bar(page).getByRole("checkbox")).toHaveJSProperty("indeterminate", true);
  const last = (await boxes.last().boundingBox())!;
  expect(last.y + last.height).toBeLessThan((await bar(page).boundingBox())!.y);
});

test("at 560 the bar keeps its words and the count whole, and Clear has an accessible name", async ({ page }) => {
  await openSessions(page, 560);
  await page.locator(".sessions-row").first().focus();
  await page.keyboard.press("Meta+A");
  const clear = bar(page).getByRole("button", { name: "Clear selection" });
  await expect(clear.locator("svg")).toBeVisible();
  await expect(clear).toHaveAccessibleName("Clear selection");
  for (const name of ["Pin", "Archive"]) {
    const button = bar(page).getByRole("button", { name });
    await expect(button).toBeVisible();
    expect(await button.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  }
  const count = bar(page).locator(".sessions-batch-count");
  expect(await count.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  const right = (await clear.boundingBox())!;
  expect(right.x + right.width).toBeLessThanOrEqual(560);
});
