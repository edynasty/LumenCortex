import { expect, test, type Page } from "@playwright/test";

// Production App with visual-main's in-memory catalog, imported history and project fixtures only.
async function open(page: Page, width = 1440, locale = "en", theme = "light") {
  await page.setViewportSize({ width, height: 840 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=${locale}&theme=${theme}`);
  await page.locator(".lc-window").waitFor();
  if (width < 880) await page.getByRole("button", { name: /Toggle sidebar|切换侧边栏/ }).click();
  await expect(page.locator('.sidebar [data-page="import"]')).toBeEnabled();
}

test("the rail does not scan history until invoked and can be moved between navigation and the footer", async ({ page }) => {
  await open(page);
  const entry = page.locator('.sidebar [data-page="import"]');
  const nav = page.locator(".sidebar .side-nav");
  const foot = page.locator(".sidebar .side-foot");
  const settings = foot.getByRole("button", { name: "Settings" });
  await expect(settings).toHaveText("");
  await expect(settings).toHaveAttribute("title", /^Settings/);
  await entry.dragTo(nav.locator('[data-page="sessions"]'), { targetPosition: { x: 30, y: 4 } });
  await expect(nav.locator("[data-page]").nth(1)).toHaveAccessibleName("Import sessions");
  await entry.dragTo(foot);
  await expect(foot.getByRole("button", { name: "Import sessions" })).toBeVisible();
  await page.reload();
  await expect(foot.getByRole("button", { name: "Import sessions" })).toBeEnabled();
  await entry.press("Shift+F10");
  await page.getByRole("menuitem", { name: "Move back to navigation" }).click();
  await expect(nav.locator("[data-page]").nth(1)).toBeFocused();
  const calls = await page.evaluate(() => (window as Window & { __lcxCalls?: string[] }).__lcxCalls!);
  expect(calls).not.toContain("ImportSources");
  expect(calls).not.toContain("ListImportSessions");
  await entry.press("Enter");
  const sheet = page.getByRole("dialog", { name: "Import sessions" });
  await expect(sheet.getByRole("textbox")).toBeFocused();
  await expect(sheet.getByRole("button", { name: /Fix the parser/ })).toBeVisible();
  await sheet.getByRole("radio").last().click();
  const elsewhere = sheet.getByRole("region", { name: "Other projects" });
  await expect(elsewhere.getByRole("button", { name: /Retire the old indexer/ })).toBeVisible();
  await sheet.getByRole("textbox").fill("indexer");
  await expect(sheet.locator(".omp-row")).toHaveCount(1);
  await sheet.locator(".omp-row").press("Enter");
  await expect(sheet.locator(".omp-preview h3")).toHaveText("Retire the old indexer");
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();
  await expect(entry).toBeFocused();
});

test("project menu names the actual destination and keeps the rail aligned across the switch", async ({ page }) => {
  await open(page, 1180);
  const entry = page.locator('.sidebar [data-page="import"]');
  const before = await entry.boundingBox();
  await page.locator(".sidebar .is-project").filter({ hasText: /^runtime$/ }).click({ button: "right" });
  await page.getByRole("menuitem", { name: "Import sessions into this project…" }).click();
  const sheet = page.getByRole("dialog", { name: "Import sessions" });
  await expect(sheet.locator(".omp-destination")).toContainText("/Users/demo/Projects/runtime");
  await expect(sheet.locator(".omp-row").first()).toBeVisible();
  await sheet.getByRole("button", { name: "Cancel" }).click();
  await expect(entry).toBeEnabled();
  expect(await entry.boundingBox()).toEqual(before);
  const left = await page.locator('.sidebar [data-page="new"] .side-title').boundingBox();
  const thread = page.locator(".sidebar .is-thread", { hasText: "Cache eviction benchmarks" });
  const text = await thread.locator(".side-title").boundingBox();
  expect(Math.abs(left!.x - text!.x)).toBeLessThanOrEqual(1);
  await thread.click();
  await expect(thread).toHaveAttribute("aria-current", "page");
  await expect.poll(async () => page.locator(".side-list .glide-mark").boundingBox()).toEqual(await thread.boundingBox());
});

for (const [width, theme, locale] of [[820, "light", "zh-CN"], [560, "dark", "en"]] as const) {
  test(`import remains keyboard accessible at ${width}px (${theme}, ${locale})`, async ({ page }) => {
    await open(page, width, locale, theme);
    await page.locator('.sidebar [data-page="import"]').click();
    const sheet = page.getByRole("dialog", { name: locale === "en" ? "Import sessions" : "导入会话" });
    const first = sheet.locator(".omp-row").first();
    await first.press("ArrowDown");
    await expect(sheet.locator(".omp-row").nth(1)).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(sheet.locator(".omp-preview h3")).toHaveText("Migration notes");
    await expect(sheet.getByRole("button", { name: locale === "en" ? "Open" : "打开", exact: true })).toBeInViewport({ ratio: 1 });
    expect(await sheet.evaluate((el) => [el, ...el.querySelectorAll(".omp-import-controls,.omp-list,.omp-preview,.omp-import-actions")]
      .every((pane) => pane.scrollWidth <= pane.clientWidth + 1))).toBe(true);
  });
}
