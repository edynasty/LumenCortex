import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type {
  EvalConfig,
  ExecutionKernel,
  ExecutionNotebook,
  ExecutionNotebookInfo,
  ExecutionNotebookRun,
  ExecutionRuntimeInfo,
  NotebookCell,
  NotebookOutputExtension,
} from "../../types";
import { onNotebookDraftSettled, recallNotebookView, rememberNotebookView, settleNotebookDraft } from "./notebook-view-memory";

/**
 * How many times one artifact is read before its failure is final. A read that keeps failing is a
 * broken reference, not a slow one: the page stops asking and offers an explicit retry.
 */
const ARTIFACT_ATTEMPTS = 3;
/** The first retry waits this long; every further attempt doubles it. */
const ARTIFACT_RETRY_MS = 250;
/** The title length Core accepts (ExecutionNotebookMaxTitleChars). */
const NOTEBOOK_TITLE_MAX_CHARS = 96;

type Status = {
  loading: boolean;
  /** The action in flight, for the toolbar's disabled state and the spinner. */
  busy: string;
  running: boolean;
  notice: string;
  error: string;
  /** The last kernel read failed; the kernels shown are the last ones Core reported. */
  kernelsError: string;
  /** The runtime list could not be read; the languages shown are the last ones Core reported. */
  runtimesError: string;
};

/**
 * The notebook page's state: Core's document and version, the session's kernels, the languages the
 * host can run, the text a cell has not saved yet, and the artifact previews the page has loaded.
 * Every write goes through Core with the version it read; a lost compare-and-set refreshes the page
 * and says so instead of overwriting the other writer.
 */
