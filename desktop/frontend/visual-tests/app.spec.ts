/**
 * Production UI regression suite. Runs the real App (visual.html) over the in-memory Core in
 * src/visual/app-stub.ts and reaches every surface the way a user does: rail, sidebar rows,
 * toolbar, shortcuts. Each test guards a defect class from the Lumen Glass acceptance: duplicated
 * navigation, sidebar collapse/resize, clipped controls and text and wrapped toolbars at real
 * window widths, file names lost in paths, invisible keyboard focus, motion that ignores the OS
 * setting, console errors, and the brand mark.
 *
 * Geometry is measured with reduced motion so transitions cannot race the measurement.
 */
import { mkdirSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import darkPlus from "@shikijs/themes/dark-plus";
import lightPlus from "@shikijs/themes/light-plus";
import { replacedColour } from "../src/lib/highlight-colours";

// A thread's composer continues it (CP-F07): its prompt says so, idle or while the run goes on.
const FOLLOW_UP = /^(Follow up on this thread…|Running; draft your follow-up…)$/;

const WIDTHS = [1568, 1440, 1180, 820, 560] as const;

async function open(page: Page, query = "", width = 1440) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=en&${query}`);
  await page.locator(".lc-window").waitFor();
  await page.waitForTimeout(150); // ResizeObserver-driven layout settles in a frame or two
}

const nav = (page: Page) => page.getByRole("navigation", { name: "Main navigation" });

/** The sidebar, including the Settings footer, lives in the drawer on narrow windows. */
async function goToPage(page: Page, name: RegExp) {
  if (!(await nav(page).isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await page.locator(".sidebar [data-page]").and(page.getByRole("button", { name })).click();
}

/** Opens Settings from the rail on one pane; Agents and Plugins are Settings panes (module-1-shell DESIGN §7.6). */
async function openSettingsPane(page: Page, pane: RegExp) {
  await goToPage(page, /^Settings/);
  const settings = page.getByRole("region", { name: "Settings" });
  await settings.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: pane }).click();
  return settings;
}

/** Opens a thread from the sidebar; below 820px the sidebar is a drawer behind the toolbar button. */
async function openThread(page: Page, title: string) {
  if (!(await nav(page).isVisible())) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  // A pinned thread's visible title also names the project it belongs to.
  await page.locator(".sidebar .is-thread").filter({ hasText: title }).first().click();
  await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText(title);
}

/** Text cut off without an ellipsis: an overflow-hidden element whose own text is wider than its box. */
function hardClippedText(page: Page) {
  return page.evaluate(() => {
    const bad: string[] = [];
    for (const el of document.querySelectorAll<HTMLElement>(".lc-window *")) {
      if (el.closest("[aria-hidden=true]") || !el.offsetParent) continue;
      const ownText = [...el.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && n.textContent!.trim());
      if (!ownText) continue;
      const cs = getComputedStyle(el);
      // text-overflow only applies to block containers; in a flex/grid container the text is cut hard.
      const ellipsis = cs.textOverflow === "ellipsis" && !/(flex|grid)/.test(cs.display);
      if (!/(hidden|clip)/.test(cs.overflowX) || ellipsis) continue;
      if (el.scrollWidth > el.clientWidth + 1) bad.push(`${el.className || el.tagName}: "${el.textContent!.trim().slice(0, 40)}"`);
    }
    return bad;
  });
}

/** Interactive controls clipped horizontally by their nearest non-scrolling overflow container. */
function clippedControls(page: Page) {
  return page.evaluate(() => {
    const bad: string[] = [];
    for (const el of document.querySelectorAll<HTMLElement>(".lc-window button, .lc-window input, .lc-window select, .lc-window textarea")) {
      if (el.closest("[aria-hidden=true]")) continue;
      const r = el.getBoundingClientRect();
      if (r.width < 1 || r.height < 1 || getComputedStyle(el).visibility === "hidden") continue;
      let p = el.parentElement;
      while (p && getComputedStyle(p).overflowX === "visible") p = p.parentElement;
      if (!p) continue;
      if (/(auto|scroll)/.test(getComputedStyle(p).overflowX) && p.scrollWidth > p.clientWidth + 1) continue;
      const pr = p.getBoundingClientRect();
      if (r.left < pr.left - 1 || r.right > pr.right + 1) {
        const label = (el.getAttribute("aria-label") || el.textContent || el.className).trim().slice(0, 40);
        bad.push(`${el.tagName.toLowerCase()} "${label}" outside ${p.className.split(" ")[0]}`);
      }
    }
    return bad;
  });
}

async function toolbarOnOneLine(page: Page) {
  const toolbar = page.locator(".lc-window > .toolbar");
  const height = (await toolbar.boundingBox())!.height;
  const overflowing = await toolbar.evaluate((t) =>
    [...t.querySelectorAll<HTMLElement>("button, .tabstrip")].filter((e) => {
      const r = e.getBoundingClientRect();
      const tr = t.getBoundingClientRect();
      return r.height > 0 && (r.top < tr.top - 1 || r.bottom > tr.bottom + 1);
    }).length);
  expect(height).toBeLessThanOrEqual(56);
  expect(overflowing).toBe(0);
}

test.describe("window shell", () => {
  test("one global navigation; each page keeps its selection", async ({ page }) => {
    await open(page);
    await expect(nav(page)).toHaveCount(1);
    await openThread(page, "Provider settings refactor");

    await nav(page).getByRole("button", { name: /^Source Control/ }).click();
    await expect(nav(page).getByRole("button", { name: /^Source Control/ })).toHaveAttribute("aria-current", "page");
    await page.getByRole("tab", { name: /^Provider settings refactor/ }).click();
    await expect(page.locator(".sidebar .is-thread[aria-current=page]")).toContainText("Provider settings refactor");
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Provider settings refactor");
  });

  test("sidebar collapses, restores and resizes within bounds", async ({ page }) => {
    await open(page);
    await page.getByRole("button", { name: /Toggle sidebar/ }).click();
    await expect(page.locator(".lc-window")).toHaveClass(/no-sidebar/);
    await page.keyboard.press("ControlOrMeta+b");
    await expect(page.locator(".lc-window")).toHaveClass(/has-sidebar/);

    const handle = page.getByRole("separator", { name: "Resize sidebar" });
    const min = Number(await handle.getAttribute("aria-valuemin"));
    const max = Number(await handle.getAttribute("aria-valuemax"));
    await handle.focus();
    await page.keyboard.press("End");
    await expect(handle).toHaveAttribute("aria-valuenow", String(max));
    await page.keyboard.press("Home");
    await expect(handle).toHaveAttribute("aria-valuenow", String(min));
    expect(Math.round((await page.locator(".sidebar-frame").boundingBox())!.width)).toBe(min);
  });

  test("inspector opens inline at 1440 and as a drawer at 820", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+i");
    await expect(page.locator(".lc-window")).toHaveClass(/has-inspector/);

    await open(page, "", 820);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+i");
    await expect(page.locator(".lc-window")).not.toHaveClass(/has-inspector/);
    await expect(page.locator(".drawer-end[role=dialog][aria-modal=true]")).toBeVisible();
  });

  test("the inspector's tab strip fits at its narrowest width in both languages", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    for (const locale of ["zh-CN", "en"]) {
      await page.goto(`/visual.html?locale=${locale}`);
      await page.locator(".lc-window").waitFor();
      await page.keyboard.press("ControlOrMeta+i");
      const inspector = page.locator(".inspector");
      await expect(inspector).toBeVisible();
      await page.getByRole("separator", { name: /检查器|inspector/i }).focus();
      await page.keyboard.press("Home");
      await expect.poll(async () => Math.round((await inspector.boundingBox())!.width), locale).toBe(280);
      const problems = await page.evaluate(() => {
        const box = document.querySelector(".inspector")!.getBoundingClientRect();
        const head = document.querySelector(".inspector-head")!;
        const close = head.querySelector(":scope > .icon-btn")!.getBoundingClientRect();
        const tabs = [...head.querySelectorAll(".segmented button")].map((b) => b.getBoundingClientRect());
        const out: string[] = [];
        if (head.scrollWidth > head.clientWidth + 1) out.push("header scrolls");
        if (tabs.some((t) => t.right > box.right + 1 || t.left < box.left - 1)) out.push("a tab leaves the pane");
        if (tabs.some((t) => t.right > close.left)) out.push("a tab runs under the close button");
        return out;
      });
      expect(problems, `inspector header @${locale}`).toEqual([]);
    }
  });

  test("Control+` opens the terminal under the chat, beside the full-height inspector, and closes it again", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+i");
    await expect(page.locator(".inspector")).toBeVisible();
    await expect(page.locator(".bottom-dock")).toHaveCount(0); // nothing mounted before the first open

    await page.keyboard.press("Control+Backquote");
    const dock = page.locator(".bottom-dock");
    await expect(dock).toBeVisible();
    await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
    const geometry = await page.evaluate(() => {
      const rect = (selector: string) => document.querySelector(selector)!.getBoundingClientRect();
      const dockBox = rect(".bottom-dock");
      const main = rect(".main-pane");
      const inspector = rect(".inspector");
      return {
        mainBottom: main.bottom, mainLeft: main.left, mainRight: main.right, mainTop: main.top,
        dockTop: dockBox.top, dockLeft: dockBox.left, dockRight: dockBox.right, dockBottom: dockBox.bottom,
        inspectorTop: inspector.top, inspectorBottom: inspector.bottom, inspectorLeft: inspector.left,
      };
    });
    // VS Code's default panel alignment (DESIGN_DECISIONS.md LC-D14): the panel spans the main pane,
    // and the right-hand column keeps the full height.
    expect(geometry.dockTop, "dock under the main pane").toBeGreaterThanOrEqual(geometry.mainBottom);
    expect(Math.round(geometry.dockLeft)).toBe(Math.round(geometry.mainLeft));
    expect(Math.round(geometry.dockRight)).toBe(Math.round(geometry.mainRight));
    expect(geometry.inspectorLeft, "inspector beside the dock").toBeGreaterThan(geometry.dockRight);
    expect(Math.round(geometry.inspectorTop)).toBe(Math.round(geometry.mainTop));
    expect(Math.round(geometry.inspectorBottom)).toBe(Math.round(geometry.dockBottom));

    // The key still works while the terminal has focus: a terminal would normally swallow it.
    await page.keyboard.press("Control+Backquote");
    await expect(dock).toBeHidden();
    await page.keyboard.press("Control+Backquote");
    await expect(dock).toBeVisible();
    await dock.getByRole("button", { name: /^Close terminal|^关闭终端/ }).click();
    await expect(dock).toBeHidden();
  });

  test("a project that is not trusted says so in the terminal, and trusting it there starts the terminal", async ({ page }) => {
    await open(page);
    await page.goto("/visual.html?locale=zh-CN");
    await page.locator(".lc-window").waitFor();
    // Core's part of an untrusted project over the daemon: it lists terminals, runs none, and trusts at the second try.
    await page.evaluate(() => {
      const app = window.go!.main.App;
      let trusted = false;
      let asked = 0;
      app.ListManagedTerminals = async () => [];
      app.TerminalStart = async () => {
        if (!trusted) throw "WORKSPACE_UNTRUSTED: ";
        return "term-managed";
      };
      app.AttachManagedTerminal = async () => undefined;
      const trust = app.TrustWorkspace.bind(app);
      app.TrustWorkspace = async (digest, generation) => {
        if (++asked === 1) throw "PRECONDITION_FAILED: global configuration changed concurrently";
        trusted = true;
        return trust(digest, generation);
      };
    });
    await page.keyboard.press("Control+Backquote");
    const dock = page.locator(".bottom-dock");
    const trust = dock.getByRole("button", { name: "信任此工作区" });
    await expect(dock.getByText("当前项目尚未受信任")).toBeVisible();
    await expect(dock).not.toContainText("WORKSPACE_UNTRUSTED");
    await page.screenshot({ path: test.info().outputPath("terminal-untrusted.png") });
    await trust.click();
    await expect(dock.getByRole("alert")).toContainText("未能信任此工作区");
    await expect(page.getByRole("alert")).toHaveCount(1); // said in place, not covered by a toast too
    for (const width of [560, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await expect(trust).toBeInViewport({ ratio: 1 });
      await page.screenshot({ path: test.info().outputPath(`terminal-untrusted-failed-${width}.png`) });
    }
    await trust.click();
    await expect(dock.getByText("当前项目尚未受信任")).toHaveCount(0);
    await expect(dock.locator(".xterm")).toBeVisible();
    await expect(dock.locator(".xterm-helper-textarea")).toBeFocused();
  });

  test("the terminal dock resizes from its top edge", async ({ page }) => {
    await open(page);
    await page.keyboard.press("Control+Backquote");
    await expect(page.locator(".xterm-helper-textarea")).toBeFocused(); // the lazy chunk has loaded and taken focus
    const handle = page.getByRole("separator", { name: /Resize terminal|调整终端高度/ });
    await expect(handle).toHaveAttribute("aria-orientation", "horizontal");
    const initial = Number(await handle.getAttribute("aria-valuenow"));
    await handle.focus();
    await page.keyboard.press("ArrowUp"); // up grows a bottom panel
    await expect(handle).toHaveAttribute("aria-valuenow", String(initial + 12));
    await page.keyboard.press("Home");
    const min = Number(await handle.getAttribute("aria-valuemin"));
    await expect(handle).toHaveAttribute("aria-valuenow", String(min));
    expect(Math.round((await page.locator(".bottom-dock").boundingBox())!.height)).toBe(min);
  });

  test("the shell has one polite live region and a running thread carries its label beside the activity ring", async ({ page }) => {
    await open(page);
    await expect(page.locator(".lc-window > [role=status][aria-live=polite]")).toHaveCount(1);
    const running = page.locator(".sidebar .side-row.is-thread", { has: page.locator(".lumen-indicator") }).first();
    await expect(running).toBeVisible();
    await expect(running).toHaveAccessibleName(/ · Active · /);
    await expect(running.locator(".side-doing")).toHaveText(/\S/);
    await expect(page.locator(".shimmer, .spin, .thread-progress-bar")).toHaveCount(0);
  });

  test("activity rings that mounted at different times turn in step", async ({ page }) => {
    await open(page);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.waitForTimeout(500);
    // The sidebar row's ring has been turning for a while; opening the thread mounts the tab's and the
    // thread's own rings now, part of a turn later.
    await openThread(page, "Provider settings refactor");
    await expect(page.locator('[role="tab"][aria-selected="true"] .lumen-indicator')).toHaveCount(1);
    const angles = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>(".lumen-indicator")]
      .filter((el) => el.getClientRects().length > 0)
      .map((el) => {
        const m = new DOMMatrix(getComputedStyle(el).transform);
        return Math.round((Math.atan2(m.b, m.a) * 180) / Math.PI);
      }));
    expect(angles.length, "the row's, the tab's and the thread's rings").toBeGreaterThanOrEqual(3);
    expect(new Set(angles).size, `angles ${angles.join(", ")}`).toBe(1);
  });

  test("a dismissed drawer plays its exit, stays inert, and returns focus at once", async ({ page }) => {
    await open(page, "", 820);
    await openThread(page, "Provider settings refactor");
    // Motion on: the suite default is reduced, which collapses the exit to 1 ms.
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const toggle = page.getByRole("button", { name: /Toggle sidebar/ });
    await toggle.focus();
    await page.keyboard.press("ControlOrMeta+i");
    const drawer = page.locator(".drawer-end");
    await expect(drawer).toHaveAttribute("data-state", "open");
    // The closed-but-mounted state lasts one --dur-fast exit, shorter than a few round trips to the
    // page, so asserting it attribute by attribute raced the unmount (1 in 3 runs alone). An observer,
    // installed before Escape, records the layer at the commit that closes it - no polling.
    await drawer.evaluate((el) => {
      (window as unknown as { drawerClosing: Promise<unknown> }).drawerClosing = new Promise((resolve) => {
        const observer = new MutationObserver(() => {
          if (el.getAttribute("data-state") !== "closed") return;
          observer.disconnect();
          resolve({ inert: el.hasAttribute("inert"), pointerEvents: getComputedStyle(el).pointerEvents });
        });
        observer.observe(el, { attributes: true, attributeFilter: ["data-state"] });
      });
    });
    await page.keyboard.press("Escape");
    // Right after Escape the layer is still mounted, closed, inert and click-through; focus is back.
    expect(await page.evaluate(() => (window as unknown as { drawerClosing: Promise<unknown> }).drawerClosing))
      .toEqual({ inert: true, pointerEvents: "none" });
    await expect(toggle).toBeFocused();
    await expect(drawer).toHaveCount(0);
  });

  test("command palette opens with the shortcut and runs an action", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+k");
    const palette = page.getByRole("dialog", { name: "Command palette" });
    await expect(palette).toBeVisible();
    await page.keyboard.type("Models");
    await page.keyboard.press("Enter");
    await expect(palette).toBeHidden();
    await expect(page.getByRole("region", { name: "Settings" })).toBeVisible();
  });

  test("a 300-column diff line is whole when wrapped, and readable by scrolling when not, in unified and split views", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("radio", { name: "Changes" }).click();
    await page.getByRole("option", { name: /ProviderSettingsPanel\.tsx/ }).click();
    const file = page.locator(".diff-file[data-path$='ProviderSettingsPanel.tsx']");
    const long = file.locator(".diff-lines code", { hasText: "longLine" });
    await expect(long).toBeVisible();
    // The line's text ends inside its cell.
    const endShows = () => long.evaluate((code) => code.querySelector(".diff-text")!.getBoundingClientRect().right <= code.getBoundingClientRect().right + 1);
    for (const layout of ["Unified", "Split"]) {
      await page.getByRole("radio", { name: layout }).click();
      expect(await endShows()).toBe(true);
      await page.getByRole("button", { name: "Wrap lines" }).click();
      expect(await endShows()).toBe(false);
      await file.locator(".diff-sideways").evaluate((scroller) => { scroller.scrollLeft = scroller.scrollWidth; });
      await expect.poll(endShows).toBe(true);
      await page.getByRole("button", { name: "Wrap lines" }).click();
    }
  });

  test("Increase Contrast makes content and float surfaces solid in both themes", async ({ page }) => {
    for (const theme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: theme, contrast: "more" });
      await open(page, "", 1180);
      await page.emulateMedia({ colorScheme: theme, contrast: "more", reducedMotion: "reduce" });
      const tokens = await page.evaluate(() => {
        const root = getComputedStyle(document.documentElement);
        const v = (name: string) => root.getPropertyValue(name).trim();
        return {
          theme: document.documentElement.dataset.theme,
          content: [v("--surface-content"), v("--surface-content-solid")],
          float: [v("--surface-float"), v("--surface-float-solid")],
          line: [v("--line"), v("--line-strong")],
          fg4: [v("--fg-4"), v("--fg-3")],
        };
      });
      expect(tokens.theme).toBe(theme);
      for (const [value, solid] of [tokens.content, tokens.float, tokens.line, tokens.fg4]) expect(value).toBe(solid);
    }
  });

  test("the wheel over a code block that only scrolls sideways still scrolls the thread", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings refactor");
    const pre = page.locator(".thread-code-block pre").first();
    await expect(pre).toBeVisible();
    // Make the thread scrollable whatever the fixture length, and start from the top.
    await page.evaluate(() => {
      const filler = document.createElement("div");
      filler.style.height = "3000px";
      document.querySelector(".ledger")!.append(filler);
      document.querySelector<HTMLElement>(".ledger-scroll")!.scrollTop = 0;
    });
    await pre.scrollIntoViewIfNeeded();
    const before = await page.evaluate(() => document.querySelector<HTMLElement>(".ledger-scroll")!.scrollTop);
    const box = (await pre.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, 300);
    await expect.poll(() => page.evaluate(() => document.querySelector<HTMLElement>(".ledger-scroll")!.scrollTop)).toBeGreaterThan(before + 100);
  });

  test("a branch or path in a toolbar popover can be selected", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    await page.locator(".wt-pill").click();
    const head = page.locator(".wt-pop-head span").first();
    await expect(head).toBeVisible();
    const box = (await head.boundingBox())!;
    // Along the first line of the (wrapping) branch and path text.
    await page.mouse.move(box.x + 2, box.y + 6);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width - 2, box.y + 6, { steps: 8 });
    await page.mouse.up();
    expect(await page.evaluate(() => window.getSelection()?.toString() ?? "")).not.toBe("");
  });

  test("material: a drawer is solid, at most two layers blur, chrome is not selectable and content is", async ({ page }) => {
    await open(page, "", 820);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("button", { name: /Toggle sidebar/ }).click();
    await expect(page.locator(".drawer-start")).toBeVisible();
    const probe = () => page.evaluate(() => {
      const blurred: string[] = [];
      for (const el of document.querySelectorAll("*")) {
        for (const pseudo of [null, "::before", "::after"]) {
          const style = getComputedStyle(el, pseudo);
          const filter = style.backdropFilter || style.getPropertyValue("-webkit-backdrop-filter");
          if (filter && filter !== "none") blurred.push(`${el.tagName.toLowerCase()}.${el.className}${pseudo ?? ""}`);
        }
      }
      const select = (selector: string) => {
        const el = document.querySelector(selector);
        return el ? (getComputedStyle(el).userSelect || getComputedStyle(el).getPropertyValue("-webkit-user-select")) : "missing";
      };
      return {
        blurred,
        drawerFilter: getComputedStyle(document.querySelector(".drawer-start")!).backdropFilter,
        chrome: [select(".toolbar"), select(".side-nav"), select(".side-row.is-thread"), select(".chip")],
        content: [select(".msg-assistant"), select(".msg-user")],
        overscroll: getComputedStyle(document.querySelector(".side-scroll")!).overscrollBehaviorY,
      };
    });
    const state = await probe();
    expect(state.drawerFilter).toBe("none");
    expect(state.blurred.length, state.blurred.join(", ")).toBeLessThanOrEqual(2);
    expect(state.chrome).toEqual(["none", "none", "none", "none"]);
    expect(state.content).not.toContain("none");
    expect(state.overscroll).toBe("contain");
    // Titles are usually Chinese: no negative tracking (docs/frontend-development-standard.md).
    const tracking = await page.evaluate(() => [".tab.is-active", ".task-intro h1"].map((selector) => {
      const el = document.querySelector(selector);
      return el ? parseFloat(getComputedStyle(el).letterSpacing) || 0 : null;
    }));
    for (const value of tracking) expect(value === null || value >= 0).toBe(true);
  });

  test("with the native menu installed, menu commands act once and the webview keys stand down", async ({ page }) => {
    await open(page, "menu=native");
    const emit = (command: string) => page.evaluate((name) => (window as Window & { __lcxEmit: (n: string, p: unknown) => void }).__lcxEmit("menu:command", name), command);
    const palette = page.getByRole("dialog", { name: "Command palette" });
    await expect(page.locator(".sidebar")).toBeVisible();

    // The menu bar owns the keys: the same press that opens the palette in a browser does nothing here.
    await page.keyboard.press("ControlOrMeta+k");
    await expect(palette).toHaveCount(0);
    await emit("palette");
    await expect(palette).toBeVisible();
    await emit("palette");
    await expect(palette).toBeHidden();

    await emit("settings");
    await expect(page.getByRole("region", { name: "Settings" })).toBeVisible();
    // The Settings tab is not a modal: Escape leaves it open (the tab closes with ⌘W, not Escape).
    await page.keyboard.press("Escape");
    await expect(page.getByRole("region", { name: "Settings" })).toBeVisible();
    await emit("close-tab");
    await expect(page.getByRole("region", { name: "Settings" })).toHaveCount(0);

    await emit("toggle-sidebar");
    await expect(page.locator(".sidebar")).toBeHidden();
    await page.keyboard.press("ControlOrMeta+b");
    await expect(page.locator(".sidebar")).toBeHidden();
    await emit("toggle-sidebar");
    await expect(page.locator(".sidebar")).toBeVisible();
  });

  test("welcome starts a conversation without a project or a worktree", async ({ page }) => {
    await open(page, "project=none");
    await page.getByRole("button", { name: "Start without a project" }).click();
    await expect(page.getByRole("button", { name: "Choose a project: No project" })).toBeVisible();
    const input = page.locator(".composer textarea");
    await expect(input).toHaveAttribute("placeholder", /Ask a question/);
    await input.fill("Draft the meeting agenda");
    await input.press("Enter");
    await expect(page.locator(".composer-env .env-project")).toHaveText("No project");
    await expect(page.locator(".composer-env").getByRole("button", { name: /^Run in:/ })).toHaveCount(0);
    await expect(page.locator(".sidebar .is-thread[aria-current=page]")).toContainText("Draft the meeting agenda");
  });

  test("cancelling the folder picker keeps the draft and checkout without reopening the project", async ({ page }) => {
    await open(page);
    const input = page.locator(".composer textarea");
    await input.fill("Keep this draft");
    await page.getByRole("button", { name: /^Run in:/ }).click();
    await page.getByRole("menuitemradio", { name: /^New worktree/ }).click();
    await page.getByRole("button", { name: /^Choose a project:/ }).click();
    await page.getByRole("menuitem", { name: /^Open another folder/ }).click();
    await expect(input).toBeFocused();
    await expect(input).toHaveValue("Keep this draft");
    await expect(page.getByRole("button", { name: "Run in: New worktree" })).toBeVisible();
    expect(await openCalls(page)).toBe(0);
  });

  test("picking a different folder opens it once with its own new draft", async ({ page }) => {
    await open(page);
    await openThread(page, "Cache eviction benchmarks");
    await openThread(page, "Provider settings refactor");
    await page.locator('.sidebar [data-page="new"]').click();
    await page.locator(".composer textarea").fill("Use the new folder");
    await page.evaluate(() => {
      const app = window.go!.main.App;
      app.PickWorkspace = () => app.OpenWorkspace("/Users/demo/Projects/runtime");
    });
    await page.getByRole("button", { name: /^Choose a project:/ }).click();
    await page.getByRole("menuitem", { name: /^Open another folder/ }).click();
    await expect(page.getByRole("heading", { name: "What should we do in runtime?" })).toBeVisible();
    await expect(page.locator(".composer textarea")).toHaveValue("");
    expect(await openCalls(page)).toBe(3);
  });

  test("the Bot label is shared by navigation, open tabs, and the page", async ({ page }) => {
    await open(page);
    await goToPage(page, /^Bot$/);
    await expect(page.locator('.toolbar [role="tab"][aria-selected="true"]')).toContainText("Bot");
    await expect(page.getByRole("heading", { name: "Bot", exact: true })).toBeVisible();
  });

  test("welcome shows the A1 mark and opens a project", async ({ page }) => {
    await open(page, "project=none");
    const welcome = page.locator(".welcome-card");
    await expect(welcome).toBeVisible();
    await expect(welcome.getByRole("img", { name: "LumenCortex" })).toBeVisible();
    await expect(page.locator(".lc-window").getByText(/^LC$/)).toHaveCount(0);
    // The project last worked in is gone: the launch reopen failed quietly and its row is greyed.
    await expect(welcome.locator(".welcome-project-row.is-missing")).toHaveCount(1);
    await welcome.getByRole("button", { name: /^lumencortex / }).click();
    await expect(page.locator(".lc-window.is-welcome")).toHaveCount(0);
    await expect(page.getByRole("tablist")).toBeVisible();
  });
});

