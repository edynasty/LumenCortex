/*
 * Core's plugin catalog and enablement (ADR-0012), read by Settings → Plugins and the rail: the
 * switch writes first and re-reads, because Core may refuse the change and its state is the truth.
 * Both read the same controller, so enabling or disabling a plugin updates the rail at once.
 *
 * The catalog belongs to one open workspace (its root and Go generation). Opening another project,
 * or reopening this one, clears the catalog at once, and a read that answers for an owner the
 * window has left, or that an even newer read has overtaken, is dropped. A toggle belongs to the
 * owner it started for: once the window has left that owner, its follow-up read is never sent (so it
 * cannot overtake the new owner's read, or read with no workspace), and its busy switch and error
 * are hidden from the new owner's first render.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { PluginCatalog, PluginInfo } from "../../types";

export type PluginCatalogState = "idle" | "loading" | "ready" | "error";

export type PluginCatalogController = {
  catalog: PluginCatalog | null;
  state: PluginCatalogState;
  error: string;
  busyId: string;
  toggleError: string;
  reload: () => Promise<void>;
  toggle: (plugin: PluginInfo) => Promise<void>;
};

type View = { owner: string; catalog: PluginCatalog | null; state: PluginCatalogState; error: string };
/** A toggle's busy plugin and refusal, stamped with the owner the toggle started for. */
type Toggle = { owner: string; busyId: string; error: string };

export function usePluginCatalog({ workspace, workspaceGeneration, labels, onError }: {
  /** Core refuses plugin calls without an open workspace, so the read waits for one. */
  workspace: string;
  /** The Go generation of that workspace: a reopen is a new owner even on the same root. */
  workspaceGeneration?: number;
  labels: AppCopy;
  onError: (message: string) => void;
}): PluginCatalogController {
  const owner = workspace ? JSON.stringify([workspace, workspaceGeneration ?? 0]) : "";
  const [view, setView] = useState<View>({ owner, catalog: null, state: owner ? "loading" : "idle", error: "" });
  const [toggleView, setToggleView] = useState<Toggle>({ owner, busyId: "", error: "" });
  const ownerRef = useRef(owner);
  ownerRef.current = owner;
  const seq = useRef(0);

  const reload = useCallback(async () => {
    // A reload for an owner the window has left neither reads nor overtakes the current owner's read.
    if (ownerRef.current !== owner) return;
    if (!owner) {
      setView({ owner, catalog: null, state: "idle", error: "" });
      return;
    }
    const mine = ++seq.current;
    const current = () => mine === seq.current && ownerRef.current === owner;
    try {
      const catalog = await bridge.plugins();
      if (current()) setView({ owner, catalog, state: "ready", error: "" });
    } catch (err) {
      if (current()) setView({ owner, catalog: null, state: "error", error: String(err) });
    }
  }, [owner]);

  useEffect(() => {
    void reload();
  }, [reload]);

  const toggle = useCallback(async (plugin: PluginInfo) => {
    const started = owner;
    if (!started || ownerRef.current !== started) return;
    setToggleView({ owner: started, busyId: plugin.manifest.id, error: "" });
    try {
      await bridge.setPluginEnabled(plugin.manifest.id, !plugin.enabled);
      // The window moved on while Core wrote: the new owner reads its own catalog.
      if (ownerRef.current !== started) return;
      await reload();
    } catch (err) {
      if (ownerRef.current !== started) return;
      // Core has no structured detail for this CAS conflict; Wails preserves the code and message.
      const message = String(err).includes("PRECONDITION_FAILED: plugins.json changed concurrently")
        ? labels.pluginsDesiredConflict : String(err);
      setToggleView({ owner: started, busyId: "", error: `${labels.pluginsToggleError}: ${message}` });
      onError(message);
      return;
    }
    if (ownerRef.current === started) setToggleView({ owner: started, busyId: "", error: "" });
  }, [owner, labels.pluginsDesiredConflict, labels.pluginsToggleError, onError, reload]);

  // Until the effect re-reads, a view kept from the previous owner reads as loading, never as theirs;
  // a toggle kept from the previous owner shows neither a busy switch nor its refusal.
  const shown: View = view.owner === owner ? view : { owner, catalog: null, state: owner ? "loading" : "idle", error: "" };
  const ownToggle = toggleView.owner === owner;
  return {
    catalog: shown.catalog, state: shown.state, error: shown.error,
    busyId: ownToggle ? toggleView.busyId : "", toggleError: ownToggle ? toggleView.error : "",
    reload, toggle,
  };
}
