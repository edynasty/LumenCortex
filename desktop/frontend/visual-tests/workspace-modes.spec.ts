/**
 * The Agents and IDE workspaces (docs/desktop-2.0/module-1-shell/DESIGN.md §6): one window, both
 * workspaces mounted, the switch in the title row. Runs the real App over the in-memory Core in
 * src/visual/app-stub.ts, whose project checkout has a small file tree, lines to search and a Git
 * status that staging changes, and reaches everything the way a person does: the switch, its keys,
 * the activity bar, the trees and lists, the editor tabs.
 */
import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, width = 1440, { motion = false } = {}) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: motion ? "no-preference" : "reduce" });
  await page.goto("/visual.html?locale=en");
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150);
}

const segment = (page: Page, name: "Agents" | "IDE") =>
  page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: new RegExp(`^${name}\\b`) });

async function toIde(page: Page) {
  await segment(page, "IDE").click();
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
}

const editorTabs = (page: Page) => page.getByRole("tablist", { name: "Open editors" });
const explorer = (page: Page) => page.getByRole("tree", { name: "Explorer" });

test("the moving thumb lands on the selected segment after rapid switching and compact resize", async ({ page }) => {
  await open(page, 1440, { motion: true });
  for (const width of [1440, 560, 1180]) {
    await page.setViewportSize({ width, height: 850 });
    for (const name of ["IDE", "Agents", "IDE"] as const) await segment(page, name).click();
    await expect.poll(async () => page.locator(".mode-switch").evaluate((group) => {
      const buttons = Array.from(group.querySelectorAll(".mode-seg"), (button) => button.getBoundingClientRect());
      const active = group.querySelector('[aria-checked="true"]')!.getBoundingClientRect();
      const thumb = group.querySelector(".mode-switch-thumb")!.getBoundingClientRect();
      return Math.max(Math.abs(buttons[0].width - buttons[1].width), Math.abs(active.left - thumb.left), Math.abs(active.right - thumb.right));
    })).toBeLessThan(1);
    await segment(page, "Agents").click();
  }
});

test("a switch keeps the Agents composer's draft and focus, and the one terminal, in both workspaces", async ({ page }) => {
  await open(page);
  await page.keyboard.press("Control+Backquote");
  await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
  // A remounted terminal is a new xterm element: this mark would be gone, and so would the shell.
  await page.locator(".xterm").evaluate((element) => {
    (element as HTMLElement).dataset.probe = "first-shell";
  });

  const composer = page.getByRole("textbox", { name: /Describe a coding task/, includeHidden: true });
  await composer.fill("Draft that must survive the switch");
  await page.keyboard.press("Control+Meta+2");
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
  // Made from the composer, the switch is spoken: the caret lands in the IDE, which does not say so.
  await expect(page.locator(".lc-window > .toolbar [role='status']")).toHaveText("IDE View");
  await expect(page.getByRole("navigation", { name: "IDE views" })).toBeVisible();
  await expect(composer).toBeHidden();
  // The IDE remembers its own panel state: closed until opened here; then it is the same shell.
  await expect(page.locator(".bottom-dock")).toBeHidden();
  await page.locator(".lc-window > .toolbar").getByRole("button", { name: /^Terminal/ }).click();
  await expect(page.locator(".xterm")).toHaveAttribute("data-probe", "first-shell");
  await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
  await page.keyboard.press("Control+Backquote");
  await expect(page.locator(".bottom-dock")).toBeHidden();

  await explorer(page).getByRole("treeitem", { name: "README.md", exact: true }).click();
  await page.keyboard.press("Control+Meta+1");
  await expect(segment(page, "Agents")).toHaveAttribute("aria-checked", "true");
  await expect(page.locator(".lc-window > .toolbar [role='status']")).toHaveText("Agents View");
  await expect(composer).toBeVisible();
  await expect(composer).toHaveValue("Draft that must survive the switch");
  await expect(page.locator(".xterm")).toHaveAttribute("data-probe", "first-shell");
  await expect(page.locator(".bottom-dock")).toBeVisible();
  await composer.focus();

  // Out and back with the keyboard from the composer: focus comes back to it, not to the window.
  await page.keyboard.press("Control+Meta+2");
  await expect(editorTabs(page).getByRole("tab", { name: "README.md, Preview" })).toBeVisible();
  await page.keyboard.press("Control+Meta+1");
  await expect(composer).toBeFocused();
});