test.describe("layout at real window widths", () => {
  const routes: Array<[string, (page: Page) => Promise<void>]> = [
    ["new thread", async () => undefined],
    ["thread", (page) => openThread(page, "Provider settings refactor")],
    ["tasks", (page) => openThread(page, "Provider settings in tasks")],
    ["approval", (page) => openThread(page, "Session tags migration")],
    ["failed", (page) => openThread(page, "Upgrade SQLite driver")],
    ["changes", async (page) => {
      await openThread(page, "Provider settings refactor");
      await page.getByRole("radio", { name: "Changes" }).click();
    }],
    ["source control", (page) => goToPage(page, /^Source Control/)],
    ["context", (page) => goToPage(page, /^Threads & files/)],
  ];

  for (const width of WIDTHS) {
    for (const [name, reach] of routes) {
      test(`${name} @${width}: no clipped controls or text, toolbar on one line`, async ({ page }) => {
        await open(page, "", width);
        await reach(page);
        await page.waitForTimeout(200);
        expect(await clippedControls(page)).toEqual([]);
        expect(await hardClippedText(page)).toEqual([]);
        await toolbarOnOneLine(page);
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        expect(overflow).toBeLessThanOrEqual(1);
      });
    }
  }

  test("the composer toolbar keeps intact labels on one line at every width", async ({ page }) => {
    for (const width of WIDTHS) {
      for (const variant of ["new task", "thread"] as const) {
        await open(page, "", width);
        if (variant === "thread") await openThread(page, "Provider settings refactor");
        const metrics = await page.locator(".composer-bar").evaluate((bar) => {
          const barBox = bar.getBoundingClientRect();
          const visibleChips = [...bar.querySelectorAll<HTMLElement>(".chip")]
            .filter((chip) => chip.offsetParent && chip.getBoundingClientRect().width > 1);
          const labels = [...bar.querySelectorAll<HTMLElement>(".chip-label")]
            .filter((label) => label.offsetWidth > 1);
          return {
            rows: new Set(visibleChips.map((chip) => Math.round(chip.getBoundingClientRect().top))).size,
            wrapped: labels.filter((label) => label.getClientRects().length > 1 || label.scrollHeight > label.clientHeight + 1)
              .map((label) => label.textContent),
            hardClipped: labels.filter((label) => label.scrollWidth > label.clientWidth + 1 && getComputedStyle(label).textOverflow !== "ellipsis")
              .map((label) => label.textContent),
            ellipsized: labels.filter((label) => label.scrollWidth > label.clientWidth + 1)
              .map((label) => label.textContent),
            outside: visibleChips.filter((chip) => {
              const box = chip.getBoundingClientRect();
              return box.left < barBox.left - 1 || box.right > barBox.right + 1;
            }).map((chip) => chip.textContent),
            gap: getComputedStyle(bar).gap,
            overflow: bar.scrollWidth - bar.clientWidth,
          };
        });
        const where = `${variant} @${width}`;
        expect(metrics.rows, `rows ${where}`).toBe(1);
        expect(metrics.wrapped, `wrapped ${where}`).toEqual([]);
        expect(metrics.hardClipped, `hard-clipped ${where}`).toEqual([]);
        expect(metrics.outside, `outside ${where}`).toEqual([]);
        expect(metrics.gap, `gap ${where}`).toBe("4px");
        expect(metrics.overflow, `overflow ${where}`).toBeLessThanOrEqual(1);
        // Above the compact breakpoint every label is whole; at 560 only the model may ellipsize.
        if (width >= 820) expect(metrics.ellipsized, `ellipsized ${where}`).toEqual([]);
        else expect(metrics.ellipsized.every((label) => label?.includes("GPT-5.6")), `ellipsized ${where}`).toBe(true);
      }
    }
  });

  test("paths shorten the directory before the file name", async ({ page }) => {
    for (const width of WIDTHS) {
      await open(page, "", width);
      await openThread(page, "Provider settings refactor");
      const lost = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>(".lc-window .path")].filter((p) => {
        const name = p.querySelector<HTMLElement>(".path-name");
        const dir = p.querySelector<HTMLElement>(".path-dir");
        if (!name || !p.offsetParent) return false;
        const nameCut = name.scrollWidth > name.clientWidth + 1;
        const dirCut = !dir || dir.scrollWidth > dir.clientWidth + 1;
        return nameCut && !dirCut;
      }).map((p) => p.title));
      expect(lost, `@${width}`).toEqual([]);
    }
  });

  test("project switcher menu stays inside the window at every width", async ({ page }) => {
    for (const width of WIDTHS) {
      await open(page, "", width);
      const trigger = page.getByRole("button", { name: "Choose a project: lumencortex" });
      await expect(trigger).toHaveAttribute("title", "/Users/demo/Projects/lumencortex");
      await trigger.click();
      const menu = page.getByRole("menu", { name: "Choose a project" });
      await expect(menu).toBeInViewport({ ratio: 1 });
      const box = (await menu.boundingBox())!;
      expect(box.y, `top @${width}`).toBeGreaterThanOrEqual(0);
      expect(box.x, `left @${width}`).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width, `right @${width}`).toBeLessThanOrEqual(width + 1);
      expect(box.y + box.height, `bottom @${width}`).toBeLessThanOrEqual(900 + 1);
      // The menu sizes to its content, never to the trigger width.
      const triggerBox = (await trigger.boundingBox())!;
      expect(box.width, `width @${width}`).toBeGreaterThan(triggerBox.width);
      // Names stay complete (wrap, not silent truncation) and every path keeps its tooltip.
      const problems = await menu.evaluate((el) => {
        const clippedNames = [...el.querySelectorAll<HTMLElement>(".menu-item-body > span:first-child")]
          .filter((name) => name.scrollWidth > name.clientWidth + 1)
          .map((name) => name.textContent);
        const pathsWithoutTooltip = [...el.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
          .filter((row) => !row.textContent?.startsWith("No project") && !row.title.startsWith("/"))
          .map((row) => row.textContent);
        const menuClipped = el.scrollWidth > el.clientWidth + 1 ? ["menu-hscroll"] : [];
        return [...clippedNames, ...pathsWithoutTooltip, ...menuClipped];
      });
      expect(problems, `content @${width}`).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(menu).toBeHidden();
      await expect(trigger).toBeFocused();
    }
  });

  test("a thread row's menu is a real menu that nothing clips, and gives the focus back on Escape", async ({ page }) => {
    await open(page);
    const row = page.locator(".sidebar .side-wrap:has(> .is-thread)").first();
    await row.hover();
    const trigger = row.locator(".side-action");
    await trigger.click();
    // The shared session menu (useSessionMenu) is portaled to the body: the sidebar slot cannot clip it.
    const menu = page.getByRole("menu");
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("menuitem").first()).toBeFocused();
    const box = (await menu.boundingBox())!;
    const viewport = page.viewportSize()!;
    expect(box.x, "menu left edge").toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, "menu right edge").toBeLessThanOrEqual(viewport.width);
    expect(box.y + box.height, "menu bottom edge").toBeLessThanOrEqual(viewport.height);
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
    await expect(trigger).toBeFocused();
  });

  test("a thread row that has the keyboard focus shows its menu button in place of the time, not over it", async ({ page }) => {
    await open(page);
    const row = page.locator(".sidebar .side-wrap:has(.side-age)").first();
    await page.mouse.move(700, 450);
    await row.locator(".is-thread").focus();
    await expect(row.locator(".side-actions")).toHaveCSS("opacity", "1");
    await expect(row.locator(".side-age")).toHaveCSS("visibility", "hidden");
  });

  test("All Sessions: a right-click opens the session menu at the pointer and keeps its row tinted", async ({ page }) => {
    await open(page);
    await goToPage(page, /^All sessions/);
    const rows = page.locator(".sessions-row");
    await expect(rows.nth(2)).toBeVisible();
    const box = (await rows.nth(1).locator(".sessions-title").boundingBox())!;
    const at = { x: Math.round(box.x + 40), y: Math.round(box.y + box.height / 2) };
    await page.mouse.click(at.x, at.y, { button: "right" });
    const menu = page.getByRole("menu");
    await expect(menu).toBeVisible();
    const placed = (await menu.boundingBox())!;
    expect(Math.abs(placed.x - at.x), "menu at the pointer (x)").toBeLessThanOrEqual(2);
    expect(Math.abs(placed.y - at.y), "menu at the pointer (y)").toBeLessThanOrEqual(2);
    // The pointer moves into the menu, off the row (the menu's rounded corner at the pointer may not take
    // the hit): only the open menu can tint the row now.
    await page.mouse.move(placed.x + placed.width / 2, placed.y + placed.height - 8);
    const background = (index: number) => rows.nth(index).evaluate((el) => getComputedStyle(el).backgroundColor);
    await expect.poll(() => background(1)).not.toBe(await background(2));
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
    await expect(rows.nth(1)).toBeFocused();
    await page.mouse.move(4, page.viewportSize()!.height - 4);
    await expect.poll(() => background(1)).toBe(await background(2));
  });

  test("thread rows span the list and stack one per line, however short their titles", async ({ page }) => {
    await open(page);
    // Titles of a word or two (a first message like "hi") must not shrink a row to its text, or let two
    // rows share a line: the selection and hover fill the full row, the menu button sits at its end.
    const rows = await page.evaluate(() => {
      const group = [...document.querySelectorAll<HTMLElement>(".sidebar .side-threads")]
        .find((section) => section.querySelectorAll(".side-wrap").length >= 2)!;
      const wraps = [...group.querySelectorAll<HTMLElement>(".side-wrap")].slice(0, 2);
      return wraps.map((wrap) => {
        const box = wrap.getBoundingClientRect();
        const list = group.getBoundingClientRect();
        return { left: box.left - list.left, right: list.right - box.right, top: box.top };
      });
    });
    expect(rows).toHaveLength(2);
    for (const row of rows) expect(row, "row edges vs its group").toMatchObject({ left: 0, right: 0 });
    expect(rows[1].top, "second row below the first").toBeGreaterThan(rows[0].top);
  });

  test("a missing project can be removed from the sidebar without opening its neighbour", async ({ page }) => {
    await open(page);
    const missing = page.locator(".sidebar .is-project.is-missing");
    await expect(missing).toContainText("old-prototype");
    await missing.click({ button: "right" });
    await page.getByRole("menuitem", { name: "Remove from list" }).click();
    await expect(missing).toHaveCount(0);
    await expect(page.getByRole("menu")).toHaveCount(0);
    await expect(page.locator(".sidebar .is-project").filter({ hasText: "payments-api" })).toBeVisible();
    expect(await openCalls(page)).toBe(0);
  });
});

