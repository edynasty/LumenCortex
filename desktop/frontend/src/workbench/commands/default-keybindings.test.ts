import { describe, expect, it } from "vitest";
import { DEFAULT_KEYBINDINGS, keysFor } from "./default-keybindings";
import { evalWhen, normalizeChord } from "./keymap";

describe("DEFAULT_KEYBINDINGS", () => {
  it("stores every key already normalised", () => {
    for (const binding of DEFAULT_KEYBINDINGS) {
      expect(normalizeChord(binding.key), binding.key).toBe(binding.key);
    }
  });

  it("has no two rows with the same key and when", () => {
    const seen = new Set<string>();
    for (const binding of DEFAULT_KEYBINDINGS) {
      const identity = `${binding.key}|${binding.when ?? ""}`;
      expect(seen.has(identity), identity).toBe(false);
      seen.add(identity);
    }
  });

  it("only uses when expressions that parse", () => {
    // A malformed expression is always false, so a parsed one must be satisfiable for some
    // assignment of its identifiers; this checks that without exporting a parser.
    for (const binding of DEFAULT_KEYBINDINGS) {
      if (binding.when === undefined) continue;
      const names = [...new Set(binding.when.match(/[A-Za-z][A-Za-z0-9_.]*/g) ?? [])];
      let satisfiable = false;
      for (let bits = 0; bits < 2 ** names.length && !satisfiable; bits++) {
        const context = Object.fromEntries(names.map((name, i) => [name, Boolean(bits & (1 << i))]));
        satisfiable = evalWhen(binding.when, context);
      }
      expect(satisfiable, binding.when).toBe(true);
    }
  });

  it("marks exactly the menu-owned chords as native", () => {
    const native = DEFAULT_KEYBINDINGS.filter((binding) => binding.native).map((binding) => binding.key).sort();
    expect(native).toEqual(["ctrl+cmd+1", "ctrl+cmd+2", "mod+,", "mod+b", "mod+j", "mod+k", "mod+n", "mod+p", "mod+t", "mod+w", "shift+mod+t"].sort());
  });
});

describe("keysFor", () => {
  it("returns the chords bound to a command in table order", () => {
    expect(keysFor("workbench.palette.commands")).toEqual(["mod+k", "shift+mod+p"]);
    expect(keysFor("workbench.tab.goTo.8")).toEqual(["mod+8"]);
    expect(keysFor("workbench.view.togglePanel")).toEqual(["mod+j"]);
    expect(keysFor("workbench.view.toggleTerminal")).toEqual(["ctrl+`"]);
  });

  it("returns nothing for menu-only commands", () => {
    expect(keysFor("workbench.tab.closeAll")).toEqual([]);
    expect(keysFor("workbench.tab.pin")).toEqual([]);
  });
});
