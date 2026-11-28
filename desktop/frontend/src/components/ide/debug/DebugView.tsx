/*
 * Run and Debug (module-4-debug DESIGN §3): program debugging in the IDE's side bar. Its states come
 * in order — the project's debugger configuration (§3.1), the host conversation the IDE's checkout
 * decides (§3.2), that conversation's grant (§3.3) — and only then the launch form, the debug
 * sessions with their controls, Variables and Call Stack (§3.4–§3.8).
 */
import { useEffect, useState } from "react";
import { bridge } from "../../../lib/bridge";
import { useDebugDiscovery, useProjectOpens } from "../../../lib/debug-discovery";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost } from "../../../lib/program-debug-types";
import { sessionRuntime } from "../../../lib/session-runtime";
import { sessionUI } from "../../../lib/session-ui";
import type { Session } from "../../../types";
import type { Checkout } from "../../../workbench/store/types";
import { Button } from "../../primitives/Button";
import { Icon } from "../../primitives/Icon";
import { fill } from "../../timeline/timeline-copy";
import { DebugGrantCard, DebugPermissions } from "./DebugGrant";
import { DebugLaunch } from "./DebugLaunch";
import { DebugSection } from "./DebugSection";
import { DebugSessionBar } from "./DebugSessionBar";
import { DebugStack } from "./DebugStack";
import { DebugVariables } from "./DebugVariables";
import { checkoutRoot, debugHost, isGone, MAX_DEBUG_SESSIONS } from "./debug-model";
import { coreErrorText } from "./debug-copy";
import { useDebugInspection } from "./useDebugInspection";
import { useProgramDebug } from "./useProgramDebug";
import "./debug.css";

/** What Run and Debug reaches outside the IDE. */
export type DebugLinks = {
  /** Opens a conversation in the Agent panel. */
  onOpenConversation: (sessionId: string) => void;
  onOpenSettings: () => void;
  /** Opens the project again (the project switch asks first when Agents are running). */
  onReopenProject: () => void;
  /** Creates a conversation in the project checkout and returns its id; no model request. */
  onCreateConversation: () => Promise<string>;
};

type Props = {
  workspace: string;
  checkout: Checkout;
  /** The Agent panel's conversation in front ("" = a new one). */
  chatActive: string;
  sessions: readonly Session[];
  /** The view is on screen: its configuration is read again when it comes back. */
  visible: boolean;
  links: DebugLinks;
  labels: AppCopy;
  onOpenFile: (path: string, line: number) => void;
};