test("a switch updates only the visible thread and its reply stream, leaving runtime and terminal alone", async ({ page }) => {
  await open(page);
  const calls = () => page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.splice(0));
  // Every call made until none has come for two 250ms windows in a row. A fixed sleep let reads that
  // belong to an earlier step (the stub's start-up events, a slow first visit) land in a later step's
  // count on a loaded machine; waiting longer can only catch more, so the counts below stay strict.
  const quiet = async () => {
    const seen: string[] = [];
    for (let empty = 0, round = 0; empty < 2; round++) {
      expect(round, "calls never went quiet").toBeLessThan(40);
      await page.waitForTimeout(250);
      const next = await calls();
      seen.push(...next);
      empty = next.length ? 0 : empty + 1;
    }
    return seen;
  };
  // A running thread in front and the terminal open: what a switch could stop, restart or resend.
  await page.locator(".sidebar .side-row.is-thread", { hasText: "Provider settings refactor" }).click();
  await expect(page.locator(".sidebar .is-thread[aria-current=page]")).toContainText("Provider settings refactor");
  await page.keyboard.press("Control+Backquote");
  await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
  // The stub's start-up runtime events are answered with reads; they belong before the baseline.
  await page.waitForFunction(() => (window as unknown as { __lcxEventsDelivered?: boolean }).__lcxEventsDelivered === true);
  await quiet();
  // The IDE's first appearance reads what its views show (files, Git status); once, and only reads.
  await page.keyboard.press("Control+Meta+2");
  await expect(explorer(page)).toBeVisible();
  await page.keyboard.press("Control+Meta+1");
  await expect(segment(page, "Agents")).toHaveAttribute("aria-checked", "true");
  const firstVisit = await quiet();
  expect(firstVisit.filter((name) => /^(Start|Continue|Cancel|Stop|Retry|Approve|Apply|Remove|Delete|Open)/.test(name)), "writes on the first visit").toEqual([]);

  for (let round = 0; round < 3; round++) {
    await page.keyboard.press("Control+Meta+2");
    await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
    await segment(page, "Agents").click();
    await expect(segment(page, "Agents")).toHaveAttribute("aria-checked", "true");
  }
  const switches = await quiet();
  expect(switches.filter((name) => name !== "ShowThread" && name !== "WatchReplies"), "No reads or mutations beyond visibility subscriptions").toEqual([]);
  for (const method of ["ShowThread", "WatchReplies"]) {
    expect(switches.filter((name) => name === method), `one ${method} update per switch`).toHaveLength(6);
  }
  await expect(page.locator(".sidebar .is-thread[aria-current=page] .lumen-indicator")).toBeVisible();

  // A real size change still reaches the shell, and once: the panel 48px taller has more rows.
  await page.getByRole("separator", { name: "Resize terminal" }).focus();
  await page.keyboard.press("Shift+ArrowUp");
  expect(await quiet(), "Core calls made by a taller terminal").toEqual(["TerminalResize"]);

  // Host baseline TAB-01 (docs/desktop-2.0/host-integration/BASELINE.md), with the whole shell mounted:
  // closing the running thread's tab is a view change. It may read what the next tab shows (Get / List /
  // Read / Recent / Query / Search / Inspect / Describe calls) and move the window's event watch to it
  // (WatchSessionEvents, a read stream); anything else - a stop, delete, interrupt, restart, release or
  // write - fails it.
  const runningTab = page.getByRole("tab", { name: /Provider settings refactor/ });
  await expect(runningTab).toHaveCount(1);
  await page.keyboard.press("ControlOrMeta+w");
  await expect(runningTab).toHaveCount(0);
  const read = /^(Get|List|Read|Recent|Query|Search|Inspect|Describe|Watch)|^HarnessCatalog$/;
  expect((await quiet()).filter((name) => name !== "ShowThread" && !read.test(name)), "Closing a running tab changes only its visibility and reads").toEqual([]);
  await expect(page.locator(".xterm-helper-textarea")).toHaveCount(1);
});

