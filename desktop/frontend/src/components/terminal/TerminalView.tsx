import { useCallback, useEffect, useRef } from "react";
import type { FitAddon } from "@xterm/addon-fit";
import type { Terminal } from "@xterm/xterm";
import { bridge, onTerminalExit, onTerminalOutput } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { ManagedTerminalView } from "./ManagedTerminalView";
import type { TerminalTrust } from "./types";
import { mayTakeFocus, type TerminalFocus, type TerminalFocusGuard, type TerminalInstance, type TerminalUpdate } from "./useTerminalInstances";
import { decodeBase64, openXterm } from "./xterm-setup";

export type TerminalViewProps = {
  instance: TerminalInstance;
  /** The tab shown; the others stay mounted (their xterm and scrollback live on) but hidden. */
  active: boolean;
  /** The panel is shown. */
  visible: boolean;
  focus: TerminalFocus;
  focusGuard?: TerminalFocusGuard;
  trust: TerminalTrust;
  /** There are tabs to label this view (more than one terminal). */
  tabbed: boolean;
  onUpdate: (key: number, patch: TerminalUpdate) => void;
  labels: AppCopy;
};

export function TerminalView(props: TerminalViewProps) {
  return props.instance.managedGeneration === undefined ? <EmbeddedTerminalView {...props} /> : <ManagedTerminalView {...props} />;
}

// One terminal: a real login shell in a checkout of the workspace, drawn by xterm (terminal.go on the
// Go side). "New terminal" restarts it in place (`instance.restart`); unmounting it - closing its tab,
// or a workspace switch dropping its generation - closes its shell, and a shell that only starts after
// that is closed as soon as Core answers.
function EmbeddedTerminalView({ instance, active, visible, focus, focusGuard, trust, tabbed, onUpdate, labels }: TerminalViewProps) {
  const { key } = instance;
  const launchLogin = useRef(instance.login);
  if (!trust.trusted) launchLogin.current = undefined;
  const hostRef = useRef<HTMLDivElement>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const idRef = useRef("");
  // Typed while the shell is starting: sent once it exists, as VS Code queues pre-launch input. null when
  // no shell is starting (a failed or exited shell takes no input).
  const pendingRef = useRef<string[] | null>(null);
  // The size Core last accepted for the shell (`id:colsxrows`). Showing the panel or the tab again
  // refits without changing the size, and must not ask Core for anything.
  const sentSizeRef = useRef("");
  // Read when the shell starts and when Core reports on it, so neither restarts it.
  const latestRef = useRef({ instance, visible, onUpdate });
  latestRef.current = { instance, visible, onUpdate };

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

  // One xterm for the view's life: a hidden tab keeps its scrollback.
  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const xterm = openXterm(host);
    terminalRef.current = xterm.terminal;
    fitRef.current = xterm.fitAddon;
    const typing = xterm.terminal.onData((data) => {
      const id = idRef.current;
      if (id) void bridge.terminalWrite(id, data).catch(() => undefined);
      else pendingRef.current?.push(data);
    });
    return () => {
      typing.dispose();
      xterm.dispose();
      terminalRef.current = null;
      fitRef.current = null;
    };
  }, []);

  // Output and exit notices are app-wide events; only this shell's are written.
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
      latestRef.current.onUpdate(key, { status: "exited", exitCode: event.code });
    });
    return () => {
      stopOutput();
      stopExit();
    };
  }, [key]);

  // Start the shell, and restart it when "New terminal" asks; hiding never restarts it.
  useEffect(() => {
    const terminal = terminalRef.current;
    const previous = idRef.current;
    idRef.current = "";
    pendingRef.current = null;
    if (previous) void bridge.terminalClose(previous).catch(() => undefined);
    if (!terminal) return;
    let cancelled = false;
    const pending: string[] = [];
    pendingRef.current = pending;
    terminal.reset();
    fit();
    const cols = terminal.cols || 80;
    const rows = terminal.rows || 24;
    void latestRef.current.instance
      .start(cols, rows)
      .then((id) => {
        if (cancelled) {
          void bridge.terminalClose(id).catch(() => undefined);
          return;
        }
        idRef.current = id;
        if (pendingRef.current === pending) pendingRef.current = null;
        const login = launchLogin.current?.isCurrent() ? launchLogin.current.login : undefined;
        launchLogin.current = undefined;
        if (login) pending.unshift(login + "\r");
        if (pending.length > 0) void bridge.terminalWrite(id, pending.join("")).catch((error: unknown) => {
          if (!cancelled && login) latestRef.current.onUpdate(key, { status: "failed", error: String(error) });
        });
        sentSizeRef.current = `${id}:${cols}x${rows}`;
        latestRef.current.onUpdate(key, { status: "running" });
        fit();
      })
      .catch((reason) => {
        if (cancelled) return;
        if (pendingRef.current === pending) pendingRef.current = null;
        // Core refusing a shell (its limit, a missing checkout) is this tab's error, not the panel's.
        latestRef.current.onUpdate(key, { status: "failed", error: reason instanceof Error ? reason.message : String(reason) });
      });
    return () => {
      cancelled = true;
    };
  }, [key, instance.restart, fit]);

  // Unmounting closes the shell: a closed tab, a dropped generation, the app window closing.
  useEffect(
    () => () => {
      const id = idRef.current;
      idRef.current = "";
      pendingRef.current = null;
      if (id) void bridge.terminalClose(id).catch(() => undefined);
    },
    []
  );

  // Refit whenever this tab is shown (the panel opened, or the tab chosen) or resized.
  const shown = visible && active;
  useEffect(() => {
    if (!shown) return;
    const host = hostRef.current;
    if (!host) return;
    fit();
    const observer = new ResizeObserver(() => fit());
    observer.observe(host);
    return () => observer.disconnect();
  }, [shown, fit]);

  // A focus request names a tab; a workspace switch that only reveals the panel makes none.
  useEffect(() => {
    if (focus.tick > 0 && focus.key === key && latestRef.current.visible && mayTakeFocus(focus, focusGuard, hostRef.current)) terminalRef.current?.focus();
  }, [focus, key, focusGuard]);

  const { status } = instance;
  return (
    <div
      className="terminal-instance"
      id={`terminal-view-${key}`}
      role={tabbed ? "tabpanel" : undefined}
      aria-labelledby={tabbed ? `terminal-tab-${key}` : undefined}
      hidden={!active}
    >
      {status === "starting" ? <p className="tp-pane-muted files-note">{labels.terminalStarting}</p> : null}
      {status === "exited" ? <p className="tp-pane-muted files-note">{fill(labels.terminalExited, { code: instance.exitCode })}</p> : null}
      {status === "failed" ? <p className="tp-pane-error">{`${labels.terminalFailed}: ${instance.error}`}</p> : null}
      <div className="terminal-host" ref={hostRef} />
    </div>
  );
}
