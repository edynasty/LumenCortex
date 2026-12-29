/*
 * Settings → Debugging (module-4-debug DESIGN §3.1): one switch, the daemon's "Find this Mac's
 * debuggers", and the debuggers the open project was built with. Core builds a project's debugger
 * when the project opens, so a change counts from the next open; until then the pane says so and
 * offers to open the project again. LCX_DEBUG_CONFIG, when set, decides instead and the switch is off
 * limits. Core only probes; it installs nothing.
 */
import { useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { useProjectOpens } from "../../lib/debug-discovery";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { ProgramDebugHost } from "../../lib/program-debug-types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { settingsCopy } from "./settings-copy";
import { InfoTip, SettingRow, SettingSection, SettingSwitch } from "./SettingRow";

export function DebugPane({ locale, labels, where, onReopenProject, onError }: {
  locale: Locale;
  labels: AppCopy;
  where: ScopeWhere;
  /** Opens the project again (the project switch asks first when Agents are running); none without one. */
  onReopenProject?: () => void;
  onError: (message: string) => void;
}) {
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
  }, [opens, where.workspace, refresh]);

  const discover = host?.discover ?? false;
  const toggle = async () => {
    if (!host) return;
    const id = request.current;
    setSaving(true);
    try {
      const next = await bridge.setDaemonProgramDebugDiscovery(!discover, host.revision ?? "");
      if (id === request.current) setHost(next);
      else setRefresh((value) => value + 1);
    } catch (cause) {
      onError(String(cause));
      // Refresh the shown preference without resending the refused mutation.
      setRefresh((value) => value + 1);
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
      <SettingSection title={labels.settingsDebugFindTitle} anchor="debug.discover" scope={<ScopeTag scope="local" labels={labels} where={where} />}
        note={pending ? undefined : labels.effectNextOpen}>
        <SettingRow
          title={labels.settingsDebugDiscover}
          titleId="settings-debug-discover"
          hint={environment ? labels.settingsDebugEnvironment : labels.settingsDebugDiscoverHint}
        >
          <SettingSwitch checked={discover} labelledBy="settings-debug-discover" disabled={environment || saving || host === null} onChange={() => void toggle()} />
        </SettingRow>
        {pending && (
          <div className="setting-callout" role="status">
            <Icon name="stale" size={14} />
            <span>{labels.rdReopenBody}</span>
            {onReopenProject ? <Button size="sm" onClick={onReopenProject}>{labels.rdReopen}</Button> : null}
          </div>
        )}
      </SettingSection>
      <SettingSection
        title={labels.settingsDebugAdapters}
        anchor="debug.adapters"
        info={<InfoTip label={fill(settingsCopy[locale].moreAbout, { title: labels.settingsDebugAdapters })}>{labels.settingsDebugPathNote}</InfoTip>}
      >
        {!where.workspace ? (
          <p className="setting-empty">{labels.settingsNoProject}</p>
        ) : host === null ? (
          <p className="setting-empty setting-waiting">{labels.rdReading}</p>
        ) : !host.source ? (
          <p className="setting-empty">{labels.settingsDebugNone}</p>
        ) : host.adapters.map((adapter) => (
          <SettingRow key={adapter.id} title={<><span className="mono">{adapter.id}</span> <span className="setting-quiet">{adapter.language}</span></>}
            hint={!adapter.available ? adapter.reason : undefined}>
            <span className={`setting-state ${adapter.available ? "is-ok" : "is-warn"}`}>
              {adapter.available ? [labels.settingsDebugAvailable, adapter.version].filter(Boolean).join(" ") : labels.rdAdapterUnavailable}
            </span>
          </SettingRow>
        ))}
        {host?.discoveryFailed ? <p className="setting-empty" role="status">{labels.settingsDebugDiscoveryFailed}</p> : null}
      </SettingSection>
    </div>
  );
}
