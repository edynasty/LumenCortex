/*
 * Run and Debug (module-4-debug DESIGN §3): program debugging in the IDE's side bar. Its states come
 * in order — the project's debugger configuration (§3.1), the host conversation the IDE's checkout
 * decides (§3.2), that conversation's grant (§3.3) — and only then the launch form, the debug
 * sessions with their controls, Variables, Call Stack and Breakpoints (§3.4–§3.9). The state is the
 * window's (useIdeDebug); this view shows it and drives it.
 */
import { useEffect, useRef, useState } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { Button } from "../../primitives/Button";
import { Icon } from "../../primitives/Icon";
import { fill } from "../../../lib/i18n/fill";
import { DebugAgents, type DebugAgentRuns } from "./DebugAgents";
import { DebugBreakpoints } from "./DebugBreakpoints";
import { DebugGrantCard, DebugPermissions } from "./DebugGrant";
import { DebugLaunch } from "./DebugLaunch";
import { DebugSection } from "./DebugSection";
import { DebugSessionBar } from "./DebugSessionBar";
import { DebugStack } from "./DebugStack";
import { DebugVariables } from "./DebugVariables";
import { isGone, MAX_DEBUG_SESSIONS } from "./debug-model";
import { coreErrorText } from "./debug-copy";
import type { IdeDebug } from "./useIdeDebug";
import type { ProgramDebug } from "./useProgramDebug";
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
  /** Opens a conversation's timeline in Agents (§3.13). */
  onOpenTimeline: (sessionId: string) => void;
};

type Props = {
  debug: IdeDebug;
  links: DebugLinks;
  labels: AppCopy;
  /** A request to move the keyboard into the view (⇧⌘D, or F5 with a launch it cannot finish). */
  focusRequest: number;
  /** The project's runs in progress: the Agents held at a boundary are listed under the program debugger (§3.13). */
  agentRuns: DebugAgentRuns;
  onOpenFile: (path: string, line: number) => void;
};

export function DebugView({ debug, links, labels, focusRequest, agentRuns, onOpenFile }: Props) {
  const { config, configError, host, hostId, hostTitle, storageKey, program, inspection } = debug;
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const body = useRef<HTMLDivElement>(null);

  // The keyboard goes to the first empty field of the launch form, else the view's first control.
  useEffect(() => {
    if (focusRequest === 0) return;
    const frame = requestAnimationFrame(() => {
      const root = body.current;
      if (!root) return;
      const empty = Array.from(root.querySelectorAll<HTMLInputElement>(".rd-launch input")).find((input) => !input.value);
      const target = empty ?? root.querySelector<HTMLElement>("button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex='-1'])");
      target?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [focusRequest]);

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
          <button type="button" className="icon-btn is-sm" aria-label={labels.retry} title={labels.retry} onClick={() => { program.reload(); debug.reloadConfig(); }}>
            <Icon name="refresh" size={14} />
          </button>
        </span>
      ) : null}
    </div>
  );

  // The Agents part is the view's last, in every state: an Agent's pause does not depend on the
  // program debugger's configuration, host or grant.
  const shell = (content: JSX.Element) => (
    <section className="ide-view rd-view" aria-label={labels.ideDebug}>
      {head}
      <div ref={body} className="rd-body">
        {content}
        <DebugAgents runs={agentRuns} labels={labels} onOpenTimeline={links.onOpenTimeline} />
      </div>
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
  if (configError) return shell(note(labels.rdReadFailed, configError, <Button size="sm" onClick={debug.reloadConfig}>{labels.retry}</Button>, "is-error"));
  if (!config) return shell(<p className="rd-empty">{labels.rdReading}</p>);
  if (!config.source) {
    return shell(config.discover
      ? note(labels.rdReopenTitle, labels.rdReopenBody, <Button size="sm" variant="primary" onClick={links.onReopenProject}>{labels.rdReopen}</Button>)
      : note(labels.rdNoDebugger, labels.rdNoDebuggerBody, <Button size="sm" onClick={links.onOpenSettings}>{labels.rdOpenSettings}</Button>));
  }

  // §3.2: the conversation debugging hangs under.
  if (host.kind === "none") {
    const reason = host.reason === "external" ? labels.harnessNoDebug
      : host.reason === "otherCheckout" ? labels.rdNoHostOther : host.reason === "noConversation" ? labels.rdNoHostNew : labels.rdNoHostUnknown;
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
  if (program.loadError && !program.state) {
    return shell(<>{hostLine}{note(labels.rdReadFailed, program.loadError, <Button size="sm" onClick={program.reload}>{labels.retry}</Button>, "is-error")}</>);
  }
  if (!program.state) return shell(<>{hostLine}<p className="rd-empty">{labels.rdReading}</p></>);
  const { grant } = program.state;
  if (!grant.enabled) {
    return shell(<>{hostLine}{reopenNote}<DebugGrantCard title={hostTitle} busy={program.busy} labels={labels} onGrant={(next) => void program.grant(next)} />{noticeLine(program, labels)}</>);
  }

  const live = program.live;
  const anyLive = program.sessions.some((session) => !isGone(session));
  const selected = program.selected;

  return shell(
    <>
      {hostLine}
      {reopenNote}
      {selected ? <DebugSessionBar debug={program} labels={labels} onStop={debug.askStop} /> : null}
      {noticeLine(program, labels)}
      <DebugSection key={anyLive ? "live" : "idle"} title={labels.rdLaunch} defaultOpen={!anyLive}>
        {live >= MAX_DEBUG_SESSIONS ? <p className="rd-hint is-warning">{fill(labels.rdLimit, { n: MAX_DEBUG_SESSIONS })}</p> : null}
        <DebugLaunch key={storageKey} root={storageKey} adapters={config.adapters} busy={program.busy || live >= MAX_DEBUG_SESSIONS} labels={labels} onLaunch={(request) => void program.launch(request)} />
        {config.environment ? <p className="rd-hint">{labels.rdFromEnvironment}</p> : null}
      </DebugSection>
      {selected ? (
        <>
          <DebugSection title={labels.rdVariables}>
            <DebugVariables inspection={inspection} labels={labels} />
          </DebugSection>
          <DebugSection title={labels.rdCallStack}>
            <DebugStack inspection={inspection} stoppedThread={selected.threadId} labels={labels} onOpenFrame={onOpenFile} />
          </DebugSection>
          {inspection.view.error ? <p className="rd-hint is-error" role="alert">{inspection.view.error}</p> : null}
        </>
      ) : null}
      <DebugBreakpoints debug={debug} labels={labels} onOpenFile={onOpenFile} />
      <DebugPermissions grant={grant} live={live} busy={program.busy} labels={labels} onGrant={(next) => void program.grant(next)} />
    </>,
  );
}

function noticeLine(program: ProgramDebug, labels: AppCopy) {
  if (!program.notice) return null;
  return (
    <p className={`rd-callout ${program.notice.tone === "error" ? "is-error" : "is-info"}`} role={program.notice.tone === "error" ? "alert" : "status"}>
      <Icon name={program.notice.tone === "error" ? "failed" : "about"} size={13} />
      <span>{program.notice.text}</span>
      <button type="button" className="icon-btn is-sm rd-callout-close" aria-label={labels.close} onClick={program.dismissNotice}>
        <Icon name="close" size={12} />
      </button>
    </p>
  );
}