test.describe("accessibility", () => {
  test("keyboard focus is visible on the rail", async ({ page }) => {
    await open(page);
    const first = nav(page).getByRole("button").first();
    await first.focus();
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    const ring = await first.evaluate((el) => {
      const cs = getComputedStyle(el);
      return el.matches(":focus-visible") && ((cs.outlineStyle !== "none" && parseFloat(cs.outlineWidth) > 0) || cs.boxShadow !== "none");
    });
    expect(ring).toBe(true);
  });

  test("reduced motion stops long animations", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    const long = await page.evaluate(() => document.getAnimations().filter((a) => {
      const t = a.effect?.getComputedTiming();
      return t && (t.iterations === Infinity || Number(t.duration) > 1);
    }).length);
    expect(long).toBe(0);
  });

  test("icon-only buttons are labelled", async ({ page }) => {
    for (const width of [1440, 560]) {
      await open(page, "", width);
      await openThread(page, "Provider settings refactor");
      const unlabeled = await page.locator(".lc-window button:visible").evaluateAll((buttons) =>
        buttons
          .filter((b) => !(b.textContent || "").trim() && !b.getAttribute("aria-label") && !b.getAttribute("title"))
          .map((b) => b.outerHTML.slice(0, 160)));
      expect(unlabeled, `@${width}`).toEqual([]);
    }
  });

  // Text rule (docs/design-system.md, Contrast): --fg-3 is the lightest readable text and passes 4.5:1
  // on every surface text sits on; --fg-4 is non-text only and passes 3:1. Ratios are computed from
  // the live custom properties, composited over the window ground, so a reverted token fails here.
  // Code is coloured by VS Code's Dark+ / Light+ (lib/highlight.ts): every foreground the theme can give a
  // token is checked on the code block surface, the same way.
  // Each is checked as drawn, after lib/highlight-colours.ts replaces the ones the stock theme gets wrong.
  const syntaxColours = (theme: typeof darkPlus) => [...new Set(
    (theme.tokenColors ?? []).map((rule) => rule.settings?.foreground).filter((colour): colour is string => Boolean(colour))
      .map((colour) => replacedColour(theme === darkPlus ? "dark-plus" : "light-plus", colour)),
  )];
  for (const theme of ["dark", "light"] as const) {
    test(`text and non-text contrast hold in the ${theme} theme`, async ({ page }) => {
      await open(page, `theme=${theme}`);
      const rows = await page.evaluate((syntax) => {
        type Rgba = [number, number, number, number];
        const probe = document.createElement("span");
        // A global `transition: color` would make getComputedStyle return the previous colour.
        probe.style.transition = "none";
        document.body.append(probe);
        const read = (value: string): Rgba => {
          probe.style.color = "";
          probe.style.color = value;
          const c = getComputedStyle(probe).color;
          let m = c.match(/rgba?\(([^)]+)\)/);
          if (m) { const p = m[1].split(/[ ,/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p[3] ?? 1]; }
          m = c.match(/color\(srgb ([^)]+)\)/);
          if (m) { const p = m[1].split(/[ /]+/).filter(Boolean).map(Number); return [p[0] * 255, p[1] * 255, p[2] * 255, p[3] ?? 1]; }
          throw new Error(`unreadable colour ${c} for ${value}`);
        };
        const root = getComputedStyle(document.documentElement);
        const tok = (name: string) => root.getPropertyValue(name).trim();
        const over = (fg: Rgba, bg: Rgba): Rgba => [0, 1, 2].map((i) => fg[i] * fg[3] + bg[i] * (1 - fg[3])).concat(1) as Rgba;
        const lum = (c: Rgba) => {
          const f = (v: number) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
          return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
        };
        const ratio = (a: Rgba, b: Rgba) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };

        // The ground is a gradient: both ends of its linear layer, each also under either radial
        // light at full strength (the worst point of each), and keep the worst ratio.
        const ground = tok("--bg-ground");
        const stops = (ground.match(/#[0-9a-f]{6}/gi) ?? []).slice(-2).map(read);
        const lights = (ground.match(/rgba\([^)]+\)/gi) ?? []).map(read);
        const grounds = stops.flatMap((stop) => [stop, ...lights.map((light) => over(light, stop))]);
        const worst = (fg: string, surface: (ground: Rgba) => Rgba) => Math.min(...grounds.map((g) => {
          const bg = surface(g);
          return ratio(over(read(fg), bg), bg);
        }));
        const content = (g: Rgba) => over(read(tok("--surface-content")), g);
        const onContent = (name: string) => (g: Rgba) => over(read(tok(name)), content(g));
        const gradient = (tok("--accent-gradient").match(/#[0-9a-f]{6}/gi) ?? []).map(read);

        const table: [string, number, number][] = [];
        const text = (label: string, color: string, surface: (g: Rgba) => Rgba) => table.push([label, worst(color, surface), 4.5]);
        const nonText = (label: string, color: string, surface: (g: Rgba) => Rgba) => table.push([label, worst(color, surface), 3]);
        for (const [name, surface] of [
          ["content", content], ["card hover", onContent("--surface-card-hover")], ["control", onContent("--surface-control")],
          ["selected row", onContent("--state-selected")], ["float", onContent("--surface-float")],
          ["solid float (drawer, toast)", (g: Rgba) => over(read(tok("--surface-float-solid")), g)],
          // The sidebar has no surface of its own: its rows and search field sit on the ground.
          ["ground (sidebar)", (g: Rgba) => g], ["selected row on ground", (g: Rgba) => over(read(tok("--state-selected")), g)],
          ["sunken field on ground", (g: Rgba) => over(read(tok("--surface-sunken")), g)],
        ] as const) {
          for (const token of ["--fg", "--fg-2", "--fg-3"]) text(`${token.slice(2)} on ${name}`, tok(token), surface);
        }
        for (const colour of syntax) text(`code token ${colour} on a code block`, colour, onContent("--surface-code"));
        text("accent-fg on accent-soft", tok("--accent-fg"), onContent("--accent-soft"));
        // Nested fill: an accent badge on the selected row of a menu (selected tint under the badge tint).
        text("accent-fg on accent-soft over a selected row", tok("--accent-fg"), (g) => over(read(tok("--accent-soft")), over(read(tok("--state-selected")), content(g))));
        table.push(["on-warn label on the solid warn fill", Math.min(...grounds.map(() => ratio(read(tok("--on-warn")), read(tok("--warn"))))), 4.5]);
        for (const name of ["ok", "warn", "bad"]) text(`${name} on ${name}-soft`, tok(`--${name}`), onContent(`--${name}-soft`));
        gradient.slice(0, 2).forEach((stop, i) => table.push([`label on gradient stop ${i}`, ratio(read(tok("--fg-on-accent")), stop), 4.5]));
        for (const [name, surface] of [
          ["content", content], ["card hover", onContent("--surface-card-hover")], ["float", onContent("--surface-float")],
        ] as const) nonText(`fg-4 on ${name}`, tok("--fg-4"), surface);
        probe.remove();
        return table;
      }, syntaxColours(theme === "dark" ? darkPlus : lightPlus));
      const failing = rows.filter(([, got, min]) => got < min).map(([label, got, min]) => `${label}: ${got.toFixed(2)} < ${min}`);
      expect(failing).toEqual([]);
      expect(rows.length).toBeGreaterThan(20);
    });
  }
});

test("no console errors across pages, themes and locales", async ({ page }) => {
  const errors: string[] = [];
  page.on("console", (m) => { if (m.type() === "error") errors.push(m.text()); });
  page.on("pageerror", (e) => errors.push(String(e)));
  for (const theme of ["light", "dark"]) {
    for (const locale of ["zh-CN", "en"]) {
      await page.goto(`/visual.html?theme=${theme}&locale=${locale}`);
      await page.locator(".lc-window").waitFor();
      for (const index of [1, 2, 0]) {
        await page.locator(".side-nav [data-page]").nth(index).click();
        await page.waitForTimeout(100);
      }
    }
  }
  expect(errors).toEqual([]);
});

