import { useCallback, useMemo, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";

const MAX_CONTEXT_PATHS = 32;

type Options = {
  workspace: string;
  workspaceGeneration?: number;
  sessionId?: string;
  setError: Dispatch<SetStateAction<string>>;
};

export function useContextAttachments({ workspace, workspaceGeneration, sessionId, setError }: Options) {
  const owner = useMemo(() => ({}), [workspace, workspaceGeneration, sessionId]);
  const currentOwner = useRef(owner);
  const [paths, setPaths] = useState<string[]>([]);
  // A native file picker can finish after the person switches conversations. Its paths
  // must not silently become resources for another executor, even after A → B → A.
  if (owner !== currentOwner.current) {
    currentOwner.current = owner;
    setPaths([]);
  }

  const merge = useCallback((incoming: string[]) => {
    if (owner === currentOwner.current) setPaths((current) => Array.from(new Set([...current, ...incoming])).slice(0, MAX_CONTEXT_PATHS));
  }, [owner]);

  const pickFiles = useCallback(async () => {
    if (!workspace) return;
    try {
      merge(await bridge.pickContextFiles());
    } catch (err) {
      if (owner === currentOwner.current) setError(String(err));
    }
  }, [merge, owner, setError, workspace]);

  const pickDirectory = useCallback(async () => {
    if (!workspace) return;
    try {
      merge(await bridge.pickContextDirectory());
    } catch (err) {
      if (owner === currentOwner.current) setError(String(err));
    }
  }, [merge, owner, setError, workspace]);

  const remove = useCallback((path: string) => {
    setPaths((current) => current.filter((item) => item !== path));
  }, []);

  const clear = useCallback(() => {
    setPaths([]);
  }, []);

  return {
    paths,
    pickFiles,
    pickDirectory,
    remove,
    clear,
  };
}
