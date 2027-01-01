import { expect, test } from "@playwright/test";

test("Muse keeps keyboard readers in place across polls until they return to the end", async ({ page }) => {
  await page.clock.install();
  await page.goto("/visual.html?locale=zh-CN&project=none&muse=1");
  const open = page.getByRole("button", { name: "机器人", exact: true });
  await expect(open).toBeEnabled();
  // Extend only the visual fixture's short main chat. Each history poll adds a row.
  await page.evaluate(() => {
    const app = window.go!.main.App;
    const original = app.MuseCall;
    let count = 20;
    app.MuseCall = async request => {
      const result = await original(request);
      if (request.operation !== "BotChatHistory" || request.body.chatId !== "main") return result;
      const messages = Array.from({ length: count++ }, (_, i) => ({ seq: i + 1, role: "assistant", text: `检查记录 ${i + 1}` }));
      return { data: { ...result.data as object, messages } };
    };
  });
  await open.click();
  const log = page.getByRole("log", { name: "主对话" });
  const rows = log.locator(".muse-message");
  const poll = async () => {
    const previous = await rows.count();
    await page.clock.fastForward(3100);
    await expect(rows.nth(previous)).toBeAttached();
  };
  const gap = () => log.evaluate(node => node.scrollHeight - node.clientHeight - node.scrollTop);
  await expect(log).toBeVisible();
  expect(await log.evaluate(node => node.scrollTop)).toBeGreaterThan(0);
  expect(await gap()).toBeLessThanOrEqual(1);
  await poll();
  expect(await gap()).toBeLessThanOrEqual(1);

  await log.press("Home");
  await expect.poll(() => log.evaluate(node => node.scrollTop)).toBe(0);
  await poll();
  expect(await log.evaluate(node => node.scrollTop)).toBe(0);
  await expect(log).toBeFocused();
  await log.press("End");
  await expect.poll(gap).toBeLessThanOrEqual(1);
  await poll();
  expect(await gap()).toBeLessThanOrEqual(1);
});