export function DebugView({ workspace, checkout, chatActive, sessions, visible, links, labels, onOpenFile }: Props) {
  const discover = useDebugDiscovery();
  const opens = useProjectOpens();
  const [config, setConfig] = useState<ProgramDebugHost | null>(null);
  const [configError, setConfigError] = useState("");
  const [configNonce, setConfigNonce] = useState(0);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");

  useEffect(() => {
    if (!visible) return;
    let disposed = false;
    bridge.programDebugHost().then(
      (next) => { if (!disposed) { setConfig(next); setConfigError(""); } },
      (cause) => { if (!disposed) setConfigError(coreErrorText(cause, labels)); },
    );
    return () => { disposed = true; };
  }, [visible, workspace, discover, opens, configNonce, labels]);

  const panelSession = sessions.find((session) => session.id === chatActive);
  const host = debugHost(checkout, chatActive, panelSession ? sessionRuntime(panelSession, workspace).kind : "");
  const hostId = host.kind === "session" && config?.source ? host.sessionId : "";
  const hostSession = host.kind === "session" ? sessions.find((session) => session.id === host.sessionId) : undefined;
  const hostTitle = hostSession ? sessionUI(hostSession).title : host.kind === "session" ? host.sessionId.slice(0, 8) : "";
  const root = checkoutRoot(workspace, checkout);
  const debug = useProgramDebug({ host: hostId, root, labels });
  const inspection = useDebugInspection(hostId, debug.selected);

  const createConversation = async () => {
    setCreating(true);
    setCreateError("");
    try {
      links.onOpenConversation(await links.onCreateConversation());
    } catch (cause) {
      setCreateError(coreErrorText(cause, labels));
    } finally {
      setCreating(false);
    }
  };

  const head = (
    <div className="ide-view-head">
      <h2>{labels.ideDebug}</h2>
      {hostId ? (
        <span className="ide-view-actions">
          <button type="button" className="icon-btn is-sm" aria-label={labels.retry} title={labels.retry} onClick={() => { debug.reload(); setConfigNonce((value) => value + 1); }}>
            <Icon name="refresh" size={14} />
          </button>
        </span>
      ) : null}
    </div>
  );

  const shell = (body: JSX.Element) => (
    <section className="ide-view rd-view" aria-label={labels.ideDebug}>
      {head}
      <div className="rd-body">{body}</div>
    </section>
  );

  const note = (title: string, text: string, action?: JSX.Element, tone: "" | "is-error" = "") => (
    <div className={`rd-note ${tone}`.trim()} role={tone ? "alert" : "note"}>
      <Icon name={tone ? "failed" : "debug"} size={18} className="rd-note-glyph" />
      <h3>{title}</h3>
      {text ? <p>{text}</p> : null}
      {action}
    </div>
  );

  // §3.1: the open project's debugger configuration.
  if (configError) return shell(note(labels.rdReadFailed, configError, <Button size="sm" onClick={() => setConfigNonce((value) => value + 1)}>{labels.retry}</Button>, "is-error"));
  if (!config) return shell(<p className="rd-empty">{labels.rdReading}</p>);
  if (!config.source) {
    return shell(config.discover
      ? note(labels.rdReopenTitle, labels.rdReopenBody, <Button size="sm" variant="primary" onClick={links.onReopenProject}>{labels.rdReopen}</Button>)
      : note(labels.rdNoDebugger, labels.rdNoDebuggerBody, <Button size="sm" onClick={links.onOpenSettings}>{labels.rdOpenSettings}</Button>));
  }

  // §3.2: the conversation debugging hangs under.
  if (host.kind === "none") {
    const reason = host.reason === "otherCheckout" ? labels.rdNoHostOther : host.reason === "noConversation" ? labels.rdNoHostNew : labels.rdNoHostUnknown;
    return shell(note(labels.rdNoHost, createError || reason, (
      <Button size="sm" variant="primary" disabled={creating} onClick={() => void createConversation()}>{labels.rdNewConversation}</Button>
    ), createError ? "is-error" : ""));
  }

  const hostLine = (
    <p className="rd-host">
      <span>{labels.rdHostPrefix}</span>
      <button type="button" className="rd-host-link" title={labels.rdOpenConversation} onClick={() => links.onOpenConversation(host.sessionId)}>{hostTitle}</button>
    </p>
  );
  const settingChanged = config.source === "setting" && !config.discover && !config.environment;
  const reopenNote = settingChanged ? (
    <p className="rd-hint">
      {labels.rdSettingOffNote} <button type="button" className="rd-inline-link" onClick={links.onReopenProject}>{labels.rdReopen}</button>
    </p>
  ) : null;

  // §3.3: the grant, read with the sessions.
  if (debug.loadError && !debug.state) {
    return shell(<>{hostLine}{note(labels.rdReadFailed, debug.loadError, <Button size="sm" onClick={debug.reload}>{labels.retry}</Button>, "is-error")}</>);
  }
  if (!debug.state) return shell(<>{hostLine}<p className="rd-empty">{labels.rdReading}</p></>);
  const { grant } = debug.state;
  if (!grant.enabled) {
    return shell(<>{hostLine}{reopenNote}<DebugGrantCard title={hostTitle} busy={debug.busy} labels={labels} onGrant={(next) => void debug.grant(next)} />{noticeLine(debug, labels)}</>);
  }

  const adapters = config.adapters;
  const live = debug.sessions.filter((session) => session.state !== "closed").length;
  const anyLive = debug.sessions.some((session) => !isGone(session));
  const selected = debug.selected;

  return shell(
    <>
      {hostLine}
      {reopenNote}
      {selected ? <DebugSessionBar debug={debug} labels={labels} /> : null}
      {noticeLine(debug, labels)}
      <DebugSection key={anyLive ? "live" : "idle"} title={labels.rdLaunch} defaultOpen={!anyLive}>
        {live >= MAX_DEBUG_SESSIONS ? <p className="rd-hint is-warning">{fill(labels.rdLimit, { n: MAX_DEBUG_SESSIONS })}</p> : null}
        <DebugLaunch root={root} adapters={adapters} busy={debug.busy || live >= MAX_DEBUG_SESSIONS} labels={labels} onLaunch={(request) => void debug.launch(request)} />
        {config.environment ? <p className="rd-hint">{labels.rdFromEnvironment}</p> : null}
      </DebugSection>
      {selected ? (
        <>
          <DebugSection title={labels.rdVariables}>
            <DebugVariables inspection={inspection} labels={labels} />
          </DebugSection>
          <DebugSection title={labels.rdCallStack}>
            <DebugStack inspection={inspection} root={root} stoppedThread={selected.threadId} labels={labels} onOpenFrame={onOpenFile} />
          </DebugSection>
          {inspection.view.error ? <p className="rd-hint is-error" role="alert">{inspection.view.error}</p> : null}
        </>
      ) : null}
      <DebugPermissions grant={grant} live={live} busy={debug.busy} labels={labels} onGrant={(next) => void debug.grant(next)} />
    </>,
  );
}

function noticeLine(debug: ReturnType<typeof useProgramDebug>, labels: AppCopy) {
  if (!debug.notice) return null;
  return (
    <p className={`rd-callout ${debug.notice.tone === "error" ? "is-error" : "is-info"}`} role={debug.notice.tone === "error" ? "alert" : "status"}>
      <Icon name={debug.notice.tone === "error" ? "failed" : "about"} size={13} />
      <span>{debug.notice.text}</span>
      <button type="button" className="icon-btn is-sm rd-callout-close" aria-label={labels.close} onClick={debug.dismissNotice}>
        <Icon name="close" size={12} />
      </button>
    </p>
  );
}