export function useExecutionNotebook(sessionId: string, labels: AppCopy) {
  const [notebooks, setNotebooks] = useState<ExecutionNotebookInfo[]>([]);
  const [notebook, setNotebook] = useState<ExecutionNotebook | null>(null);
  const [kernels, setKernels] = useState<ExecutionKernel[]>([]);
  const [runtimes, setRuntimes] = useState<ExecutionRuntimeInfo[]>([]);
  const [evalConfig, setEvalConfig] = useState<EvalConfig | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [artifacts, setArtifacts] = useState<Record<string, string>>({});
  // Artifact reads that failed for good, by artifact id: the page says so and stops asking until the
  // user asks again.
  const [artifactErrors, setArtifactErrors] = useState<Record<string, string>>({});
  // The runs Core reports as in flight. A run is Core's, not this page's: a route switch or a reload
  // must not lose it, and a page that thinks nothing runs would queue a second one.
  const [runs, setRuns] = useState<ExecutionNotebookRun[]>([]);
  const [status, setStatus] = useState<Status>({
    loading: true, busy: "", running: false, notice: "", error: "", kernelsError: "", runtimesError: "",
  });

  // The newest notebook the page has seen, so an action never reads a stale render.
  const current = useRef<ExecutionNotebook | null>(null);
  current.current = notebook;
  // Artifact previews already fetched, the ones being fetched, and the ones whose read is final,
  // keyed by artifact id.
  const artifactCache = useRef<Record<string, string>>({});
  const artifactInflight = useRef<Set<string>>(new Set());
  const artifactFailures = useRef<Record<string, string>>({});
  // The save in flight per cell, so a blur save and a run never write twice or race.
  const pendingSaves = useRef<Map<string, Promise<boolean>>>(new Map());
  // The kernel mutation in flight (a restart, a reset or a close). A run waits for it: Core refuses to
  // execute on a kernel that is being reset, and the keyboard shortcut reaches a run even while its button is
  // disabled, so the ordering has to be enforced here and not only by the controls.
  const mutationTail = useRef<Promise<void>>(Promise.resolve());

  const set = useCallback((patch: Partial<Status>) => setStatus((prev) => ({ ...prev, ...patch })), []);

  // What the view holds, for when the user comes back to it (§15.4). Only once a document is loaded:
  // before that, an empty draft set would overwrite the text the memory still has to restore.
  const notebookId = notebook?.id;
  useEffect(() => {
    if (notebookId) rememberNotebookView(sessionId, { notebookId, drafts });
  }, [drafts, notebookId, sessionId]);

  const loadNotebooks = useCallback(async (): Promise<ExecutionNotebookInfo[]> => {
    const list = await bridge.executionNotebooks(sessionId);
    setNotebooks(list);
    return list;
  }, [sessionId]);

  /**
   * Read the session's kernels. A failed read keeps the last state the page knows and says the read
   * failed: showing "no kernels" would claim a state Core did not report.
   */
  const loadKernels = useCallback(async () => {
    try {
      setKernels(await bridge.executionKernels(sessionId));
      set({ kernelsError: "" });
    } catch (err) {
      set({ kernelsError: message(err, labels) });
    }
  }, [labels, sessionId, set]);

  /**
   * Read the runs Core reports as in flight. A failed read keeps the last list the page knows: showing
   * "nothing runs" would claim a state Core did not report, and the page would offer Run again and
   * queue a duplicate.
   */
  const loadRuns = useCallback(async () => {
    try {
      setRuns(await bridge.executionNotebookRuns(sessionId));
    } catch {
      // The previous list stays.
    }
  }, [sessionId]);

  /**
   * Drop the previews and failures of artifacts the open document no longer references. Nothing else
   * is evicted: a preview is kept for as long as the document that shows it, so a page with more
   * images than any cache size still shows them without refetching in a loop.
   */
  const pruneArtifacts = useCallback((next: ExecutionNotebook) => {
    const referenced = new Set<string>();
    for (const cell of next.document.cells) {
      for (const output of cell.outputs ?? []) {
        const id = output.metadata?.lc?.artifactId;
        if (id) referenced.add(id);
      }
    }
    const keep = (map: Record<string, string>): Record<string, string> => {
      let changed = false;
      const out: Record<string, string> = {};
      for (const [key, value] of Object.entries(map)) {
        if (referenced.has(key)) out[key] = value;
        else changed = true;
      }
      return changed ? out : map;
    };
    setArtifacts((prev) => {
      const kept = keep(prev);
      artifactCache.current = kept;
      return kept;
    });
    setArtifactErrors((prev) => keep(prev));
    for (const key of Object.keys(artifactFailures.current)) {
      if (!referenced.has(key)) delete artifactFailures.current[key];
    }
  }, []);

  const open = useCallback(async (ref: string) => {
    const next = await bridge.executionNotebook(sessionId, ref);
    const switched = current.current?.id !== next.id;
    setNotebook(next);
    // A draft belongs to the document it was typed in: switching documents drops it, but a refresh of
    // the document already open (an execution event, a lost compare-and-set) keeps the text the user
    // has not saved yet.
    if (switched) setDrafts({});
    pruneArtifacts(next);
  }, [pruneArtifacts, sessionId]);

  /** Refresh the page from Core: the notebook list, the open document and the kernels. */
  const refresh = useCallback(async (quiet = false) => {
    if (!quiet) set({ loading: true });
    try {
      const list = await loadNotebooks();
      const ref = current.current?.id ?? list[0]?.id ?? "";
      if (ref) await open(ref);
      else setNotebook(null);
      await loadKernels();
      await loadRuns();
      set({ error: "" });
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      set({ loading: false });
    }
  }, [labels, loadKernels, loadNotebooks, loadRuns, open, set]);

  // A save can land after its own view unmounted and this one mounted (⌘[ and ⌘] while it was in
  // flight): the draft this page loaded from the memory is then Core's text, not something unsaved. It
  // also means this page's document is older than Core's, so it re-reads rather than swapping the text
  // on screen for the version it had loaded.
  const refreshRef = useRef(refresh);
  refreshRef.current = refresh;
  useEffect(() => onNotebookDraftSettled((draft) => {
    if (draft.sessionId !== sessionId || draft.notebookId !== current.current?.id) return;
    const cell = current.current?.document.cells.find((entry) => entry.id === draft.cellId);
    if ((cell?.source ?? "") === draft.source) return;
    setDrafts((prev) => (prev[draft.cellId] === draft.source ? without(prev, draft.cellId) : prev));
    void refreshRef.current(true);
  }), [sessionId]);

  // First load: the notebook list, the languages this host can run, and the host's eval configuration.
  useEffect(() => {
    let cancelled = false;
    (async () => {
      set({ loading: true, error: "" });
      try {
        const [list, available, config] = await Promise.all([
          bridge.executionNotebooks(sessionId),
          // A failed runtime read is reported as such: an empty list would claim this host can run
          // nothing, which is a different fact.
          bridge.executionRuntimes().then(
            (value): { runtimes: ExecutionRuntimeInfo[] } => ({ runtimes: value }),
            (err: unknown): { error: string } => ({ error: err instanceof Error ? err.message : String(err) })
          ),
          bridge.evalConfig().catch(() => null),
        ]);
        if (cancelled) return;
        setNotebooks(list);
        if ("runtimes" in available) {
          setRuntimes(available.runtimes);
          set({ runtimesError: "" });
        } else {
          set({ runtimesError: available.error });
        }
        setEvalConfig(config);
        setArtifacts({});
        setArtifactErrors({});
        artifactCache.current = {};
        artifactFailures.current = {};
        // Coming back to the view (§15.4): the notebook that was open, if it still exists, with the
        // text its cells had not saved. The document and its drafts are set together, so the memory
        // is never rewritten with an empty draft set for a document that has not loaded yet.
        const memory = recallNotebookView(sessionId);
        const ref = list.some((entry) => entry.id === memory?.notebookId) ? memory!.notebookId : list[0]?.id;
        const next = ref ? await bridge.executionNotebook(sessionId, ref) : null;
        if (cancelled) return;
        setNotebook(next);
        setDrafts(next && memory?.notebookId === next.id ? memory.drafts : {});
        await loadKernels();
        await loadRuns();
      } catch (err) {
        if (!cancelled) set({ error: message(err, labels) });
      } finally {
        if (!cancelled) set({ loading: false });
      }
    })();
    return () => { cancelled = true; };
    // The page is bound to one session; a different session is a different page.
  }, [labels, loadKernels, loadRuns, sessionId]);

  /** Run one write, apply the returned document, and report a lost compare-and-set. */
  const write = useCallback(async (action: string, run: () => Promise<ExecutionNotebook>): Promise<ExecutionNotebook | null> => {
    set({ busy: action, error: "" });
    try {
      const next = await run();
      setNotebook(next);
      await loadKernels();
      return next;
    } catch (err) {
      const text = message(err, labels);
      if (/version/i.test(text)) {
        set({ notice: labels.notebookConflict });
        await refresh(true);
      } else {
        set({ error: text });
      }
      return null;
    } finally {
      set({ busy: "" });
    }
  }, [labels, loadKernels, refresh, set]);

  const create = useCallback(async (title: string, language: string) => {
    const created = await write("create", () => bridge.createExecutionNotebook(sessionId, title, language));
    if (!created) return null;
    setDrafts({});
    await loadNotebooks();
    return created;
  }, [loadNotebooks, sessionId, write]);

  const remove = useCallback(async (ref: string) => {
    set({ busy: "delete", error: "" });
    try {
      await bridge.deleteExecutionNotebook(sessionId, ref);
      setNotebook(null);
      const list = await loadNotebooks();
      if (list[0]) await open(list[0].id);
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      set({ busy: "" });
    }
  }, [labels, loadNotebooks, open, sessionId, set]);

  const importFile = useCallback(async () => {
    const path = await bridge.pickNotebookFile();
    if (!path) return null;
    const title = fileTitle(path);
    const imported = await write("import", () => bridge.importExecutionNotebook(sessionId, title, path));
    if (imported) {
      setDrafts({});
      await loadNotebooks();
      set({ notice: fill(labels.notebookImported, { title: imported.title }) });
    }
    return imported;
  }, [labels, loadNotebooks, sessionId, set, write]);

  const exportFile = useCallback(async () => {
    const nb = current.current;
    if (!nb) return;
    const path = await bridge.pickNotebookExportPath(`${nb.title || "notebook"}.ipynb`);
    if (!path) return;
    set({ busy: "export", error: "" });
    try {
      const saved = await bridge.exportExecutionNotebook(sessionId, nb.id, path);
      set({ notice: fill(labels.notebookExportDone, { path: saved }) });
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      set({ busy: "" });
    }
  }, [labels, sessionId, set]);

  const addCell = useCallback(async (kind: NotebookCell["cell_type"], language: string) => {
    const nb = current.current;
    if (!nb) return;
    const cell: NotebookCell = {
      cell_type: kind,
      id: "",
      metadata: kind === "code" && language ? { lc: { language } } : {},
      source: "",
    };
    await write("cell", () => bridge.addExecutionCell(sessionId, nb.id, cell, -1, nb.version));
  }, [sessionId, write]);

  /**
   * Save one cell's source. A cell whose text is unchanged writes nothing. It reports whether the
   * text the page shows is what Core now holds, so a run never executes code that failed to save.
   */
  const saveCell = useCallback(async (cellId: string, source: string): Promise<boolean> => {
    // One save per cell at a time: the blur save and a run that follows it serialize here.
    const previous = pendingSaves.current.get(cellId);
    if (previous) await previous;
    // Only the text this save wrote stops being a draft: text typed while the write was in flight
    // stays, so a slow save never replaces a newer edit.
    const attempt = (async (): Promise<boolean> => {
      const nb = current.current;
      if (!nb) return false;
      const cell = nb.document.cells.find((entry) => entry.id === cellId);
      if (!cell) return false;
      if ((cell.source ?? "") === source) {
        settleNotebookDraft(sessionId, nb.id, cellId, source);
        setDrafts((prev) => (prev[cellId] === source ? without(prev, cellId) : prev));
        return true;
      }
      const saved = await write("save", () => bridge.updateExecutionCell(sessionId, nb.id, { ...cell, source }, nb.version));
      if (!saved) return false;
      // Also when the view has already unmounted (a blur save that lands after a view switch).
      settleNotebookDraft(sessionId, nb.id, cellId, source);
      setDrafts((prev) => (prev[cellId] === source ? without(prev, cellId) : prev));
      return true;
    })();
    pendingSaves.current.set(cellId, attempt);
    try {
      return await attempt;
    } finally {
      if (pendingSaves.current.get(cellId) === attempt) pendingSaves.current.delete(cellId);
    }
  }, [sessionId, write]);

  const deleteCell = useCallback(async (cellId: string) => {
    const nb = current.current;
    if (!nb) return;
    await write("cell", () => bridge.deleteExecutionCell(sessionId, nb.id, cellId, nb.version));
  }, [sessionId, write]);

  const moveCell = useCallback(async (cellId: string, index: number) => {
    const nb = current.current;
    if (!nb) return;
    await write("cell", () => bridge.moveExecutionCell(sessionId, nb.id, cellId, index, nb.version));
  }, [sessionId, write]);

  const setCellLanguage = useCallback(async (cell: NotebookCell, language: string) => {
    const nb = current.current;
    if (!nb) return;
    const metadata = { ...cell.metadata, lc: { ...(cell.metadata?.lc ?? {}), language } };
    await write("cell", () => bridge.updateExecutionCell(sessionId, nb.id, { ...cell, metadata }, nb.version));
  }, [sessionId, write]);

  /** Execute one cell. Its draft is saved first; a failed save stops the run. */
  const runCell = useCallback(async (cellId: string) => {
    // A reset or close may still be in flight: wait for the kernel to be usable instead of letting Core
    // refuse the execution with "manager is closed: … is RESETTING".
    await mutationTail.current;
    const nb = current.current;
    if (!nb) return;
    // A blur save may still be in flight when the user clicks Run: wait for it, then save whatever
    // text is left, so the click is never dropped and the cell runs the code the page shows.
    const pending = pendingSaves.current.get(cellId);
    if (pending) await pending;
    const draft = drafts[cellId];
    if (draft !== undefined && !(await saveCell(cellId, draft))) return;
    const latest = current.current;
    if (!latest) return;
    set({ running: true, notice: "" });
    try {
      setNotebook(await bridge.runExecutionCell(sessionId, latest.id, cellId));
      await loadKernels();
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      set({ running: false });
      // Core owns the run: read it back, so a refusal (the notebook already runs) leaves the page
      // showing that run and offering Cancel instead of Run.
      await loadRuns();
    }
  }, [drafts, labels, loadKernels, loadRuns, saveCell, sessionId, set]);

  /**
   * Execute every code cell in order. replay closes the kernels and clears every recorded result
   * first, which is the explicit way to reproduce a notebook; nothing replays on open or import.
   */
  const runAll = useCallback(async (replay: boolean) => {
    // Same ordering as one cell: a reset or close in flight finishes before anything executes.
    await mutationTail.current;
    const nb = current.current;
    if (!nb) return;
    // Every draft is saved before anything runs: one failed save stops the run instead of executing
    // code Core no longer holds.
    for (const [cellId, source] of Object.entries(drafts)) {
      if (!(await saveCell(cellId, source))) return;
    }
    const latest = current.current;
    if (!latest) return;
    set({ running: true, notice: replay ? labels.notebookReplaying : "" });
    try {
      setNotebook(await bridge.runExecutionNotebook(sessionId, latest.id, replay));
      await loadKernels();
      set({ notice: "" });
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      set({ running: false });
      await loadRuns();
    }
  }, [drafts, labels, loadKernels, loadRuns, saveCell, sessionId, set]);

  const cancel = useCallback(async () => {
    const nb = current.current;
    if (!nb) return;
    try {
      await bridge.interruptExecutionNotebook(sessionId, nb.id);
      set({ notice: labels.notebookCancelled });
    } catch (err) {
      set({ error: message(err, labels) });
    } finally {
      // The interrupt ends the run in Core; reading it back is what turns Cancel back into Run.
      await loadRuns();
    }
  }, [labels, loadRuns, sessionId, set]);

  /**
   * Run one kernel mutation, then read the kernels back and say it is done. The call is registered as
   * the notebook's pending kernel mutation before it starts, so a run that lands while it is in flight
   * waits for it: Core refuses to execute on a kernel that is being reset or restarted, and "Reset, then
   * Run" must not surface that.
   */
  const mutateKernel = useCallback(async (action: "reset" | "close" | "restart", call: () => Promise<unknown>, done: string) => {
    set({ busy: action, error: "" });
    const work = mutationTail.current
      .catch(() => undefined)
      .then(async () => {
        await call();
        await loadKernels();
        set({ notice: done });
      })
      .catch((err: unknown) => set({ error: message(err, labels) }))
      .finally(() => set({ busy: "" }));
    mutationTail.current = work;
    await work;
  }, [labels, loadKernels, set]);

  /** Reset (clear its variables) or close the kernel of one language. */
  const controlKernel = useCallback((action: "reset" | "close", language: string) => mutateKernel(
    action,
    () => action === "reset" ? bridge.resetExecutionKernel(sessionId, language) : bridge.closeExecutionKernel(sessionId, language),
    action === "reset" ? labels.notebookKernelResetDone : labels.notebookKernelCloseDone,
  ), [labels, mutateKernel, sessionId]);

  /**
   * Restart one kernel's process by its id: its variables go, the files in its workspace stay. Unlike
   * a reset it is addressed to the kernel the toolbar shows, not to a language.
   */
  const restartKernel = useCallback((kernelId: string) => mutateKernel(
    "restart",
    () => bridge.restartEvalKernel(sessionId, kernelId),
    labels.notebookKernelRestartDone,
  ), [labels, mutateKernel, sessionId]);

  /**
   * Read one artifact's bytes as a data URL, once per artifact and once while it is in flight.
   *
   * A read that fails is retried a bounded number of times with exponential backoff, and then the
   * failure is final: the page records it, says so, and stops asking. Without that, a broken reference
   * turns every render into another bridge call. Only an explicit retry asks again.
   */
  const loadArtifact = useCallback(async (reference: NotebookOutputExtension, force = false) => {
    // Core writes the extension under the output's metadata: nbformat allows no other extra key.
    const key = reference.artifactId;
    if (!key || !reference.sessionId) return;
    if (artifactCache.current[key] || artifactInflight.current.has(key)) return;
    if (!force && artifactFailures.current[key]) return;
    artifactInflight.current.add(key);
    let lastErr: unknown = null;
    try {
      for (let attempt = 0; attempt < ARTIFACT_ATTEMPTS; attempt += 1) {
        if (attempt > 0) await new Promise((resolve) => setTimeout(resolve, ARTIFACT_RETRY_MS * 2 ** (attempt - 1)));
        try {
          // A durable reference is served from the notebook's own store (survives a restart); a
          // volatile one only from the kernel that produced it.
          const data = reference.notDurable
            ? await bridge.executionArtifact(sessionId, reference.sessionId ?? "", key)
            : await bridge.storedExecutionArtifact(sessionId, key);
          const mime = data.mime || reference.mime || "application/octet-stream";
          const url = `data:${mime};base64,${data.data}`;
          setArtifacts((prev) => {
            const next = { ...prev, [key]: url };
            artifactCache.current = next;
            return next;
          });
          delete artifactFailures.current[key];
          setArtifactErrors((prev) => without(prev, key));
          return;
        } catch (err) {
          lastErr = err;
        }
      }
      const text = message(lastErr, labels);
      artifactFailures.current[key] = text;
      setArtifactErrors((prev) => ({ ...prev, [key]: text }));
    } finally {
      artifactInflight.current.delete(key);
    }
  }, [labels, sessionId]);

  /** Ask again for one artifact whose read is final, at the user's request. */
  const retryArtifact = useCallback(async (reference: NotebookOutputExtension) => {
    const key = reference.artifactId;
    if (!key) return;
    delete artifactFailures.current[key];
    setArtifactErrors((prev) => without(prev, key));
    await loadArtifact(reference, true);
  }, [loadArtifact]);

  const languages = useMemo(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const runtime of runtimes) {
      const language = runtime.language.trim();
      if (language && !seen.has(language)) {
        seen.add(language);
        out.push(language);
      }
    }
    return out;
  }, [runtimes]);

  // The run of the open notebook, as Core reports it. This page's own flag only covers the moment
  // between the click and Core's first report, so a run that started before a route switch is still
  // shown as running here.
  const activeRun = useMemo(
    () => runs.find((run) => run.notebookId === notebook?.id) ?? null,
    [notebook?.id, runs],
  );
  const running = status.running || activeRun !== null;

  return {
    notebooks, notebook, kernels, runtimes, evalConfig, languages, drafts, artifacts, artifactErrors,
    runs, activeRun, running, status,
    actions: {
      refresh, open, create, remove, importFile, exportFile, addCell, saveCell, deleteCell,
      moveCell, setCellLanguage, runCell, runAll, cancel, controlKernel, restartKernel, loadArtifact, retryArtifact,
      setDraft: (cellId: string, value: string) => setDrafts((prev) => ({ ...prev, [cellId]: value })),
      clearNotice: () => set({ notice: "", error: "" }),
    },
  };
}

function without(map: Record<string, string>, key: string): Record<string, string> {
  if (!(key in map)) return map;
  const next = { ...map };
  delete next[key];
  return next;
}

/**
 * A notebook title from a chosen file: its name without the .ipynb suffix, bounded to the title Core
 * accepts. A long file name is truncated here, where the user can see the title, instead of failing the
 * import with a limit error.
 */
function fileTitle(path: string): string {
  const name = path.replace(/\\/g, "/").split("/").filter(Boolean).pop() ?? "notebook";
  const title = name.replace(/\.ipynb$/i, "") || "notebook";
  const chars = Array.from(title);
  if (chars.length <= NOTEBOOK_TITLE_MAX_CHARS) return title;
  return chars.slice(0, NOTEBOOK_TITLE_MAX_CHARS).join("").trim() || "notebook";
}

/** One error message for the page: Core's text, which names what to fix. */
function message(err: unknown, labels: AppCopy): string {
  if (err instanceof Error && err.message) return err.message;
  if (typeof err === "string" && err) return err;
  return labels.notebookErrorTitle;
}