test("the caret the window opened with comes back: the composer's first-paint focus survives a round trip", async ({ page }) => {
  // Normal motion here; the test above runs with reduced motion, where the arriving workspace must be
  // focusable in the same frame it is shown.
  await open(page, 1440, { motion: true });
  const composer = page.getByRole("textbox", { name: /Describe a coding task/, includeHidden: true });
  await expect(composer).toBeFocused();
  await page.keyboard.type("typed before any switch");
  await page.keyboard.press("Control+Meta+2");
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
  await page.keyboard.press("Control+Meta+1");
  await expect(composer).toBeFocused();
  await page.keyboard.type(", and after it");
  await expect(composer).toHaveValue("typed before any switch, and after it");
});

test("each workspace keeps its own sidebar: folding the IDE's side bar leaves the Agents sidebar open", async ({ page }) => {
  await open(page);
  await toIde(page);
  await expect(page.locator(".lc-window")).toHaveClass(/has-sidebar/);
  // VS Code's activity bar: the current view's own button folds the side bar.
  await page.getByRole("navigation", { name: "IDE views" }).getByRole("button", { name: /^Explorer/ }).click();
  await expect(page.locator(".lc-window")).toHaveClass(/no-sidebar/);

  await segment(page, "Agents").click();
  await expect(page.locator(".lc-window")).toHaveClass(/has-sidebar/);
  await expect(page.locator(".sidebar").getByText("Upgrade SQLite driver", { exact: true })).toBeVisible();

  await segment(page, "IDE").click();
  await expect(page.locator(".lc-window")).toHaveClass(/no-sidebar/);
  // Another view's key unfolds it on that view.
  await page.keyboard.press("ControlOrMeta+Shift+f");
  await expect(page.locator(".lc-window")).toHaveClass(/has-sidebar/);
  await expect(page.getByRole("textbox", { name: "Search the project" })).toBeFocused();
});

test("a switch gives the sidebar the other workspace's width at once instead of animating it", async ({ page }) => {
  await open(page, 1440, { motion: true });
  const agentsWidth = (await page.locator(".sidebar-slot").boundingBox())!.width;
  await toIde(page);
  const handle = page.getByRole("separator", { name: "Resize sidebar" });
  await handle.focus();
  // Two large steps: 264 → 360, inside the 380 maximum.
  for (let i = 0; i < 2; i += 1) await page.keyboard.press("Shift+ArrowRight");
  const slotWidth = () => page.evaluate(() => {
    const { promise, resolve } = Promise.withResolvers<number>();
    requestAnimationFrame(() => resolve(document.querySelector<HTMLElement>(".sidebar-slot")!.getBoundingClientRect().width));
    return promise;
  });
  await page.waitForTimeout(400); // the keyboard resize itself animates; let it land
  expect(await slotWidth()).toBe(360);

  await segment(page, "Agents").click();
  expect(await slotWidth(), "the Agents width in the first frame after the switch").toBe(agentsWidth);
  await segment(page, "IDE").click();
  expect(await slotWidth(), "the IDE width in the first frame after the switch").toBe(360);
});

for (const width of [1440, 560]) {
  test(`@${width}: the other workspace's segment counts what waits there, in words and a shape`, async ({ page }) => {
    await open(page, width);
    // The fixture's sidebar lists one thread waiting for approval and one that failed.
    await expect(segment(page, "IDE")).toHaveAccessibleName("IDE");
    await expect(page.locator(".mode-pulse")).toHaveCount(0);
    await toIde(page);
    const agents = segment(page, "Agents");
    await expect(agents).toHaveAccessibleName("Agents, 2 waiting: 1 needs approval, 1 failed");
    await expect(agents.locator(".mode-pulse")).toHaveText("2");
    await expect(agents.locator(".mode-pulse")).toHaveClass(/is-approval/);
    if (width >= 880) await expect(agents.locator(".mode-pulse svg")).toHaveCount(1);
  });
}

