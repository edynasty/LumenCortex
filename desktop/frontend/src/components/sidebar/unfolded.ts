import { useCallback, useEffect, useState } from "react";

const KEY = "lcx-projects-unfolded";
/** A project nobody has folded or unfolded yet shows its threads when it is among the first ones. */
const OPEN_AT_FIRST = 3;

function saved(): Record<string, boolean> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(KEY) ?? "{}");
    return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, boolean> : {};
  } catch {
    return {};
  }
}

/** Which projects show their threads, kept across restarts. Opening a project unfolds it. */
export function useUnfolded(workspace: string) {
  const [choices, setChoices] = useState(saved);
  const choose = useCallback((path: string, open: boolean) => {
    setChoices((current) => {
      if (current[path] === open) return current;
      const next = { ...current, [path]: open };
      localStorage.setItem(KEY, JSON.stringify(next));
      return next;
    });
  }, []);
  useEffect(() => {
    if (workspace) choose(workspace, true);
  }, [workspace, choose]);
  return [(path: string, index: number) => choices[path] ?? index < OPEN_AT_FIRST, choose] as const;
}
