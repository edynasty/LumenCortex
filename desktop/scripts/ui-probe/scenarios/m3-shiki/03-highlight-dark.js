// @screenshot shiki-dark
// @timeout 60000
// Every code block of the thread (the reply, and the delivery card that repeats it) highlighted, and every token colour's contrast on the code surface.
const check = async (theme) => {
  const blocks = () => probe.qa(".thread-code-block code");
  await probe.wait(() => blocks().length >= 5, { timeout: 15000, label: "five code blocks" });
  await probe.wait(() => blocks().every((code) => code.dataset.highlighted === "true"), { timeout: 15000, label: "every block highlighted" }).catch(() => undefined);
  await probe.settle();
  const rgb = (value) => {
    const m = value.match(/rgba?\(([^)]+)\)/);
    if (!m) return null;
    const [r, g, b, a = 1] = m[1].split(/[ ,/]+/).filter(Boolean).map(Number);
    return { r, g, b, a };
  };
  const surface = (el) => {
    for (let node = el; node; node = node.parentElement) {
      const c = rgb(getComputedStyle(node).backgroundColor);
      if (c && c.a === 1) return c;
    }
    return null;
  };
  const lum = ({ r, g, b }) => {
    const ch = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
    return 0.2126 * ch(r) + 0.7152 * ch(g) + 0.0722 * ch(b);
  };
  const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };
  const result = blocks().map((code) => {
    const bg = surface(code.closest("pre"));
    const spans = [...code.querySelectorAll(".hl.has-color")];
    const colours = new Map();
    for (const span of spans) {
      const fg = rgb(getComputedStyle(span).color);
      if (fg && bg) colours.set(getComputedStyle(span).color, ratio(fg, bg));
    }
    const min = colours.size ? Math.min(...colours.values()) : null;
    const where = code.closest("[hidden], [inert], [aria-hidden='true']");
    return { visible: code.getClientRects().length > 0 && !where, container: where ? where.className || where.tagName : "", language: code.dataset.language, highlighted: code.dataset.highlighted === "true", colouredTokens: spans.length, colours: colours.size, minContrast: min && Math.round(min * 100) / 100 };
  });
  return {
    theme: probe.theme(),
    blocks: result,
    pass: probe.theme() === theme && result.length >= 5 && result.every((b) => b.visible && b.highlighted && b.colours >= 1 && b.minContrast >= 4.5),
  };
};
const api = probe.api;
const goal = "[code] Show the change";
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", goal);
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal === goal), { timeout: 10000, label: "session" });
await probe.wait(async () => (await api.GetSession(session.id)).status === "completed", { timeout: 30000, label: "run completed" });
return await check("dark");
