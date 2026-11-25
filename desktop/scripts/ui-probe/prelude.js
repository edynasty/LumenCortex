// Helpers for probe steps. Injected once per page load; idempotent.
if (!window.probe) {
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const q = (sel) => document.querySelector(sel);
  const qa = (sel) => Array.from(document.querySelectorAll(sel));
  const rectOf = (el) => {
    const r = el.getBoundingClientRect();
    return { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) };
  };
  const resolveTarget = (target) => (typeof target === "string" ? q(target) : target);
  const centre = (el) => {
    const r = el.getBoundingClientRect();
    return { clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 };
  };
  const visibleEl = (target) => {
    const el = resolveTarget(target);
    if (!el) throw new Error(`no element for ${target}`);
    el.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) throw new Error(`element not visible: ${target}`);
    return el;
  };
  const mouse = (el, type, extra) => el.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, view: window, button: 0, ...centre(el), ...extra }));
  const wait = (fn, { timeout = 5000, interval = 50, label = "condition" } = {}) => new Promise((resolve, reject) => {
    const start = Date.now();
    const tick = async () => {
      let value = null;
      try { value = await fn(); } catch (_) { value = null; }
      if (value) return resolve(value);
      if (Date.now() - start > timeout) return reject(new Error(`timed out waiting for ${label}`));
      setTimeout(tick, interval);
    };
    tick();
  });
  const setValue = (el, value) => {
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value").set.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  };
  const KEY_CODES = { Tab: "Tab", Enter: "Enter", Escape: "Escape", Backspace: "Backspace", Delete: "Delete", Space: "Space",
    ArrowLeft: "ArrowLeft", ArrowRight: "ArrowRight", ArrowUp: "ArrowUp", ArrowDown: "ArrowDown", Home: "Home", End: "End",
    Backquote: "Backquote", BracketLeft: "BracketLeft", BracketRight: "BracketRight", Comma: "Comma", Period: "Period" };
  const DIGITS = { "1": "Digit1", "2": "Digit2", "3": "Digit3", "4": "Digit4", "5": "Digit5", "6": "Digit6", "7": "Digit7", "8": "Digit8", "9": "Digit9", "0": "Digit0" };
  const keyFields = (name) => {
    if (name.length === 1 && /[a-z]/i.test(name)) return { key: name.toLowerCase(), code: `Key${name.toUpperCase()}` };
    if (DIGITS[name]) return { key: name, code: DIGITS[name] };
    if (name === "`" || name === "Backquote") return { key: "`", code: "Backquote" };
    if (name === "BracketLeft") return { key: "[", code: "BracketLeft" };
    if (name === "BracketRight") return { key: "]", code: "BracketRight" };
    if (name === "Comma") return { key: ",", code: "Comma" };
    if (name === "Space") return { key: " ", code: "Space" };
    if (KEY_CODES[name]) return { key: name === "Space" ? " " : name, code: KEY_CODES[name] };
    if (/^F\d+$/.test(name)) return { key: name, code: name };
    return { key: name, code: name };
  };
  const MODIFIER_KEYS = { Meta: "Meta", Control: "Control", Alt: "Alt", Shift: "Shift" };
  // key("Meta+w"), key("Control+Tab"), key("Shift+Meta+t"), key("Alt+Meta+ArrowRight"), key("Meta+BracketLeft").
  const key = (chord, target) => {
    const parts = chord.split("+");
    const name = parts.pop();
    const mods = new Set(parts);
    const init = {
      key: keyFields(name).key, code: keyFields(name).code,
      metaKey: mods.has("Meta") || mods.has("Cmd"), ctrlKey: mods.has("Control") || mods.has("Ctrl"),
      altKey: mods.has("Alt"), shiftKey: mods.has("Shift"), bubbles: true, cancelable: true, composed: true,
    };
    const el = resolveTarget(target) || document.activeElement || document.body;
    const down = new KeyboardEvent("keydown", init);
    el.dispatchEvent(down);
    el.dispatchEvent(new KeyboardEvent("keyup", init));
    return down.defaultPrevented;
  };
  const keyUp = (name) => {
    const fields = keyFields(MODIFIER_KEYS[name] ?? name);
    (document.activeElement || document.body).dispatchEvent(new KeyboardEvent("keyup", { key: MODIFIER_KEYS[name] ?? fields.key, code: `${name}Left`, bubbles: true, composed: true }));
  };
  window.probe = {
    q, qa, sleep, wait, key, keyUp,
    text: (sel) => { const el = q(sel); return el ? el.textContent.trim() : null; },
    exists: (sel) => Boolean(q(sel)),
    rect: (sel) => { const el = q(sel); return el ? rectOf(el) : null; },
    click: (target) => { const el = visibleEl(target); mouse(el, "pointerdown"); mouse(el, "mousedown"); mouse(el, "pointerup"); mouse(el, "mouseup"); mouse(el, "click"); return true; },
    rightClick: (target) => { const el = visibleEl(target); mouse(el, "contextmenu", { button: 2 }); return true; },
    type: (target, value) => { const el = visibleEl(target); el.focus(); setValue(el, value); return true; },
    tabs: () => qa('[role="tab"]').map((el) => ({
      id: el.id, title: el.getAttribute("aria-label"), selected: el.getAttribute("aria-selected") === "true", pinned: el.classList.contains("is-pinned"),
    })),
    ls: (prefix) => Object.keys(localStorage).filter((k) => k.startsWith(prefix)),
    menu: (name) => window.go.main.App.ProbeMenuCommand(name),
    resize: async (width, height) => {
      await window.go.main.App.ProbeWindow(width, height);
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      return true;
    },
    // Rendering gate: a hidden or occluded window does not run frames, so screenshots would be empty.
    rendered: async () => {
      const visibility = document.visibilityState;
      const raf = await new Promise((resolve) => {
        let fired = false;
        requestAnimationFrame(() => { fired = true; resolve(true); });
        setTimeout(() => resolve(fired), 1000);
      });
      return { visibility, raf };
    },
    // Waits for motion to finish, so a screenshot shows the settled page.
    settle: async () => {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const start = Date.now();
      while (Date.now() - start < 1000 && document.getAnimations().some((a) => a.playState === "running")) {
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      return true;
    },
    api: window.go?.main?.App,
    theme: () => document.documentElement.dataset.theme,
    lang: () => document.documentElement.lang,
    // The title row (docs/desktop-2.0/DESIGN_SYSTEM.md §3): its height, how far any control's centre is
    // from the row's centre, the control heights, and the longest run of window-draggable pixels on the
    // centre line right of the tab strip (with the IDE in front, which has no tabs there: right of the
    // lead), with the client point in its middle. The workspace switch is one control, its 28px groove;
    // the 24px segments inside it count for the centre line only.
    titleRow: () => {
      const row = q(".lc-window > .toolbar");
      const box = row.getBoundingClientRect();
      const y = box.top + box.height / 2;
      const visible = (selector) => Array.from(row.querySelectorAll(selector)).map((el) => el.getBoundingClientRect()).filter((r) => r.width > 0 && r.height > 0);
      const controls = visible("button:not([role='radio']), [role='tab'], [role='radiogroup']");
      const centred = [...controls, ...visible("[role='radio']")];
      const strip = (row.querySelector(".tabstrip") ?? row.querySelector(".toolbar-lead")).getBoundingClientRect();
      let best = { length: 0, start: 0 };
      let run = 0;
      for (let x = Math.ceil(strip.right); x < box.right; x += 1) {
        const target = document.elementFromPoint(x, y);
        run = target instanceof HTMLElement && getComputedStyle(target).getPropertyValue("--wails-draggable").trim() === "drag" ? run + 1 : 0;
        if (run > best.length) best = { length: run, start: x - run + 1 };
      }
      return {
        height: box.height,
        maxCentreOffset: Math.max(...centred.map((r) => Math.abs(r.top + r.height / 2 - y))),
        controlHeights: [...new Set(controls.map((r) => r.height))],
        drag: { length: best.length, x: best.start + best.length / 2, y },
      };
    },
  };
}
"prelude-ready";
