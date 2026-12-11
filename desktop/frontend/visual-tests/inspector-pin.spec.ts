/**
 * The Agents inspector's subject and pin (module-2-agents DESIGN §8, RC-ENH-02): pinned to thread A,
 * the inspector stays on A while thread B is in front, says so in words, and leaves B's composer
 * settings to B's composer. The production App over the in-memory Core (src/visual/app-stub.ts):
 * "Provider settings refactor" has the subagent "Review provider tests"; "Provider settings in tasks"
 * has none of it.
 */
import { expect, test, type Page } from "@playwright/test";

const A = "Provider settings refactor";
const B = "Provider settings in tasks";
/** A's subagent, as the Run pane's subagent tree lists it. */
const subagentOfA = (page: Page) => page.locator(".inspector").getByRole("button", { name: /^Review provider tests/ });

async function openThread(page: Page, title: string) {
  await page.locator(".sidebar").getByText(title, { exact: true }).first().click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
}

test.beforeEach(async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  // ?tabs=keep: the project's workbench state (tabs and the pin) survives the reload below.
  await page.goto("/visual.html?locale=en&tabs=keep");
  await page.locator(".lc-window").waitFor();
});

test("pinned to A, the inspector stays on A while B is in front, and unpins back to B", async ({ page }) => {
  await openThread(page, A);
  await page.keyboard.press("ControlOrMeta+i");
  const inspector = page.locator(".inspector");
  await inspector.getByRole("radio", { name: "Run" }).click();
  await expect(subagentOfA(page)).toBeVisible();

  const pin = inspector.getByRole("button", { name: "Pin activity panel" });
  await expect(pin).toHaveAttribute("aria-pressed", "false");
  await pin.click();
  await expect(pin).toHaveAttribute("aria-pressed", "true");
  // Pinned to the thread in front: named, nothing to open.
  await expect(inspector.locator(".inspector-subject")).toContainText(`Pinned${A}`);
  await expect(inspector.getByRole("button", { name: `Open ${A}` })).toHaveCount(0);

  await openThread(page, B);
  await expect(inspector.getByRole("button", { name: `Open ${A}` })).toBeVisible();
  await expect(subagentOfA(page)).toBeVisible();
  await expect(inspector.getByText(/pinned to another session/)).toBeVisible();
  await expect(inspector.getByLabel("Model")).toHaveCount(0);
  await expect(inspector.getByLabel("Command", { exact: true })).toBeVisible();

  // The pin outlives a reload: it is kept with the project's tabs. The panel's open state and its
  // pane are window preferences the harness resets, so both are chosen again.
  await page.reload();
  await page.locator(".lc-window").waitFor();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(B);
  if (!(await page.locator(".inspector").isVisible())) await page.keyboard.press("ControlOrMeta+i");
  await page.locator(".inspector").getByRole("radio", { name: "Run" }).click();
  await expect(page.locator(".inspector-subject")).toContainText(`Pinned${A}`);
  await expect(subagentOfA(page)).toBeVisible();

  await page.locator(".inspector").getByRole("button", { name: `Open ${A}` }).click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(A);
  await expect(page.getByRole("button", { name: `Open ${A}` })).toHaveCount(0);

  // Unpinned on B: the strip stays (it names the subject) without the tag, and the panel is B's again.
  await openThread(page, B);
  await page.locator(".inspector").getByRole("button", { name: "Pin activity panel" }).click();
  await expect(page.locator(".inspector-subject")).toHaveText(B);
  await expect(page.locator(".inspector").getByText("Pinned", { exact: true })).toHaveCount(0);
  await expect(subagentOfA(page)).toHaveCount(0);
  await expect(page.locator(".inspector").getByLabel("Max steps")).toBeVisible();
});

test("at its narrowest, the header keeps its tabs whole and the strip keeps its tag and pin, in both languages", async ({ page }) => {
  const long = "Refactor the provider configuration loader so that project scopes resolve first";
  for (const locale of ["en", "zh-CN"]) {
    await page.goto(`/visual.html?locale=${locale}`);
    await page.locator(".lc-window").waitFor();
    // A title too long for the strip, set the way a rename does (Core's session ui key), then re-read.
    // The event carries the workspace generation, as Go's emitter stamps it.
    await page.evaluate(async (title) => {
      const app = window.go!.main.App;
      await app.UpdateSessionUI("session-demo", { title });
      const { workspaceGeneration } = await app.GetState();
      window.__lcxEmit("runtime:event", { type: "run.stopped", sessionId: "session-demo", workspaceGeneration: workspaceGeneration ?? 0 });
    }, long);
    await openThread(page, long);
    await page.keyboard.press("ControlOrMeta+i");
    await page.locator(".inspector .inspector-subject .icon-btn").click();
    await openThread(page, B);
    await page.getByRole("separator", { name: /检查器|inspector/i }).focus();
    await page.keyboard.press("Home");
    await expect.poll(async () => Math.round((await page.locator(".inspector").boundingBox())!.width), locale).toBe(280);
    const problems = await page.evaluate(() => {
      const out: string[] = [];
      const box = document.querySelector(".inspector")!.getBoundingClientRect();
      const head = document.querySelector(".inspector-head")!;
      if (head.scrollWidth > head.clientWidth + 1) out.push("header scrolls");
      // Every tab's word is whole: the tabs give up padding, not letters (the title row's drag reserve once squeezed them).
      for (const tab of head.querySelectorAll('[role="radio"]')) {
        if (tab.scrollWidth > tab.clientWidth) out.push(`tab "${tab.textContent}" clipped`);
      }
      const strip = document.querySelector(".inspector-subject")!;
      if (strip.scrollWidth > strip.clientWidth + 1) out.push("strip scrolls");
      const tag = strip.querySelector(".inspector-subject-tag")!.getBoundingClientRect();
      const title = strip.querySelector(".inspector-subject-title")!;
      const pin = strip.querySelector(".icon-btn")!.getBoundingClientRect();
      if (pin.right > box.right + 1) out.push("pin leaves the pane");
      if (tag.right > title.getBoundingClientRect().left + 1) out.push("tag runs under the title");
      if (title.getBoundingClientRect().right > pin.left + 1) out.push("title runs under the pin");
      if (title.scrollWidth <= title.clientWidth) out.push("long title did not truncate (fixture changed?)");
      return out;
    });
    expect(problems, `subject strip @${locale}`).toEqual([]);
  }
});

test("a picker in the Run pane shows its value whole and gives its description up first", async ({ page }) => {
  await openThread(page, A);
  await page.keyboard.press("ControlOrMeta+i");
  await page.locator(".inspector").getByRole("radio", { name: "Run" }).click();
  const permissions = page.locator(".inspector").getByRole("button", { name: "Permissions" });
  await expect(permissions).toContainText("Workspace");
  for (const width of [320, 280]) {
    if (width === 280) {
      await page.getByRole("separator", { name: /inspector/i }).focus();
      await page.keyboard.press("Home");
    }
    await expect.poll(async () => Math.round((await page.locator(".inspector").boundingBox())!.width)).toBe(width);
    const clip = await permissions.evaluate((trigger) => {
      const [value, description] = [trigger.querySelector(".desktop-select-trigger-copy > span")!, trigger.querySelector(".desktop-select-trigger-copy small")!];
      return { value: value.scrollWidth > value.clientWidth, description: description.scrollWidth > description.clientWidth };
    });
    // English's description is wider than the pane: it is the part that gives way.
    expect(clip, `@${width}`).toEqual({ value: false, description: true });
  }
});