// Behaviour that crosses the bridge: every assertion follows what the in-memory Core answers.
test.describe("Core-backed interactions", () => {
  test("a run that fell back names the model that answered; task cards name their agent", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings in tasks");
    await expect(page.getByRole("status").filter({ hasText: "Answered by" })).toHaveText(
      "Answered by deepseek/deepseek-v4: openai/gpt-5.6 was unavailable, so the agent's model list moved on. The next turn starts with openai/gpt-5.6 again.",
    );
    const tasks = page.getByRole("region", { name: "Execution tasks" });
    await expect(tasks.getByLabel("Agent running it: worker")).toHaveCount(5);
    // Another thread's run did not fall back.
    await openThread(page, "Provider settings refactor");
    await expect(page.getByRole("status").filter({ hasText: "Answered by" })).toHaveCount(0);
  });

  test("a proposal runs only after Core reports it started; Stop ends just that subtree", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings in tasks");
    const tasks = page.getByRole("region", { name: "Execution tasks" });
    await expect(tasks.locator(".task-block.phase-proposed")).toHaveCount(1);
    await tasks.locator(".task-block.phase-proposed").getByRole("button", { name: "Start" }).click();
    await expect(tasks.locator(".task-block.phase-proposed")).toHaveCount(0);
    await expect(tasks.locator(".task-block.phase-running")).toHaveCount(2);
    await tasks.locator(".task-block.phase-running").first().getByRole("button", { name: /^Stop:/ }).click();
    await expect(tasks.locator(".task-block.phase-running")).toHaveCount(1);
    await expect(tasks.locator(".task-block.phase-interrupted")).toHaveCount(1);
  });

  test("a human gate offers Approve and continue, and the card leaves once Core clears the gate", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Session tags migration");
    const gate = page.getByRole("region", { name: "Approval required" });
    await expect(gate.getByRole("heading", { name: "Apply migration 0007_session_tags" })).toBeVisible();
    await gate.getByRole("button", { name: "Approve and continue" }).click();
    await expect(gate).toHaveCount(0);
  });

  test("the delegation grant offers three modes and records the choice", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings in tasks");
    await page.getByRole("button", { name: /^Delegation:/ }).click();
    const menu = page.getByRole("menu", { name: "Delegation" });
    await expect(menu.getByRole("menuitemradio")).toHaveCount(3);
    await menu.getByRole("menuitemradio", { name: /Isolated/ }).click();
    await expect(page.getByRole("button", { name: /^Delegation:/ })).toHaveAccessibleName("Delegation: Isolated");
  });

  test("accepting a failing check records a human result from Core", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+i");
    await page.getByRole("radio", { name: "Evidence", exact: true }).click();
    const failing = page.locator(".check-card").filter({ hasText: "go-test" });
    await failing.getByRole("button", { name: "Diff" }).click();
    await expect(page.locator(".check-artifact pre")).toContainText("out.Headers = workspace.Headers");
    await failing.getByRole("button", { name: "Accept current state" }).click();
    await expect(page.locator(".check-row").first()).toContainText("Accepted by desktop-user");
  });

  // toBeVisible ignores clipping by an overflow ancestor, so the picker is hit-tested.
  for (const width of WIDTHS) {
    test(`model picker receives clicks @${width}`, async ({ page }) => {
      await open(page, "", width);
      await page.getByRole("button", { name: /^Model:/ }).first().click();
      await expect(page.getByRole("textbox", { name: "Search models" })).toBeFocused();
      const misses = await page.evaluate(() => {
        const popover = document.querySelector(".model-popover");
        const targets = [...(popover?.querySelectorAll("input, [role=option]") ?? [])];
        if (!targets.length) return ["no picker targets"];
        return targets.flatMap((el) => {
          const r = el.getBoundingClientRect();
          const inView = r.top >= 0 && r.bottom <= window.innerHeight && r.left >= 0 && r.right <= window.innerWidth;
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          return inView && hit && el.contains(hit) ? [] : [`${el.textContent || el.tagName}`];
        });
      });
      expect(misses).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(page.getByRole("textbox", { name: "Search models" })).toHaveCount(0);
    });
  }


  // ————— Stage A composer: agent, effort, model picker, execution environment —————

  test("the Ask agent's ceiling caps the permission and delegation controls; Agent restores them", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("button", { name: /^Agent:/ }).click();
    await page.getByRole("menu", { name: "Agent" }).getByRole("menuitemradio", { name: /^Ask/ }).click();
    await expect(page.getByRole("button", { name: /^Agent:/ })).toHaveAccessibleName("Agent: Ask");

    // The chips show what Core will run (min(grant, ceiling)) and say why they cannot change.
    const policy = page.getByRole("button", { name: /^Permissions:/ });
    await expect(policy).toBeDisabled();
    await expect(policy).toHaveAccessibleName("Permissions: Read only");
    await expect(policy).toHaveAttribute("title", /Ask is capped here by its ceiling/);
    const delegation = page.getByRole("button", { name: /^Delegation:/ });
    await expect(delegation).toBeDisabled();
    await expect(delegation).toHaveAccessibleName("Delegation: None");

    // The grant itself was kept: the Agent built-in (no ceiling) offers every level again.
    await page.getByRole("button", { name: /^Agent:/ }).click();
    await page.getByRole("menu", { name: "Agent" }).getByRole("menuitemradio", { name: /^Agent/ }).click();
    await expect(page.getByRole("button", { name: /^Permissions:/ })).toBeEnabled();
    await expect(page.getByRole("button", { name: /^Delegation:/ })).toBeEnabled();
    await page.getByRole("button", { name: /^Permissions:/ }).click();
    await expect(page.getByRole("menu", { name: "Permissions" }).getByRole("menuitemradio")).toHaveCount(3);
    await page.keyboard.press("Escape");
  });

  test("Settings → Agents edits a built-in's instructions and saves them through Core", async ({ page }) => {
    await open(page, "", 1180);
    const settings = await openSettingsPane(page, /^Agents/);
    await expect(settings.getByRole("heading", { level: 3, name: "Agents" })).toBeVisible();

    const agentRow = settings.locator(".expand-row", { has: page.locator(".expand-name", { hasText: /^Agent$/ }) }).locator(".expand-toggle");
    await agentRow.click();
    await settings.locator(".agents-instructions").fill("Lead with the conclusion, then the evidence.");
    await expect(settings.getByText("Unsaved changes")).toBeVisible();
    // Exact: the nav item of a pane with unsaved edits is named "Agents Unsaved changes".
    await settings.getByRole("button", { name: "Save", exact: true }).click();
    await expect(settings.getByText("Unsaved changes")).toHaveCount(0);

    // The edit survives the pane unmounting: it went through the bridge, and no draft holds it.
    await settings.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: /^General/ }).click();
    await settings.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: /^Agents/ }).click();
    await agentRow.click();
    await expect(settings.locator(".agents-instructions")).toHaveValue("Lead with the conclusion, then the evidence.");
  });

  test("creates a read-only custom agent and the composer sends its id with the user's grant", async ({ page }) => {
    await open(page, "", 1180);
    await openSettingsPane(page, /^Agents/);
    await page.getByRole("button", { name: "New agent" }).click();
    await page.getByLabel("Name").fill("Release reviewer");
    await page.getByRole("button", { name: /^Permission ceiling:/ }).click();
    await page.getByRole("menu", { name: "Permission ceiling" }).getByRole("menuitemradio", { name: /^Read only/ }).click();
    await page.locator(".agents-instructions").fill("Only flag release-blocking risks.");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page.getByRole("button", { name: /^Release reviewer$/ })).toBeVisible();

    // Record what the composer hands the bridge; the stub answers like Core.
    await page.evaluate(() => {
      const app = window.go?.main?.App;
      if (!app) throw new Error("stub bridge is not installed");
      const recorded: { agent?: string; policy?: string; modelRef?: string }[] = [];
      (window as Window & { __lcxAgents?: typeof recorded }).__lcxAgents = recorded;
      const original = app.StartAgent.bind(app);
      app.StartAgent = async (id, cfg) => {
        recorded.push({ agent: cfg.agent, policy: cfg.policy, modelRef: cfg.modelRef });
        return original(id, cfg);
      };
    });

    // Closing the Settings tab returns to the new-task tab it was opened over.
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("region", { name: "Settings" })).toHaveCount(0);
    await page.getByRole("button", { name: /^Agent:/ }).click();
    await page.getByRole("menu", { name: "Agent" }).getByRole("menuitemradio", { name: /^Release reviewer/ }).click();
    await expect(page.getByRole("button", { name: /^Permissions:/ })).toBeDisabled();
    await page.getByRole("textbox", { name: /Describe a coding task/ }).fill("Review the release branch");
    await page.keyboard.press("Enter");
    await expect.poll(() => page.evaluate(() => (window as Window & { __lcxAgents?: unknown[] }).__lcxAgents?.length ?? 0)).toBe(1);
    const sent = await page.evaluate(() => (window as Window & { __lcxAgents?: { agent?: string; policy?: string }[] }).__lcxAgents?.[0]);
    // The id is Core's; the policy is the user's grant, which Core caps by the agent's ceiling.
    expect(sent?.agent).toMatch(/^release-reviewer/);
    expect(sent?.policy).toBeTruthy();
  });

  for (const limit of [undefined, 40]) {
    test(`the Run pane sends ${limit ?? "no"} step limit on resume`, async ({ page }) => {
      await open(page);
      await openThread(page, "Improve review diff rendering");
      await page.keyboard.press("ControlOrMeta+i");
      const pane = page.locator(".inspector");
      await pane.getByRole("radio", { name: "Run" }).click();
      const steps = pane.getByRole("spinbutton", { name: "Max steps" });
      await expect(steps).toHaveValue("");
      await steps.fill("40");
      if (limit === undefined) await steps.clear();
      await expect(steps).toHaveValue(String(limit ?? ""));
      const sent = page.waitForEvent("console", message => message.text().startsWith("run-limits:"));
      await page.evaluate(() => {
        const app = window.go!.main!.App!;
        const original = app.ContinueAgent.bind(app);
        app.ContinueAgent = (id, message, config) => {
          console.log(`run-limits:${config.maxSteps}:${config.maxToolCallsPerStep}`);
          return original(id, message, config);
        };
      });
      await page.getByRole("textbox", { name: FOLLOW_UP }).fill("Check the next file");
      await page.getByRole("button", { name: "Resume" }).click();
      expect((await sent).text()).toBe(`run-limits:${limit}:8`);
    });
  }

  test("an unwatched step-limit stop clears the running UI without offering review", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    await page.waitForFunction(() => Reflect.get(window, "__lcxEventsDelivered"));
    await expect(page.locator(".run-line")).toBeVisible();
    await expect(page.getByRole("note", { name: /Tool calls returned the same results/ })).toBeVisible();
    await expect(page.locator(".interrupted-block")).toHaveCount(0);
    // A second surface finishes the run. The watched stream missed the terminal page;
    // only the project reader sees that the daemon no longer owns the run.
    await page.evaluate(async () => {
      const app = window.go!.main!.App!;
      const before = await app.GetState();
      const sessions = before.sessions.map(row => row.id === "session-demo"
        ? { ...row, status: "interrupted", cause: { kind: "max_steps" } } : row);
      const stopped = { ...before, sessions, activeRuns: [] };
      app.GetState = async () => stopped;
      Reflect.get(window, "__lcxEmit")("project:state", { path: before.workspace, state: stopped });
    });
    await expect(page.locator(".run-line")).toBeHidden();
    await expect(page.locator(".interrupted-block")).toContainText("Step limit reached");
    await expect(page.getByText("Ready for review")).toHaveCount(0);
  });

  test("a stale running row recovers even if both readers already see an empty run set", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    await page.waitForFunction(() => Reflect.get(window, "__lcxEventsDelivered"));
    await page.evaluate(async () => {
      const app = window.go!.main!.App!;
      const state = await app.GetState();
      app.GetState = async () => ({ ...state, activeRuns: [] });
      Reflect.get(window, "__lcxEmit")("runtime:event", { type: "watch.closed", workspaceGeneration: state.workspaceGeneration, sessionId: "session-demo" });
    });
    await expect(page.locator(".run-line")).toBeHidden();
    await page.evaluate(async () => {
      const app = window.go!.main!.App!;
      const before = await app.GetState();
      const sessions = before.sessions.map(row => row.id === "session-demo"
        ? { ...row, status: "interrupted", cause: { kind: "max_steps" } } : row);
      const stopped = { ...before, sessions };
      app.GetState = async () => stopped;
      Reflect.get(window, "__lcxEmit")("project:state", { path: before.workspace, state: stopped });
    });
    await expect(page.locator(".interrupted-block")).toContainText("Step limit reached");
  });

  test("an untrusted project explains the missing context and offers one import recovery", async ({ page }) => {
    await open(page, "harness=untrusted");
    await openThread(page, "Provider settings refactor");
    await page.locator(".meter-control").click();
    const stats = page.getByRole("dialog", { name: "Session statistics" });
    await expect(stats).toContainText("Trust this workspace to view the context window");
    await expect(stats).toContainText("25.8k");
    await stats.getByRole("button", { name: "View context details" }).click();
    await expect(page.locator(".inspector")).toContainText("Trust this workspace to view the context window");
    await nav(page).getByRole("button", { name: "Import sessions" }).click();
    const sheet = page.locator(".omp-import-sheet");
    await expect(sheet).toContainText("Only trust projects from a source you know");
    await expect(sheet).not.toContainText("WORKSPACE_UNTRUSTED");
    await sheet.getByRole("button", { name: "Trust this workspace", exact: true }).click();
    await expect(sheet.getByRole("button", { name: /Fix the parser bug/ })).toBeVisible();
    await sheet.getByRole("button", { name: "Cancel" }).click();
    await expect(page.locator(".inspector")).toContainText("14,000 / 28,000");
    await expect(page.locator(".inspector")).toContainText("90%");
  });

  test("the context ring pins session statistics and separates session totals from recent receipts", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("button", { name: "50% of the usable window occupied" }).click();
    const details = page.getByRole("dialog", { name: "Session statistics" });
    await page.mouse.move(20, 20);
    await expect(details).toContainText("25.8k");
    await expect(details).toContainText("Next effort");
    await expect(details).toContainText("66.7 tok/s");
    await expect(details).toContainText("90%");
    await expect(details.getByRole("img", { name: /Cache hit rate/ })).toHaveAccessibleName(/50%, 90%/);
    await expect(details.getByRole("meter", { name: "Cache hits" })).toHaveAttribute("value", "0.74");
    const plot = details.getByRole("slider", { name: "Throughput and cache" });
    await plot.press("ArrowLeft");
    await expect(plot).toHaveAttribute("aria-valuetext", /41.5 tok\/s · 50%/);
    await plot.press("End");
    await expect(plot).toHaveAttribute("aria-valuetext", /66.7 tok\/s · 90%/);
    await details.getByText("More statistics").click();
    await expect(details).toContainText("18,500");
    await expect(details).toContainText("6,500");
    await page.keyboard.press("Escape");
    await expect(details).toBeHidden();
    await openThread(page, "Improve review diff rendering");
    await page.getByRole("button", { name: "50% of the usable window occupied" }).hover();
    await expect(details).toContainText("No usage recorded yet");
    await expect(details).not.toContainText("25.8k");
  });

  test("effort switches in place without changing priority; the meter reports the live window", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Improve review diff rendering");
    const meter = page.getByRole("button", { name: "50% of the usable window occupied" });
    const details = page.getByRole("dialog", { name: "Session statistics" });
    await meter.hover();
    await expect(details).toContainText("50%");
    await details.hover();
    await expect(details).toBeVisible();
    await details.getByText("Context usage").click();
    await expect(details).toContainText("50% of the usable window occupied");
    await page.keyboard.press("Escape");
    await expect(details).toBeHidden();
    const bar = page.locator(".composer-bar");
    const chip = bar.getByRole("button", { name: /^Effort:/ });
    const fast = bar.getByRole("switch", { name: "Priority processing" });
    await expect(fast).toHaveText("");
    await expect(fast).not.toBeChecked();
    await fast.click();
    await chip.click();
    await bar.getByRole("radio", { name: "Slider" }).click();
    await expect(fast).toBeChecked();
    const slider = bar.getByRole("slider", { name: "Effort" });
    await slider.press("End");
    await expect(slider).toHaveAttribute("aria-valuetext", "High");
    await bar.getByRole("radio", { name: "List" }).click();
    await expect(bar.getByRole("menuitemradio", { name: "High" })).toBeChecked();
    await page.keyboard.press("Escape");
    await expect(fast).toBeChecked();
    await expect(chip).toHaveAccessibleName("Effort: High");
    const sent = page.waitForEvent("console", (message) => message.text().startsWith("effort-tier:"));
    await page.evaluate(() => {
      const app = window.go!.main!.App!;
      const original = app.ContinueAgent.bind(app);
      app.ContinueAgent = (id, message, config) => {
        console.log(`effort-tier:${config.effort}:${config.serviceTier}`);
        return original(id, message, config);
      };
    });
    await page.getByRole("textbox", { name: FOLLOW_UP }).fill("Review the diff");
    await page.getByRole("button", { name: "Resume" }).click();
    expect((await sent).text()).toBe("effort-tier:high:priority");
  });

  test("a wide right panel expands and restores the user's exact split and draft", async ({ page }) => {
    await open(page, "", 1568);
    await openThread(page, "Provider settings refactor");
    const input = page.getByRole("textbox", { name: FOLLOW_UP });
    await input.fill("Keep this draft");
    await page.keyboard.press("ControlOrMeta+i");
    const pane = page.locator(".inspector-slot");
    const splitter = pane.getByRole("separator").first();
    const point = (await splitter.boundingBox())!;
    await page.mouse.move(point.x + point.width - 2, point.y + 50);
    await page.mouse.down();
    await page.mouse.move(point.x - 360, point.y + 50, { steps: 8 });
    await page.mouse.up();
    const wide = (await pane.boundingBox())!.width;
    expect(wide).toBeGreaterThan(640);
    await page.getByRole("button", { name: "Expand right panel" }).click();
    expect((await pane.boundingBox())!.width).toBeGreaterThan(1200);
    await expect(input).toBeHidden();
    await page.getByRole("button", { name: "Restore right panel" }).click();
    expect((await pane.boundingBox())!.width).toBe(wide);
    await expect(input).toHaveValue("Keep this draft");
    await page.getByRole("button", { name: "Expand right panel" }).click();
    await page.keyboard.press("ControlOrMeta+/");
    await expect(input).toBeFocused();
    await page.getByRole("button", { name: "Expand right panel" }).click();
    await page.keyboard.press("ControlOrMeta+Shift+KeyM");
    await expect(page.getByRole("textbox", { name: "Search models" })).toBeFocused();
    await page.keyboard.press("Escape");
    await splitter.press("End");
    expect((await page.locator(".work-main").boundingBox())!.width).toBeGreaterThanOrEqual(460);
  });

  test("the effort picker offers Auto and only the selected model's levels, and disables when fixed", async ({ page }) => {
    await open(page, "", 1180);
    // GPT-5.6 has efforts; the effort chip opens a menu with Default + Auto + its levels.
    await page.getByRole("button", { name: /^Effort:/ }).click();
    const menu = page.getByRole("menu", { name: "Effort" });
    await expect(menu.getByRole("menuitemradio")).toHaveCount(5);
    await menu.getByRole("menuitemradio", { name: "High" }).click();
    await expect(page.getByRole("button", { name: /^Effort:/ })).toHaveAccessibleName("Effort: High");

    // Switch to a model without efforts: the picker shows the not-configurable state.
    await page.getByRole("button", { name: /^Model:/ }).first().click();
    await page.getByRole("textbox", { name: "Search models" }).fill("mini");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("button", { name: /^Effort:/ })).toBeDisabled();
    await expect(page.getByRole("button", { name: /^Effort:/ })).toHaveAccessibleName("Effort: Effort fixed");
    await expect(page.getByRole("switch", { name: "Priority processing" })).toHaveCount(0);
  });

  test("a saved summary toggles separately from the assistant answer", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Improve review diff rendering");
    const toggle = page.getByRole("button", { name: /^Thinking$/ });
    const detail = page.getByText("Compared the left and right gutters at narrow widths.", { exact: true });
    await expect(toggle).toBeVisible();
    await expect(detail).toBeHidden();
    await toggle.press("Enter");
    await expect(detail).toBeVisible();
    await expect(page.getByText(/Diff rows now keep their gutter width/).first()).toBeVisible();
    await toggle.click();
    await expect(detail).toBeHidden();
  });

  test("picking Auto is keyboard reachable and sends effort auto to the bridge", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Improve review diff rendering");

    // Record what the app hands the bridge; the stub still answers as Core would.
    await page.evaluate(() => {
      const app = window.go?.main?.App;
      if (!app) throw new Error("stub bridge is not installed");
      const recorded: { effort?: string }[] = [];
      (window as Window & { __lcxEfforts?: { effort?: string }[] }).__lcxEfforts = recorded;
      const original = app.ContinueAgent.bind(app);
      app.ContinueAgent = async (id, content, cfg) => {
        recorded.push({ effort: cfg.effort });
        return original(id, content, cfg);
      };
    });

    // Auto is a concise choice, not a paragraph about how the runtime decides.
    const chip = page.getByRole("button", { name: /^Effort:/ });
    await chip.click();
    const menu = page.getByRole("menu", { name: "Effort" });
    await expect(menu.getByRole("menuitemradio")).toHaveCount(5);
    const auto = menu.getByRole("menuitemradio", { name: /^Auto/ });
    await expect(auto).toHaveText("Auto");
    await page.keyboard.press("Escape");

    // Keyboard: opening focuses the checked row (Default), ArrowDown walks to Auto, Enter picks.
    await chip.click();
    await expect(menu.getByRole("menuitemradio").first()).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await expect(chip).toHaveAccessibleName("Effort: Auto");

    await page.getByRole("textbox", { name: FOLLOW_UP }).fill("judge this turn");
    await page.getByRole("button", { name: "Resume" }).click();
    const sent = await page.evaluate(() => (window as Window & { __lcxEfforts?: { effort?: string }[] }).__lcxEfforts ?? []);
    expect(sent.at(-1)?.effort).toBe("auto");
  });

  test("the model picker filters, shows reasons for refused models, keeps Recent, and re-pins on send", async ({ page }) => {
    await open(page, "", 1180);
    // An idle thread: its composer offers Resume (the active fixture thread shows Stop instead).
    await openThread(page, "Improve review diff rendering");
    const chip = page.getByRole("button", { name: /^Model:/ });
    await expect(chip).toHaveAccessibleName("Model: GPT-5.6");

    // A refused model (missing key) stays visible, disabled, with its reason.
    await chip.click();
    const listbox = page.getByRole("listbox", { name: "Model" });
    const noKey = listbox.getByRole("option", { name: /DeepSeek Chat/ });
    await expect(noKey).toBeDisabled();
    await expect(noKey).toContainText("API key not set");
    const noTools = listbox.getByRole("option", { name: /Embed Text/ });
    await expect(noTools).toBeDisabled();
    await expect(noTools).toContainText("No tool calling");

    // Keyboard: filter by upstream id, arrow to it, Enter picks it.
    await page.getByRole("textbox", { name: "Search models" }).fill("gpt-5.6-mini");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("button", { name: /^Model:/ })).toHaveAccessibleName("Model: GPT-5.6 Mini");
    // The choice is pending: it is sent on the next turn, not yet what the session is pinned to.
    await expect(page.getByRole("button", { name: /^Model:/ })).toContainText("Pending");

    // Recent holds the pick; the provider group still lists it.
    await page.getByRole("button", { name: /^Model:/ }).click();
    await expect(page.getByRole("listbox", { name: "Model" }).getByText("Recent")).toBeVisible();
    await page.keyboard.press("Escape");

    // Sending applies it once: the stub re-pins like Core's model.user rule.
    await page.getByRole("textbox", { name: FOLLOW_UP }).fill("continue with mini");
    await page.getByRole("button", { name: "Resume" }).click();
    await expect(page.getByRole("button", { name: /^Model:/ })).toHaveAccessibleName("Model: GPT-5.6 Mini");
    await expect(page.getByRole("button", { name: /^Model:/ })).not.toContainText("Pending");
  });

  test("a new conversation is given its project and checkout in the strip, and a thread keeps them", async ({ page }) => {
    await open(page, "", 1180);
    const strip = page.locator(".composer-env");
    const project = strip.getByRole("button", { name: /^Choose a project:/ });
    const runIn = strip.getByRole("button", { name: /^Run in:/ });
    await expect(project).toHaveAccessibleName("Choose a project: lumencortex");
    await expect(runIn).toHaveAccessibleName("Run in: Local");

    // Full access is the one permission that carries the warning colour.
    await page.getByRole("button", { name: /^Permissions:/ }).click();
    await page.getByRole("menu", { name: "Permissions" }).getByRole("menuitemradio", { name: /^Full access/ }).click();
    await expect(page.locator(".composer-policy")).toHaveClass(/is-full/);

    // Keyboard only: ArrowDown on the chip opens the menu on the checked option, Up + Enter picks,
    // and focus is back on the chip.
    const chip = page.getByRole("button", { name: /^Permissions:/ });
    await chip.focus();
    await page.keyboard.press("ArrowDown");
    await expect(page.getByRole("menuitemradio", { name: /^Full access/ })).toBeFocused();
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("Enter");
    await expect(page.locator(".composer-policy")).not.toHaveClass(/is-full/);
    await expect(chip).toBeFocused();

    await runIn.click();
    await page.getByRole("menuitemradio", { name: /^New worktree/ }).click();
    await expect(runIn).toHaveAccessibleName("Run in: New worktree");
    await expect(runIn).toBeFocused();

    // Switching projects keeps keyboard focus but selects the destination's own draft.
    const input = page.locator(".composer textarea");
    await input.fill("Compare the two caches");
    await project.click();
    await page.getByRole("menuitemradio", { name: "runtime", exact: true }).click();
    await expect(page.getByRole("heading", { name: "What should we do in runtime?" })).toBeVisible();
    await expect(input).toHaveValue("");
    await expect(input).toBeFocused();
    await input.fill("Measure startup");
    await project.click();
    await page.getByRole("menuitemradio", { name: /^No project/ }).click();
    await expect(project).toHaveAccessibleName("Choose a project: No project");
    await expect(input).toHaveValue("");
    await input.fill("Unassigned task");
    await expect(runIn).toHaveCount(0);
    await expect(page.locator(".composer-bar").getByRole("button", { name: "Context", exact: true })).toHaveCount(0);
    await project.click();
    await page.getByRole("menuitemradio", { name: "lumencortex", exact: true }).click();
    await expect(page.getByRole("heading", { name: "What should we do in lumencortex?" })).toBeVisible();
    await expect(input).toHaveValue("Compare the two caches");

    // An existing conversation shows the session's runtime identity in the same strip, read-only.
    await openThread(page, "Provider settings refactor");
    await expect(page.locator(".composer-env .runtime-identity")).toBeVisible();
    await expect(page.locator(".composer-env .runtime-identity")).toContainText("Worktree");
    await expect(page.locator(".composer-env .runtime-identity")).toContainText("lumencortex/demo");
    await strip.locator(".location-trigger").click();
    await expect(strip.getByRole("dialog")).toContainText("LumenCortex");
    await expect(strip.getByRole("button", { name: /^Run in:/ })).toHaveCount(0);
  });

  test("switching to a shorter model list does not move the picker across the trigger", async ({ page }) => {
    await open(page, "harness=live", 1440);
    const chip = page.locator(".composer-bar > .model-anchor .model-chip");
    await chip.click();
    const routes = page.locator(".model-routes");
    const side = () => routes.evaluate(rail => rail.getBoundingClientRect().top < rail.closest(".model-anchor")!.getBoundingClientRect().top);
    const initial = await side();
    await routes.getByRole("button", { name: "OMP", exact: true }).click();
    await expect(page.getByRole("option", { name: "demo/fast" })).toBeVisible();
    await page.evaluate(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
    expect(await side()).toBe(initial);
  });

  test("the external executor's model menu stays usable near the top of a scrolling home page", async ({ page }) => {
    await open(page, "harness=live", 820);
    await page.setViewportSize({ width: 820, height: 510 });
    await page.getByRole("button", { name: /^Model:/ }).click();
    await page.getByRole("button", { name: "OMP", exact: true }).click();
    const chip = page.locator(".composer-bar > .model-anchor .model-chip");
    await expect(chip).not.toContainText("OMP");
    await page.getByRole("listbox").getByRole("option").first().click();
    await expect(chip).toContainText("OMP");
    await expect(chip).toBeEnabled();
    await chip.evaluate((el) => el.scrollIntoView({ block: "start" }));
    await chip.click();
    await page.getByRole("textbox", { name: "Search models" }).fill("long-context");
    const model = page.getByRole("listbox").getByRole("group", { name: "OMP" }).getByRole("option", { name: /demo\/long-context/ });
    await expect(model).toBeInViewport();
    await model.click();
    await expect(chip).toContainText("demo/long-context");
  });

  test("a draft can pick a cached peer model, switch peers and return to LCX without changing its prompt", async ({ page }) => {
    await open(page, "harness=live", 560);
    const input = page.locator(".composer textarea");
    await input.fill("Review the diff");
    const chip = page.locator(".composer-bar > .model-anchor .model-chip");
    const search = page.getByRole("textbox", { name: "Search models" });
    await chip.click();
    await expect(page.getByRole("button", { name: "Refresh all external models" })).toBeEnabled();
    await search.fill("omp");
    await search.press("Enter");
    await expect(chip).toContainText("OMP");
    await chip.click();
    await search.fill("agy");
    await search.press("Enter");
    await expect(chip).toContainText("Antigravity");
    await chip.click();
    await search.fill("gpt-5.6-mini");
    await search.press("Enter");
    await expect(chip).toHaveAccessibleName("Model: GPT-5.6 Mini");
    await expect(input).toHaveValue("Review the diff");
    const calls = await page.evaluate(() => (window as Window & { __lcxCalls?: string[] }).__lcxCalls ?? []);
    expect(calls).toContain("HarnessCatalog");
    expect(calls).not.toContain("DiscoverHarness");
  });

  test("the composer shortcuts focus the input and open the model picker", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+/");
    await expect(page.getByRole("textbox", { name: FOLLOW_UP })).toBeFocused();
    await page.keyboard.press("ControlOrMeta+Shift+KeyM");
    await expect(page.getByRole("textbox", { name: "Search models" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: /^Model:/ })).toBeFocused();
  });

  test("the changes shortcut opens a diff beside the draft, then closes it without leaving chat", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    const input = page.getByRole("textbox", { name: FOLLOW_UP });
    await input.fill("Check this diff");
    await page.keyboard.press("ControlOrMeta+d");
    const panel = page.locator(".changes.is-panel");
    await expect(panel.locator(".diff-row").first()).toBeVisible();
    await expect(input).toHaveValue("Check this diff");
    const box = (await input.boundingBox())!;
    expect((await panel.boundingBox())!.x).toBeGreaterThanOrEqual(box.x + box.width);
    await page.keyboard.press("ControlOrMeta+d");
    await expect(panel).toBeHidden();
    await expect(input).toHaveValue("Check this diff");
  });

  // CP-F04: at 1440×900 the folded checklist leaves the diff most of the view.
  test("the Changes view folds its checklist to one line and gives the diff the room", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("radio", { name: "Changes" }).click();
    await expect(page.locator(".diff-row").first()).toBeVisible();
    const height = (selector: string) => page.locator(selector).evaluate((element) => element.getBoundingClientRect().height);
    const unfolded = await height(".changes-scroll");
    await page.getByRole("button", { name: "Collapse delivery checklist" }).click();
    expect(await height(".delivery")).toBeLessThanOrEqual(40);
    const folded = await height(".changes-scroll");
    expect(folded).toBeGreaterThan(unfolded);
    expect(folded).toBeGreaterThanOrEqual(520);
    await page.getByRole("button", { name: "Expand delivery checklist" }).click();
  });

  test("the split layout waits for room for both columns", async ({ page }) => {
    await open(page, "", 820);
    await openThread(page, "Provider settings refactor");
    await page.getByRole("radio", { name: "Changes" }).click();
    await expect(page.locator(".diff-row").first()).toBeVisible();
    await expect(page.getByRole("radio", { name: /^Split/ })).toBeDisabled();
  });

  test("long checkout lists scroll without hiding the selected diff on compact windows", async ({ page }) => {
    await open(page, "", 560);
    await page.setViewportSize({ width: 560, height: 520 });
    await goToPage(page, /^Threads & files/);
    const list = page.locator(".context-page .page-list");
    await expect(list.locator(".context-row").first()).toBeVisible();
    await list.locator(".context-row").last().click();
    expect(await list.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    const pane = page.locator(".context-page .page-body");
    await expect(pane).toBeInViewport();
    expect((await pane.boundingBox())!.height).toBeGreaterThan((await list.boundingBox())!.height);
  });

  test("on a compact window a worktree can be selected in Source Control without reopening the sidebar", async ({ page }) => {
    await open(page, "", 560);
    await goToPage(page, /Source Control/);
    await page.locator(".scm-row").filter({ hasText: "lumencortex/demo" }).click();
    await expect(page.locator(".drawer:visible")).toHaveCount(0);
    await expect(page.locator(".main-pane h2")).toContainText("lumencortex/demo");
  });
});

