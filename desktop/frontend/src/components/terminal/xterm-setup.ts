import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";

/** Reads the live design tokens so the terminal follows the app theme, not a hardcoded palette. */
function readTheme() {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback;
  return {
    background: token("--surface-code", "#141518"),
    foreground: token("--fg", "#e9eef7"),
    cursor: token("--accent", "#4d97ff"),
    cursorAccent: token("--surface-code", "#141518"),
    selectionBackground: token("--state-selected-strong", "rgba(77, 151, 255, 0.25)"),
    selectionForeground: token("--fg", "#e9eef7"),
  };
}

/** pty bytes arrive base64 (they are not always valid UTF-8); xterm writes bytes. */
export function decodeBase64(value: string): Uint8Array {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

/** An xterm opened in `host` with its fit addon, following the app theme until `dispose`. */
export function openXterm(host: HTMLElement) {
  const style = getComputedStyle(document.documentElement);
  const terminal = new Terminal({
    cursorStyle: "bar",
    cursorWidth: 2,
    fontFamily: style.getPropertyValue("--font-mono").trim() || "monospace",
    fontSize: parseFloat(style.getPropertyValue("--mono-size")) || 12,
    lineHeight: 1.35,
    minimumContrastRatio: 4.5,
    scrollback: 5000,
    theme: readTheme(),
  });
  const fitAddon = new FitAddon();
  terminal.loadAddon(fitAddon);
  terminal.open(host);
  // Follow the app theme: the tokens are replaced when the preference changes.
  const observer = new MutationObserver(() => {
    terminal.options.theme = readTheme();
  });
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "data-palette", "class", "style"] });
  const dispose = () => {
    observer.disconnect();
    terminal.dispose();
  };
  return { terminal, fitAddon, dispose };
}
