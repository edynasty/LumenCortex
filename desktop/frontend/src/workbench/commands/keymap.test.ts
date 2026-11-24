import { describe, expect, it } from "vitest";
import {
  chordLabel,
  chordMatches,
  eventChord,
  evalWhen,
  normalizeChord,
  resolveKeybinding,
  type Keybinding,
} from "./keymap";

type Event = Parameters<typeof eventChord>[0];

function ev(key: string, init: Partial<Event> = {}): Event {
  return { key, code: "", metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...init };
}

describe("normalizeChord", () => {
  it("lower-cases, reorders modifiers and accepts aliases", () => {
    expect(normalizeChord("Mod+K")).toBe("mod+k");
    expect(normalizeChord("command+shift+t")).toBe("shift+cmd+t");
    expect(normalizeChord("control+option+K")).toBe("ctrl+alt+k");
    expect(normalizeChord(" cmd + return ")).toBe("cmd+enter");
    expect(normalizeChord("cmd+esc")).toBe("cmd+escape");
    expect(normalizeChord("alt+cmd+arrowleft")).toBe("alt+cmd+left");
    expect(normalizeChord("ctrl+backquote")).toBe("ctrl+`");
  });

  it("keeps punctuation keys and already normalised chords", () => {
    expect(normalizeChord("mod+,")).toBe("mod+,");
    expect(normalizeChord("mod+[")).toBe("mod+[");
    expect(normalizeChord("shift+mod+t")).toBe("shift+mod+t");
  });
});

describe("eventChord", () => {
  it("reads plain and shifted letters from the layout key", () => {
    expect(eventChord(ev("k", { code: "KeyK", metaKey: true }))).toBe("cmd+k");
    expect(eventChord(ev("T", { code: "KeyT", metaKey: true, shiftKey: true }))).toBe("shift+cmd+t");
  });

  it("uses the physical code when Option changes the key", () => {
    expect(eventChord(ev("¡", { code: "Digit1", metaKey: true, altKey: true }))).toBe("alt+cmd+1");
  });

  it("uses the physical code for shifted punctuation", () => {
    expect(eventChord(ev("{", { code: "BracketLeft", metaKey: true, shiftKey: true }))).toBe("shift+cmd+[");
  });

  it("maps arrows, backquote, space and function keys", () => {
    expect(eventChord(ev("ArrowRight", { code: "ArrowRight", metaKey: true, altKey: true }))).toBe("alt+cmd+right");
    expect(eventChord(ev("`", { code: "Backquote", ctrlKey: true }))).toBe("ctrl+`");
    expect(eventChord(ev(" ", { code: "Space" }))).toBe("space");
    expect(eventChord(ev("F6", { code: "F6" }))).toBe("f6");
  });

  it("returns null for IME composition, bare modifiers and unknown keys", () => {
    expect(eventChord(ev("k", { code: "KeyK", metaKey: true, isComposing: true }))).toBeNull();
    expect(eventChord(ev("Process", { code: "KeyK", keyCode: 229 }))).toBeNull();
    expect(eventChord(ev("Shift", { code: "ShiftLeft", shiftKey: true }))).toBeNull();
    expect(eventChord(ev("Meta", { code: "MetaLeft", metaKey: true }))).toBeNull();
    expect(eventChord(ev("Dead", { code: "" }))).toBeNull();
  });
});

describe("chordMatches", () => {
  it("matches mod against Command or Control, but not both", () => {
    expect(chordMatches("mod+k", "cmd+k")).toBe(true);
    expect(chordMatches("mod+k", "ctrl+k")).toBe(true);
    expect(chordMatches("mod+k", "cmd+ctrl+k")).toBe(false);
    expect(chordMatches("mod+k", "alt+k")).toBe(false);
  });

  it("matches an explicit ctrl or cmd only exactly", () => {
    expect(chordMatches("ctrl+tab", "ctrl+tab")).toBe(true);
    expect(chordMatches("ctrl+tab", "cmd+tab")).toBe(false);
    expect(chordMatches("cmd+k", "ctrl+k")).toBe(false);
  });

  it("requires the same key and extra modifiers", () => {
    expect(chordMatches("mod+k", "cmd+shift+k")).toBe(false);
    expect(chordMatches("shift+mod+t", "shift+cmd+t")).toBe(true);
  });
});

