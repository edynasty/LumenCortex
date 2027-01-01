import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { IMPORT_LIST_LIMIT, type ImportGroup, type ImportSelection } from "../../lib/omp-import";
import { isWorkspaceUntrusted } from "../../lib/region-error";
import type { ImportPreview, ImportSource } from "../../types";

export type OmpLoadState = "idle" | "loading" | "ready" | "error";

// Stale handles identify a specific revision. Neither preview nor commit can reuse one.
function staleHandle(error: unknown) {
  return /^(?:Error: )?(?:PRECONDITION_FAILED|NOT_FOUND|CURSOR_EXPIRED):/.test(String(error));
}

type Options = {
  all: boolean;
  query: string;
  initialSourceId?: string;
  eligible?: readonly string[];
  onUntrusted: () => void;
};

// A dialog owns exactly one opening in one workspace. Never retain source handles across openings.
// The plugin catalog controls eligibility; ImportSources confirms what is actually running now.
export function useOmpImport({ all, query, initialSourceId = "", eligible, onUntrusted }: Options) {
  const [sources, setSources] = useState<ImportSource[] | null>(null);
  const [sourcesError, setSourcesError] = useState("");
  const [sourceId, setSourceId] = useState(initialSourceId);
  const [reload, setReload] = useState(0);
  const [retry, setRetry] = useState(0);
  const [selection, setSelection] = useState<ImportSelection | null>(null);
  const [preview, setPreview] = useState<ImportPreview | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState("");
  const alive = useRef(false);
  const submitting = useRef(false);
  useLayoutEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);

  useEffect(() => {
    let current = true;
    setSourcesError("");
    // Allow an immediately discarded mount to settle before starting a host read.
    queueMicrotask(() => {
      if (!current) return;
      bridge.importSources().then((rows) => {
        if (!current) return;
        const available = eligible ? rows.filter(({ id }) => eligible.includes(id)) : rows;
        // A named plugin disappearing must never start another plugin's read on its behalf.
        setSources(initialSourceId && !available.some(({ id }) => id === initialSourceId) ? [] : available);
      }, (error) => {
        if (!current) return;
        if (isWorkspaceUntrusted(error)) onUntrusted();
        else setSourcesError(String(error));
      });
    });
    return () => { current = false; };
  }, [initialSourceId, eligible, reload, onUntrusted]);

  const request = useMemo(() => ({
    sources: sourceId ? sources?.filter(({ id }) => id === sourceId) : sources,
    all, query, retry,
  }), [sources, sourceId, all, query, retry]);
  const [result, setResult] = useState<{ request: typeof request; groups: ImportGroup[] } | null>(null);
  const groups = result?.request === request ? result.groups : [];
  const loading = !sources || groups.length < (request.sources?.length ?? 0);

  useEffect(() => {
    const pending = request.sources;
    if (!pending?.length) return;
    let current = true;
    let next = 0;
    const completed = new Map<string, ImportGroup>();
    async function scan() {
      // A few slow roots must not block results from the others, nor start unbounded I/O.
      while (current && pending && next < pending.length) {
        const source = pending[next++];
        let group: ImportGroup;
        try {
          const sessions = await bridge.importSessions(source.id, { all: request.all, query: request.query, limit: IMPORT_LIST_LIMIT });
          group = { source, sessions };
        } catch (error) {
          if (!current) return;
          // Trust gates the whole workspace, not an individual plugin. Stop the other workers
          // before the sheet unmounts so no more queued sources start a read.
          if (isWorkspaceUntrusted(error)) {
            current = false;
            onUntrusted();
            return;
          }
          group = { source, sessions: [], error: String(error) };
        }
        if (!current) return;
        completed.set(source.id, group);
        setResult({ request, groups: pending.flatMap(({ id }) => completed.get(id) ?? []) });
      }
    }
    const start = () => {
      for (let i = 0; i < Math.min(3, pending.length); i++) void scan();
    };
    // Invalidate the old list immediately, but coalesce keystrokes before touching source files.
    const timer = request.query ? window.setTimeout(start, 180) : undefined;
    if (timer === undefined) start();
    return () => { current = false; window.clearTimeout(timer); };
  }, [request, onUntrusted]);

  // A change in scope, source, search or retry invalidates selection and preview together. In
  // particular, opaque handles can be identical across two plugins and are never used alone.
  function select(next: ImportSelection | null) {
    setSelection(next);
    setPreview(null);
    setPreviewError("");
    setImportError("");
  }
  function refreshChangedSource(error: unknown) {
    select(null);
    setImportError(String(error));
    setRetry((n) => n + 1);
  }
  useEffect(() => {
    if (!selection) return;
    let current = true;
    const { source, session } = selection;
    bridge.previewImport(source.id, session.path).then((value) => {
      if (!current) return;
      // A redacted preview can omit the title that Core supplied in the list. Keep that display
      // name rather than showing an opaque entry handle as the title.
      setPreview(value.source.title || !session.title ? value : { ...value, source: { ...value.source, title: session.title } });
    }, (error) => {
      if (!current) return;
      if (isWorkspaceUntrusted(error)) onUntrusted();
      else if (staleHandle(error)) refreshChangedSource(error);
      else setPreviewError(String(error));
    });
    return () => { current = false; };
  }, [selection, onUntrusted]);

  async function runImport() {
    if (!selection || !preview || submitting.current || !alive.current) return null;
    const existing = preview.source.imported?.sessionId;
    if (existing) return existing;
    submitting.current = true;
    setImporting(true);
    setImportError("");
    try {
      const result = await bridge.importSession(selection.source.id, selection.session.path);
      return alive.current ? result.sessionId : null;
    } catch (error) {
      // A commit consumes the preview proof even on failure. Refresh before another explicit
      // attempt so a lost receipt can resolve to Open instead of replaying the write.
      if (alive.current) {
        if (isWorkspaceUntrusted(error)) onUntrusted();
        else if (staleHandle(error)) refreshChangedSource(error);
        else {
          select({ ...selection });
          setImportError(String(error));
        }
      }
      return null;
    } finally {
      submitting.current = false;
      if (alive.current) setImporting(false);
    }
  }

  const previewState: OmpLoadState = !selection ? "idle" : previewError ? "error" : preview ? "ready" : "loading";
  return {
    sources, sourcesError, sourceId, groups, loading, selection, preview, previewState, previewError,
    importing, importError, runImport, select,
    chooseSource(id: string) { select(null); setSourceId(id); },
    retrySources() { setSources(null); setSourcesError(""); setReload((n) => n + 1); },
    retryList() { select(null); setRetry((n) => n + 1); },
  };
}
