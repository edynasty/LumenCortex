import { useEffect, useMemo, useRef } from "react";
import { bridge, onIslandOpen } from "../../lib/bridge";
import type { Locale } from "../../lib/i18n/app-copy";
import { islandWords } from "../../lib/i18n/island-copy";
import { useIslandPreference } from "../../lib/island-preference";
import type { AgentPolicy } from "../../types";
import { buildAgentConfig } from "../agent-config";

type Input = {
  locale: Locale;
  /** The composer's policy and step limit: what a run goes on with after an approval outside the thread. */
  policy: AgentPolicy;
  maxSteps: number;
  /** Shows the thread the user opened from the island. The window is already in front. */
  onOpen: (path: string, sessionId: string) => void;
};

/**
 * Keeps the native island (app_island.go) at the user's settings and language, and opens the threads
 * chosen there. The island follows the listed projects by itself.
 */
export function useIsland({ locale, policy, maxSteps, onOpen }: Input) {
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

  const open = useRef(onOpen);
  useEffect(() => {
    open.current = onOpen;
  });
  useEffect(() => onIslandOpen(({ path, sessionId }) => open.current(path, sessionId)), []);
}