describe("evalWhen", () => {
  const context = { hasProject: true, inputFocus: false, mode: "dark", empty: "" };

  it("treats undefined and blank expressions as true", () => {
    expect(evalWhen(undefined, {})).toBe(true);
    expect(evalWhen("  ", {})).toBe(true);
  });

  it("evaluates identifiers, negation, && and ||", () => {
    expect(evalWhen("hasProject", context)).toBe(true);
    expect(evalWhen("!hasProject", context)).toBe(false);
    expect(evalWhen("hasProject && !inputFocus", context)).toBe(true);
    expect(evalWhen("hasProject && inputFocus", context)).toBe(false);
    expect(evalWhen("inputFocus || hasProject", context)).toBe(true);
    expect(evalWhen("inputFocus || !hasProject", context)).toBe(false);
  });

  it("gives && higher precedence than ||", () => {
    expect(evalWhen("a || b && c", { a: true, b: false, c: false })).toBe(true);
    expect(evalWhen("a || b && c", { a: false, b: true, c: false })).toBe(false);
  });

  it("compares values with == and !=, with quoted or bare words", () => {
    expect(evalWhen("mode == dark", context)).toBe(true);
    expect(evalWhen('mode == "dark"', context)).toBe(true);
    expect(evalWhen("mode != light", context)).toBe(true);
    expect(evalWhen("mode == light", context)).toBe(false);
    expect(evalWhen("hasProject == true", context)).toBe(true);
  });

  it("treats missing and empty values as false, with empty comparing equal to the missing value", () => {
    expect(evalWhen("missing", context)).toBe(false);
    expect(evalWhen("!missing", context)).toBe(true);
    expect(evalWhen("missing == ''", context)).toBe(true);
    expect(evalWhen("empty", context)).toBe(false);
  });

  it("evaluates malformed expressions to false without throwing", () => {
    for (const expr of [
      "hasProject &&",
      "&& hasProject",
      "hasProject ==",
      "hasProject = x",
      "(hasProject)",
      "1abc",
      "hasProject inputFocus",
      "'unclosed",
    ]) {
      expect(evalWhen(expr, context), expr).toBe(false);
    }
  });
});

describe("resolveKeybinding", () => {
  it("prefers a binding with a when clause over one without", () => {
    const bindings: Keybinding[] = [
      { key: "mod+t", command: "plain" },
      { key: "mod+t", command: "conditional", when: "hasProject" },
    ];
    expect(resolveKeybinding(bindings, "cmd+t", { hasProject: true })?.command).toBe("conditional");
    expect(resolveKeybinding(bindings, "cmd+t", { hasProject: false })?.command).toBe("plain");
  });

  it("lets a later binding win among equals", () => {
    const bindings: Keybinding[] = [
      { key: "mod+t", command: "first" },
      { key: "mod+t", command: "second" },
    ];
    expect(resolveKeybinding(bindings, "cmd+t", {})?.command).toBe("second");
  });

  it("filters to terminal-capable bindings while a terminal has focus", () => {
    const bindings: Keybinding[] = [{ key: "mod+k", command: "palette" }];
    expect(resolveKeybinding(bindings, "cmd+k", { terminalFocus: true })).toBeUndefined();
    expect(resolveKeybinding(bindings, "cmd+k", { terminalFocus: false })?.command).toBe("palette");
    const inTerminal: Keybinding[] = [{ key: "mod+k", command: "palette", inTerminal: true }];
    expect(resolveKeybinding(inTerminal, "cmd+k", { terminalFocus: true })?.command).toBe("palette");
  });

  it("returns undefined when nothing matches", () => {
    expect(resolveKeybinding([{ key: "mod+k", command: "x" }], "cmd+j", {})).toBeUndefined();
  });
});

describe("chordLabel", () => {
  it("renders modifiers as symbols in ⌃⌥⇧⌘ order and keys as glyphs", () => {
    expect(chordLabel("shift+mod+t")).toBe("⇧⌘T");
    expect(chordLabel("ctrl+tab")).toBe("⌃⇥");
    expect(chordLabel("ctrl+`")).toBe("⌃`");
    expect(chordLabel("alt+cmd+right")).toBe("⌥⌘→");
    expect(chordLabel("mod+,")).toBe("⌘,");
    expect(chordLabel("f6")).toBe("F6");
    expect(chordLabel("mod+enter")).toBe("⌘↩");
    expect(chordLabel("cmd+escape")).toBe("⌘Esc");
  });
});
