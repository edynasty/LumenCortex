import { useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { INSPECTOR_DOCK_MIN } from "../../components/app-shell/AppShell";
import type { SettingsPane } from "../../components/settings/SettingsSheet";
import { requestSettingsReveal } from "../../components/settings/settings-reveal-request";
import { bridge, onIslandOpen, type IslandOpenTarget } from "../../lib/bridge";
import { islandWords } from "../../lib/i18n/island-copy";
import { useIslandPreference } from "../../lib/island-preference";
import { buildAgentConfig } from "../agent-config";
import type { WorkspaceViewProps } from "../workspace-view-props";

type Input = Pick<WorkspaceViewProps,
  "locale" | "policy" | "maxSteps" | "workspace" | "onGo" | "onNewTaskInFolder" | "onPaletteOpenChange" | "onSidebarDrawerOpenChange"
> & {
  projects: { loosePath: string };
  settings: { open: boolean };
};

type Navigation = {
  openSettings: (pane: SettingsPane) => void;
  closeSettings: () => void;
  closeQuickOpen: () => void;
  closeAuxiliary: () => void;
  inAgents: (go: () => void) => void;
};

/** Keep the native island configured and route its selections in the frontmost window. */
export function useIsland(input: Input, navigation: Navigation) {
  const { locale, policy, maxSteps } = input;
  const { enabled, display } = useIslandPreference();
  const config = useMemo(
    () => ({ enabled, display, ...islandWords(locale), run: buildAgentConfig(undefined, policy, maxSteps) }),
    [enabled, display, locale, policy, maxSteps],
  );
  // One at a time: two calls under way may arrive in either order, and the last one is to stand.
  const sent = useRef(Promise.resolve());
  useEffect(() => {
    sent.current = sent.current.then(() => bridge.configureIsland(config)).catch(() => undefined);
  }, [config]);

  const onOpen = ({ action, path, sessionId }: IslandOpenTarget) => {
    if (action === undefined) {
      if (!path?.trim() || !sessionId?.trim()) return;
    } else if (action !== "new" && action !== "update") return;
    navigation.closeQuickOpen();
    input.onPaletteOpenChange(false);
    input.onSidebarDrawerOpenChange(false);
    if (window.innerWidth < INSPECTOR_DOCK_MIN) navigation.closeAuxiliary();
    if (action === "update") {
      navigation.openSettings("about");
      requestSettingsReveal("about.update");
      return;
    }
    if (input.settings.open) navigation.closeSettings();
    if (action === "new") {
      // Like Welcome, use the separate conversation directory only when no project is open.
      const target = input.workspace || input.projects.loosePath;
      if (!target) return input.onNewTaskInFolder();
      navigation.inAgents(() => input.onGo(target, { kind: "new-task" }));
      return;
    }
    input.onGo(path, { kind: "thread", sessionId, view: "conversation" });
  };
  const open = useRef(onOpen);
  useLayoutEffect(() => {
    open.current = onOpen;
  });
  useEffect(() => onIslandOpen((target) => open.current(target)), []);
}