/** Opens Settings on the Models & providers pane, as the palette does. */
async function openProviderPane(page: Page) {
  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await page.keyboard.type("Models");
  await page.keyboard.press("Enter");
  await expect(palette).toBeHidden();
  await expect(page.getByRole("region", { name: "Settings" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Models & providers" })).toBeVisible();
  await page.locator(".expand-row", { has: page.locator(".expand-name", { hasText: "DeepSeek" }) }).locator(".expand-toggle").click();
  await expect(page.getByText("Reads environment variable DEEPSEEK_API_KEY (not set)")).toBeVisible();
}

test.describe("provider pane: protocol and direct-input API keys", () => {
  test("keeps the new controls unclipped at every window width", async ({ page }) => {
    for (const width of WIDTHS) {
      await open(page, "", width);
      await openThread(page, "Provider settings refactor");
      await openProviderPane(page);

      const pane = page.getByRole("region", { name: "Settings" });
      // ONE API key field shows the env reference as visible text; no source radio group.
      await expect(pane.getByRole("radiogroup", { name: "Source" })).toHaveCount(0);
      await expect(pane.getByRole("textbox", { name: "API key" })).toHaveValue("$" + "{DEEPSEEK_API_KEY}");
      await pane.getByRole("button", { name: "Edit" }).first().click();
      await expect(pane.getByRole("radiogroup", { name: "Protocol" })).toBeVisible();
      await expect(pane.getByRole("radio", { name: "Anthropic Messages" })).toBeVisible();
      expect(await clippedControls(page)).toEqual([]);
      expect(await hardClippedText(page)).toEqual([]);

      const responses = pane.getByRole("radio", { name: "OpenAI Responses" });
      await responses.click();
      await expect(responses).toBeChecked();
      await expect(pane.getByPlaceholder("https://api.openai.com/v1/responses")).toBeVisible();

      expect(await clippedControls(page)).toEqual([]);
      expect(await hardClippedText(page)).toEqual([]);
      await page.keyboard.press("Escape");
    }
  });

  test("side-by-side fields share one height: text input and select trigger", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+k");
    await page.keyboard.type("Settings");
    await page.keyboard.press("Enter");
    const pane = page.getByRole("region", { name: "Settings" });
    await pane.getByRole("button", { name: /MCP servers/ }).click();
    await pane.getByRole("button", { name: "Add server" }).first().click();
    const heights = await pane.evaluate((root) => {
      const h = (el: Element) => Math.round(el.getBoundingClientRect().height);
      const fields = [...root.querySelectorAll(".extensions-form input.input")].map(h);
      const selects = [...root.querySelectorAll(".extensions-form .desktop-select-trigger")].map(h);
      return { fields, selects, token: parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--ctl-field")) };
    });
    expect(heights.fields.length).toBeGreaterThan(0);
    expect(heights.selects.length).toBeGreaterThan(0);
    expect([...new Set([...heights.fields, ...heights.selects])]).toEqual([heights.token]);
  });

  test("single key field: placeholder input, literal storage, remove, and no leaks", async ({ page }) => {
    await open(page, "", 1180);
    await openThread(page, "Provider settings refactor");
    await openProviderPane(page);
    const pane = page.getByRole("region", { name: "Settings" });
    const field = pane.getByRole("textbox", { name: "API key" });

    // A literal goes through masked; the value leaves with the save call.
    await field.fill("sk-stub-NEVER-PRINT-2468");
    await pane.getByRole("button", { name: "Save" }).click();
    await expect(pane.getByText("Saved locally")).toBeVisible();
    await expect(page.locator(".lc-window")).not.toContainText("sk-stub-NEVER-PRINT-2468");
    await expect(field).toHaveValue("");
    await expect(field).toHaveAttribute("placeholder", "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022");

    // Replace with an environment placeholder: visible plain text, env status adopted.
    await field.fill("$" + "{MY_PROVIDER_KEY}");
    await pane.getByRole("button", { name: "Replace" }).click();
    await expect(pane.getByText("Reads environment variable MY_PROVIDER_KEY (not set)")).toBeVisible();
    await expect(field).toHaveValue("$" + "{MY_PROVIDER_KEY}");

    // With an env reference configured there is no stored key to remove, so no key actions
    // button exists (backend leaves env references alone). Store a literal again to remove it.
    await expect(pane.getByRole("button", { name: "API key actions" })).toHaveCount(0);
    await field.fill("sk-stub-NEVER-PRINT-2468");
    await pane.getByRole("button", { name: "Save" }).click();
    await expect(pane.getByText("Saved locally")).toBeVisible();
    await pane.getByRole("button", { name: "API key actions" }).click();
    await page.getByRole("menuitem", { name: "Clear saved API key" }).click();
    await pane.getByRole("button", { name: "Confirm removal" }).click();
    await expect(pane.getByText("No API key configured")).toBeVisible();
    await expect(page.locator(".lc-window")).not.toContainText("sk-stub-NEVER-PRINT-2468");
  });

  test("the stub bridge never returns the key value", async ({ page }) => {
    await open(page);
    const leaked = await page.evaluate(async () => {
      const app = window.go?.main?.App as Record<string, (...args: unknown[]) => Promise<unknown>> | undefined;
      if (!app) throw new Error("stub bridge is not installed");
      const marker = "sk-stub-NEVER-PRINT-1357";
      const after = await app.SaveProviderCredential("global", "deepseek", marker);
      const answers = await Promise.all([
        app.GetProviderCredentialStatus("global", "deepseek"),
        app.GetProviderCatalogScope("global"),
        app.GetConfigState(),
        app.TestProviderConnection("global", "deepseek", marker),
        Promise.resolve(after),
      ]);
      return JSON.stringify(answers).includes(marker);
    });
    expect(leaked).toBe(false);
  });

});

test.describe("skills pane: discovered sources and conflicts", () => {
  test("Settings → Skills shows source, scope, link, read-only and conflict badges", async ({ page }) => {
    await open(page, "", 1440);
    await openThread(page, "Provider settings refactor");
    await page.keyboard.press("ControlOrMeta+k");
    await page.keyboard.type("Settings");
    await page.keyboard.press("Enter");
    const pane = page.getByRole("region", { name: "Settings" });
    await pane.getByRole("button", { name: "Skills", exact: true }).click();

    const list = pane.getByRole("list", { name: "Skills" });
    // The project scope: this repository's own skill plus the linked .agents skill.
    await expect(list.locator(".skill-badges .badge", { hasText: "LumenCortex" }).first()).toBeVisible();
    await expect(list.locator(".skill-badges .badge", { hasText: ".agents" }).first()).toBeVisible();
    await expect(list.locator(".skill-badges .badge", { hasText: "Link" }).first()).toBeVisible();
    await expect(list.locator(".skill-badges .badge", { hasText: "Read-only" }).first()).toBeVisible();

    // The global scope: the same-id .claude duplicate is shadowed, and one link is broken.
    await pane.getByRole("radio", { name: "Global" }).click();
    await expect(list.locator(".skill-badges .badge", { hasText: ".claude" }).first()).toBeVisible();
    await expect(list.getByText("Shadowed by global:lumencortex")).toBeVisible();
    await expect(list.getByText(/broken link/)).toBeVisible();
    const omp = list.getByRole("button", { name: /Review notes/ });
    await expect(omp.getByText(".omp")).toBeVisible();
    await expect(omp.getByText("Read-only")).toBeVisible();
    await omp.click();
    const body = pane.locator("textarea.extensions-content");
    await expect(body).toHaveValue(/Group findings by severity/);
    await expect(body).not.toBeEditable();

    // The effective view is the winner set; the project entry overrides the global one.
    await pane.getByRole("radio", { name: "Effective" }).click();
    await expect(list.getByText("Overrides global")).toBeVisible();
    expect(await clippedControls(page)).toEqual([]);
  });
});

test.describe("OMP session import", () => {
  test("an OMP session imports from the sidebar plugin entry and opens as a native thread", async ({ page }) => {
    await open(page);
    await expect(page.locator(".sidebar").getByRole("button", { name: "Import sessions" })).toHaveCount(1);
    await nav(page).getByRole("button", { name: "Import sessions" }).click();
    const sheet = page.locator(".omp-import-sheet");
    await expect(sheet).toBeVisible();
    // The default scope is this workspace, so another workspace's session is not listed.
    await expect(sheet.getByRole("button", { name: /Fix the parser bug/ })).toBeVisible();
    await expect(sheet.getByRole("button", { name: /Retire the old indexer/ })).toHaveCount(0);

    // A session imported before says so and offers Open; Open shows the existing thread and the
    // notice rows the import wrote, without importing again.
    await sheet.getByRole("button", { name: /Migration notes/ }).click();
    await expect(sheet.locator(".omp-preview-imported")).toContainText("This session was imported already");
    await sheet.getByRole("button", { name: "Open", exact: true }).click();
    await expect(sheet).toBeHidden();
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Migration notes");
    await expect(page.locator(".notice-line").filter({ hasText: "Source notice" })).toContainText("[OMP async-result]");
    await expect(page.locator(".notice-line").filter({ hasText: "History imported from another runtime" })).toBeVisible();

    await nav(page).getByRole("button", { name: "Import sessions" }).click();
    await sheet.getByRole("button", { name: /Fix the parser bug/ }).click();
    await expect(sheet.getByText("Fix the parser bug in src/parse.go.")).toBeVisible();
    await expect(sheet.locator(".omp-safety")).toContainText("Hidden reasoning is excluded");
    await expect(sheet.locator(".omp-counts")).toContainText("Thinking blocks left out");
    await sheet.getByRole("button", { name: "Import", exact: true }).click();

    await expect(sheet).toBeHidden();
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Fix the parser bug");
    await expect(page.locator(".notice-line").filter({ hasText: "History imported from another runtime" })).toBeVisible();
  });

  test("the OMP sheet stays usable at the narrow window width", async ({ page }) => {
    await open(page, "", 560);
    // The rail rides in the sidebar drawer at this width; its plugin entry works the same.
    await page.getByRole("button", { name: /Toggle sidebar/ }).click();
    await nav(page).getByRole("button", { name: "Import sessions" }).click();
    const sheet = page.locator(".omp-import-sheet");
    await sheet.getByRole("button", { name: /Fix the parser bug/ }).click();
    await expect(sheet.getByText("Fix the parser bug in src/parse.go.")).toBeVisible();
    await expect(sheet.getByRole("button", { name: "Import", exact: true })).toBeVisible();
  });
});

// The plugin surface (ADR-0012): Core's plugins are a Settings pane (module-1-shell DESIGN §7.6) and a
// plugin's entry rides in the activity bar. The import dialog is reached from the plugin's entry.
test.describe("plugins", () => {
  test("Settings → Plugins lists Core's plugins and runs their entry", async ({ page }) => {
    await open(page);
    const settings = await openSettingsPane(page, /^Plugins/);
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Settings");

    const row = settings.getByRole("listitem", { name: "OMP session import" });
    await expect(row.getByText("omp-import · v1.0.0")).toBeVisible();
    await expect(row.getByText("session-import")).toBeVisible();

    await row.getByRole("button", { name: "Import sessions" }).click();
    const sheet = page.locator(".omp-import-sheet");
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole("button", { name: /Fix the parser bug/ })).toBeVisible();
  });

  test("the sidebar switch hides the plugin's entry and the choice survives a reload", async ({ page }) => {
    await open(page);
    const settings = await openSettingsPane(page, /^Plugins/);

    const toggle = settings.getByRole("switch", { name: "Show in the sidebar OMP session import" });
    await expect(toggle).toHaveAttribute("aria-checked", "true");
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-checked", "false");
    const home = page.getByRole("tab", { name: /^New thread/ });
    await home.click();
    await expect(nav(page)).toBeVisible();
    await expect(nav(page).getByRole("button", { name: "Import sessions" })).toHaveCount(0);

    await page.reload();
    await page.locator(".lc-window").waitFor();
    await expect(nav(page).getByRole("button", { name: "Import sessions" })).toHaveCount(0);

    await (await openSettingsPane(page, /^Plugins/)).getByRole("switch", { name: "Show in the sidebar OMP session import" }).click();
    await home.click();
    await expect(nav(page).getByRole("button", { name: "Import sessions" })).toBeVisible();
  });

  test("the rail carries no build version; Settings -> About lists the build identity", async ({ page }) => {
    await open(page);
    await expect(page.locator(".rail-version")).toHaveCount(0);
    await expect(nav(page)).not.toContainText("v0.1.0");

    await goToPage(page, /^Settings/);
    const sheet = page.getByRole("region", { name: "Settings" });
    await expect(sheet).toBeVisible();
    await sheet.getByRole("button", { name: /^About/ }).click();
    await expect(sheet.getByText("Desktop version")).toBeVisible();
    await expect(sheet.getByText("v0.1.0")).toBeVisible();
    await expect(sheet.getByText("v0.1.2")).toBeVisible();
    await expect(sheet.getByText("darwin/arm64")).toBeVisible();
    await expect(sheet.getByRole("button", { name: "Copy version info" })).toBeVisible();
  });
});

const TAB = (page: Page, title: RegExp) => page.getByRole("tab", { name: title });
const activeTab = (page: Page) => page.locator('.lc-window > .toolbar [role="tab"][aria-selected="true"]');

async function openTabThread(page: Page, title: string) {
  await openThread(page, title);
  await expect(TAB(page, new RegExp(`^${title}`))).toHaveAttribute("aria-selected", "true");
}

test.describe("tabs", () => {
  test("opening threads adds one tab each; re-opening a thread focuses its tab", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    await openTabThread(page, "Migration notes");
    await expect(page.getByRole("tab")).toHaveCount(4);
    await openTabThread(page, "Upgrade SQLite driver");
    await expect(page.getByRole("tab")).toHaveCount(4);
  });

  test("closing the active tab focuses the most recently used one and keeps the thread listed", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    await openTabThread(page, "Migration notes");
    await TAB(page, /^Migration notes/).click();
    await TAB(page, /^Migration notes/).focus();
    await page.keyboard.press("Delete");
    await expect(activeTab(page)).toHaveAccessibleName(/^Session tags migration/);
    await expect(page.locator(".sidebar").getByText("Migration notes", { exact: true }).first()).toBeVisible();
  });

  // The strip is content-sized, so with a few tabs the drag reserve sits to its right rather than the
  // list's own right edge being a scroll edge: a release past the last tab must still reach the end.
  test("a tab dragged past the last tab lands at the end when the strip does not scroll", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    await openTabThread(page, "Migration notes");
    const strip = await page.evaluate(() => {
      const list = document.querySelector<HTMLElement>(".tabstrip-list")!;
      const box = list.getBoundingClientRect();
      return { scrolls: list.scrollWidth > list.clientWidth, right: box.right };
    });
    expect(strip.scrolls, "the strip has room, so this is not the list's own scroll edge").toBe(false);
    const titles = () => page.getByRole("tab").evaluateAll((nodes) => nodes.map((node) => node.getAttribute("aria-label")));
    const before = await titles();
    expect(before).toHaveLength(4);
    const box = (await TAB(page, /^Session tags migration/).boundingBox())!;
    const y = box.y + box.height / 2;
    await page.mouse.move(box.x + box.width / 2, y);
    await page.mouse.down();
    await page.mouse.move(strip.right + 40, y, { steps: 12 });
    await page.mouse.up();
    await page.waitForTimeout(100);
    expect(await titles()).toEqual([before[0], before[1], before[3], before[2]]);
    await expect(activeTab(page)).toHaveAccessibleName(/^Session tags migration/);
  });

  test("Conversation, Changes, then Back and Forward move through the history with correct disabled states", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    const back = page.locator(".lc-window > .toolbar .toolbar-nav").getByRole("button", { name: "Back", exact: true });
    const forward = page.locator(".lc-window > .toolbar .toolbar-nav").getByRole("button", { name: "Forward", exact: true });
    await expect(back).toHaveAttribute("aria-disabled", "true");
    await expect(forward).toHaveAttribute("aria-disabled", "true");

    await page.getByRole("radio", { name: /Changes|变更/ }).click();
    await expect(back).toHaveAttribute("aria-disabled", "false");
    await expect(forward).toHaveAttribute("aria-disabled", "true");

    await back.click();
    await expect(page.getByRole("radio", { name: /Conversation|对话/ })).toHaveAttribute("aria-checked", "true");
    await expect(forward).toHaveAttribute("aria-disabled", "false");

    await forward.click();
    await expect(page.getByRole("radio", { name: /Changes|变更/ })).toHaveAttribute("aria-checked", "true");
    await expect(forward).toHaveAttribute("aria-disabled", "true");
  });

  test("pin, close others, close all and reopen behave on the tab's context menu", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    await openTabThread(page, "Migration notes");

    await TAB(page, /^Migration notes/).click({ button: "right" });
    await page.getByRole("menuitem", { name: "Pin tab" }).click();
    await expect(TAB(page, /^Migration notes/).locator(".tab-pin")).toBeVisible();

    await TAB(page, /^Session tags migration/).click({ button: "right" });
    await page.getByRole("menuitem", { name: "Close other tabs" }).click();
    await expect(page.getByRole("tab")).toHaveCount(3);
    await expect(TAB(page, /^Migration notes/)).toBeVisible();
    await expect(TAB(page, /^Session tags migration/)).toBeVisible();
    await expect(page.getByRole("tab").first()).toHaveAccessibleName(/^New thread/);

    await TAB(page, /^Session tags migration/).click({ button: "right" });
    await page.getByRole("menuitem", { name: "Close all tabs" }).click();
    await expect(page.getByRole("tab")).toHaveCount(2);
    await expect(TAB(page, /^Migration notes/)).toBeVisible();

    await TAB(page, /^Migration notes/).click({ button: "right" });
    await page.getByRole("menuitem", { name: "Reopen closed tab" }).click();
    await expect(page.getByRole("tab")).toHaveCount(3);
  });

  test("tabs and the active tab persist across a reload of the same project", async ({ page }) => {
    await open(page, "tabs=keep");
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    // Saves are debounced (300 ms); let the last change reach storage before the reload.
    await page.waitForTimeout(400);
    await page.reload();
    await page.locator(".lc-window").waitFor();
    await expect(page.getByRole("tab")).toHaveCount(3);
    await expect(activeTab(page)).toHaveAccessibleName(/^Session tags migration/);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`eight tabs fit the strip at every width in the ${theme} theme`, async ({ page }) => {
      mkdirSync("/tmp/lc-redesign/shots", { recursive: true });
      await open(page, `theme=${theme}`);
      expect(await page.evaluate(() => document.documentElement.dataset.theme)).toBe(theme);
      await openTabThread(page, "Upgrade SQLite driver");
      await openTabThread(page, "Session tags migration");
      await openTabThread(page, "Migration notes");
      await openTabThread(page, "Improve review diff rendering");
      for (const name of [/^Threads & files/, /^Source Control/, /^Settings/]) {
        await goToPage(page, name);
      }
      await expect(page.getByRole("tab")).toHaveCount(8);

      for (const width of [1440, 1180, 820, 560] as const) {
        await page.setViewportSize({ width, height: 900 });
        await page.waitForTimeout(150);
        const metrics = await page.evaluate(() => {
          const toolbar = document.querySelector<HTMLElement>(".lc-window > .toolbar")!;
          const list = document.querySelector<HTMLElement>(".tabstrip-list")!;
          const tabs = [...document.querySelectorAll<HTMLElement>('[role="tab"]')];
          const minWidth = parseFloat(getComputedStyle(tabs[1]).minWidth);
          const active = document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')!;
          const listRect = list.getBoundingClientRect();
          const activeRect = active.getBoundingClientRect();
          const toolbarRect = toolbar.getBoundingClientRect();
          return {
            toolbarHeight: toolbarRect.height,
            toolbarToken: parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--toolbar-h")),
            tabsInToolbar: tabs.every((el) => toolbar.contains(el)),
            tabDrag: getComputedStyle(tabs[0]).getPropertyValue("--wails-draggable").trim(),
            spacerDrag: getComputedStyle(document.querySelector<HTMLElement>(".toolbar-spacer")!).getPropertyValue("--wails-draggable").trim(),
            lineHeights: tabs.map((el) => el.getBoundingClientRect().top),
            narrow: tabs.filter((el) => el.getBoundingClientRect().width + 0.5 < minWidth).length,
            activeInside: activeRect.left >= listRect.left - 0.5 && activeRect.right <= listRect.right + 0.5,
            listOverflows: list.scrollWidth > list.clientWidth,
            newButton: Boolean(document.querySelector('.tabstrip-new[aria-label^="New thread"], .tabstrip-new[aria-label^="新对话"]')),
            allTabsButton: Boolean(document.querySelector('button[aria-label="All tabs"], button[aria-label="全部标签页"]')),
            overflowsWidth: document.documentElement.scrollWidth > document.documentElement.clientWidth,
          };
        });
        expect(metrics.toolbarHeight, `toolbar stays one line at ${width}`).toBeLessThanOrEqual(metrics.toolbarToken + 8);
        expect(metrics.tabsInToolbar, `tabs sit in the title row at ${width}`).toBe(true);
        expect(metrics.tabDrag, `tabs are not draggable at ${width}`).toBe("no-drag");
        expect(metrics.spacerDrag, `the spacer after the tabs is draggable at ${width}`).toBe("drag");
        expect(new Set(metrics.lineHeights.map((top) => Math.round(top))).size, `one line at ${width}`).toBeLessThanOrEqual(2);
        expect(metrics.newButton, `the + button is visible at ${width}`).toBe(true);
        expect(metrics.narrow, `no tab narrower than min-width at ${width}`).toBe(0);
        expect(metrics.activeInside, `active tab inside the strip at ${width}`).toBe(true);
        expect(metrics.allTabsButton, `all-tabs button shown exactly when the list overflows, at ${width}`).toBe(metrics.listOverflows);
        expect(metrics.overflowsWidth, `no horizontal page scroll at ${width}`).toBe(false);
        await page.screenshot({ path: `/tmp/lc-redesign/shots/tabs-${theme}-${width}.png`, clip: { x: 0, y: 0, width, height: 120 } });
      }
    });
  }
});

