import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { bridge, onTerminalExit, onTerminalOutput } from "../../lib/bridge";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

/** A checkout a shell can start in (module-3-ide/DESIGN.md §4.7): its identity, name and path. */
export type TerminalCheckout = { key: string; name: string; path: string };

type Props = {
  // The open workspace; the shell restarts in the new directory when it changes.
  workspace: string;
  workspaceOpen: boolean;
  /** The checkout the IDE works on: a new shell starts there. A shell never changes directory, so
   *  another checkout later only marks the running shell as not the IDE's. */
  checkout: TerminalCheckout;
  /** Starts a shell at the root of `checkout`; Core names the directory. */
  start: (cols: number, rows: number) => Promise<string>;
  // The bottom panel stays mounted while it is hidden, so a running command survives closing it;
  // it is refitted when it is shown again.
  visible: boolean;
  /** Bumped when the person opens the panel: the terminal takes the keyboard. A workspace switch that
   *  reveals an already open panel does not bump it, so it does not steal focus. */
  focusRequest: number;
  /** Hides the panel; the shell keeps running. */
  onClose: () => void;
  /** The IDE panel's view tabs (module-4-debug DESIGN §3.12), in place of the "Terminal" title; the
   *  close button then closes the panel, not only the terminal. */
  title?: ReactNode;
  labels: AppCopy;
};

type Status = "idle" | "starting" | "running" | "exited" | "failed";

/** Reads the live design tokens so the terminal follows the app theme, not a hardcoded palette. */
function readTheme() {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback;
  return {
    background: token("--bg-window", "#0b111c"),
    foreground: token("--fg", "#e9eef7"),
    cursor: token("--accent", "#4d97ff"),
    cursorAccent: token("--bg-window", "#0b111c"),
    selectionBackground: token("--accent-soft", "rgba(77, 151, 255, 0.25)"),
    selectionForeground: token("--fg", "#e9eef7"),
  };
}

