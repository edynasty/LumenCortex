// The regular-expression features Shiki's precompiled grammars rely on, in this WebKit.
const features = {};
const tryRe = (name, make) => {
  try { features[name] = make(); } catch (err) { features[name] = `throws: ${err?.message ?? err}`; }
};
tryRe("vFlag", () => new RegExp("[\\p{L}--[a-z]]", "v").test("Ä"));
tryRe("unicodeProperty", () => /\p{Lu}/u.test("Ä"));
tryRe("lookbehind", () => /(?<=\$)\d+/.test("$42"));
tryRe("negativeLookbehind", () => /(?<!\\)"/.test('a"'));
tryRe("namedGroups", () => /(?<word>\w+)/.exec("hi")?.groups?.word === "hi");
tryRe("dFlag", () => Array.isArray(/a/d.exec("a")?.indices));
return {
  userAgent: navigator.userAgent,
  features,
  pass: Object.values(features).every((value) => value === true),
};
