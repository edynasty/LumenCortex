import { useCallback, useState } from "react";
import type { AgentEntry } from "../../types";
import { presetDraft } from "../agent-catalog";

type Options = {
  /** Reads Core's compiled-in specialists; the page passes the catalog controller's loader. */
  loadPresets: () => Promise<AgentEntry[]>;
  /** The current catalog, for the name dedupe. */
  agents: AgentEntry[];
  /** Opens the preset as an unsaved draft; the page asks first when the editor has unsaved edits. */
  onDraft: (draft: AgentEntry) => void;
};

export type AgentPresetsController = {
  open: boolean;
  presets: AgentEntry[] | null;
  loading: boolean;
  error: string;
  toggle: () => Promise<void>;
  close: () => void;
  pick: (preset: AgentEntry) => void;
};

/**
 * The preset panel's state: the list is read on first open and kept, and a pick never writes
 * anything. A preset is turned into an unsaved draft, so the user still reviews and saves it.
 */
export function useAgentPresets({ loadPresets, agents, onDraft }: Options): AgentPresetsController {
  const [open, setOpen] = useState(false);
  const [presets, setPresets] = useState<AgentEntry[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const toggle = useCallback(async () => {
    if (open) {
      setOpen(false);
      return;
    }
    setOpen(true);
    if (presets || loading) return;
    setLoading(true);
    setError("");
    try {
      setPresets(await loadPresets());
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setLoading(false);
    }
  }, [loadPresets, loading, open, presets]);

  const pick = useCallback((preset: AgentEntry) => {
    setOpen(false);
    onDraft(presetDraft(preset, agents));
  }, [agents, onDraft]);

  return {
    open,
    presets,
    loading,
    error,
    toggle,
    close: () => setOpen(false),
    pick,
  };
}
