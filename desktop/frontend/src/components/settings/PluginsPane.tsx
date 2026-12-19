/*
 * Settings → Plugins (ADR-0012; module-1-shell DESIGN §7.6): Core's in-process extensions, one row
 * each — enablement, lifecycle state, the entry Desktop derives from the plugin's capabilities, whether
 * that entry rides in the activity bar, the manifest's details and the failure record. Enablement is
 * global and Core applies it to the open Engine at once, so a disabled import source leaves the import
 * dialog and the activity bar as soon as its switch flips. The list renders over the app's shared
 * catalog, the one the activity bar reads.
 */
import { useId } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import {
  pluginFailureMessage, pluginIcon, pluginStateAlert, pluginStateLabel, pluginStateLocation, pluginStateTone, primaryEntry,
} from "../../lib/plugins";
import { setPluginRailVisible, useHiddenPluginIds } from "../../lib/rail-plugins";
import { formatRelative } from "../../lib/relative-time";
import type { PluginInfo } from "../../types";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { LoadingState } from "../primitives/LoadingState";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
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

  if (state === "loading" || state === "idle") return <LoadingState label={labels.pluginsLoading} />;
  if (state === "error") {
    return <EmptyState icon={<Icon name="failed" size={18} />} title={labels.pluginsError} body={error} />;
  }
  const empty = <EmptyState icon={<Icon name="plugin" size={18} />} title={labels.pluginsEmpty} />;
  if (!catalog) return empty;
  // An empty catalog still carries the enablement alert and location (NEON-SUBWP3-N01).
  if (catalog.plugins.length === 0 && !stateAlert && !location) return empty;

  return (
    <section className="pane" aria-label={labels.settingsPlugins}>
      <p className="pane-intro">{labels.pluginsLede}</p>
      {toggleError && <p className="plugin-error" role="alert">{toggleError}</p>}
      {stateAlert && <p className="plugin-error" role="alert">{stateAlert}</p>}
      {catalog.plugins.length === 0 ? empty : <ul className="plugin-list">
        {catalog.plugins.map((plugin) => (
          <PluginRow
            key={plugin.manifest.id}
            plugin={plugin}
            labels={labels}
            locale={locale}
            controller={controller}
            shown={!hidden.has(plugin.manifest.id)}
            onOpenImport={onOpenImport}
          />
        ))}
      </ul>}
      {location && <p className="pane-hint">{labels.pluginsStatePath}: {location}</p>}
    </section>
  );
}

function PluginRow({ plugin, labels, locale, controller, shown, onOpenImport }: PaneProps & {
  plugin: PluginInfo;
  /** The entry rides in the activity bar (a preference of this Mac). */
  shown: boolean;
}) {
  const ids = useId();
  const nameId = `${ids}-name`;
  const manifest = plugin.manifest;
  const entry = primaryEntry(plugin, labels);
  const failures = plugin.failures ?? 0;
  const failure = pluginFailureMessage(plugin, labels);
  return (
    <li className={`plugin-row ${plugin.state === "failed" ? "is-failed" : ""}`} aria-labelledby={nameId}>
      <div className="plugin-head">
        <span className="plugin-glyph" aria-hidden><Icon name={pluginIcon(manifest.icon)} size={16} /></span>
        <span className="plugin-heading">
          <span className="plugin-title">
            <strong id={nameId}>{manifest.name}</strong>
            {plugin.builtin && <span className="badge">{labels.pluginsBuiltin}</span>}
            <span className={`badge ${pluginStateTone(plugin)}`}>{pluginStateLabel(plugin, labels)}</span>
          </span>
          <span className="mono plugin-id">{manifest.id} · v{manifest.version}</span>
        </span>
        <button
          type="button"
          className="switch"
          role="switch"
          aria-checked={plugin.enabled}
          aria-label={manifest.name}
          title={plugin.enabled ? labels.pluginsDisable : labels.pluginsEnable}
          disabled={controller.busyId === manifest.id}
          onClick={() => void controller.toggle(plugin)}
        >
          <span />
        </button>
      </div>
      {manifest.description && <p className="plugin-description">{manifest.description}</p>}
      {entry && (
        <div className="plugin-entry-block">
          <button
            type="button"
            className="plugin-entry"
            aria-label={entry.title}
            aria-describedby={`${ids}-hint`}
            disabled={!plugin.enabled}
            onClick={() => onOpenImport(entry.sourceId)}
          >
            <span className="plugin-entry-icon"><Icon name={pluginIcon(manifest.icon)} size={15} /></span>
            <span className="plugin-entry-text">
              <span className="plugin-entry-title">{entry.title}</span>
              <span id={`${ids}-hint`} className="plugin-entry-hint">{plugin.enabled ? entry.hint : labels.pluginEntryDisabled}</span>
            </span>
            <Icon name="expand" size={14} className="plugin-entry-chevron" />
          </button>
          <div className="plugin-setting">
            <span className="plugin-setting-text">
              <span id={`${ids}-rail`}>{labels.pluginRailShow}</span>
              <span className="plugin-setting-hint">{labels.pluginRailShowHint}</span>
            </span>
            <button
              type="button"
              className="switch"
              role="switch"
              aria-checked={shown}
              // Each plugin has this switch: the plugin's name tells them apart.
              aria-labelledby={`${ids}-rail ${nameId}`}
              disabled={!plugin.enabled}
              onClick={() => setPluginRailVisible(manifest.id, !shown)}
            >
              <span />
            </button>
          </div>
        </div>
      )}
      <dl className="plugin-meta">
        <div>
          <dt>{labels.pluginsAPIVersion}</dt>
          <dd className="mono">{manifest.apiVersion}</dd>
        </div>
        <div>
          <dt>{labels.pluginsCapabilities}</dt>
          <dd className="mono">{manifest.capabilities.length > 0 ? manifest.capabilities.join(", ") : labels.pluginsNoCapabilities}</dd>
        </div>
        {plugin.importSource && (
          <div>
            <dt>{labels.pluginsImportSource}</dt>
            <dd className="mono">{plugin.importSource.id}</dd>
          </div>
        )}
      </dl>
      {(failure || failures > 0) && (
        <div className="plugin-failure">
          {failure && <p className="plugin-error" role="alert">{failure}</p>}
          {failures > 0 && (
            <p className="plugin-failure-count">
              {fill(labels.pluginsFailures, { count: failures })}
              {plugin.lastFailureAt && ` · ${fill(labels.pluginsLastFailure, { time: formatRelative(plugin.lastFailureAt, Date.now(), locale) })}`}
            </p>
          )}
        </div>
      )}
    </li>
  );
}
