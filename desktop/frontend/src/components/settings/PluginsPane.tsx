/*
 * Settings → Plugins (ADR-0012; module-1-shell DESIGN §7.6): Core's in-process extensions, one card
 * each — enablement, lifecycle state, the entry Desktop derives from the plugin's capabilities, whether
 * that entry rides in the activity bar, the manifest's details and the failure record. Enablement is
 * global and Core applies it to the open Engine at once, so a disabled import source leaves the import
 * dialog and the activity bar as soon as its switch flips. The list renders over the app's shared
 * catalog, the one the activity bar reads.
 */
import { useEffect, useId } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import {
  pluginFailureMessage, pluginIcon, pluginStateAlert, pluginStateLabel, pluginStateLocation, pluginStateTone, primaryEntry,
} from "../../lib/plugins";
import { setPluginRailVisible, useHiddenPluginIds } from "../../lib/rail-plugins";
import { formatRelative } from "../../lib/relative-time";
import type { PluginInfo, PluginRuntimeStatus } from "../../types";
import { Icon } from "../primitives/Icon";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
import { PluginContributions } from "../plugins/PluginContributions";
import { SettingRow, SettingSection, SettingSwitch } from "./SettingRow";
import "./plugins.css";

type PaneProps = {
  labels: AppCopy;
  locale: Locale;
  controller: PluginCatalogController;
  /** Runs a plugin's entry: the import dialog on its source. */
  onOpenImport: (sourceId: string) => void;
};

export function PluginsPane({ labels, locale, controller, onOpenImport }: PaneProps) {
  const { catalog, state, error, toggleError } = controller;
  const hidden = useHiddenPluginIds();
  // The Host reports closed codes and a symbolic location; the page says them in the user's language.
  const stateAlert = catalog ? pluginStateAlert(catalog, labels) : "";
  const location = catalog ? pluginStateLocation(catalog, labels) : "";
  const runtime = catalog?.runtime;
  const { reload, busyId } = controller;
  useEffect(() => {
    if (busyId || !runtime?.plugins.some((plugin) => plugin.pending && plugin.state !== "failed")) return;
    const check = window.setTimeout(() => void reload(), 1000);
    return () => window.clearTimeout(check);
  }, [runtime, reload, busyId]);

  if (state === "loading" || state === "idle") return <p className="setting-waiting" role="status">{labels.pluginsLoading}</p>;
  if (state === "error") {
    return (
      <div className="config-notice" role="alert">
        <Icon name="failed" size={15} />
        <div><strong>{labels.pluginsError}</strong>{error && <p>{error}</p>}</div>
      </div>
    );
  }
  const empty = <SettingSection><p className="setting-empty">{labels.pluginsEmpty}</p></SettingSection>;
  if (!catalog) return empty;
  // An empty catalog still carries the enablement alert and location (NEON-SUBWP3-N01).
  if (catalog.plugins.length === 0 && !stateAlert && !location && !runtime) return empty;
  const observed = runtime && new Map(runtime.plugins.map((plugin) => [plugin.pluginId, plugin]));
  const contributionGeneration = runtime && JSON.stringify(runtime.plugins.map(({ pluginId, instanceGeneration, state }) => [pluginId, instanceGeneration, state]));

  return (
    <section className="pane" aria-label={labels.settingsPlugins}>
      {toggleError && <p className="plugin-error" role="alert">{toggleError}</p>}
      {stateAlert && <p className="plugin-error" role="alert">{stateAlert}</p>}
      {catalog.plugins.length === 0 ? empty : (
        <ul className="plugin-list">
          {catalog.plugins.map((plugin) => (
            <PluginRow
              key={plugin.manifest.id}
              plugin={plugin}
              runtime={observed?.get(plugin.manifest.id)}
              labels={labels}
              locale={locale}
              controller={controller}
              shown={!hidden.has(plugin.manifest.id)}
              onOpenImport={onOpenImport}
            />
          ))}
        </ul>
      )}
      <div className="plugin-notes">
        <p className="setting-note">{labels.pluginsLede}</p>
        {location && <p className="setting-note">{labels.pluginsStatePath}: {location}</p>}
      </div>
      {runtime && <PluginContributions key={contributionGeneration} labels={labels} />}
    </section>
  );
}