for (const width of [1440, 560]) {
  test(`@${width}: the badge opens the inbox under it; a gate is approved in place, a row opens its session in Agents`, async ({ page }) => {
    await open(page, width);
    await toIde(page);
    const badge = page.getByRole("button", { name: "Agents, 2 waiting: 1 needs approval, 1 failed. Open inbox" });
    await expect(badge).toHaveAttribute("aria-expanded", "false");
    // The hit area covers the drawn badge: a click on the pill itself lands on the button.
    const pill = await page.locator(".mode-pulse").boundingBox();
    await page.mouse.click(pill!.x + pill!.width / 2, pill!.y + pill!.height / 2);
    const inbox = page.getByRole("dialog", { name: "Needs you" });
    await expect(inbox).toBeVisible();
    await expect(badge).toHaveAttribute("aria-expanded", "true");
    await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
    const box = (await inbox.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(8);
    expect(box.x + box.width).toBeLessThanOrEqual(width - 8);
    expect(box.y).toBeGreaterThan(pill!.y + pill!.height);

    // Waiting for approval first, then failed; the gate row names the gate and carries the action.
    const rows = inbox.getByRole("listitem");
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText("Apply migration 0007_session_tags");
    await expect(rows.nth(0).getByRole("button", { name: "Approve and continue: Apply migration 0007_session_tags" })).toBeVisible();
    await expect(rows.nth(1).getByRole("button")).toHaveCount(1);
    await expect(rows.nth(0).locator(".brief-row")).toBeFocused();

    await page.keyboard.press("Escape");
    await expect(inbox).toBeHidden();
    await expect(badge).toBeFocused();

    await badge.click();
    await rows.nth(0).getByRole("button", { name: /^Approve and continue/ }).click();
    await expect.poll(() => page.evaluate(() => (window as unknown as { __lcxCalls: string[] }).__lcxCalls.filter((name) => name === "ApproveWorkflowGate" || name === "StartAgent"))).toEqual(["ApproveWorkflowGate", "StartAgent"]);
    await expect(rows.nth(0)).toHaveClass(/is-leaving/);

    await rows.nth(1).locator(".brief-row").click();
    await expect(inbox).toBeHidden();
    await expect(segment(page, "Agents")).toHaveAttribute("aria-checked", "true");
    await expect(page.locator(".lc-window > .toolbar").getByRole("tab", { name: /Upgrade SQLite driver/ })).toHaveAttribute("aria-selected", "true");
  });
}

test("Explorer: a click previews a file, another click replaces it, a double-click keeps it; ⌘W and ⇧⌘T act on editors", async ({ page }) => {
  await open(page);
  await toIde(page);
  const tree = explorer(page);
  await tree.getByRole("treeitem", { name: "README.md", exact: true }).click();
  await expect(editorTabs(page).getByRole("tab", { name: "README.md, Preview" })).toBeVisible();
  // Core reads the file (CORE-REQ-02) and the VS Code editor shows it, read-only and highlighted.
  const code = page.locator(".code-view-host[data-ready]");
  await expect(code.locator(".view-line", { hasText: "# LumenCortex Desktop" })).toBeVisible({ timeout: 20_000 });
  await expect(page.getByText("Read-only", { exact: true })).toBeVisible();
  // The accessible name says read-only; an attempted edit changes nothing and says why.
  const input = page.getByRole("textbox", { name: "README.md (read-only)" });
  await code.locator(".view-line").first().click();
  await page.keyboard.type("x");
  await expect(code.locator(".monaco-editor-overlaymessage")).toHaveText("Editing and saving need Core's host write, which is not authorised yet.");
  await expect(code.locator(".view-line").first()).toHaveText(/^#\s+LumenCortex\s+Desktop$/);
  await expect(input).toBeFocused();
  await input.press("Escape");

  await tree.getByRole("treeitem", { name: "go.mod", exact: true }).click();
  await expect(editorTabs(page).getByRole("tab")).toHaveCount(1);
  await expect(editorTabs(page).getByRole("tab", { name: "go.mod, Preview" })).toBeVisible();
  await tree.getByRole("treeitem", { name: "go.mod", exact: true }).dblclick();
  await expect(editorTabs(page).getByRole("tab", { name: "go.mod", exact: true })).toBeVisible();

  await tree.getByRole("treeitem", { name: "internal", exact: true }).click();
  await tree.getByRole("treeitem", { name: "backend", exact: true }).click();
  await tree.getByRole("treeitem", { name: "runtime.go", exact: true }).click();
  await expect(editorTabs(page).getByRole("tab")).toHaveCount(2);
  await expect(page.getByRole("navigation", { name: "internal/backend/runtime.go" })).toBeVisible();
  await expect(code.locator(".view-line", { hasText: /^package\s+backend$/ })).toBeVisible();
  // TextMate tokens, not one colour: the grammar and theme extensions registered.
  await expect.poll(() => code.locator(".view-line span span[class^='mtk']").evaluateAll((spans) => new Set(spans.map((span) => span.className.split(" ")[0])).size)).toBeGreaterThan(3);

  await tree.getByRole("treeitem", { name: "frontend", exact: true }).click();
  await tree.getByRole("treeitem", { name: "src", exact: true }).click();
  await tree.getByRole("treeitem", { name: "logo.png", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Binary file, contents not shown" })).toBeVisible();
  await tree.getByRole("treeitem", { name: "runtime.go", exact: true }).click();

  await page.keyboard.press("ControlOrMeta+w");
  await expect(editorTabs(page).getByRole("tab")).toHaveCount(1);
  await page.keyboard.press("ControlOrMeta+w");
  await expect(page.getByRole("heading", { name: "No editor is open" })).toBeVisible();
  expect(await page.evaluate(() => (window as unknown as { __lcxHideWindowCalls?: number }).__lcxHideWindowCalls ?? 0)).toBe(0);
  await page.keyboard.press("ControlOrMeta+Shift+t");
  await expect(editorTabs(page).getByRole("tab", { name: "go.mod", exact: true })).toBeVisible();
});

test("Search finds text, groups it by file and opens a result at its line", async ({ page }) => {
  await open(page);
  await toIde(page);
  await page.keyboard.press("ControlOrMeta+Shift+f");
  const input = page.getByRole("textbox", { name: "Search the project" });
  await expect(input).toBeFocused();
  await input.fill("Runtime");
  await input.press("Enter");
  const view = page.getByRole("region", { name: "Search" });
  await expect(view.getByText("2 results in 1 file")).toBeVisible();
  await view.getByTitle("internal/backend/runtime.go:42").click();
  await expect(editorTabs(page).getByRole("tab", { name: "runtime.go, internal/backend, Preview" })).toBeVisible();
  // The editor puts the cursor on the hit's line and scrolls it into view.
  const hit = page.locator(".code-view-host[data-ready] .view-line", { hasText: "// StartRuntime runs the engine's background work" });
  await expect(hit).toBeVisible({ timeout: 20_000 });
  await expect(page.locator(".code-view-host .line-numbers.active-line-number")).toHaveText("42");
});

test("Source Control stages and unstages from the lists and opens a change as a diff", async ({ page }) => {
  await open(page);
  await toIde(page);
  await page.keyboard.press("Control+Shift+g");
  const view = page.getByRole("region", { name: "Source Control" });
  await expect(view.getByRole("group", { name: "Staged Changes (1)" })).toBeVisible();
  await expect(view.getByRole("group", { name: "Changes (2)" })).toBeVisible();

  const row = view.getByRole("group", { name: /^Changes/ }).locator(".ide-scm-row").filter({ has: page.getByTitle("frontend/src/styles/tokens.css") });
  await row.hover();
  await row.getByRole("button", { name: "Stage" }).click();
  // No optimistic update: the lists change because Core's status changed.
  await expect(view.getByRole("group", { name: "Staged Changes (2)" })).toBeVisible();
  await expect(view.getByRole("group", { name: "Changes (1)" })).toBeVisible();

  const staged = view.getByRole("group", { name: /^Staged Changes/ }).locator(".ide-scm-row").filter({ has: page.getByTitle("frontend/src/styles/tokens.css") });
  await staged.hover();
  await staged.getByRole("button", { name: "Unstage" }).click();
  await expect(view.getByRole("group", { name: "Changes (2)" })).toBeVisible();

  await view.getByTitle("docs/architecture.md").click();
  await expect(editorTabs(page).getByRole("tab", { name: /^architecture\.md \(Index\)/ })).toBeVisible();
  await expect(page.locator(".ide-group").getByText("new line").first()).toBeVisible();
});

test("Go to File works from the Agents workspace and brings the IDE forward with the file open", async ({ page }) => {
  await open(page);
  await page.keyboard.press("ControlOrMeta+p");
  const dialog = page.getByRole("dialog", { name: "Go to File" });
  await expect(dialog).toBeVisible();
  await page.keyboard.type("worktree");
  await expect(dialog.getByRole("option", { name: /worktree\.go/ })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(segment(page, "IDE")).toHaveAttribute("aria-checked", "true");
  await expect(editorTabs(page).getByRole("tab", { name: "worktree.go, internal/backend" })).toBeVisible();

  // In the IDE the command center names what the IDE works on and opens the same search.
  await expect(page.getByRole("group", { name: "The checkout the IDE works on" })).toContainText("Project checkout");
  const center = page.getByRole("button", { name: /^Go to File: lumencortex/ });
  await center.click();
  await expect(dialog).toBeVisible();
});

// INN-TETHER (module-3-ide/DESIGN.md §4): the IDE follows the session brought to the front, works on
// its worktree, says so in the title row and the Explorer, and can be pinned elsewhere. A running
// shell never changes directory: it is marked as not the IDE's, and a new one starts where the IDE is.
test("the IDE follows a worktree session, can be pinned to the project checkout, and never moves a running shell", async ({ page }) => {
  await open(page);
  await page.getByRole("button", { name: /^Provider settings refactor · Active/ }).first().click();
  await toIde(page);
  const where = page.getByRole("group", { name: "The checkout the IDE works on" });
  const checkout = where.getByRole("button", { name: /^The checkout the IDE works on: lumencortex\/demo\. Following/ });
  await expect(checkout).toBeVisible();
  await expect(page.locator(".ide-view-head")).toContainText("lumencortex/demo");

  await page.keyboard.press("Control+Backquote");
  const terminalHead = page.locator(".terminal-head");
  await expect(terminalHead).toContainText("lumencortex/demo");
  await expect(terminalHead).not.toContainText("≠ IDE");

  await checkout.click();
  const menu = page.getByRole("menu", { name: "IDE checkout" });
  await expect(menu.getByRole("menuitemcheckbox", { name: "Follow the current session" })).toHaveAttribute("aria-checked", "true");
  await menu.getByRole("menuitemradio", { name: /^Project checkout/ }).click();
  await expect(menu).toBeHidden();
  await expect(where.getByRole("button", { name: /Project checkout\. Pinned$/ })).toBeVisible();
  await expect(page.locator(".ide-view-head")).toContainText("lumencortex");
  await expect(terminalHead).toContainText("lumencortex/demo");
  await expect(terminalHead.getByText("≠ IDE")).toBeVisible();

  await terminalHead.getByRole("button", { name: "Terminal actions" }).click();
  await page.getByRole("menuitem", { name: "Restart terminal" }).click();
  await expect(terminalHead).toContainText("Project checkout");
  await expect(terminalHead).not.toContainText("≠ IDE");
  // The new shell takes the keyboard.
  await expect(page.locator(".bottom-dock .xterm-helper-textarea")).toBeFocused();

  // Back to following: the session in front is the worktree's again.
  await where.getByRole("button", { name: /Pinned$/ }).click();
  await menu.getByRole("menuitemcheckbox", { name: "Follow the current session" }).click();
  await expect(where.getByRole("button", { name: /lumencortex\/demo\. Following/ })).toBeVisible();
});

// DT-01e (WORKBENCH_EXTENSION_DESIGN.md §4.4): the IDE's status bar. Every item has a source and is
// absent without one; the language servers are the IDE checkout's, not the Agents thread's.
test("the IDE status bar names the checkout, follows the cursor, and reads the language servers of the IDE's checkout", async ({ page }) => {
  await open(page);
  const bar = page.getByRole("contentinfo", { name: "IDE status bar" });
  await expect(bar).toHaveCount(0);
  await page.getByRole("button", { name: /^Provider settings refactor · Active/ }).first().click();
  await toIde(page);
  await expect(bar).toBeVisible();
  expect((await bar.boundingBox())!.height).toBe(24);

  // Following the worktree session: its checkout, and its worktree's servers, none started there.
  const where = bar.getByRole("button", { name: /^The checkout the IDE works on: lumencortex\/demo\. Following/ });
  await expect(where).toBeVisible();
  const servers = bar.getByRole("button", { name: /^Language servers: / });
  await expect(servers).toHaveAccessibleName("Language servers: LSP · Stopped. Click to read again");
  // Nothing open: no cursor, no read-only.
  await expect(bar.getByText(/^Ln \d+, Col \d+$/)).toHaveCount(0);
  await expect(bar.getByText("Read-only", { exact: true })).toHaveCount(0);

  // The bar opens the command center's menu, upwards from the bottom of the window.
  await where.click();
  const menu = page.getByRole("menu", { name: "IDE checkout" });
  await expect(menu).toBeVisible();
  expect((await menu.boundingBox())!.y + (await menu.boundingBox())!.height).toBeLessThanOrEqual((await bar.boundingBox())!.y);
  await menu.getByRole("menuitemradio", { name: /^Project checkout/ }).click();
  await expect(bar.getByRole("button", { name: /^The checkout the IDE works on: Project checkout\. Pinned$/ })).toBeVisible();
  // Pinned to the project while the Agents thread is still the worktree's: the project's servers.
  await expect(servers).toHaveAccessibleName("Language servers: typescript-language-server. Click to read again");

  await explorer(page).getByRole("treeitem", { name: "README.md", exact: true }).click();
  const code = page.locator(".code-view-host[data-ready]");
  await expect(code.locator(".view-line", { hasText: "# LumenCortex Desktop" })).toBeVisible({ timeout: 20_000 });
  await expect(bar.getByText("Ln 1, Col 1", { exact: true })).toBeVisible();
  await expect(bar.getByText("Read-only", { exact: true })).toBeVisible();
  // Read-only is said once: in the bar, not again in the editor's head.
  await expect(page.locator(".ide-editor-head").getByText("Read-only", { exact: true })).toHaveCount(0);
  await code.locator(".view-line").first().click();
  await page.keyboard.press("ControlOrMeta+ArrowUp");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("End");
  await expect(bar.getByText(/^Ln 3, Col \d{2,}$/)).toBeVisible();

  // No file editor in front: the cursor items go.
  await page.keyboard.press("ControlOrMeta+w");
  await expect(editorTabs(page).getByRole("tab")).toHaveCount(0);
  await expect(bar.getByText(/^Ln \d+, Col \d+$/)).toHaveCount(0);
  await expect(bar.getByText("Read-only", { exact: true })).toHaveCount(0);

  await page.keyboard.press("Control+Meta+1");
  await expect(bar).toHaveCount(0);
});

// M1S3-IR-O5: below the dock width the side bar is a drawer that keeps its contents once shown, so
// the IDE's views keep their state across closing and reopening it; the side bar is never mounted
// twice (docked and in a drawer) at once.
test("@820: the side bar drawer keeps a typed search across closing and reopening", async ({ page }) => {
  await open(page, 820);
  await toIde(page);
  const toggle = page.getByRole("button", { name: /^Toggle sidebar/ });
  const drawer = page.locator(".drawer-start");
  await page.keyboard.press("ControlOrMeta+Shift+f");
  await expect(drawer).toHaveAttribute("data-state", "open");
  const input = page.getByRole("textbox", { name: "Search the project" });
  await expect(input).toBeFocused();
  await input.fill("Runtime");
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(page.locator(".ide-sidebar")).toHaveCount(1);

  await toggle.click();
  await expect(drawer).toHaveAttribute("data-state", "open");
  await expect(input).toHaveValue("Runtime");
  await expect(page.locator(".ide-sidebar")).toHaveCount(1);
});

