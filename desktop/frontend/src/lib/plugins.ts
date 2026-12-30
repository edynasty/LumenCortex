/*
 * Plugin presentation shared by Settings → Plugins and the activity bar: the icon name
 * mapping, the lifecycle labels and the entries Desktop derives from a plugin's capabilities.
 * Core exposes capabilities, not UI contributions, so an entry exists only for a capability
 * Desktop knows how to run.
 */
import type { IconName } from "../components/primitives/icons";
import type { PluginCatalog, PluginInfo, PluginState } from "../types";
import type { AppCopy } from "./i18n/app-copy";

// The semantic names a manifest may carry (manifest.icon). Anything else falls back to the
// generic plugin glyph, so a newer Core never shows a broken or invented icon.
const PLUGIN_ICONS: Record<string, IconName> = {
  import: "import",
};

export function pluginIcon(name?: string): IconName {
  return (name && PLUGIN_ICONS[name]) || "plugin";
}

export const PLUGIN_STATE_LABEL: Record<PluginState, keyof AppCopy> = {
  registered: "pluginsStateRegistered",
  running: "pluginsStateRunning",
  disabled: "pluginsStateDisabled",
  stopped: "pluginsStateStopped",
  failed: "pluginsStateFailed",
};

// The shared badge tones: a failure reads as a problem, a running plugin as healthy.
export const PLUGIN_STATE_TONE: Record<PluginState, string> = {
  registered: "tone-accent",
  running: "tone-ok",
  disabled: "",
  stopped: "",
  failed: "tone-bad",
};

function knownState(state: string): state is PluginState {
  return Object.hasOwn(PLUGIN_STATE_LABEL, state);
}

/** The lifecycle badge text; a state a newer Core reports reads as unknown, never blank. */
export function pluginStateLabel(plugin: PluginInfo, labels: AppCopy): string {
  return knownState(plugin.state) ? labels[PLUGIN_STATE_LABEL[plugin.state]] as string : labels.pluginsStateUnknown;
}

/** The lifecycle badge tone; an unknown state stays neutral. */
export function pluginStateTone(plugin: PluginInfo): string {
  return knownState(plugin.state) ? PLUGIN_STATE_TONE[plugin.state] : "";
}

/**
 * The Host's closed codes as the page says them. Any recorded failure, a newer code included, is
 * the localized failure note: the code itself is never shown.
 */
export function pluginFailureMessage(plugin: PluginInfo, labels: AppCopy): string {
  return plugin.error ? labels.pluginsFailureRecorded : "";
}

/** The catalog-level alert: an unreadable enablement document, whatever code the Host used. */
export function pluginStateAlert(catalog: PluginCatalog, labels: AppCopy): string {
  return !catalog.stateReadable || catalog.stateError ? labels.pluginsStateUnreadable : "";
}

/** Where enablement lives, as a location hint: the global plugins file, or a generic Core location. */
export function pluginStateLocation(catalog: PluginCatalog, labels: AppCopy): string {
  if (!catalog.statePath) return "";
  return catalog.statePath.kind === "global_plugins_file" ? labels.pluginsStateLocationGlobal : labels.pluginsStateLocationOther;
}

/** A plugin's entry: what Settings → Plugins offers to run and the activity bar can pin. */
export type PluginEntry = {
  plugin: PluginInfo;
  title: string;
  /** One line under the title in Settings → Plugins: what running the entry does. */
  hint: string;
  /** The import source the entry opens; empty when Core reports none (the plugin is not running). */
  sourceId: string;
};

/** The entry the rail pins: today only a session-import entry. */
export function primaryEntry(plugin: PluginInfo, labels: AppCopy): PluginEntry | null {
  if (!plugin.manifest.capabilities.includes("session-import")) return null;
  return { plugin, title: labels.pluginEntryImport, hint: labels.pluginEntryImportHint, sourceId: plugin.importSource?.id ?? "" };
}

/** Only running entries with a real source can be invoked. An empty id opens the aggregate. */
export function railPlugins(plugins: PluginInfo[], hidden: ReadonlySet<string>, labels: AppCopy): PluginEntry[] {
  return plugins
    .filter((plugin) => plugin.enabled && plugin.state === "running" && plugin.importSource?.id && !hidden.has(plugin.manifest.id))
    .map((plugin) => primaryEntry(plugin, labels))
    .filter((entry): entry is PluginEntry => entry !== null);
}
