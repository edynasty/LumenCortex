import { useEffect, useRef, useState } from "react";
import { bridge, onManagedTerminalExit, onManagedTerminalOutput } from "../../lib/bridge";
import { fill } from "../../lib/i18n/fill";
import type { LoginRequest } from "./harness-login";
import { refusedAsUntrusted, TerminalTrustNotice } from "./TerminalTrustNotice";
import type { TerminalViewProps } from "./TerminalView";
import { mayTakeFocus } from "./useTerminalInstances";
import { decodeBase64, openXterm } from "./xterm-setup";

// An observer resumes the last bytes this window rendered for the exact Host reference. A new
// Desktop process starts at 0 and Core reports a gap if the beginning is no longer retained.
const offsets = new Map<string, string>();
let observerSequence = 0;

function rememberOffset(id: string, offset: string) {
  // Old terminal generations never identify a new shell. Bound the cache across workspace switches.
  offsets.delete(id);
  offsets.set(id, offset);
  if (offsets.size > 128) offsets.delete(offsets.keys().next().value!);
}

export function ManagedTerminalView({ instance, active, visible, focus, focusGuard, trust, tabbed, onUpdate, labels }: TerminalViewProps) {
  const { key, managedGeneration, status } = instance;
  const hostRef = useRef<HTMLDivElement>(null);
  const latest = useRef({ instance, active, visible, onUpdate });
  latest.current = { instance, active, visible, onUpdate };
  const fitRef = useRef<(() => void) | null>(null);
  const focusRef = useRef<(() => void) | null>(null);
  const reconnectRef = useRef<(() => Promise<void>) | null>(null);
  const startAgainRef = useRef<(() => void) | null>(null);
  const [gap, setGap] = useState(false);
  const [disconnected, setDisconnected] = useState("");
  const [inputError, setInputError] = useState("");
  const [resumedHere, setResumedHere] = useState(0);
  // This promise belongs to the tab, not its observer. Restarting the view does not resend start.
  const startedRef = useRef<Promise<string> | null>(null);
  const login = useRef(instance.login);
  if (!trust.trusted) login.current = undefined;

  useEffect(() => {
    const host = hostRef.current;
    if (!host || managedGeneration === undefined) return;
    const { terminal, fitAddon, dispose } = openXterm(host);
    let observer = "";
    let id = "";
    let ready = false;
    let detached = false;
    let outputFailed = false;
    let size = "";
    let input = Promise.resolve();
    // Keystrokes typed while the view connects (the terminal takes the keyboard first) wait here. Those
    // typed at a refused or lost terminal are dropped: a later start or attach must not run them.
    const early: string[] = [];
    let connecting = false;
    let omitted = false;

    const stopInput = () => {
      ready = false;
      connecting = false;
      early.length = 0;
    };
    const disconnect = (reason: unknown) => {
      stopInput();
      setDisconnected(String(reason));
    };
    // `by` sent the request: a late refusal of an earlier observer says nothing about this one's trust.
    const refuse = (reason: unknown, by: string) => {
      if (detached) return;
      if (!refusedAsUntrusted(String(reason))) setInputError(String(reason));
      else if (by === observer) disconnect(reason);
    };
    const fit = () => {
      if (!host.clientWidth || !host.clientHeight) return;
      try {
        fitAddon.fit();
      } catch {
        return;
      }
      const next = `${terminal.cols}:${terminal.rows}`;
      if (ready && size !== next) {
        size = next;
        const currentObserver = observer;
        void bridge.terminalResize(id, terminal.cols, terminal.rows).catch((reason: unknown) => refuse(reason, currentObserver));
      }
    };
    fitRef.current = fit;
    focusRef.current = () => terminal.focus();
    const send = (data: string | LoginRequest) => {
      // xterm gives the input in order. Do not race Wails promises for input sequence, coalesce
      // distinct keystrokes, or send the same input again if a response goes missing.
      const currentObserver = observer;
      input = input.then(async () => {
        if (detached || !ready || observer !== currentObserver) return;
        try {
          if (typeof data !== "string" && !data.isCurrent()) return;
          await bridge.terminalWrite(id, typeof data === "string" ? data : data.login + "\r");
        } catch (reason) {
          refuse(reason, currentObserver);
        }
      });
    };
    const typing = terminal.onData((data) => {
      if (ready) send(data);
      else if (connecting && early.length < 256) early.push(data);
    });
    const stopOutput = onManagedTerminalOutput((event) => {
      if (detached || event.id !== id || event.observer !== observer) return;
      if (event.error) {
        outputFailed = true;
        disconnect(event.error);
        return;
      }
      const consumed = () => {
        if (event.nextOffset && !detached && !exited) rememberOffset(id, event.nextOffset);
      };
      if (event.outputGap && !omitted) {
        omitted = true;
        setGap(true);
      }
      if (event.data || event.outputGap) {
        // Use an empty write for a gap so its acknowledged offset cannot pass pending xterm writes.
        try {
          terminal.write(event.data ? decodeBase64(event.data) : "", consumed);
        } catch (reason) {
          outputFailed = true;
          disconnect(reason);
          void bridge.detachManagedTerminal(id, observer).catch(disconnect);
        }
      }
    });
    let exited = false;
    const stopExit = onManagedTerminalExit((event) => {
      if (detached || event.id !== id || event.observer !== observer) return;
      exited = true;
      stopInput();
      offsets.delete(id);
      latest.current.onUpdate(key, { status: "exited", exitCode: event.code, error: "" });
    });

    const attach = async () => {
      if (detached) return;
      ready = false;
      connecting = true;
      const previous = observer;
      const currentObserver = `view-${++observerSequence}`;
      observer = currentObserver;
      outputFailed = false;
      size = "";
      try {
        if (previous) {
          await bridge.detachManagedTerminal(id, previous);
          if (detached || observer !== currentObserver) return;
          // Consume the already queued bytes before choosing the resume offset.
          const flushed = Promise.withResolvers<void>();
          terminal.write("", flushed.resolve);
          await flushed.promise;
          if (detached || observer !== currentObserver) return;
        }
        await bridge.attachManagedTerminal(id, currentObserver, offsets.get(id) ?? "0", managedGeneration);
      } catch (reason) {
        if (!detached && observer === currentObserver) {
          disconnect(reason);
          latest.current.onUpdate(key, { status: "failed" });
        }
        return;
      }
      if (detached || observer !== currentObserver) {
        // If cleanup reached Wails before the outstanding attach, detach the late observer too.
        void bridge.detachManagedTerminal(id, currentObserver).catch(() => undefined);
        return;
      }
      if (!exited && !outputFailed) {
        ready = true;
        connecting = false;
        if (login.current) {
          send(login.current);
          login.current = undefined;
        }
        for (const data of early.splice(0)) send(data);
        latest.current.onUpdate(key, { status: "running", error: "" });
        fit();
      }
    };
    reconnectRef.current = attach;
    fit();
    const begin = () => {
      connecting = true;
      const current = latest.current.instance;
      const started = current.managedId ? Promise.resolve(current.managedId)
        : (startedRef.current ??= current.start(terminal.cols || 80, terminal.rows || 24));
      void started.then((terminalID) => {
        if (detached) return;
        id = terminalID;
        latest.current.onUpdate(key, { managedId: id });
        void attach();
      }, (reason: unknown) => {
        if (detached) return;
        stopInput();
        latest.current.onUpdate(key, { status: "failed", error: String(reason) });
      });
    };
    // Only after a definite refusal: a start whose answer was lost may have left a shell running.
    startAgainRef.current = () => {
      startedRef.current = null;
      begin();
    };
    begin();
    return () => {
      detached = true;
      if (id && observer) void bridge.detachManagedTerminal(id, observer).catch(() => undefined);
      stopOutput();
      stopExit();
      typing.dispose();
      dispose();
      fitRef.current = null;
      focusRef.current = null;
      reconnectRef.current = null;
      startAgainRef.current = null;
    };
  }, [key, managedGeneration]);

  const shown = visible && active;
  useEffect(() => {
    const host = hostRef.current;
    if (!shown || !host) return;
    const fit = () => fitRef.current?.();
    fit();
    const resize = new ResizeObserver(fit);
    resize.observe(host);
    return () => resize.disconnect();
  }, [shown]);

  useEffect(() => {
    if (focus.tick > 0 && focus.key === key && latest.current.visible && mayTakeFocus(focus, focusGuard, hostRef.current)) focusRef.current?.();
  }, [focus, key, focusGuard]);

  const reconnect = () => {
    setDisconnected("");
    setInputError("");
    onUpdate(key, { status: "starting", error: "" });
    void reconnectRef.current?.();
  };
  const neverStarted = !instance.managedId;
  const untrusted = refusedAsUntrusted(neverStarted ? instance.error : disconnected);
  const resume = (here: boolean) => {
    if (neverStarted) {
      onUpdate(key, { status: "starting", error: "" });
      startAgainRef.current?.();
    } else {
      reconnect();
    }
    if (here) setResumedHere((count) => count + 1);
  };
  // The notice's button is gone by now; the keyboard goes to the terminal unless the person moved it.
  useEffect(() => {
    if (resumedHere > 0 && (document.activeElement ?? document.body) === document.body) focusRef.current?.();
  }, [resumedHere]);
  return (
    <div className="terminal-instance" id={`terminal-view-${key}`} role={tabbed ? "tabpanel" : undefined}
      aria-labelledby={tabbed ? `terminal-tab-${key}` : undefined} hidden={!active}>
      {status === "starting" ? <p className="tp-pane-muted files-note">{labels.terminalStarting}</p> : null}
      {status === "exited" ? <p className="tp-pane-muted files-note">{fill(labels.terminalExited, { code: instance.exitCode })}</p> : null}
      {gap ? <p className="tp-pane-muted files-note" role="status">{labels.terminalOutputOmitted}</p> : null}
      {untrusted ? <TerminalTrustNotice trust={trust} onTrusted={resume} labels={labels} /> : null}
      {disconnected && !untrusted ? <div className="tp-pane-error" role="alert">
        {fill(labels.terminalOutputDisconnected, { reason: disconnected })}{" "}
        <button className="tp-btn" type="button" onClick={reconnect}>{labels.terminalAttach}</button>
      </div> : null}
      {inputError && !disconnected ? <div className="tp-pane-error" role="alert">
        {fill(labels.terminalInputFailed, { reason: inputError })}{" "}
        <button className="tp-btn" type="button" onClick={reconnect}>{labels.terminalAttach}</button>
      </div> : null}
      {instance.error && !untrusted ? <p className="tp-pane-error" role="alert">
        {status === "failed" && neverStarted ? `${labels.terminalFailed}: ` : ""}{instance.error}
      </p> : null}
      <div className="terminal-host" ref={hostRef} hidden={untrusted && neverStarted} />
    </div>
  );
}
