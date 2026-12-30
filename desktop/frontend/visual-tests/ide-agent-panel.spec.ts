/**
 * The IDE's Agent panel (docs/desktop-2.0/module-3-ide/DESIGN.md §3, DESIGN_DECISIONS.md LC-D12): the
 * IDE workspace's right-hand column, showing a conversation of the same Core session the Agents
 * workspace shows, with tabs of its own. Runs the real App over the in-memory Core in
 * src/visual/app-stub.ts and reaches everything the way a person does: keys, the panel's own buttons.
 */
import { expect, test, type Page } from "@playwright/test";

// A thread's composer continues it (CP-F07): its prompt says so, idle or while the run goes on.
const FOLLOW_UP = /^(Follow up on this thread…|Running; draft your follow-up…)$/;

async function open(page: Page, width = 1440, query = "") {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=en${query}`);
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150);
}

const segment = (page: Page, name: "Agents" | "IDE") =>
  page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: new RegExp(`^${name}\\b`) });

async function toIde(page: Page) {
  await page.keyboard.press("Control+Meta+2");
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
}

const panel = (page: Page) => page.locator(".agent-panel");
const panelTabs = (page: Page) => panel(page).getByRole("tab");
const newConversation = (page: Page) => panel(page).getByRole("textbox", { name: "Ask the agent or hand over a task" });
const calls = (page: Page) => page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.splice(0));

/** Opens a conversation in the panel from its Recent menu. */
async function openInPanel(page: Page, title: string) {
  await panel(page).getByRole("button", { name: "Recent conversations" }).click();
  await page.getByRole("menuitemradio", { name: new RegExp(title) }).click();
  await expect(panelTabs(page).filter({ hasText: title })).toHaveAttribute("aria-selected", "true");
}

test("the IDE opens with the Agent panel beside the editors, and a conversation chosen there stays in the IDE", async ({ page }) => {
  await open(page);
  await toIde(page);
  // Docked in the window's right-hand column, on a new conversation, without taking the keyboard: the
  // composer there does not focus itself as the Agents home's does (DESIGN.md §3.3).
  await expect(page.locator(".inspector-slot .agent-panel")).toBeVisible();
  await expect(newConversation(page)).toBeVisible();
  await expect(newConversation(page)).not.toBeFocused();

  await openInPanel(page, "Session tags migration");
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
  await expect(panel(page).getByRole("textbox", { name: FOLLOW_UP })).toBeVisible();

  // The panel's tabs are its own: the Agents title row did not gain one.
  await page.keyboard.press("Control+Meta+1");
  await expect(page.locator(".lc-window > .toolbar").getByRole("tab", { name: /Session tags migration/ })).toHaveCount(0);
});

test("the terminal opens under the editors and grows there: the panel keeps its height and its composer at the bottom", async ({ page }) => {
  await open(page);
  await toIde(page);
  await openInPanel(page, "Provider settings refactor");
  const box = (selector: string) => page.locator(selector).first().boundingBox();
  const before = (await box(".agent-panel"))!;
  await page.keyboard.press("Control+Backquote");
  await expect(page.locator(".bottom-dock")).toBeVisible();
  const after = (await box(".agent-panel"))!;
  const dock = (await box(".bottom-dock"))!;
  const editors = (await box(".main-pane"))!;
  expect(after).toEqual(before);
  expect(Math.round(dock.x + dock.width)).toBe(Math.round(editors.x + editors.width));
  expect(dock.x + dock.width).toBeLessThan(after.x);

  // Dragged taller by its separator, the terminal takes the editors' height, never the panel's.
  const grip = (await page.getByRole("separator", { name: "Resize terminal" }).boundingBox())!;
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
  await page.mouse.down();
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2 - 120, { steps: 6 });
  await page.mouse.up();
  const taller = (await box(".bottom-dock"))!;
  expect(taller.height).toBeGreaterThan(dock.height + 100);
  expect((await box(".agent-panel"))!).toEqual(before);
  expect(Math.round((await box(".main-pane"))!.height)).toBe(Math.round(editors.height - (taller.height - dock.height)));
});

test("a switch leaves the panel's conversation as it was: only visibility subscriptions, the same tabs, the draft", async ({ page }) => {
  await open(page);
  await toIde(page);
  await openInPanel(page, "Provider settings refactor");
  const composer = panel(page).getByRole("textbox", { name: FOLLOW_UP, includeHidden: true });
  await composer.fill("draft typed in the panel");
  // The baseline comes after the stub's start-up runtime events, which the app answers with reads,
  // and after calls have stopped for two 250ms windows in a row (as in workspace-modes.spec.ts): a
  // fixed sleep let those reads land in the switch count on a loaded machine.
  await page.waitForFunction(() => (window as unknown as { __lcxEventsDelivered?: boolean }).__lcxEventsDelivered === true);
  for (let empty = 0, round = 0; empty < 2; round++) {
    expect(round, "calls never went quiet").toBeLessThan(40);
    await page.waitForTimeout(250);
    empty = (await calls(page)).length ? 0 : empty + 1;
  }

  for (let round = 0; round < 3; round++) {
    await page.keyboard.press("Control+Meta+1");
    await expect(segment(page, "Agents")).toHaveAttribute("aria-checked", "true");
    await toIde(page);
  }
  await page.waitForTimeout(300);
  // A remounted conversation would read its task state, messages and workflow again.
  const switches = await calls(page);
  expect(switches.sort(), "only one visibility and stream update per switch").toEqual([
    ...Array(6).fill("ShowThread"), ...Array(6).fill("WatchReplies"),
  ]);
  await expect(composer).toHaveValue("draft typed in the panel");
  await expect(panelTabs(page).filter({ hasText: "Provider settings refactor" })).toHaveAttribute("aria-selected", "true");
});

test("⌘L puts the caret in the panel's composer; Escape in an empty composer hands it back to the editor", async ({ page }) => {
  await open(page);
  await toIde(page);
  await page.keyboard.press("ControlOrMeta+l");
  await expect(newConversation(page)).toBeFocused();

  // Escape keeps the caret while there is text (an input method's marked text is text too).
  await page.keyboard.type("x");
  await page.keyboard.press("Escape");
  await expect(newConversation(page)).toBeFocused();
  await page.keyboard.press("Backspace");

  await page.keyboard.press("Escape");
  await expect(page.locator("[data-ide-group]").first()).toBeFocused();
});

test("⌘I and ⌥⌘B close and reopen the panel, and the IDE remembers it closed", async ({ page }) => {
  await open(page, 1440, "&tabs=keep");
  await toIde(page);
  await expect(panel(page)).toBeVisible();
  await page.keyboard.press("ControlOrMeta+i");
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("Alt+ControlOrMeta+b");
  await expect(panel(page)).toBeVisible();
  await page.locator(".lc-window > .toolbar").getByRole("button", { name: /^Agent panel/ }).click();
  await expect(panel(page)).toBeHidden();

  await open(page, 1440, "&tabs=keep");
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("ControlOrMeta+i");
  await expect(panel(page)).toBeVisible();
});

test("a window too narrow to dock keeps the panel closed until ⌘L opens it as a drawer", async ({ page }) => {
  await open(page, 768);
  await toIde(page);
  await expect(panel(page)).toBeHidden();
  await page.keyboard.press("ControlOrMeta+l");
  await expect(page.locator(".drawer .agent-panel")).toBeVisible();
  await expect(newConversation(page)).toBeFocused();
  // In a drawer, Escape is the drawer's: it closes.
  await page.keyboard.press("Escape");
  await expect(panel(page)).toBeHidden();
});

// M1S3-IR-O5: the right-hand drawer unmounts when closed, and loses nothing the person typed: the
// unsent draft lives in the window's conversation state (App.tsx useConversation), not in the panel.
test("a closed Agent panel drawer keeps the unsent draft for when ⌘L opens it again", async ({ page }) => {
  await open(page, 768);
  await toIde(page);
  await page.keyboard.press("ControlOrMeta+l");
  await expect(newConversation(page)).toBeFocused();
  await newConversation(page).fill("half a request for the agent");
  await page.keyboard.press("Escape");
  await expect(page.locator(".drawer-end")).toHaveCount(0);
  await page.keyboard.press("ControlOrMeta+l");
  await expect(newConversation(page)).toHaveValue("half a request for the agent");
});

test("⌘L in the editor quotes the selection into the panel's composer as an excerpt, and sends it as message text", async ({ page }) => {
  await open(page);
  await toIde(page);
  await page.getByRole("tree", { name: "Explorer" }).getByRole("treeitem", { name: "README.md", exact: true }).click();
  const code = page.locator(".code-view-host[data-ready]");
  await expect(code.locator(".view-line", { hasText: "# LumenCortex Desktop" })).toBeVisible({ timeout: 20_000 });
  // Nothing selected: ⌘L only moves the keyboard to the composer.
  await code.locator(".view-line").first().click();
  await page.keyboard.press("ControlOrMeta+l");
  await expect(newConversation(page)).toBeFocused();
  const quotes = panel(page).getByRole("list", { name: "Editor selection excerpts" });
  await expect(quotes).toHaveCount(0);

  // Lines 1-3 selected by keyboard; the selection ends at the start of line 4, which it does not take.
  // Monaco binds cursorTop to Meta+ArrowUp on macOS and Control+Home on Linux/Windows
  // (Control+ArrowUp scrolls the viewport on Linux instead of moving the cursor).
  const cursorTop = process.platform === "darwin" ? "Meta+ArrowUp" : "Control+Home";
  await code.locator(".view-line").first().click();
  await page.keyboard.press(cursorTop);
  for (let i = 0; i < 3; i += 1) await page.keyboard.press("Shift+ArrowDown");
  await page.keyboard.press("ControlOrMeta+l");
  await expect(newConversation(page)).toBeFocused();
  const chip = quotes.getByRole("listitem");
  await expect(chip).toHaveText("README.md:1-3");
  await expect(chip).toHaveAttribute("title", /^Editor selection excerpt: README\.md, lines 1-3\nProject checkout · revision .+\nSent as message text, not a reference Core recorded$/);
  // The same selection again is the same excerpt.
  await code.locator(".view-line").first().click();
  await page.keyboard.press(cursorTop);
  for (let i = 0; i < 3; i += 1) await page.keyboard.press("Shift+ArrowDown");
  await page.keyboard.press("ControlOrMeta+l");
  await expect(chip).toHaveCount(1);
  // It is not a file attachment: the attach control counts none.
  await expect(panel(page).getByRole("button", { name: "Context" }).locator(".count-badge")).toHaveCount(0);

  await newConversation(page).fill("What does this say?");
  await newConversation(page).press("Enter");
  await expect(quotes).toHaveCount(0);
  // The thread is titled by what was typed; the message carries the excerpt under its header.
  await expect(panelTabs(page).filter({ hasText: "What does this say?" })).toHaveAttribute("aria-selected", "true");
  await expect(panel(page).getByRole("heading", { name: "What does this say?", exact: true })).toBeVisible();
  const sent = panel(page).locator(".msg-user-bubble");
  await expect(sent).toContainText("Excerpts I selected in my editor (client excerpts, not references Core recorded):");
  await expect(sent).toContainText(/README\.md:1-3 \(Project checkout, revision \S+ when read\)/);
  await expect(sent).toContainText("# LumenCortex Desktop");
});
