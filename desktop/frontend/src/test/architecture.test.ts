import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

function walk(dir: string, pattern = /\.(ts|tsx)$/): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) return walk(full, pattern);
    return pattern.test(entry.name) ? [full] : [];
  });
}

describe("frontend architecture", () => {
  it("keeps direct Wails globals inside the typed bridge", () => {
    const src = path.resolve(process.cwd(), "src");
    const offenders = walk(src)
      .filter((file) => !file.endsWith(path.join("lib", "bridge.ts")))
      .filter((file) => !file.endsWith(".test.ts") && !file.endsWith(".test.tsx"))
      .filter((file) => {
        const content = fs.readFileSync(file, "utf8");
        return content.includes("window.go") || content.includes("window.runtime");
      });
    expect(offenders).toEqual([]);
  });

  it("keeps application copy out of App.tsx", () => {
    const app = fs.readFileSync(path.resolve(process.cwd(), "src", "App.tsx"), "utf8");
    expect(app).not.toContain("const copy =");
  });

  it("keeps production React components within the split threshold", () => {
    const src = path.resolve(process.cwd(), "src");
    const offenders = walk(src)
      .filter((file) => file.endsWith(".tsx"))
      .filter((file) => !file.endsWith(".test.tsx"))
      .map((file) => ({
        file: path.relative(src, file),
        lines: fs.readFileSync(file, "utf8").split("\n").length,
      }))
      .filter((entry) => entry.lines > 350);

    expect(offenders).toEqual([]);
  });

  // An undefined custom property or keyframe fails silently: the declaration falls back to
  // its initial value (no color, no animation) and nothing reports it.
  it("references only custom properties and keyframes the stylesheets define", () => {
    const src = path.resolve(process.cwd(), "src");
    const css = walk(src, /\.css$/).map((file) => ({ file: path.relative(src, file), text: fs.readFileSync(file, "utf8") }));
    const tsx = walk(src).filter((file) => !/\.test\.tsx?$/.test(file)).map((file) => ({ file: path.relative(src, file), text: fs.readFileSync(file, "utf8") }));
    const all = [...css, ...tsx];
    // Custom properties may also be set inline from TSX (`"--x": v`, `["--x" as string]: v`, `setProperty("--x", v)`).
    const defined = new Set(all.flatMap(({ text }) => [...text.matchAll(/["'\s{;(\[](--[\w-]+)["']?(?:\s+as\s+\w+)?\]?\s*[:,]/g)].map((m) => m[1])));
    const keyframes = new Set(css.flatMap(({ text }) => [...text.matchAll(/@keyframes\s+([\w-]+)/g)].map((m) => m[1])));
    const offenders = all.flatMap(({ file, text }) => [
      // A var() with a fallback is an explicit optional hook, not a missing definition.
      ...[...text.matchAll(/var\((--[\w-]+)\s*\)/g)].map((m) => m[1]).filter((name) => !defined.has(name)).map((name) => `${file}: ${name}`),
      ...[...text.matchAll(/animation(?:-name)?\s*:\s*([^;}]+)/g)]
        .flatMap((m) => m[1].split(","))
        .map((part) => part.trim().split(/\s+/).find((word) => /^[a-z][\w-]*$/i.test(word) && !/^(none|infinite|alternate|reverse|forwards|backwards|both|linear|ease(-in|-out|-in-out)?|step-(start|end)|normal|paused|running|var|calc|cubic-bezier|inherit|initial)$/.test(word)))
        .filter((name): name is string => Boolean(name) && !keyframes.has(name!))
        .map((name) => `${file}: @keyframes ${name}`),
    ]);
    expect([...new Set(offenders)]).toEqual([]);
  });

  // Radii come from the scale in tokens.css (docs/desktop-2.0/DESIGN_SYSTEM.md §4). Geometry that is
  // not a rounded corner stays literal: 0, a circle (50%), inherit, and hairline markers up to 2px.
  it("rounds corners only with radius tokens", () => {
    const src = path.resolve(process.cwd(), "src");
    const allowed = /^(var\(--r-[\w-]+\)|0|50%|inherit|[0-2]px)$/;
    const offenders = walk(src, /\.css$/)
      .filter((file) => !file.endsWith(path.join("styles", "tokens.css")))
      .flatMap((file) => [...fs.readFileSync(file, "utf8").matchAll(/border(?:-[a-z]+)*-radius\s*:\s*([^;}]+)/g)]
        .filter((m) => !m[1].trim().split(/\s+/).every((part) => allowed.test(part)))
        .map((m) => `${path.relative(src, file)}: ${m[0].trim()}`));
    expect(offenders).toEqual([]);
  });

  // Motion (docs/desktop-2.0/LC_DESKTOP_MOTION_SPEC.md §2, §5; acceptance AC-M-01). Every duration is one
  // of the duration tokens and every curve one of the four, named: a transition that leaves the curve out
  // gets the browser's `ease`, a curve nobody chose. Entrances ease out and exits ease in. Layout
  // properties transition only where the spec lists them, because each frame of one lays the page out.
  // The same rules hold for the longhands `transition-property`, `transition-delay` and `animation-name`:
  // they are what the shorthand expands to, so a size transition or a sixth time value could hide there.
  const motionProblems = (file: string, text: string) => {
    const DURATIONS = /^var\(--dur-(instant|fast|base|panel|page|glide|reveal)\)$/;
    const EASINGS = /^var\(--ease-(standard|out|in|spring)\)$/;
    const INSTANT = /^(0m?s|1ms)$/;
    const TIME = /^(var\(--dur-[\w-]+\)|-?[\d.]+m?s)$/;
    const CURVE = /^(var\(--ease-[\w-]+\)|linear|ease(-in|-out|-in-out)?|step-(start|end)|cubic-bezier\(.*\)|steps\(.*\))$/;
    // Keyframes outside the tokens, each with the decision that set it.
    const OWN_TIMING: Record<string, string> = {
      "lumen-turn": "1.2s linear: the running ring is a loop, not a transition (LC-D10)",
      "settings-located": "1.2s ease-in: the located setting holds, then fades (module-1-shell DESIGN §7.9)",
      "breathe": "1.6s: live text breathes while a run works; a loop, not a transition (LC-D22)",
    };
    const ENTER = new Set(["fade-in", "rise-in", "pop-in", "pop-in-up", "sheet-in", "toast-in", "drawer-start", "drawer-end", "inspectorEnter", "draft-bar-in", "mode-pulse-arrive", "text-in", "mark-in"]);
    const EXIT = new Set(["fade-out", "sheet-out", "toast-out", "drawer-start-out", "drawer-end-out", "pop-out"]);
    const LAYOUT = /^(all|width|height|(min|max)-(width|height)|top|right|bottom|left|inset|margin(-[a-z-]+)?|padding(-[a-z-]+)?|flex(-basis)?|gap|grid-template-[a-z]+)$/;
    // [file, selector, property]: the size transitions the spec allows (§5).
    const LAYOUT_ALLOWED = [
      ["workbench/mode/mode-switch.css", ".mode-switch.is-ready .mode-switch-thumb", "width"],
      ["workbench/tabs/tabs.css", ".tabstrip-list.is-unlocking", "width"],
      ["workbench/tabs/tabs.css", ".tabstrip-list.is-unlocking .tab", "width"],
      ["components/inspector/inspector.css", ".memory-meter span", "width"],
      // The fold moves what is below it; the marks are out of the flow and contain their own layout.
      ["components/primitives/motion.css", ".fold", "grid-template-rows"],
      ["components/primitives/motion.css", ".glide-fill", "width"],
      ["components/primitives/motion.css", ".glide-fill", "height"],
      ["components/primitives/motion.css", ".glide-mark", "width"],
      ["components/primitives/motion.css", ".glide-mark", "height"],
      ["components/primitives/motion.css", ".segmented-thumb", "width"],
    ];
    const splitTop = (value: string, separator: RegExp) => {
      const parts: string[] = [];
      let depth = 0;
      let current = "";
      for (const char of value) {
        if (char === "(") depth += 1;
        if (char === ")") depth -= 1;
        if (depth === 0 && separator.test(char)) { parts.push(current); current = ""; } else current += char;
      }
      parts.push(current);
      return parts.map((part) => part.trim()).filter(Boolean);
    };
    const text2 = text.replace(/\/\*[\s\S]*?\*\//g, "");
    return [...text2.matchAll(/([^{}]*)\{([^{}]*)\}/g)].flatMap(([, rawSelector, body]) => {
      const selector = rawSelector.trim().replace(/\s+/g, " ");
      return body.split(";").flatMap((declaration) => {
        // The shorthand, and the longhands it expands to: duration, curve, property, name and delay.
        const match = declaration.match(/^\s*(transition|animation)(-duration|-timing-function|-property|-name|-delay)?\s*:\s*([\s\S]+)$/);
        if (!match) return [];
        const [, kind, longhand, rawValue] = match;
        const value = rawValue.replace(/!important/, "").trim();
        const where = `${file} ${selector} { ${kind}${longhand ?? ""}: ${value} }`;
        if (value === "none") return [];
        const names = longhand === "-property" || longhand === "-name";
        return splitTop(value, /,/).flatMap((layer) => {
          const words = splitTop(layer, /\s/);
          const times = longhand === "-timing-function" || names ? [] : words.filter((word) => TIME.test(word));
          const curves = longhand === "-duration" || names ? [] : words.filter((word) => CURVE.test(word));
          const subject = longhand ? undefined : words.find((word) => !TIME.test(word) && !CURVE.test(word)
            && !/^(infinite|forwards|backwards|both|alternate|reverse|normal|\d+)$/.test(word)) ?? (kind === "transition" ? "all" : undefined);
          const own = kind === "animation" && subject ? OWN_TIMING[subject] : undefined;
          const problems: string[] = [];
          // Every time value, not only the first: a delay is a duration too (spec §2 allows the five tokens).
          if (!own) {
            times.forEach((time, index) => {
              if (INSTANT.test(time) || DURATIONS.test(time)) return;
              problems.push(longhand === "-delay" ? `delay ${time} is not a token`
                : index === 0 ? `duration ${time} is not a token` : `time value ${time} is not a token`);
            });
          }
          const duration = times[0];
          const moves = duration !== undefined && !INSTANT.test(duration);
          if (moves && !longhand && !own) {
            if (curves.length === 0) problems.push("no curve named (falls back to ease)");
            else if (!EASINGS.test(curves[0])) problems.push(`curve ${curves[0]} is not a token`);
            else if (kind === "animation" && subject && ENTER.has(subject) && curves[0] !== "var(--ease-out)") problems.push(`entrance ${subject} must ease out`);
            else if (kind === "animation" && subject && EXIT.has(subject) && curves[0] !== "var(--ease-in)") problems.push(`exit ${subject} must ease in`);
          }
          if (longhand === "-timing-function" && !curves.every((curve) => EASINGS.test(curve))) problems.push("curve is not a token");
          // A size property may not be animated by the shorthand or by `transition-property` alike, and one
          // written as a longhand is assumed to move: its duration is in another declaration.
          const sized = kind !== "transition" ? [] : (longhand === "-property" ? words : subject ? [subject] : [])
            .filter((property) => LAYOUT.test(property) && !LAYOUT_ALLOWED.some(([f, s, p]) => f === file && s === selector && p === property));
          if ((longhand === "-property" || (moves && !longhand)) && sized.length > 0) problems.push(`transitions layout property ${sized.join(", ")}`);
          return problems.map((problem) => `${where}: ${problem}`);
        });
      });
    });
  };

  it("moves only with the motion tokens, the right curve for the role, and the listed layout transitions", () => {
    const src = path.resolve(process.cwd(), "src");
    const offenders = walk(src, /\.css$/)
      .filter((full) => !full.includes(`${path.sep}design-lab${path.sep}`))
      .flatMap((full) => motionProblems(path.relative(src, full).split(path.sep).join("/"), fs.readFileSync(full, "utf8")));
    expect(offenders).toEqual([]);
  });

  // The same motion, written as the longhand the shorthand expands to, must be caught: a guard that reads
  // only the shorthand lets a size transition, or a sixth time value, in through it (S5 review).
  it("catches a size transition and a time value after the first, written as longhands", () => {
    expect(motionProblems("test/forms.css", [
      ".a { transition-property: width; transition-duration: var(--dur-panel); }",
      ".b { transition-delay: 400ms; }",
      ".c { animation: fade-in var(--dur-base) var(--ease-out) 300ms; }",
    ].join("\n"))).toEqual([
      "test/forms.css .a { transition-property: width }: transitions layout property width",
      "test/forms.css .b { transition-delay: 400ms }: delay 400ms is not a token",
      "test/forms.css .c { animation: fade-in var(--dur-base) var(--ease-out) 300ms }: time value 300ms is not a token",
    ]);
  });

  it("keeps the workbench free of the bridge, the app and UI components beyond primitives", () => {
    const src = path.resolve(process.cwd(), "src");
    const offenders = walk(path.join(src, "workbench"))
      .filter((file) => !/\.test\.tsx?$/.test(file))
      .flatMap((file) => {
        const specifiers = [...fs.readFileSync(file, "utf8").matchAll(/(?:from|import)\s*\(?\s*["']([^"']+)["']/g)].map((m) => m[1]);
        const inUI = (spec: string) => spec.includes("/components/") || spec.startsWith("../../components");
        return specifiers
          .filter((spec) => spec.includes("lib/bridge") || spec.includes("/app/") || spec.startsWith("../../app")
            || (inUI(spec) && !spec.includes("components/primitives/")))
          .map((spec) => `${path.relative(src, file)}: ${spec}`);
      });
    expect(offenders).toEqual([]);
  });
});
