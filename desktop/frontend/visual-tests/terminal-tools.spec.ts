import { expect, test } from "@playwright/test";

for (const [locale, theme] of [["en", "light"], ["zh-CN", "dark"]] as const) {
  test(`terminal tools stay in reach with eight shells (${locale}, ${theme})`, async ({ page }) => {
    const en = locale === "en";
    await page.setViewportSize({ width: 560, height: 800 });
    await page.emulateMedia({ reducedMotion: "reduce", colorScheme: theme });
    await page.goto(`/visual.html?locale=${locale}&theme=${theme}`);
    await page.locator(".lc-window").waitFor();
    await page.keyboard.press("Control+Backquote");
    const dock = page.locator(".bottom-dock");
    const header = dock.locator(".terminal-head");
    const input = dock.locator(".terminal-instance:visible .xterm-helper-textarea");
    const selected = header.getByRole("tab", { selected: true });
    await expect(input).toBeFocused();
    await page.keyboard.press("Alt+F10");
    await expect(selected).toBeFocused();
    await expect(selected).toHaveAccessibleName(/^1[:：]/);
    await page.keyboard.press("Enter");
    await expect(input).toBeFocused();
    const add = header.getByRole("button", { name: en ? /^Add terminal/ : /^添加终端/ });
    for (let count = 1; count < 8; count++) await add.click();
    await expect(add).toBeDisabled();
    await expect(selected).toHaveAccessibleName(/^8[:：]/);
    await expect(dock.locator(".xterm")).toHaveCount(8);

    const tools = dock.getByRole("group", { name: en ? "Terminal output tools" : "终端输出工具" });
    await expect(tools).toBeVisible();
    for (const width of [1440, 1180, 820, 560]) {
      await page.setViewportSize({ width, height: 800 });
      await expect(header.locator(".terminal-tab.is-on")).toBeInViewport({ ratio: 0.99 });
      const bounds = await dock.evaluate((element) => {
        const head = element.querySelector<HTMLElement>(".terminal-head")!;
        const line = head.getBoundingClientRect();
        const rail = element.querySelector(".terminal-tools")!.getBoundingClientRect();
        const host = element.querySelector(".terminal-instance:not([hidden]) .terminal-host")!.getBoundingClientRect();
        const buttons = head.querySelectorAll(":scope > button, .terminal-tab.is-on button");
        return {
          overflow: head.scrollWidth - head.clientWidth,
          centers: Array.from(buttons).map((button) => {
            const box = button.getBoundingClientRect();
            return Math.abs(box.top + box.height / 2 - line.top - line.height / 2);
          }),
          leftStrip: rail.right <= host.left && rail.top >= line.bottom && rail.height > rail.width,
        };
      });
      expect(bounds.overflow).toBeLessThanOrEqual(1);
      expect(Math.max(...bounds.centers)).toBeLessThanOrEqual(1);
      expect(bounds.leftStrip).toBe(true);
    }

    const chooser = header.getByRole("button", { name: en ? "Switch terminal" : "切换终端" });
    await chooser.press("ArrowDown");
    const menu = page.getByRole("menu", { name: en ? "Switch terminal" : "切换终端" });
    await expect(menu.getByRole("menuitemradio", { checked: true })).toHaveAccessibleName(/^8[:：]/);
    await page.keyboard.press("Home");
    await page.keyboard.press("Enter");
    await expect(selected).toHaveAccessibleName(/^1[:：]/);
    await expect(input).toBeFocused();
    const actions = header.getByRole("button", { name: en ? "Terminal actions" : "终端操作" });
    await actions.press("Enter");
    await expect(page.getByRole("menuitem", { name: en ? /^Restart terminal/ : /^重启终端/ })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(actions).toBeFocused();
    await tools.getByRole("button", { name: en ? "Scroll to bottom" : "滚动到底部" }).click();
    await expect(input).toBeFocused();
    await dock.screenshot({ path: test.info().outputPath(`terminal-${theme}-560.png`) });
    await header.getByRole("button", { name: en ? /^Close terminal/ : /^关闭终端/ }).click();
    await expect(dock).toBeHidden();
    await page.keyboard.press("Control+Backquote");
    await expect(input).toBeFocused();
    await expect(dock.locator(".xterm")).toHaveCount(8);
    await expect(selected).toHaveAccessibleName(/^1[:：]/);
  });
}