// Opaque sRGB colours as returned by getComputedStyle. Never silently discard an alpha channel.
function opaqueContrast(a: string, b: string) {
  const luminance = (colour: string) => {
    const rgb = /^rgb\((\d+),\s*(\d+),\s*(\d+)\)$/.exec(colour);
    const channels = rgb ?? /^color\(srgb ([\d.]+) ([\d.]+) ([\d.]+)\)$/.exec(colour);
    if (!channels) throw new Error(`Expected an opaque RGB colour, got ${colour}`);
    const [r, g, b] = channels.slice(1).map((channel) => {
      const v = Number(channel) / (rgb ? 255 : 1);
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const x = luminance(a), y = luminance(b);
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

test.describe("tabs under increased contrast", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`the active tab is marked without colour and its text holds 4.5:1 in the ${theme} theme`, async ({ page }) => {
      await open(page, `theme=${theme}`);
      await openTabThread(page, "Upgrade SQLite driver");
      await page.emulateMedia({ contrast: "more", reducedMotion: "reduce" });
      await page.waitForTimeout(150);
      const measured = await page.evaluate(() => {
        const pane = getComputedStyle(document.querySelector(".main-pane")!).backgroundColor;
        const active = document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')!;
        const inactive = document.querySelector<HTMLElement>('[role="tab"][aria-selected="false"]')!;
        return {
          activeShadow: getComputedStyle(active).boxShadow,
          pane,
          active: getComputedStyle(active.querySelector(".tab-title")!).color,
          inactive: getComputedStyle(inactive.querySelector(".tab-title")!).color,
        };
      });
      expect(measured.activeShadow, "the active tab has an outline that needs no colour").not.toBe("none");
      expect(opaqueContrast(measured.active, measured.pane), "active tab text against the pane").toBeGreaterThanOrEqual(4.5);
      expect(opaqueContrast(measured.inactive, measured.pane), "inactive tab text against the pane").toBeGreaterThanOrEqual(4.5);
    });
  }
});

const hideCalls = (page: Page) => page.evaluate(() => (window as unknown as { __lcxHideWindowCalls?: number }).__lcxHideWindowCalls ?? 0);
const openCalls = (page: Page) => page.evaluate(() => (window as unknown as { __lcxOpenWorkspaceCalls?: number }).__lcxOpenWorkspaceCalls ?? 0);

test.describe("keymap, rail and project switch", () => {
  test("⌘W closes the active thread tab; with only the permanent tab it hides the window and keeps the tab", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(1);
    expect(await hideCalls(page)).toBe(0);

    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(1);
    expect(await hideCalls(page)).toBe(1);
  });

  test("⇧⌘T reopens the closed tab; Control+Tab returns to the previously used tab", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await openTabThread(page, "Session tags migration");
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(2);
    await page.keyboard.press("ControlOrMeta+Shift+t");
    await expect(page.getByRole("tab")).toHaveCount(3);

    // The two most recent tabs swap: Control held, Tab, release.
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.down("Control");
    await page.keyboard.press("Tab");
    await page.keyboard.up("Control");
    await expect(activeTab(page)).toHaveAccessibleName(/^Session tags migration/);
  });

  test("⌘2 activates the second tab; ⌘[ and ⌘] go back and forward through the thread's history", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.press("ControlOrMeta+2");
    await expect(activeTab(page)).toHaveAccessibleName(/^Upgrade SQLite driver/);

    await page.getByRole("radio", { name: /Changes|变更/ }).click();
    await page.keyboard.press("ControlOrMeta+[");
    await expect(page.getByRole("radio", { name: /Conversation|对话/ })).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("ControlOrMeta+]");
    await expect(page.getByRole("radio", { name: /Changes|变更/ })).toHaveAttribute("aria-checked", "true");
  });

  test("with the palette open ⌘W does not close a tab", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.press("ControlOrMeta+k");
    await expect(page.getByRole("dialog", { name: /Command palette/ })).toBeVisible();
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(2);
    await page.keyboard.press("Escape");
  });

  test("with the terminal focused ⌘1 does not switch tabs, and ⌃` still closes the panel", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.press("Control+Backquote");
    const dock = page.locator(".bottom-dock");
    await expect(dock).toBeVisible();
    await dock.locator(".xterm").click();
    await expect.poll(() => page.evaluate(() => Boolean(document.activeElement?.closest(".xterm")))).toBe(true);

    await page.keyboard.press("ControlOrMeta+1");
    await expect(activeTab(page)).toHaveAccessibleName(/^Upgrade SQLite driver/);
    await page.keyboard.press("Control+Backquote");
    await expect(dock).toBeHidden();
  });

  test("switching projects keeps the first run in the sidebar and opens a thread only once", async ({ page }) => {
    await open(page);
    await openThread(page, "Provider settings refactor");
    await expect(page.getByRole("button", { name: "Stop", exact: true })).toHaveCount(1);
    await openThread(page, "Cache eviction benchmarks");
    await expect(page.locator(".composer-env .env-project")).toHaveText("runtime");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.locator(".sidebar .is-thread").filter({ hasText: "Provider settings refactor" }).locator(".lumen-indicator")).toBeVisible();
    expect(await openCalls(page)).toBe(1);
    await openThread(page, "Provider settings refactor");
    await expect(page.locator(".composer-env .env-project")).toHaveText("lumencortex");
    expect(await openCalls(page)).toBe(2);
  });

  test("an island jump wins over a pending project switch, even back to the original project", async ({ page }) => {
    await open(page);
    await page.evaluate(() => {
      const app = window.go!.main.App;
      const request = app.OpenWorkspace;
      const pause = Promise.withResolvers<void>();
      window.addEventListener("resume-project-open", () => pause.resolve(), { once: true });
      app.OpenWorkspace = async (path) => { await pause.promise; return request(path); };
    });
    await page.getByRole("button", { name: /^Choose a project:/ }).click();
    await page.getByRole("menuitemradio", { name: "runtime", exact: true }).click();
    await expect(page.getByRole("button", { name: /^Choose a project:/ })).toBeDisabled();
    await page.evaluate(() => {
      (window as Window & { __lcxEmit: (name: string, data: unknown) => void })
        .__lcxEmit("island:open", { path: "/Users/demo/Projects/lumencortex", sessionId: "session-demo" });
      window.dispatchEvent(new Event("resume-project-open"));
    });
    await expect.poll(() => openCalls(page)).toBe(2);
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Provider settings refactor");
    await expect(page.locator(".env-project")).toHaveText("lumencortex");
  });

  test("an island jump clears a compact changes drawer or a palette, but not a docked comparison", async ({ page }) => {
    await open(page, "", 820);
    await openThread(page, "Provider settings refactor");
    const jump = (sessionId: string) => page.evaluate((sessionId) => (window as Window & { __lcxEmit: (name: string, data: unknown) => void })
      .__lcxEmit("island:open", { path: "/Users/demo/Projects/lumencortex", sessionId }), sessionId);
    await page.keyboard.press("ControlOrMeta+d");
    await expect(page.locator(".drawer-end .changes")).toBeVisible();
    await jump("session-demo");
    await expect(page.locator(".drawer-end")).toBeHidden();
    await page.keyboard.press("ControlOrMeta+k");
    const palette = page.getByRole("dialog", { name: "Command palette" });
    await expect(palette).toBeVisible();
    await jump("session-demo");
    await expect(palette).toBeHidden();
    await page.setViewportSize({ width: 1440, height: 900 });
    await expect(nav(page)).toBeVisible();
    await page.keyboard.press("ControlOrMeta+d");
    await expect(page.locator(".changes.is-panel")).toBeVisible();
    await jump("session-demo");
    await expect(page.locator(".changes.is-panel")).toBeVisible();
  });

  test("an island jump restores the conversation, not its previous Changes tab", async ({ page }) => {
    await open(page);
    await openThread(page, "Cache eviction benchmarks");
    await page.getByRole("radio", { name: "Changes" }).click();
    await openThread(page, "Provider settings refactor");
    await page.evaluate(() => (window as Window & { __lcxEmit: (name: string, data: unknown) => void })
      .__lcxEmit("island:open", { path: "/Users/demo/Projects/runtime", sessionId: "rt-evict" }));
    await expect(page.locator('[role="tab"][aria-selected="true"]')).toContainText("Cache eviction benchmarks");
    await expect(page.getByRole("textbox", { name: FOLLOW_UP })).toBeVisible();
    expect(await openCalls(page)).toBe(3);
  });
});