/** pty bytes arrive base64 (they are not always valid UTF-8); xterm writes bytes. */
function decodeBase64(value: string): Uint8Array {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

// TerminalPanel is a real login shell in a checkout of the workspace, drawn by xterm (terminal.go on
// the Go side). One shell per workspace; "new terminal" restarts it in the IDE's checkout; unmount
// closes it.
export default function TerminalPanel({ workspace, workspaceOpen, checkout, start, visible, focusRequest, onClose, title, labels }: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const idRef = useRef("");
  // Typed while the shell is starting: sent once it exists, as VS Code queues pre-launch input. null when
  // no shell is starting (a failed or exited shell takes no input).
  const pendingRef = useRef<string[] | null>(null);
  // The size Core last accepted for the shell (`id:colsxrows`). Showing the panel again (a workspace
  // switch) refits without changing the size, and must not ask Core for anything.
  const sentSizeRef = useRef("");
  // Read when a shell starts, so another checkout never restarts the running one.
  const startRef = useRef({ checkout, start });
  startRef.current = { checkout, start };
  const [status, setStatus] = useState<Status>("idle");
  const [exitCode, setExitCode] = useState(0);
  const [error, setError] = useState("");
  const [generation, setGeneration] = useState(0);
  /** Where the current shell started (or is starting). */
  const [startedIn, setStartedIn] = useState<TerminalCheckout | null>(null);

  const fit = useCallback(() => {
    const terminal = terminalRef.current;
    const fitAddon = fitRef.current;
    const host = hostRef.current;
    if (!terminal || !fitAddon || !host || host.clientWidth === 0 || host.clientHeight === 0) return;
    try {
      fitAddon.fit();
    } catch {
      return;
    }
    const id = idRef.current;
    const size = `${id}:${terminal.cols}x${terminal.rows}`;
    if (!id || size === sentSizeRef.current) return;
    sentSizeRef.current = size;
    void bridge.terminalResize(id, terminal.cols, terminal.rows).catch(() => {
      if (sentSizeRef.current === size) sentSizeRef.current = "";
    });
  }, []);

  // One xterm instance for the pane's life; it is only created once the terminal is shown.
  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const terminal = new Terminal({
      cursorBlink: true,
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim() || "monospace",
      fontSize: 12,
      lineHeight: 1.2,
      scrollback: 5000,
      theme: readTheme(),
    });
    const fitAddon = new FitAddon();
    terminal.loadAddon(fitAddon);
    terminal.open(host);
    terminalRef.current = terminal;
    fitRef.current = fitAddon;
    const dispose = terminal.onData((data) => {
      const id = idRef.current;
      if (id) void bridge.terminalWrite(id, data).catch(() => undefined);
      else pendingRef.current?.push(data);
    });

    // Follow the app theme: the tokens are replaced when the preference changes.
    const observer = new MutationObserver(() => {
      terminal.options.theme = readTheme();
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "class", "style"] });

    return () => {
      observer.disconnect();
      dispose.dispose();
      terminal.dispose();
      terminalRef.current = null;
      fitRef.current = null;
    };
  }, []);

  // Output and exit notices are app-wide events; only this terminal's are written.
  useEffect(() => {
    const stopOutput = onTerminalOutput((event) => {
      if (event.id !== idRef.current) return;
      try {
        terminalRef.current?.write(decodeBase64(event.data));
      } catch {
        // A malformed chunk is dropped; the shell keeps running.
      }
    });
    const stopExit = onTerminalExit((event) => {
      if (event.id !== idRef.current) return;
      idRef.current = "";
      setExitCode(event.code);
      setStatus("exited");
    });
    return () => {
      stopOutput();
      stopExit();
    };
  }, []);

  // Start the shell (and restart it when the workspace changes or "new terminal" is pressed).
  // Hiding the panel never restarts the shell.
  useEffect(() => {
    const terminal = terminalRef.current;
    const previous = idRef.current;
    idRef.current = "";
    pendingRef.current = null;
    if (previous) void bridge.terminalClose(previous).catch(() => undefined);
    if (!terminal || !workspaceOpen) return;
    let cancelled = false;
    const pending: string[] = [];
    pendingRef.current = pending;
    terminal.reset();
    setStatus("starting");
    setError("");
    fit();
    const cols = terminal.cols || 80;
    const rows = terminal.rows || 24;
    const target = startRef.current;
    setStartedIn(target.checkout);
    void target
      .start(cols, rows)
      .then((id) => {
        if (cancelled) {
          void bridge.terminalClose(id).catch(() => undefined);
          return;
        }
        idRef.current = id;
        if (pendingRef.current === pending) pendingRef.current = null;
        if (pending.length > 0) void bridge.terminalWrite(id, pending.join("")).catch(() => undefined);
        sentSizeRef.current = `${id}:${cols}x${rows}`;
        setStatus("running");
        fit();
      })
      .catch((reason) => {
        if (cancelled) return;
        if (pendingRef.current === pending) pendingRef.current = null;
        setStatus("failed");
        setError(reason instanceof Error ? reason.message : String(reason));
      });
    return () => {
      cancelled = true;
    };
  }, [workspace, workspaceOpen, generation, fit]);

  // The pane outlives hiding the panel; unmounting it (or closing the app window) closes the shell.
  useEffect(
    () => () => {
      const id = idRef.current;
      idRef.current = "";
      if (id) void bridge.terminalClose(id).catch(() => undefined);
    },
    []
  );

  // Refit whenever the panel is shown or resized.
  useEffect(() => {
    if (!visible) return;
    const host = hostRef.current;
    if (!host) return;
    fit();
    const observer = new ResizeObserver(() => fit());
    observer.observe(host);
    return () => observer.disconnect();
  }, [visible, fit]);

  useEffect(() => {
    if (focusRequest > 0 && visible) terminalRef.current?.focus();
  }, [focusRequest]);

  if (!workspaceOpen) {
    return <p className="tp-pane-muted files-note">{labels.terminalNoWorkspace}</p>;
  }

  const drifted = startedIn !== null && startedIn.key !== checkout.key;
  return (
    <div className="terminal-pane">
      <header className="terminal-head">
        {title ?? <h4>{labels.terminal}</h4>}
        {startedIn ? (
          <span className="terminal-checkout" title={startedIn.path}>
            <Icon name={startedIn.key === "" ? "local" : "worktree"} size={12} />
            <span className="terminal-checkout-name">{startedIn.name}</span>
            {drifted ? (
              <span className="terminal-drift" title={labels.terminalNotIdeHint.replace("{checkout}", checkout.name)}>
                {labels.terminalNotIde}
              </span>
            ) : null}
          </span>
        ) : null}
        <span className="toolbar-spacer" />
        <IconButton
          size="sm"
          label={labels.terminalNew}
          icon={<Icon name="refresh" size={13} />}
          // A new shell is for typing into: it takes the keyboard, as VS Code's "Create New Terminal" does.
          onClick={() => {
            setGeneration((value) => value + 1);
            terminalRef.current?.focus();
          }}
        />
        <IconButton size="sm" label={title ? `${labels.closePanel} ⌘J` : `${labels.terminalClose} ⌃\``} icon={<Icon name="close" size={14} />} onClick={onClose} />
      </header>
      {status === "starting" ? <p className="tp-pane-muted files-note">{labels.terminalStarting}</p> : null}
      {status === "exited" ? (
        <p className="tp-pane-muted files-note">{labels.terminalExited.replace("{code}", String(exitCode))}</p>
      ) : null}
      {status === "failed" ? <p className="tp-pane-error">{`${labels.terminalFailed}: ${error}`}</p> : null}
      <div className="terminal-host" ref={hostRef} />
    </div>
  );
}
