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
  // Percentiles of frame intervals ({ at, gap } in ms, in order). `long`: each interval over 20 ms and
  // when it ended, in ms after the action started; `intervals` keeps them all for probe.pooled.
  const frameStats = (intervals) => {
    const gaps = intervals.map((frame) => frame.gap).sort((a, b) => a - b);
    const at = (p) => (gaps.length ? gaps[Math.min(gaps.length - 1, Math.ceil(p * gaps.length) - 1)] : null);
    return { frames: gaps.length, p50: at(0.5), p95: at(0.95), max: at(1), over20: gaps.filter((g) => g > 20).length,
      long: intervals.filter((frame) => frame.gap > 20), intervals };
  };
  window.probe = {
    q, qa, sleep, wait, key, keyUp,
    // Frame intervals around an action (motion spec §5, AC-M-04): requestAnimationFrame timestamps from
    // the frame before the action until `ms` after it, each as { at, gap }: when the interval ended, in
    // ms after the action started, and how long it was. `applied`: when the action had changed the
    // state. `animations` lists what was running one frame in (keyframes by name, transitions by
    // property), so a measurement over a transition that never started cannot pass for a smooth one.
    frames: async (action, ms = 450) => {
      const stamps = [];
      let on = true;
      const tick = (t) => { stamps.push(t); if (on) requestAnimationFrame(tick); };
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      await new Promise((resolve) => requestAnimationFrame((t) => { stamps.push(t); requestAnimationFrame(tick); resolve(); }));
      const started = performance.now();
      await action();
      const applied = Math.round(performance.now() - started);
      await new Promise((resolve) => requestAnimationFrame(resolve));
      const animations = [...new Set(document.getAnimations().map((a) => a.animationName || a.transitionProperty).filter(Boolean))];
      await sleep(ms);
      on = false;
      const ordered = stamps.slice(1).map((t, i) => ({ at: Math.round(t - started), gap: Math.round((t - stamps[i]) * 10) / 10 }));
      return { ...frameStats(ordered), applied, animations };
    },
    // Several runs of one transition, pooled (a 95th percentile over one run's ~30 intervals moves with a
    // single late frame), and split the way a person sees them:
    // - `response`: from the command to the end of the first frame drawn after the state changed, the
    //   longest over the runs. That frame carries the change itself (React's commit, style and layout
    //   for the new state, a new layer for what starts to fade), so it is held to its own bound.
    // - `moving`: the intervals after it while the transition runs (`duration` ms from the change, plus
    //   one frame), where a late frame is a visible stutter.
    // - `all`: every interval of the measurement window, as recorded.
    motion: (runs, duration) => {
      const split = runs.map((run) => {
        const after = run.intervals.filter((frame) => frame.at >= run.applied);
        const first = after[1] ?? after[0];
        return { response: first ? first.at : null, moving: after.slice(2).filter((frame) => frame.at <= run.applied + duration + 17) };
      });
      const { intervals: _all, ...all } = frameStats(runs.flatMap((run) => run.intervals));
      const { intervals: _moving, ...moving } = frameStats(split.flatMap((s) => s.moving));
      return { runs: runs.length, response: Math.max(...split.map((s) => s.response ?? Infinity)), moving, all };
    },
    text: (sel) => { const el = q(sel); return el ? el.textContent.trim() : null; },
    exists: (sel) => Boolean(q(sel)),
    rect: (sel) => { const el = q(sel); return el ? rectOf(el) : null; },
    click: (target) => { const el = visibleEl(target); mouse(el, "pointerdown"); mouse(el, "mousedown"); mouse(el, "pointerup"); mouse(el, "mouseup"); mouse(el, "click"); return true; },
    rightClick: (target) => { const el = visibleEl(target); mouse(el, "contextmenu", { button: 2 }); return true; },
    type: (target, value) => { const el = visibleEl(target); el.focus(); setValue(el, value); return true; },
    tabs: () => qa('.tabstrip [role="tab"]').map((el) => ({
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