test.describe("compact sidebar and ⌘W behind Settings", () => {
  for (const mode of ["hover", "focus"] as const) {
    test(`at 560px the sidebar shows the command and its shortcut inside the drawer on ${mode}`, async ({ page }) => {
      await open(page, "", 560);
      await page.getByRole("button", { name: /Toggle sidebar/ }).click();
      const drawer = page.locator(".drawer-start");
      const button = drawer.locator('[data-page="new"]');
      if (mode === "hover") await button.hover();
      else {
        await button.focus();
        await page.keyboard.press("Tab");
        await page.keyboard.press("Shift+Tab");
        await expect(button).toBeFocused();
      }
      await expect(button.locator(".side-key")).toHaveCSS("opacity", "1");
      for (const selector of [".side-key", ".side-title"]) {
        const item = button.locator(selector);
        await expect(item).toBeInViewport({ ratio: 1 });
        expect(await item.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      }
    });
  }

  test("with the Settings sheet open ⌘W closes no tab and hides nothing; closing the sheet makes it work again", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.getByRole("button", { name: /^Settings/ }).first().click();
    await expect(page.getByRole("region", { name: /Settings/ }).first()).toBeVisible();
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(2);
    expect(await hideCalls(page)).toBe(0);

    await page.keyboard.press("Escape");
    await expect(page.getByRole("region", { name: /Settings/ }).first()).toBeHidden();
    await page.keyboard.press("ControlOrMeta+w");
    await expect(page.getByRole("tab")).toHaveCount(1);
  });
});

const settingsRegion = (page: Page) => page.getByRole("region", { name: "Settings" });
const settingsTabs = (page: Page) => page.getByRole("tab", { name: /^(Settings|设置)/ });