function PluginRow({ plugin, runtime, labels, locale, controller, shown, onOpenImport }: PaneProps & {
  plugin: PluginInfo;
  runtime?: PluginRuntimeStatus;
  /** The entry rides in the activity bar (a preference of this Mac). */
  shown: boolean;
}) {
  const ids = useId();
  const nameId = `${ids}-name`;
  const manifest = plugin.manifest;
  const entry = primaryEntry(plugin, labels);
  const failures = plugin.failures ?? 0;
  const failure = pluginFailureMessage(plugin, labels);
  const observed = runtime ? { ...plugin, state: runtime.state } : plugin;
  const converged = runtime && !runtime.pending && runtime.enabled === plugin.enabled &&
    (plugin.enabled ? runtime.state === "running" : runtime.state === "disabled");
  const lifecycle = runtime?.state === "draining" ? labels.pluginsRuntimeDraining
    : runtime?.state === "failed" ? labels.pluginsRuntimeFault : pluginStateLabel(observed, labels);
  const canUseImport = runtime ? runtime.state === "running" && plugin.enabled : plugin.enabled;
  const details = [
    { key: "api", label: labels.pluginsAPIVersion, value: String(manifest.apiVersion) },
    { key: "capabilities", label: labels.pluginsCapabilities, value: manifest.capabilities.join(", ") || labels.pluginsNoCapabilities },
    ...(plugin.importSource ? [{ key: "source", label: labels.pluginsImportSource, value: plugin.importSource.id }] : []),
  ];
  return (
    <li className="setting-card" aria-labelledby={nameId}>
      <div className="plugin-head">
        <span className="setting-tile" aria-hidden="true"><Icon name={pluginIcon(manifest.icon)} size={16} /></span>
        <div className="expand-text">
          <span className="expand-title">
            <strong id={nameId} className="expand-name">{manifest.name}</strong>
            {plugin.builtin && <span className="badge">{labels.pluginsBuiltin}</span>}
          </span>
          <span className="expand-meta mono">{manifest.id} · v{manifest.version}</span>
        </div>
        {runtime && runtime.state !== "draining" && runtime.state !== "failed" && (
          <span className="setting-quiet plugin-sync">{converged ? labels.pluginsRuntimeConverged : labels.pluginsRuntimePending}</span>
        )}
        <span className={`setting-state ${pluginStateTone(observed).replace("tone-", "is-")}`}>{lifecycle}</span>
        <SettingSwitch
          checked={plugin.enabled}
          label={manifest.name}
          title={plugin.enabled ? labels.pluginsDisable : labels.pluginsEnable}
          disabled={runtime ? Boolean(controller.busyId) : controller.busyId === manifest.id}
          onChange={() => void controller.toggle(plugin)}
        />
        {manifest.description && <p className="plugin-description">{manifest.description}</p>}
      </div>
      {(failure || failures > 0) && (
        <div className="setting-messages">
          {failure && <p className="plugin-error" role="alert">{failure}</p>}
          {failures > 0 && (
            <p className="setting-quiet">
              {fill(labels.pluginsFailures, { count: failures })}
              {plugin.lastFailureAt && ` · ${fill(labels.pluginsLastFailure, { time: formatRelative(plugin.lastFailureAt, Date.now(), locale) })}`}
            </p>
          )}
        </div>
      )}
      {entry && (
        <>
          <button
            type="button"
            className="plugin-entry"
            aria-label={entry.title}
            aria-describedby={`${ids}-hint`}
            disabled={!canUseImport}
            onClick={() => onOpenImport(entry.sourceId)}
          >
            <span className="setting-row-text">
              <span className="setting-row-title">{entry.title}</span>
              <span id={`${ids}-hint`} className="setting-row-hint">{canUseImport ? entry.hint : labels.pluginEntryDisabled}</span>
            </span>
            <Icon name="expand" size={14} className="expand-caret" />
          </button>
          <SettingRow title={labels.pluginRailShow} titleId={`${ids}-rail`} hint={labels.pluginRailShowHint}>
            {/* Each plugin has this switch: the plugin's name tells them apart. */}
            <SettingSwitch checked={shown} labelledBy={`${ids}-rail ${nameId}`} disabled={!plugin.enabled} onChange={(next) => setPluginRailVisible(manifest.id, next)} />
          </SettingRow>
        </>
      )}
      <dl className="plugin-meta">
        {details.map((detail) => <div key={detail.key}><dt>{detail.label}</dt><dd className="mono">{detail.value}</dd></div>)}
      </dl>
    </li>
  );
}
