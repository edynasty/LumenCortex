// Pure key handling: chords, key-event translation and `when` expressions. No DOM, no React.

export type KeyContext = Readonly<Record<string, boolean | string | undefined>>;

export type Keybinding = {
  /** Normalised chord, e.g. "mod+k", "shift+mod+t", "ctrl+tab", "alt+cmd+right", "f6". */
  key: string;
  command: string;
  /** Context expression; the binding applies only when it is true. */
  when?: string;
  /** The macOS menu bar owns this key: the web listener stands down while the native menu is installed. */
  native?: boolean;
  /** Still handled while a terminal has focus (everything else is left to the shell). */
  inTerminal?: boolean;
};

type KeyEventLike = Pick<KeyboardEvent, "key" | "code" | "metaKey" | "ctrlKey" | "altKey" | "shiftKey"> & { isComposing?: boolean; keyCode?: number };

type Parsed = { ctrl: boolean; alt: boolean; shift: boolean; cmd: boolean; mod: boolean; key: string };

const MODIFIERS: Partial<Record<string, keyof Omit<Parsed, "key">>> = {
  ctrl: "ctrl",
  control: "ctrl",
  alt: "alt",
  option: "alt",
  opt: "alt",
  shift: "shift",
  cmd: "cmd",
  command: "cmd",
  meta: "cmd",
  mod: "mod",
};

const KEY_ALIASES: Partial<Record<string, string>> = {
  return: "enter",
  esc: "escape",
  arrowleft: "left",
  arrowright: "right",
  arrowup: "up",
  arrowdown: "down",
  backquote: "`",
};

const CODE_KEYS: Partial<Record<string, string>> = {
  Backquote: "`",
  Minus: "-",
  Equal: "=",
  BracketLeft: "[",
  BracketRight: "]",
  Backslash: "\\",
  Semicolon: ";",
  Quote: "'",
  Comma: ",",
  Period: ".",
  Slash: "/",
};

const NAMED_KEYS: Partial<Record<string, string>> = {
  ArrowLeft: "left",
  ArrowRight: "right",
  ArrowUp: "up",
  ArrowDown: "down",
  Tab: "tab",
  Enter: "enter",
  Escape: "escape",
  " ": "space",
  Backspace: "backspace",
  Delete: "delete",
  Home: "home",
  End: "end",
  PageUp: "pageup",
  PageDown: "pagedown",
};

const MODIFIER_KEYS = new Set(["Shift", "Control", "Alt", "Meta"]);

const KEY_LABELS: Partial<Record<string, string>> = {
  left: "←",
  right: "→",
  up: "↑",
  down: "↓",
  enter: "↩",
  escape: "Esc",
  tab: "⇥",
  backspace: "⌫",
  delete: "⌦",
  space: "Space",
  home: "Home",
  end: "End",
  pageup: "PgUp",
  pagedown: "PgDn",
};

function parseChord(chord: string): Parsed {
  const parts = chord.trim().toLowerCase().split("+").map((part) => part.trim()).filter((part) => part !== "");
  const key = parts.pop() ?? "";
  const parsed: Parsed = { ctrl: false, alt: false, shift: false, cmd: false, mod: false, key: KEY_ALIASES[key] ?? key };
  for (const part of parts) {
    const modifier = MODIFIERS[part];
    if (modifier) parsed[modifier] = true;
  }
  return parsed;
}

function formatChord(parsed: Parsed): string {
  const out: string[] = [];
  if (parsed.ctrl) out.push("ctrl");
  if (parsed.alt) out.push("alt");
  if (parsed.shift) out.push("shift");
  // `mod` already stands for Command or Control, so a chord carries one of the two, never both.
  if (parsed.mod) out.push("mod");
  else if (parsed.cmd) out.push("cmd");
  out.push(parsed.key);
  return out.join("+");
}

export function normalizeChord(chord: string): string {
  return formatChord(parseChord(chord));
}

function keyName(event: KeyEventLike): string | null {
  if (/^[A-Za-z0-9]$/.test(event.key)) return event.key.toLowerCase();

  // Option and Shift change `key` (⌥1 is "¡", ⇧[ is "{"), so the physical code is the reliable source.
  const letter = /^Key([A-Z])$/.exec(event.code);
  if (letter) return letter[1].toLowerCase();
  const digit = /^Digit([0-9])$/.exec(event.code);
  if (digit) return digit[1];
  const coded = CODE_KEYS[event.code];
  if (coded) return coded;

  const named = NAMED_KEYS[event.key];
  if (named) return named;
  if (/^F([1-9]|1[0-2])$/.test(event.key)) return event.key.toLowerCase();
  return null;
}

