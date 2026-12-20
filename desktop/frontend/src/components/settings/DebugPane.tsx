/*
 * Settings → Debugging (module-4-debug DESIGN §3.1): one switch of this Mac, "Find this Mac's
 * debuggers", and the debuggers the open project was built with. Core builds a project's debugger
 * when the project opens, so a change counts from the next open; until then the pane says so and
 * offers to open the project again. LCX_DEBUG_CONFIG, when set, decides instead and the switch is off
 * limits. Core only probes; it installs nothing.
 */
import { useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { useDebugDiscovery, useProjectOpens } from "../../lib/debug-discovery";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ProgramDebugHost } from "../../lib/program-debug-types";
import { Button } from "../primitives/Button";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import "./debug-pane.css";

export function DebugPane({ labels, where, onReopenProject, onError }: {
  labels: AppCopy;
  where: ScopeWhere;
  /** Opens the project again (the project switch asks first when Agents are running); none without one. */
  onReopenProject?: () => void;
  onError: (message: string) => void;
}) {
  const localDiscover = useDebugDiscovery();
  const opens = useProjectOpens();
  const [host, setHost] = useState<ProgramDebugHost | null>(null);
  const [saving, setSaving] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const request = useRef(0);
  const report = useRef(onError);
  report.current = onError;

  useEffect(() => {
    const id = ++request.current;
    bridge.programDebugHost().then(
      (next) => { if (id === request.current) setHost(next); },
      (cause) => { if (id === request.current) report.current(String(cause)); },
    );
    return () => { request.current++; };
  }, [localDiscover, opens, where.workspace, refresh]);

  const discover = host?.revision !== undefined ? host.discover : localDiscover;
  const toggle = async () => {
    const id = request.current;
    setSaving(true);
    try {
      if (host?.revision !== undefined) {
        const next = await bridge.setDaemonProgramDebugDiscovery(!discover, host.revision);
        if (id === request.current) setHost(next);
        else setRefresh((value) => value + 1);
      } else {
        await bridge.setProgramDebugDiscovery(!discover);
      }
    } catch (cause) {
      onError(String(cause));
      // Refresh the shown preference without resending the refused mutation.
      if (host?.revision !== undefined) setRefresh((value) => value + 1);
    } finally {
      setSaving(false);
    }
  };

  const environment = host?.environment ?? false;
  // The open project was built with discovery the other way round from the switch now.
  const opened = host ? host.source === "setting" : false;
  const pending = Boolean(where.workspace) && host !== null && !environment && opened !== discover;

  return (
    <div className="pane">
      <section className="pane-section" data-setting="debug.discover">
        <h4>{labels.settingsDebugFindTitle}<ScopeTag scope="local" labels={labels} where={where} /></h4>
        <div className="setting-row">
          <span className="debug-setting-text">
            <span id="settings-debug-discover">{labels.settingsDebugDiscover}</span>
            <small>{environment ? labels.settingsDebugEnvironment : labels.settingsDebugDiscoverHint}</small>
          </span>
          <button
            type="button"
            className="switch"
            role="switch"
            aria-checked={discover}
            aria-labelledby="settings-debug-discover"
            disabled={environment || saving || host === null}
            onClick={() => void toggle()}
          >
            <span />
          </button>
        </div>
        {pending ? (
          <div className="debug-pane-pending" role="status">
            <span>{labels.rdReopenBody}</span>
            {onReopenProject ? <Button size="sm" onClick={onReopenProject}>{labels.rdReopen}</Button> : null}
          </div>
        ) : (
          <p className="pane-hint">{labels.effectNextOpen}</p>
        )}
      </section>
      <section className="pane-section" data-setting="debug.adapters" aria-labelledby="settings-debug-adapters">
        <h4 id="settings-debug-adapters">{labels.settingsDebugAdapters}</h4>
        {!where.workspace ? (
          <p className="pane-hint">{labels.settingsNoProject}</p>
        ) : host === null ? (
          <p className="pane-hint">{labels.rdReading}</p>
        ) : !host.source ? (
          <p className="pane-hint">{labels.settingsDebugNone}</p>
        ) : (
          <ul className="debug-adapters" role="list">
            {host.adapters.map((adapter) => (
              <li key={adapter.id} className="debug-adapter">
                <span className="debug-adapter-name">{adapter.id}</span>
                <span className="debug-adapter-language">{adapter.language}</span>
                <span className={`badge ${adapter.available ? "tone-ok" : "tone-warn"}`}>
                  {adapter.available ? [labels.settingsDebugAvailable, adapter.version].filter(Boolean).join(" ") : labels.rdAdapterUnavailable}
                </span>
                {!adapter.available && adapter.reason ? <p className="debug-adapter-reason">{adapter.reason}</p> : null}
              </li>
            ))}
          </ul>
        )}
        {host?.discoveryFailed ? <p className="pane-hint" role="status">{labels.settingsDebugDiscoveryFailed}</p> : null}
        <p className="pane-hint">{labels.settingsDebugPathNote}</p>
      </section>
    </div>
  );
}
