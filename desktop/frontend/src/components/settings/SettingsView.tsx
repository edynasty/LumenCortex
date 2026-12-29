/*
 * Settings: the product's real configuration surfaces (appearance, the provider/model catalogue, agents,
 * tool permissions, MCP servers, skills, plugins, workspace trust, keyboard shortcuts and identity). One
 * view with two hosts: the sheet over the welcome screen, and a tab in the main pane while a project is
 * open. Search sits over the navigation (module-1-shell DESIGN §7.7) and shows its results in place of
 * the pane, which stays mounted underneath: clearing the query returns to the pane as it was, scroll
 * position included.
 */
import { useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react";
import type { AgentCatalogController } from "../../app/hooks/useAgentCatalog";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import type { ThemePreference } from "../../lib/theme";
import type { ConfigState, Health, SessionRuntimeView } from "../../types";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { PANE_SCOPE, type SettingEntry } from "./settings-registry";
import { paneIcon, paneTitle, SettingsNav } from "./SettingsNav";
import { SettingsPaneBody } from "./SettingsPaneBody";
import { SettingsSearchField, SettingsSearchResults, useSettingsSearch } from "./SettingsSearch";
import { useSettingsReveal } from "./useSettingsReveal";
import { takeSettingsReveal, useSettingsRevealRequest } from "./settings-reveal-request";

export type SettingsPane =
  | "general" | "models" | "agents" | "permissions" | "mcp" | "skills" | "plugins" | "debug" | "workspace" | "shortcuts" | "about";

export type SettingsViewProps = {
  host: "sheet" | "tab";
  pane: SettingsPane;
  locale: Locale;
  labels: AppCopy;
  themePreference: ThemePreference;
  workspace: string;
  config: ConfigState;
  configFailed?: boolean;
  notice?: ReactNode;
  trusting: boolean;
  health?: Health;
  /** The app's plugin catalog, shared with the rail so enablement updates both. */
  plugins: PluginCatalogController;
  /** Core's agent catalog, shared with every composer's agent choice. */
  agents: AgentCatalogController;
  sessionId: string;
  runtime: SessionRuntimeView;
  onPaneChange: (pane: SettingsPane) => void;
  /** Closes the sheet. Not used by the tab host, which closes with its tab. */
  onClose?: () => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onTrust: () => void;
  onConfigChanged: () => void;
  onError: (message: string) => void;
  /** Runs a plugin's entry: the import dialog on its source. */
  onOpenImport: (sourceId: string) => void;
  /** Opens the project again: a debugger setting counts from the next open. None without a project. */
  onReopenProject?: () => void;
};

export function SettingsView(props: SettingsViewProps) {
  const { pane, labels, workspace } = props;
  const search = useSettingsSearch(props.locale);
  const searching = search.query.trim() !== "";
  const listId = useId();
  const scroll = useRef<HTMLDivElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const layout = useRef<HTMLDivElement>(null);
  const reveal = useSettingsReveal({ pane, scroll, title: titleRef, onPaneChange: props.onPaneChange });
  const where: ScopeWhere = { globalPath: props.config.globalPath, workspace };
  const scope = searching ? undefined : PANE_SCOPE[pane];

  // Results cover the pane at the top of the same scroll area; clearing the query puts the pane back
  // where it was. The offset is tracked while the pane shows, because once the results replace it the
  // area's offset is already clamped to their height. A pane opened from the results, or another pane,
  // starts at the top and scrolls itself (useSettingsReveal).
  const paneScroll = useRef(0);
  const restore = useRef(false);
  useLayoutEffect(() => {
    const area = scroll.current;
    if (!area) return;
    if (searching) {
      restore.current = true;
      area.scrollTop = 0;
      return;
    }
    if (restore.current) area.scrollTop = paneScroll.current;
    restore.current = false;
  }, [searching]);
  useLayoutEffect(() => {
    paneScroll.current = 0;
    if (scroll.current) scroll.current.scrollTop = 0;
  }, [pane]);

  const open = (entry: SettingEntry) => {
    restore.current = false;
    search.clear();
    reveal(entry);
  };
  const changePane = (next: SettingsPane) => {
    restore.current = false;
    search.clear();
    props.onPaneChange(next);
  };

  // An item asked for from outside (the command palette): the view on screen reveals it. A view that
  // is mounted but hidden (the other workspace's Settings) never takes it; the pane may still be
  // switching in, so the check runs for a few frames.
  const revealRequest = useSettingsRevealRequest();
  const openRef = useRef(open);
  openRef.current = open;
  useEffect(() => {
    if (!revealRequest) return;
    let frame = 0;
    let tries = 0;
    const attempt = () => {
      const area = scroll.current;
      if (area && area.getClientRects().length > 0) {
        const entry = search.entries.find((each) => each.id === revealRequest.id);
        if (takeSettingsReveal(revealRequest) && entry) openRef.current(entry);
        return;
      }
      if (++tries < 12) frame = requestAnimationFrame(attempt);
    };
    attempt();
    return () => cancelAnimationFrame(frame);
  }, [revealRequest, search.entries]);

  // "/" goes to the search field, from anywhere in the view that is not itself taking text.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey || event.isComposing || event.defaultPrevented) return;
      const target = event.target instanceof HTMLElement ? event.target : document.body;
      if (target.isContentEditable || target.matches("input, textarea, select")) return;
      if (target !== document.body && !layout.current?.contains(target)) return;
      if (!layout.current?.getClientRects().length) return;
      const field = layout.current.querySelector<HTMLInputElement>(".settings-search-input");
      if (!field) return;
      event.preventDefault();
      field.focus();
      field.select();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);

  return (
    <div className={props.host === "tab" ? "settings-page" : "settings-view"} role={props.host === "tab" ? "region" : undefined} aria-label={props.host === "tab" ? labels.settings : undefined}>
      <div ref={layout} className="settings-layout">
        <SettingsSearchField search={search} labels={labels} listId={listId} onOpen={open} />
        <SettingsNav pane={pane} locale={props.locale} labels={labels} workspace={workspace} onPaneChange={changePane} />
        {props.host === "sheet" && props.onClose && <IconButton className="settings-close" icon={<Icon name="close" />} label={labels.close} onClick={props.onClose} />}
        <div
          ref={scroll}
          className="settings-scroll"
          onScroll={() => {
            if (!searching && scroll.current) paneScroll.current = scroll.current.scrollTop;
          }}
        >
          <div className="settings-column">
            <header className="settings-title">
              <h3 ref={titleRef} tabIndex={-1}>{searching ? labels.settingsSearchResults : paneTitle(pane, labels)}</h3>
              {scope && <ScopeTag scope={scope} labels={labels} where={where} />}
            </header>
            {props.notice}
            {searching && (
              <SettingsSearchResults
                search={search}
                labels={labels}
                listId={listId}
                where={where}
                paneTitle={(entry) => paneTitle(entry.pane, labels)}
                paneIcon={(entry) => paneIcon(entry.pane)}
                onOpen={open}
              />
            )}
            <div className="settings-pane-body" hidden={searching}>
              <SettingsPaneBody {...props} />
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