export function eventChord(event: KeyEventLike): string | null {
  if (event.isComposing || event.keyCode === 229 || MODIFIER_KEYS.has(event.key)) return null;
  const key = keyName(event);
  if (key === null) return null;
  return formatChord({
    ctrl: event.ctrlKey,
    alt: event.altKey,
    shift: event.shiftKey,
    cmd: event.metaKey,
    mod: false,
    key,
  });
}

export function chordMatches(bindingKey: string, eventChord: string): boolean {
  if (normalizeChord(bindingKey) === normalizeChord(eventChord)) return true;

  const binding = parseChord(bindingKey);
  if (!binding.mod) return false;
  const event = parseChord(eventChord);
  if (event.key !== binding.key || event.alt !== binding.alt || event.shift !== binding.shift) return false;
  // `mod` is exactly one of Command or Control: either the event has Command and matches the
  // binding's own Control flag, or it has Control and matches its own Command flag.
  return (event.cmd && event.ctrl === binding.ctrl) || (event.ctrl && event.cmd === binding.cmd);
}

type Token = { kind: "op" | "word" | "str"; text: string };

const IDENTIFIER = /^[A-Za-z][A-Za-z0-9_.]*$/;

function tokenize(expr: string): Token[] {
  const tokens: Token[] = [];
  let rest = expr.trimStart();
  while (rest.length > 0) {
    const match = /^(&&|\|\||==|!=|!|"[^"]*"|'[^']*'|[A-Za-z0-9_.-]+)/.exec(rest);
    if (!match) throw new SyntaxError(`unexpected character in when: ${rest[0]}`);
    const text = match[1];
    if (text.startsWith('"') || text.startsWith("'")) {
      tokens.push({ kind: "str", text: text.slice(1, -1) });
    } else if (/^[A-Za-z0-9_.-]+$/.test(text)) {
      tokens.push({ kind: "word", text });
    } else {
      tokens.push({ kind: "op", text });
    }
    rest = rest.slice(text.length).trimStart();
  }
  return tokens;
}

function truthy(value: boolean | string | undefined): boolean {
  return value === true || (typeof value === "string" && value !== "");
}

/** Grammar: or := and ("||" and)*; and := term ("&&" term)*; term := "!" ident | ident (("=="|"!=") value)? */
function evaluate(tokens: Token[], context: KeyContext): boolean {
  let pos = 0;
  const at = (kind: Token["kind"], text: string) => tokens[pos]?.kind === kind && tokens[pos].text === text;

  const ident = (): string => {
    const token = tokens[pos];
    if (!token || token.kind !== "word" || !IDENTIFIER.test(token.text)) throw new SyntaxError("expected identifier");
    pos++;
    return token.text;
  };

  const term = (): boolean => {
    if (at("op", "!")) {
      pos++;
      return !truthy(context[ident()]);
    }
    const name = ident();
    if (at("op", "==") || at("op", "!=")) {
      const op = tokens[pos].text;
      pos++;
      const value = tokens[pos];
      if (!value || (value.kind !== "word" && value.kind !== "str")) throw new SyntaxError("expected value");
      pos++;
      const equal = String(context[name] ?? "") === value.text;
      return op === "==" ? equal : !equal;
    }
    return truthy(context[name]);
  };

  const and = (): boolean => {
    let result = term();
    while (at("op", "&&")) {
      pos++;
      const right = term();
      result = result && right;
    }
    return result;
  };

  const or = (): boolean => {
    let result = and();
    while (at("op", "||")) {
      pos++;
      const right = and();
      result = result || right;
    }
    return result;
  };

  const result = or();
  if (pos !== tokens.length) throw new SyntaxError("unexpected trailing tokens");
  return result;
}

export function evalWhen(expr: string | undefined, context: KeyContext): boolean {
  if (expr === undefined || expr.trim() === "") return true;
  try {
    return evaluate(tokenize(expr), context);
  } catch {
    return false;
  }
}

export function resolveKeybinding(
  bindings: readonly Keybinding[],
  chord: string,
  context: KeyContext,
): Keybinding | undefined {
  let best: Keybinding | undefined;
  let bestScore = -1;
  for (const binding of bindings) {
    if (!chordMatches(binding.key, chord)) continue;
    if (context.terminalFocus === true && !binding.inTerminal) continue;
    if (!evalWhen(binding.when, context)) continue;
    // A conditional binding beats an unconditional one; among equals a later row wins, so
    // user overrides appended after the defaults take precedence.
    const score = binding.when ? 2 : 1;
    if (score >= bestScore) {
      best = binding;
      bestScore = score;
    }
  }
  return best;
}

export function chordLabel(chord: string): string {
  const parsed = parseChord(chord);
  const modifiers =
    (parsed.ctrl ? "⌃" : "") + (parsed.alt ? "⌥" : "") + (parsed.shift ? "⇧" : "") + (parsed.mod || parsed.cmd ? "⌘" : "");
  return modifiers + (KEY_LABELS[parsed.key] ?? parsed.key.toUpperCase());
}
