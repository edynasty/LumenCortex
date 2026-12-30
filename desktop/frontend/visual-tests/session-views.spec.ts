import { expect, test, type Page } from "@playwright/test";

async function openSessions(page: Page, width: number, height: number) {
  await page.setViewportSize({ width, height });
  await page.goto(`/visual.html?locale=${width === 1440 ? "zh-CN" : "en"}&theme=${width > 820 ? "dark" : "light"}`);
  await page.locator(".lc-window").waitFor();
  const sessions = page.locator('.sidebar [data-page="sessions"]');
  if (!await sessions.isVisible()) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await sessions.click();
  await expect(page.locator(".sessions-row")).toHaveCount(6);
}

for (const width of [1440, 1180, 820, 560]) {
  test(`sessions: aligned columns, usable lanes and fit-to-window at ${width}`, async ({ page }) => {
    await openSessions(page, width, width === 560 ? 420 : 760);
    const views = page.locator(".sessions-layout").getByRole("radio");
    await expect(views).toHaveCount(3);
    for (const option of await views.all()) await expect(option).toBeInViewport({ ratio: 1 });
    const widths = await views.evaluateAll((buttons) => buttons.map((button) => button.getBoundingClientRect().width));
    expect(Math.max(...widths) - Math.min(...widths)).toBeLessThan(1);
    const list = page.locator(".sessions-list");
    const head = list.locator(".sessions-head");
    const first = list.locator(".sessions-row").first();
    for (const cell of ["status", "title", "agent", "model", "runtime", "time"]) {
      const label = head.locator(`.sessions-cell-${cell}`);
      const content = first.locator(`.sessions-cell-${cell}`);
      if (!await label.isVisible()) {
        await expect(content).toBeHidden();
        continue;
      }
      const a = (await label.boundingBox())!;
      const b = (await content.boundingBox())!;
      const delta = cell === "time" ? (a.x + a.width) - (b.x + b.width) : a.x - b.x;
      expect(Math.abs(delta), cell).toBeLessThan(1);
    }
    const headerY = (await head.boundingBox())!.y;
    await list.locator(".sessions-row").last().focus();
    expect((await head.boundingBox())!.y).toBe(headerY);
    await views.nth(1).click();
    await expect(page.locator(".sessions-card")).toHaveCount(6);
    const dots = await page.locator(".sessions-col-head .sessions-dot").evaluateAll((items) => items.map((item) => getComputedStyle(item).backgroundColor));
    expect(new Set(dots).size).toBeGreaterThanOrEqual(4);
    const overflow = await page.locator(".sessions-col-body, .sessions-card").evaluateAll((items) =>
      items.some((item) => item.scrollWidth > item.clientWidth + 1));
    expect(overflow).toBe(false);
    await views.nth(2).click();
    await expect(page.locator(".sessions-map-session").first()).toBeVisible();
    await page.getByRole("button", { name: /Fit to window|适应窗口/ }).click();
    await expect.poll(() => page.locator(".sessions-map-viewport").evaluate((el) =>
      Math.max(el.scrollWidth - el.clientWidth, el.scrollHeight - el.clientHeight))).toBeLessThanOrEqual(1);
    for (const node of await page.locator(".sessions-map-node").all()) await expect(node).toBeInViewport({ ratio: .99 });
    await views.first().click();
    await expect(list).toBeVisible();
  });
}

test("the mind map pans after zoom and remains selected after opening a session", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openSessions(page, 560, 500);
  await page.getByRole("radio", { name: "Mind map" }).click();
  await page.getByRole("button", { name: "Zoom in", exact: true }).click({ clickCount: 3 });
  const port = page.locator(".sessions-map-viewport");
  const left = await port.evaluate((box) => box.scrollLeft);
  expect(left).toBeGreaterThan(0);
  const rect = (await port.boundingBox())!;
  await page.mouse.move(rect.x + 12, rect.y + 12);
  await page.mouse.down();
  await page.mouse.move(rect.x + 80, rect.y + 12, { steps: 4 });
  await page.mouse.up();
  expect(await port.evaluate((box) => box.scrollLeft)).toBeLessThan(left);
  await page.getByRole("button", { name: "Fit to window" }).click();
  await page.locator(".sessions-map-session").first().click();
  await expect(port).toBeHidden();
  await page.getByRole("tab", { name: /All sessions/ }).click();
  await expect(page.getByRole("radio", { name: "Mind map" })).toBeChecked();
  await expect(port).toBeVisible();
});
