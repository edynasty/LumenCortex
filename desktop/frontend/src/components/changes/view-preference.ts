import { useCallback, useState } from "react";
import type { DiffMode } from "./rows";

/** How a person likes to read a diff: kept for every thread. */
export type ViewPreference = {
  mode: DiffMode;
  wrap: boolean;
  ignoreBlanks: boolean;
  /** The file list beside the diff, chosen apart for the side panel and the full page. */
  listInPanel: boolean;
  listOnPage: boolean;
};

const KEY = "lcx-changes-view";
const INITIAL: ViewPreference = { mode: "unified", wrap: true, ignoreBlanks: false, listInPanel: false, listOnPage: true };

export function readViewPreference(): ViewPreference {
  let stored: Partial<Record<keyof ViewPreference, unknown>> = {};
  try {
    stored = JSON.parse(localStorage.getItem(KEY) || "{}") ?? {};
  } catch {
    stored = {};
  }
  const flag = (name: Exclude<keyof ViewPreference, "mode">) => (typeof stored[name] === "boolean" ? stored[name] : INITIAL[name]);
  return {
    mode: stored.mode === "split" ? "split" : "unified",
    wrap: flag("wrap"),
    ignoreBlanks: flag("ignoreBlanks"),
    listInPanel: flag("listInPanel"),
    listOnPage: flag("listOnPage"),
  };
}

export function useViewPreference() {
  const [view, setView] = useState(readViewPreference);
  const change = useCallback((patch: Partial<ViewPreference>) => {
    // From storage, not from this view: another open view may have written the other choices since.
    const next = { ...readViewPreference(), ...patch };
    localStorage.setItem(KEY, JSON.stringify(next));
    setView(next);
  }, []);
  return [view, change] as const;
}
