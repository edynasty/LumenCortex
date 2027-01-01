import { expect, test, type Locator, type Page } from "@playwright/test";

async function sidebar(page: Page, entry: string) {
  const row = page.locator(`.sidebar ${entry}`).first();
  if (!(await row.isVisible())) await page.getByRole("button", { name: /切换侧边栏/ }).click();
  await row.click();
}

async function fits(surface: Locator, action: Locator) {
  await expect(action).toBeEnabled();
  await action.click({ trial: true });
  const layout = await surface.evaluate((el) => {
    const { left, right } = el.getBoundingClientRect();
    const outside = [...el.querySelectorAll("button, input, select, textarea, summary")].filter((node) => {
      const r = node.getBoundingClientRect();
      return r.width && (r.left < Math.max(0, left) - 1 || r.right > Math.min(innerWidth, right) + 1);
    });
    return { overflow: el.scrollWidth - el.clientWidth, outside: outside.map((node) => node.textContent || node.tagName) };
  });
  expect(layout.outside).toEqual([]);
  expect(layout.overflow).toBeLessThanOrEqual(1);
}

for (const width of [1440, 1180, 820, 560]) {
  test(`delivery and local Queen Bee @${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto("/visual.html?locale=zh-CN&muse=1&delivery=1");
    await page.locator(".lc-window").waitFor();
    await sidebar(page, '[data-page="muse"]');
    const muse = page.locator(".muse-surface");
    const button = (name: string) => muse.getByRole("button", { name, exact: true });
    await button("派活隔离").click();
    await expect(muse.getByText("orphan", { exact: true })).toBeVisible();
    for (const label of ["进程树已停止", "检出已清理", "外部会话已关闭"]) await muse.getByLabel(label).check();
    await fits(muse, button("核销隔离"));
    await button("派活隔离").click();
    await button("交付").click();
    await button("工位").click();
    await fits(muse, button("暂停工位"));
    await button("新建交付目标").click();
    await expect(muse.getByText(/没有业务验收判据/)).toBeVisible();
    await fits(muse, button("创建目标草稿"));
    await button("选择目标").click();
    await muse.getByRole("button", { name: /release-check/ }).click();
    await expect(muse.getByText("额度暂占")).toBeVisible();
    await expect(muse.getByText("待核销", { exact: true })).toBeVisible();
    await fits(muse, button("批准发布"));
    await button("下一页").click();
    await fits(muse, button("重新核对并应用"));
    await muse.locator(".delivery-stages").scrollIntoViewIfNeeded();
    await page.screenshot({ path: info.outputPath(`delivery-${width}.png`) });
    await button("工单").click();
    await muse.getByLabel("工单 ID", { exact: true }).fill("approved");
    await button("按 ID 复读").click();
    await fits(muse, button("加入批次"));
    await button("加入批次").click();
    await fits(muse, button("启动批次"));
    await button("委派信封").click();
    await muse.locator("summary").filter({ hasText: "scope-api" }).click();
    await fits(muse, button("撤销授权"));
    await sidebar(page, ".is-thread:has-text('Provider settings refactor')");
    await expect(page.locator('[role="tab"][aria-selected="true"]').first()).toContainText("Provider settings refactor");
    await sidebar(page, '[data-page="settings"]');
    await page
      .getByRole("navigation", { name: "设置" })
      .getByRole("button", { name: /^智能体/ })
      .click();
    const agents = page.locator(".agents-page");
    await agents.getByRole("button", { name: "选择父会话" }).click();
    await page.getByRole("option", { name: "session-demo" }).click();
    await fits(agents, agents.getByRole("button", { name: "由父级重派" }));
    await page.screenshot({ path: info.outputPath(`agents-${width}.png`) });
    expect(errors).toEqual([]);
  });
}