test.describe("settings tab", () => {
  test("color palettes follow system mode, survive reload and restore the default", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    const region = settingsRegion(page);
    // A local draft exposes the real primary Save button without writing any configuration.
    await region.getByRole("spinbutton").first().fill("9");
    await expect(region.locator(".draft-bar .btn-primary")).toBeEnabled();
    await expect(region.getByRole("switch", { name: "Show the island" })).toBeChecked();
    const group = region.getByRole("radiogroup", { name: "Color palette" });
    const radio = (name: string) => group.getByRole("radio", { name, exact: true });
    const root = page.locator("html");
    await expect(radio("Default")).toBeChecked();
    await radio("Default").press("ArrowRight");
    await expect(radio("Graphite")).toBeFocused();
    await expect(radio("Graphite")).toBeChecked();
    const minima = new Map<string, { ratio: number; scenario: string }>();
    function check(metric: string, scenario: string, a: string, b: string, threshold: number) {
      const ratio = opaqueContrast(a, b);
      if (ratio < (minima.get(metric)?.ratio ?? Infinity)) minima.set(metric, { ratio, scenario });
      expect.soft(ratio, `${metric}: ${scenario} (${a} on ${b})`).toBeGreaterThanOrEqual(threshold);
    }
    for (const mode of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: mode, reducedMotion: "reduce" });
      await expect(root).toHaveAttribute("data-theme", mode);
      const fills = new Set<string>();
      for (const name of ["Default", "Graphite", "Ocean", "Jade", "Earth", "Morandi", "Macaron", "Pop", "Aurora"]) {
        await radio(name).check();
        const colours = await region.evaluate((settings) => {
          const style = getComputedStyle(document.documentElement);
          const rgb = (name: string) => {
            const hex = style.getPropertyValue(name).trim();
            if (!/^#[a-f0-9]{6}$/i.test(hex)) throw new Error(`Expected #rrggbb for ${name}, got ${hex}`);
            return `rgb(${hex.slice(1).match(/../g)!.map((pair) => parseInt(pair, 16)).join(", ")})`;
          };
          const button = getComputedStyle(settings.querySelector(".draft-bar .btn-primary")!);
          const toggle = getComputedStyle(settings.querySelector('[data-setting="general.island"] .switch[aria-checked="true"]')!);
          const swatch = settings.querySelector(".palette-choice input:checked + .palette-swatch")!;
          return {
            fill: rgb("--accent-fill"), ink: rgb("--fg-on-accent"),
            surfaces: ["--bg-window", "--surface-content", "--surface-raised"].map((key) => [key, rgb(key)]),
            button: { fill: button.backgroundColor, ink: button.color },
            toggle: toggle.backgroundColor,
            swatch: { fill: getComputedStyle(swatch).backgroundColor, ink: getComputedStyle(swatch.querySelector("svg")!).stroke },
          };
        });
        const scenario = `${name} ${mode}`;
        expect(colours.ink).toBe(name === "Aurora" && mode === "dark" ? "rgb(9, 19, 17)" : "rgb(255, 255, 255)");
        expect(colours.button, scenario).toEqual({ fill: colours.fill, ink: colours.ink });
        expect(colours.swatch, scenario).toEqual(colours.button);
        for (const [key, background] of colours.surfaces) {
          check("checked switch", `${scenario} ${key}`, colours.toggle, background, 3);
          check("primary button", `${scenario} ${key}`, colours.button.fill, background, 3);
        }
        check("button label", scenario, colours.button.ink, colours.button.fill, 4.5);
        check("selected swatch", scenario, colours.swatch.ink, colours.swatch.fill, 4.5);
        const save = region.locator(".draft-bar .btn-primary");
        await save.hover();
        for (const state of ["hover", "active"] as const) {
          if (state === "active") await page.mouse.down();
          const { fill, ink } = await save.evaluate((el, pseudo) => {
            if (!el.matches(`:${pseudo}`)) throw new Error(`Save is not :${pseudo}`);
            const style = getComputedStyle(el);
            return { fill: style.backgroundColor, ink: style.color };
          }, state);
          for (const [key, background] of colours.surfaces) check(`button ${state}`, `${scenario} ${key}`, fill, background, 3);
          check(`${state} label`, scenario, ink, fill, 4.5);
        }
        await page.mouse.move(2, 2); // Release outside the button; keep the draft.
        await page.mouse.up();
        fills.add(colours.fill);
      }
      expect(fills.size).toBe(9);
      await expect(root).toHaveAttribute("data-theme", mode);
    }
    console.info("Palette contrast minima", Object.fromEntries(minima));
    await region.locator(".draft-bar .btn-ghost").click();
    await page.reload();
    await expect(root).toHaveAttribute("data-palette", "aurora");
    await page.keyboard.press("ControlOrMeta+,");
    await expect(radio("Aurora")).toBeChecked();
    await radio("Default").check();
    await expect(root).not.toHaveAttribute("data-palette");
  });

  test("custom palette previews the locked seed and keeps tuning across a reload", async ({ page }) => {
    await open(page, "", 1120);
    await page.keyboard.press("ControlOrMeta+,");
    const region = settingsRegion(page);
    const seed = region.getByLabel("Seed HEX");
    await seed.fill("#ffb61e");
    await region.getByRole("checkbox", { name: "Lock seed" }).check();
    await region.getByRole("radio", { name: "Jade", exact: true }).check();
    await expect(seed).toHaveValue("#ffb61e");
    await expect(page.locator("html")).toHaveAttribute("data-palette", "custom");
    await region.getByRole("button", { name: "Fine-tune" }).click();
    const tint = region.getByRole("slider", { name: /Surface tint/ });
    await tint.press("End");
    await expect(tint).toHaveValue("35");
    const ground = () => page.locator("html").evaluate(node => getComputedStyle(node).getPropertyValue("--p-ground"));
    const colour = await ground();
    await page.reload();
    await page.locator(".lc-window").waitFor();
    await expect(page.locator("html")).toHaveAttribute("data-palette", "custom");
    expect(await ground()).toEqual(colour);
    if (!await seed.isVisible()) await page.keyboard.press("ControlOrMeta+,");
    await expect(seed).toHaveValue("#ffb61e");
    await page.setViewportSize({ width: 720, height: 840 });
    const picker = region.locator(".palette-picker");
    expect(await picker.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  });

  test("⌘, opens a Settings tab, a second press focuses it without adding one", async ({ page }) => {
    await open(page);
    await openTabThread(page, "Upgrade SQLite driver");
    await page.keyboard.press("ControlOrMeta+,");
    await expect(settingsRegion(page)).toBeVisible();
    await expect(page.getByRole("dialog", { name: "Settings" })).toHaveCount(0);
    const count = await page.getByRole("tab").count();
    await page.keyboard.press("ControlOrMeta+,");
    await expect(page.getByRole("tab")).toHaveCount(count);
    await expect(settingsTabs(page)).toHaveAttribute("aria-selected", "true");
  });

  test("pane switches push history and Back returns to the previous pane", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    await expect(settingsRegion(page).locator(".settings-nav-item.is-selected")).toContainText(/General|通用/);
    await settingsRegion(page).locator(".settings-nav-item", { hasText: /^(Models|模型)/ }).click();
    await expect(settingsRegion(page).locator(".settings-nav-item.is-selected")).toContainText(/Models|模型/);
    await page.getByRole("button", { name: "Back" }).click();
    await expect(settingsRegion(page).locator(".settings-nav-item.is-selected")).toContainText(/General|通用/);
  });

  test("the palette's Models entry navigates the existing Settings tab", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    await settingsRegion(page).locator(".settings-nav-item", { hasText: /^(Tool permissions|工具权限)/ }).click();
    await page.keyboard.press("ControlOrMeta+k");
    await page.keyboard.type("Models");
    await page.keyboard.press("Enter");
    await expect(settingsRegion(page).locator(".settings-nav-item.is-selected")).toContainText(/Models|模型/);
    await expect(page.getByRole("tab", { name: /^(Settings|设置)/ })).toHaveCount(1);
  });

  // RC-DEL-03: the agent catalog left the activity bar for Settings; the home composer's agent menu
  // reaches it in one step.
  test("the composer's Manage agents… opens the Settings tab on Agents", async ({ page }) => {
    await open(page);
    await page.locator(".new-thread").getByRole("button", { name: /^Agent:/ }).click();
    await page.getByRole("menu").getByRole("menuitem", { name: "Manage agents…" }).click();
    // The title row's tab: the Agents pane has a Settings tab of its own (an agent's settings).
    await expect(page.locator(".lc-window > .toolbar").getByRole("tab", { name: /^Settings/ })).toHaveAttribute("aria-selected", "true");
    await expect(settingsRegion(page).locator(".settings-nav-item.is-selected")).toContainText(/^Agents/);
  });

  // M1-L10: a pane mounts only while shown; its unsaved edit lives in the draft store (module-1-shell
  // DESIGN §7.3), so no remount, close or host move can drop it.
  test("an unsaved concurrency edit survives a pane switch, ⌘W and reopening, and the IDE host", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    const region = settingsRegion(page);
    const item = (name: RegExp) => region.locator(".settings-nav-item", { hasText: name });
    await region.getByRole("spinbutton").first().fill("9");
    await expect(region.locator(".draft-bar")).toContainText("Unsaved changes");
    await expect(settingsTabs(page)).toHaveAccessibleName("Settings, Unsaved changes");

    await item(/^Models/).click();
    await expect(item(/^General/).getByRole("img", { name: "Unsaved changes" })).toBeVisible();
    await expect(item(/^Models/).getByRole("img", { name: "Unsaved changes" })).toHaveCount(0);
    await item(/^General/).click();
    await expect(region.getByRole("spinbutton").first()).toHaveValue("9");

    await page.keyboard.press("ControlOrMeta+w");
    await expect(settingsTabs(page)).toHaveCount(0);
    await page.keyboard.press("ControlOrMeta+,");
    await expect(settingsRegion(page).getByRole("spinbutton").first()).toHaveValue("9");

    // The IDE shows the same Settings as one of its editors: the edit and its marks come along.
    await page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^IDE\b/ }).click();
    await page.keyboard.press("ControlOrMeta+,");
    await expect(settingsRegion(page).getByRole("spinbutton").first()).toHaveValue("9");
    await expect(settingsRegion(page).locator(".draft-bar")).toContainText("Unsaved changes");
    const editorTab = page.getByRole("tablist", { name: "Open editors" }).getByRole("tab", { name: /^Settings/ });
    await expect(editorTab).toHaveAccessibleName("Settings, Unsaved changes");

    // Saved: every mark goes, in both workspaces.
    await settingsRegion(page).locator(".draft-bar").getByRole("button", { name: "Save" }).click();
    await expect(editorTab).toHaveAccessibleName("Settings");
    await expect(settingsRegion(page).getByRole("img", { name: "Unsaved changes" })).toHaveCount(0);
    await page.getByRole("radiogroup", { name: "Workspace" }).getByRole("radio", { name: /^Agents\b/ }).click();
    await expect(settingsTabs(page)).toHaveAccessibleName("Settings");
  });

  // AC-G-03 names the model pane: the provider form is a draft editor of its own, wired to the same
  // DraftStore. A reopened Settings tab starts on General; the mark says where the edit is.
  test("an unsaved provider form survives a pane switch and closing the Settings tab (AC-G-03)", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    const region = settingsRegion(page);
    const item = (name: RegExp) => region.locator(".settings-nav-item", { hasText: name });
    await item(/^Models/).click();
    await region.locator(".expand-row .expand-toggle").first().click();
    await region.getByRole("button", { name: "Edit", exact: true }).first().click();
    await region.getByLabel(/^Display name/).fill("Anthropic EU");
    await expect(item(/^Models/).getByRole("img", { name: "Unsaved changes" })).toBeVisible();

    await item(/^General/).click();
    await expect(region.locator(".provider-form")).toHaveCount(0);
    await item(/^Models/).click();
    await expect(region.getByLabel(/^Display name/)).toHaveValue("Anthropic EU");

    await page.keyboard.press("ControlOrMeta+w");
    await expect(settingsTabs(page)).toHaveCount(0);
    await page.keyboard.press("ControlOrMeta+,");
    await expect(settingsTabs(page)).toHaveAccessibleName("Settings, Unsaved changes");
    await item(/^Models/).click();
    await expect(region.getByLabel(/^Display name/)).toHaveValue("Anthropic EU");

    // Cancel is the form's Discard: the draft and every mark go.
    await region.locator(".provider-form .draft-bar").getByRole("button", { name: "Cancel" }).click();
    await expect(settingsTabs(page)).toHaveAccessibleName("Settings");
    await expect(region.getByRole("img", { name: "Unsaved changes" })).toHaveCount(0);
  });

  test("a form opened below the fold comes into view with its first field focused, clear of its save bar", async ({ page }) => {
    await open(page, "", 1180);
    await page.setViewportSize({ width: 1180, height: 640 });
    await openProviderPane(page);
    await settingsRegion(page).getByRole("button", { name: "Edit", exact: true }).first().click();
    const form = settingsRegion(page).locator(".provider-form");
    await expect(form.locator("input").first()).toBeFocused();
    await page.keyboard.press("Tab");
    await page.keyboard.type(" renamed");
    await expect(form.locator(".draft-bar")).toContainText("Unsaved changes");
    const geometry = await page.evaluate(() => {
      const scroll = document.querySelector<HTMLElement>(".settings-page .settings-scroll")!;
      const top = scroll.getBoundingClientRect().top + scroll.clientTop;
      const bar = document.querySelector<HTMLElement>(".provider-form .draft-bar")!.getBoundingClientRect();
      const field = (document.activeElement as HTMLElement).getBoundingClientRect();
      return { top, edge: top + scroll.clientHeight, barTop: bar.top, barBottom: bar.bottom, fieldTop: field.top, fieldBottom: field.bottom };
    });
    expect(geometry.fieldTop).toBeGreaterThanOrEqual(geometry.top);
    expect(geometry.fieldBottom).toBeLessThanOrEqual(geometry.barTop);
    expect(geometry.barBottom).toBeLessThanOrEqual(geometry.edge + 0.5);
  });

  test("a save bar stuck to the bottom meets the scroll area's visible edge, with nothing showing below it", async ({ page }) => {
    await open(page, "", 1180);
    await page.setViewportSize({ width: 1180, height: 640 });
    await openProviderPane(page);
    await settingsRegion(page).getByRole("button", { name: "Edit", exact: true }).first().click();
    await settingsRegion(page).locator(".provider-form input").nth(1).fill("DeepSeek renamed");
    // The form starts 120px down the scroll area, so it runs past the bottom and its bar sticks.
    const geometry = await page.evaluate(() => {
      const scroll = document.querySelector<HTMLElement>(".settings-page .settings-scroll")!;
      const form = document.querySelector<HTMLElement>(".provider-form")!;
      scroll.scrollTop += form.getBoundingClientRect().top - scroll.getBoundingClientRect().top - 120;
      const edge = scroll.getBoundingClientRect().top + scroll.clientTop + scroll.clientHeight;
      const bar = document.querySelector<HTMLElement>(".provider-form .draft-bar")!.getBoundingClientRect();
      return { edge, bar: bar.bottom, runsPast: form.getBoundingClientRect().bottom > edge };
    });
    expect(geometry.runsPast).toBe(true);
    expect(Math.abs(geometry.bar - geometry.edge), `bar bottom ${geometry.bar} vs edge ${geometry.edge}`).toBeLessThanOrEqual(1);
  });

  test("the Keyboard shortcuts pane lists ⌘W for Close tab", async ({ page }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+,");
    await settingsRegion(page).locator(".settings-nav-item", { hasText: /^(Keyboard shortcuts|快捷键)/ }).click();
    const row = settingsRegion(page).locator("tr").filter({ hasText: /^(Close tab|关闭标签页)/ });
    await expect(row).toContainText("⌘W");
  });

  for (const theme of ["light", "dark"] as const) {
    for (const width of [1440, 1180, 820, 560] as const) {
      test(`Settings tab at ${width}px in the ${theme} theme: no horizontal scroll, nav collapses at 560, screenshot`, async ({ page }) => {
        mkdirSync("/tmp/lc-redesign/shots", { recursive: true });
        await open(page, `theme=${theme}`, width);
        await page.keyboard.press("ControlOrMeta+,");
        await expect(settingsRegion(page)).toBeVisible();
        const metrics = await page.evaluate(() => {
          const scroll = document.querySelector<HTMLElement>(".settings-page .settings-scroll");
          const nav = document.querySelector<HTMLElement>(".settings-page .settings-nav");
          return {
            overflow: (scroll?.scrollWidth ?? 0) > (scroll?.clientWidth ?? 0),
            navWidth: nav?.getBoundingClientRect().width ?? 0,
          };
        });
        expect(metrics.overflow, `no horizontal scroll at ${width}`).toBe(false);
        if (width === 560) expect(metrics.navWidth, "nav collapses to icons").toBeLessThanOrEqual(64);
        await page.screenshot({ path: `/tmp/lc-redesign/shots/settings-tab-${theme}-${width}.png` });
      });
    }
  }
});
