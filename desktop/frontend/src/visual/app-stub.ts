import type { ContextGraphView } from "../lib/context-evidence-types";
import type { AppAPI } from "../lib/bridge";
import { museFixture } from "./muse-fixture";
import type { ProjectState, AgentConfig, HarnessCatalogEntry, HarnessSetting, HarnessView } from "../types";
import type { ExecutionNotebook, GitStatus, Message, Session, SessionRuntime, StartOutcome, TaskStateInfo, WorkflowSummary, WorkspaceState, WorktreeHandoffPlan } from "../types";
import {
  checkpoints,
  health,
  localRuntime,
  lspServers,
  lspStatus,
  runtime,
  session,
  subagents,
  threadMessages,
  visualAppStub,
  visualBuildInfo,
  visualEvents,
  visualAgentDebugSnapshot,
  visualHubView,
  visualImportSources,
  visualNotebook,
  visualNotebookInfo,
  visualNotebookKernels,
  visualNotebookRuns,
  visualNotebookRuntimes,
  visualOMPPreview,
  visualOMPSessions,
  visualFindFiles,
  visualPlugins,
  visualSaveConcurrency,
  visualSearchText,
  visualToolTranscript,
  workspace,
} from "./fixture-data";
import { liveReplies, liveTranscript } from "./live-fixture";
import { gitCommitDetail, gitHistory } from "./git-history";
import { noProjectDir, otherProjects, otherTranscript } from "./projects-fixture";
import { taskSession, taskThreadMessages, visualTaskList, visualTaskTree } from "./task-fixture";

// The visual QA harness's Core: the real App renders over these answers (visual.html only; the
// production build has a single index.html entry). Every value has Core's wire shape; the few
// mutations (new thread, follow-up, pin/archive, delete) change this in-memory copy like Core would.

const at = (minutes: number) => new Date(Date.UTC(2026, 8, 22, 1, minutes)).toISOString();
const ok = (output: string) => ({ output, truncated: false });

// Core rule model.user: an AgentOptions.ModelRef that differs from the session's pinned model
// re-pins it; empty keeps the pin.
function pinModel(session: Session, cfg: { modelRef?: string } | undefined, status: string): Session {
  const modelRef = cfg?.modelRef ?? session.modelRef;
  return { ...session, modelRef, status };
}

const failed: Session = {
  id: "session-failed",
  createdAt: at(30),
  updatedAt: at(42),
  status: "failed",
  modelRef: "deepseek/deepseek-chat",
  goal: "Upgrade the SQLite driver and rerun the migration tests",
  cause: { kind: "provider:capacity" },
  title: "Upgrade SQLite driver",
};

const gate: Session = {
  id: "session-gate",
  createdAt: at(20),
  updatedAt: at(28),
  status: "waiting_gate",
  modelRef: "openai/gpt-5.6",
  goal: "Add a schema migration for session tags",
  title: "Session tags migration",
};

const recent: Session = {
  id: "session-recent",
  createdAt: at(0),
  updatedAt: at(9),
  status: "completed",
  modelRef: "openai/gpt-5.6",
  goal: "Improve review diff rendering",
  final: "Diff rows now keep their gutter width while scrolling horizontally.",
  title: "Improve review diff rendering", pinned: true,
};

const tasks: Session = { ...taskSession, delegation: "propose", title: "Provider settings in tasks" };

// A thread imported from OMP before (ADR-0011): its transcript ends with the notice rows the
// import writes, so the harness shows what an imported history looks like in the native view.
const importedOMP: Session = {
  id: "session-omp-imported",
  createdAt: at(44),
  updatedAt: at(45),
  status: "completed",
  goal: "Migration notes",
  title: "Migration notes",
};

let sessions: Session[] = [session, tasks, gate, failed, recent, importedOMP];

// The fixture cite the harness reports as changed since its note was written.
const staleFixtureCites: Record<string, true> = { "internal/backend/provider_config.go": true };

// Per-thread Task State for the Context page: each scene thread carries the references the
// graph draws (thread→file, thread→thread, excluded rows that never draw). Wire shapes only.
const contextTaskStates: Record<string, () => Promise<TaskStateInfo> | TaskStateInfo> = {
  [session.id]: () => visualAppStub().GetTaskState(session.id),
  [tasks.id]: () => ({
    sessionId: tasks.id,
    version: 2,
    pendingEdits: 0,
    state: {
      references: [
        { id: "ctx_task_1", kind: "thread", target: session.id, state: "included", by: "user", at: at(12), note: "same refactor" },
        { id: "ctx_task_2", kind: "path", target: "internal/backend/provider_config.go", state: "included", by: "agent", at: at(13) },
        { id: "ctx_task_3", kind: "path", target: "frontend/src/components/provider/ProvidersPane.tsx", state: "suggested", by: "agent", at: at(14) },
      ],
      resolution: { state: "open" },
      windowStartSeq: 0,
      notes: [
        { id: "u3f0a", text: "The schema test is the only evidence the gate accepts; do not widen it.", by: "user", at: at(16) },
      ],
    },
    obligations: ["tasks"],
    readyForReview: false,
  }),
  [gate.id]: () => ({
    sessionId: gate.id,
    version: 1,
    pendingEdits: 0,
    state: {
      references: [
        { id: "ctx_gate_1", kind: "path", target: "internal/store/migrations.go", state: "included", by: "user", at: at(21) },
        { id: "ctx_gate_2", kind: "path", target: "docs/schema-notes.md", state: "suggested", by: "agent", at: at(24) },
      ],
      resolution: { state: "open" },
      windowStartSeq: 0,
    },
    obligations: ["gate"],
    readyForReview: false,
  }),
  [failed.id]: () => ({
    sessionId: failed.id,
    version: 3,
    pendingEdits: 0,
    state: {
      references: [
        { id: "ctx_failed_1", kind: "path", target: "internal/store/migrations.go", state: "included", by: "user", at: at(31) },
        { id: "ctx_failed_2", kind: "path", target: "internal/store/sqlite.go", state: "included", by: "agent", at: at(36) },
        { id: "ctx_failed_3", kind: "path", target: "docs/legacy-provider-notes.md", state: "excluded", by: "user", at: at(38) },
      ],
      resolution: { state: "dropped", by: "user", at: at(40) },
      windowStartSeq: 0,
    },
    obligations: null,
    readyForReview: false,
  }),
  [recent.id]: () => ({
    sessionId: recent.id,
    version: 1,
    pendingEdits: 0,
    state: {
      references: [
        { id: "ctx_recent_1", kind: "path", target: "frontend/src/components/inspector/DiffView.tsx", state: "included", by: "user", at: at(2) },
      ],
      resolution: { state: "done", by: "user", at: at(8) },
      windowStartSeq: 0,
    },
    obligations: null,
    readyForReview: false,
  }),
};

const transcripts: Record<string, Message[]> = {
  [session.id]: threadMessages,
  [importedOMP.id]: [
    { sessionId: importedOMP.id, seq: 0, role: "user", json: { content: "Write down the migration notes." } },
    { sessionId: importedOMP.id, seq: 1, role: "assistant", json: { content: "Notes are in docs/migrations.md." } },
    { sessionId: importedOMP.id, seq: 2, role: "user", json: { content: "[OMP async-result]\nBackground task finished.", origin: "imported_notice" } },
    { sessionId: importedOMP.id, seq: 3, role: "user", json: { content: "[runtime] The messages above were imported from a session of another agent runtime.", origin: "imported" } },
  ],
  [tasks.id]: taskThreadMessages,
  [gate.id]: [
    { sessionId: gate.id, seq: 0, role: "user", json: { content: "Add a schema migration for session tags." } },
    { sessionId: gate.id, seq: 1, role: "assistant", json: { content: "The migration is drafted. Applying it changes the workspace database, so the workflow asks for your approval first." } },
  ],
  [failed.id]: [
    { sessionId: failed.id, seq: 0, role: "user", json: { content: "Upgrade the SQLite driver and rerun the migration tests." } },
    { sessionId: failed.id, seq: 1, role: "assistant", json: { content: "I’ll bump modernc.org/sqlite and run the migration suite." } },
    { sessionId: failed.id, seq: 2, role: "tool", json: { name: "shell", content: JSON.stringify({ command: "go get modernc.org/sqlite@latest", exitCode: 0 }) } },
  ],
  [recent.id]: [
    { sessionId: recent.id, seq: 0, role: "user", json: { content: "Improve review diff rendering." } },
    { sessionId: recent.id, seq: 1, role: "assistant", json: { content: recent.final }, displayThought: "Compared the left and right gutters at narrow widths." },
    // FIXTURE DATA: an answer with code fences, so the visual harness shows highlighted code (DT-03b).
    { sessionId: recent.id, seq: 2, role: "user", json: { content: "Show me the change." } },
    { sessionId: recent.id, seq: 3, role: "assistant", json: { content: [
      "The gutter is now sticky, and its width comes from the widest line number:",
      "",
      "```tsx",
      "/* The gutter stays put while the code scrolls. */",
      "export function DiffGutter({ line, width }: { line?: number; width: number }) {",
      "  return <span className=\"diff-num\" style={{ minWidth: `${width}ch` }}>{line ?? \"\"}</span>;",
      "}",
      "```",
      "",
      "and the stylesheet keeps it on the left:",
      "",
      "```css",
      ".diff-num { position: sticky; left: 0; color: var(--fg-3); } /* 1ch per digit */",
      "```",
      "",
      "```go",
      "// Width is the number of digits in the last line number.",
      "func Width(lines int) int { return len(strconv.Itoa(lines)) }",
      "```",
    ].join("\n") } },
  ],
};

const gateSummary: WorkflowSummary = {
  id: "wf-migration",
  title: "Schema migration",
  currentAction: "apply",
  currentTitle: "Apply migration",
  terminal: false,
  status: "waiting_gate",
  canFinish: false,
  pendingGates: [{ id: "gate-apply", type: "human", title: "Apply migration 0007_session_tags", description: "Writes the new session_tags table to the workspace database." }],
  revision: "tv4",
};

// The project checkout's status. Staging moves a file between git's index and worktree columns, so a
// view that re-reads the status after an action (the IDE's Source Control) sees what git would report.
const mainStatus: GitStatus = {
  files: [
    { path: "docs/architecture.md", index: "M", worktree: " " },
    { path: "frontend/src/styles/tokens.css", index: " ", worktree: "M" },
    { path: "notes/release-checklist.md", index: "?", worktree: "?" },
  ],
};

function setStaged(path: string, staged: boolean) {
  mainStatus.files = mainStatus.files.map((file) => {
    if (file.path !== path) return file;
    if (staged) return file.worktree === "?" ? { ...file, index: "A", worktree: " " } : file.worktree === " " ? file : { ...file, index: file.worktree, worktree: " " };
    return file.index === "A" ? { ...file, index: "?", worktree: "?" } : file.index === " " ? file : { ...file, index: " ", worktree: file.index };
  });
}

/** Checkouts of worktree threads made in this harness, as GetSessionRuntime reports them. */
const createdRuntimes: Record<string, SessionRuntime> = {};

function runtimeOf(sessionId: string): SessionRuntime {
  if (sessionId === session.id) return runtime;
  if (createdRuntimes[sessionId]) return createdRuntimes[sessionId];
  const child = visualTaskTree().find((node) => node.sessionId === sessionId);
  return child?.runtime ?? localRuntime;
}

function handoff(sessionId: string): WorktreeHandoffPlan {
  return {
    sessionId,
    runtime: { ...runtimeOf(sessionId), path: "" },
    targetBranch: "main",
    targetHead: "0f6c33a",
    sourceHead: "98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b",
    // As Core lists them (`git cherry`): full hashes, no subjects.
    commits: ["98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b", "71c0e3d2a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4"],
    sourceFiles: ["frontend/src/components/provider/ProviderSettingsPanel.tsx", "internal/backend/provider_config_test.go"],
    targetFiles: ["frontend/src/styles/tokens.css"],
    overlappingFiles: [],
    sourceDirty: false,
    targetDirty: true,
    canApply: true,
  };
}

// The project the window has open, and the threads of the ones it left.
let openPath = workspace;
let generation = 1;
const shelf: Record<string, Session[]> = {};

function threadsOf(path: string): Session[] {
  return path === openPath ? sessions : shelf[path] ?? otherProjects[path]?.sessions ?? [];
}

function openProject(path: string) {
  if (path === openPath) return;
  shelf[openPath] = sessions;
  sessions = threadsOf(path);
  openPath = path;
  generation += 1;
  for (const row of sessions) transcripts[row.id] ??= otherTranscript(row);
}

function activeRunsOf(rows: Session[]): WorkspaceState["activeRuns"] {
  return rows
    .filter((row) => row.status === "running" && (row.id === session.id || row.harness || row.id in (otherProjects[openPath]?.doing ?? {}) || !(rows === sessions)))
    .map((row) => ({ sessionId: row.id, runId: row.id === session.id ? "run-demo" : `run-${row.id}`, sessionEpoch: "1" }));
}

function state(open: boolean): WorkspaceState {
  if (!open) return { workspace: "", sessions: [], activeRuns: [] };
  return { workspace: openPath, workspaceGeneration: generation, sessions, activeRuns: activeRunsOf(sessions) };
}

const seen = new Set<string>();
/** One listed project as Desktop's Go side sends it: `project:state`. */
function sendProject(path: string) {
  const rows = threadsOf(path);
  const fixture = otherProjects[path];
  const gone = path.includes("/Archive/");
  const project: ProjectState = {
    path,
    state: gone ? { workspace: "", sessions: [], activeRuns: [] } : { workspace: path, sessions: rows, activeRuns: activeRunsOf(rows) },
    doing: path === workspace ? { [session.id]: { tool: "shell", target: "go test ./internal/backend/..." } } : fixture?.doing,
    gates: Object.fromEntries(rows.filter((row) => row.status === "waiting_gate").map((row) => [row.id, { id: "gate-1", title: "Approve the plan" }])),
    unseen: fixture?.unseen?.filter((id) => !seen.has(id)),
    error: gone ? "no such file or directory" : undefined,
  };
  (window as unknown as { __lcxEmit?: (name: string, payload: unknown) => void }).__lcxEmit?.("project:state", project);
}
let listed: string[] = [];

function find(sessionId: string): Session {
  const found = sessions.find((item) => item.id === sessionId);
  if (!found) throw "session not found";
  return found;
}

/** A Start the Host admitted and settled, with the row read after it. */
function started(row: Session): StartOutcome {
  return { sessionId: row.id, runId: `run-${row.id}`, phase: "admitted", session: row };
}

function replace(next: Session): Session {
  sessions = sessions.map((item) => (item.id === next.id ? next : item));
  return next;
}

/** `withSessions: false` opens the project with no sessions yet (a new project's home page). */
export function visualApp(projectOpen: boolean, withSessions = true, scenario = "", writing = false): Omit<AppAPI, "GetUpdateState" | "UpdateAction"> {
  let open = projectOpen;
  if (writing) transcripts[session.id] = liveTranscript(session.id);
  const live = writing ? liveReplies({
    sessionId: session.id,
    emit: (name, payload) => (window as unknown as { __lcxEmit?: (name: string, payload: unknown) => void }).__lcxEmit?.(name, payload),
    generation: () => generation,
    store: (row) => { transcripts[session.id] = [...transcripts[session.id], row]; },
    finish: (final) => { replace({ ...find(session.id), status: "completed", final }); },
  }) : undefined;
  const views = new Map<string, HarnessView>();
  let trusted = scenario !== "untrusted";
  async function currentConfig() {
    const config = await visualAppStub().GetConfigState();
    const warnings = trusted ? config.warnings.filter((item) => item.code !== "untrusted_override") : config.warnings;
    return { ...config, workspace: open ? openPath : "", trusted, warnings };
  }
  function registry() {
    if (scenario === "legacy") throw new Error("NOT_SUPPORTED");
    return [
      { id: "omp", label: "OMP", loginCommand: "omp login" },
      { id: "agy", label: "Antigravity", loginCommand: "agy acp --login" },
      { id: "opencode", label: "OpenCode", loginCommand: "opencode auth login" },
      ...(trusted ? [{ id: "review-agent", label: "Review Agent", loginCommand: "review-agent auth login" }] : []),
    ];
  }
  function selections(id: string, changes: HarnessSetting[]) {
    return [...(views.get(id)?.settings ?? []).filter((saved) => !changes.some((c) => c.id === saved.id)), ...changes];
  }
  function catalog(harness: string, changes: HarnessSetting[]): HarnessView {
    const state = changes.find((item) => item.id === "model")?.value ?? "demo/fast";
    const option = (id: string, name: string, choices: string[]) => ({
      id, name, currentValue: changes.find((item) => item.id === id && choices.includes(item.value))?.value ?? choices[0],
      options: choices.map((value) => ({ value, name: value })),
    });
    const models = scenario === "large" ? Array.from({ length: 8192 - 6 }, (_, i) => `demo/model-${i}`)
      : ["demo/fast", "demo/long-context-model-with-a-very-long-label"];
    const configOptions = [
      option("model", "Model", models),
      option(harness === "agy" ? "thought_level" : "thinking", "Thinking", state === "demo/fast" ? ["Low", "Medium"] : ["High"]),
      option("mode", "Mode", ["Plan", "Edit"]),
      option("auto-review", "Auto review", ["false", "true"]),
    ];
    return { harness, status: "ready", version: "QA", configOptions,
      settings: configOptions.map(({ id, currentValue }) => ({ id, value: currentValue })) };
  }
  function start(id: string, cfg: AgentConfig) {
    const row = replace(pinModel({ ...find(id) }, cfg, "running"));
    if (cfg.harness) views.set(id, {
      ...catalog(cfg.harness, selections(id, cfg.harnessSettings ?? [])), status: "running", runId: `run-${id}`,
      text: "Reviewing the selected file…", thought: "Checking the scope of this change.",
      activities: [
        { id: "plan", kind: "plan", title: "Review", text: "Inspect file and suggest a change", status: "in_progress" },
        { id: "read", kind: "tool_call", title: "Read src/view.ts", status: "completed", text: "Read one file" },
        { id: "edit", kind: "diff", title: "src/view.ts", text: "-const page = 0;\n+const page = 1;" },
      ],
      permission: scenario === "permission" || scenario === "large" ? { id: "edit-1",
        title: `Edit src/view.ts?\n${"-const before = 0;\n+const page = 1;\n".repeat(scenario === "large" ? 440 : 1)}[redacted]${scenario === "large" ? " [truncated]" : ""}`,
        options: [
        { optionId: "deny", kind: "reject_once", name: "Skip edit" }, { optionId: "allow", kind: "allow_once", name: "Apply edit" },
        { optionId: "deny-all", kind: "reject_always", name: "Skip edits" }, { optionId: "allow-all", kind: "allow_always", name: "Apply edits" },
      ] } : undefined,
    });
    return started(row);
  }
  if (!withSessions) sessions = [];
  // The fixture notebook as Core would hold it: a cell edit lands with its expected version and bumps
  // it, and a stale version is refused, so a view switch can show text that was saved (FIXTURE DATA).
  let notebookDoc: ExecutionNotebook = JSON.parse(JSON.stringify(visualNotebook));
  const notebookCopy = (): ExecutionNotebook => JSON.parse(JSON.stringify(notebookDoc));
  return {
    ...visualAppStub(),
    ...museFixture(),
    // DESK-W3 Terminal: the visual fixture runs in Embedded mode.
    ListManagedTerminals: async () => null,
    MCPConfigScopeView: async () => null,
    ApplyMCPConfigChange: async () => { throw "NOT_SUPPORTED: this action needs the daemon session"; },
    AttachManagedTerminal: async () => { throw "NOT_SUPPORTED: this action needs the daemon session"; },
    DetachManagedTerminal: async () => undefined,
    // ⌘W with no tab to close asks the window to hide; tests read the count to see the call happened.
     GetDaemonStatus: async () => ({ mode: "embedded", connected: false, workspaces: [] }),
     WatchAgentDebug: async () => ({ items: [], unavailable: true }),
    DrainDaemon: async () => { throw "NOT_SUPPORTED: the visual stub runs no daemon"; },
    HideWindow: async () => { (window as unknown as { __lcxHideWindowCalls: number }).__lcxHideWindowCalls = ((window as unknown as { __lcxHideWindowCalls?: number }).__lcxHideWindowCalls ?? 0) + 1; },
    GetHubView: async id => {
      const root = sessions.find((item) => item.id === id);
      return root ? visualHubView(id, root) : { root: id, generatedAt: new Date(0).toISOString(), eventCursor: { state: "unavailable" }, agents: [], tasks: [] };
    },
    ControlHub: async () => { throw new Error("Visual fixture has no live Hub run"); },
    StartHubEvents: async () => 0,
    StopHubEvents: async () => undefined,
    WatchSessionEvents: async () => undefined,
    WatchReplies: async (_generation, ids) => live?.(ids),
    ConfigureHub: async () => { throw new Error("Visual fixture has no Hub runtime"); },
    SendWorkerMessage: async () => { throw new Error("Visual fixture has no Hub runtime"); },
    GetWorkerMessages: async () => ({ messages: [], hasMore: false }),
    GetAgentDebugSnapshot: async (id) => visualAgentDebugSnapshot(id),
    ControlAgentDebug: async () => { throw new Error("Visual fixture has no executing agent"); },
    // DESK-W3 Program DAP
    SetDaemonProgramDebugDiscovery: async () => { throw new Error("Visual fixture has no daemon debugger"); },
    ReadProgramDebugOutput: async () => { throw new Error("Visual fixture has no daemon debugger"); },
    GetProgramDebugHost: async () => ({ environment: false, discover: false, source: "", adapters: [] }),
    GetProgramDebugState: async () => ({ adapters: [], sessions: [], grant: { enabled: false, allowAttach: false, allowEvaluate: false } }),
    SetProgramDebugGrant: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    StartProgramDebug: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    TakeoverProgramDebug: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    SetProgramBreakpoints: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    InspectProgramDebug: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    EvaluateProgramDebug: async () => ({ expression: "", value: "" }),
    ControlAndWaitProgramDebug: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    StopProgramDebug: async () => { throw new Error("Visual fixture has no debugger runtime"); },
    SetProgramExceptionBreakpoints: async () => ({ selected: [], supported: [] }),
    ProcessCensus: async () => [],
    EvalKernels: async () => [],
    CreateEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    ExecuteEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    InspectEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    RestartEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    ResetEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    InterruptEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    CloseEvalKernel: async () => { throw new Error("Visual fixture has no eval runtime"); },
    // FIXTURE DATA in Core's shape (internal/editing.Lease): the running thread holds the internal/ directory.
    WriteLeases: async () => [{ root: workspace, target: `${workspace}/internal`, holder: "session-running", prefix: true, acquiredAt: at(5), expires: new Date(Date.now() + 4 * 60_000).toISOString() }],
    ReleaseWriteLease: async () => { throw new Error("Visual fixture has no editing runtime"); },
    GetFileRevision: async () => "",
    GetEditDiff: async () => "",
    ResumeRuntimeEvents: async ({ sessionId, search, type, after, limit }) => {
      const from = after ? Number(after.slice(3)) : 0;
      const rows = visualEvents.filter(event => event.sessionId === sessionId && event.reliability !== "live" && (!type || event.type === type));
      const matches = rows.filter(event => (event.cursor ?? event.seq) > from && JSON.stringify(event).toLowerCase().includes(search.toLowerCase()));
      const events = matches.slice(0, limit || 50);
      const last = events.at(-1);
      const tail = rows.at(-1);
      return {
        events: events.map(event => ({ id: event.id ?? `${sessionId}:${event.seq}`, type: event.type, schemaVersion: event.schemaVersion ?? 1, reliability: "durable", sessionId: event.sessionId, runId: event.runId, workerId: event.workerId, taskId: event.taskId, phase: event.phase, at: event.at, cursor: `cs.${event.cursor ?? event.seq}`, data: event.data })),
        cursor: last ? `cs.${last.cursor ?? last.seq}` : after,
        highWatermark: tail ? `cs.${tail.cursor ?? tail.seq}` : "", prunedThrough: "", hasMore: matches.length > events.length,
      };
    },
    // Core's durable history through the Host, from the same FIXTURE DATA; the cursor is opaque.
    GetEventsHistory: async (id, after, limit) => {
      const rows = visualEvents.filter(event => event.sessionId === id && event.reliability !== "live");
      const from = after ? Number(after.slice(3)) : 0;
      const matches = rows.filter(event => (event.cursor ?? event.seq) > from);
      const events = matches.slice(0, limit || 200);
      const last = events.at(-1);
      return {
        events: events.map(event => ({ id: event.id ?? `${id}:${event.seq}`, type: event.type, schemaVersion: event.schemaVersion ?? 1, reliability: "durable", sessionId: event.sessionId, runId: event.runId, workerId: event.workerId, taskId: event.taskId, phase: event.phase, at: event.at, cursor: `cx.${event.cursor ?? event.seq}`, data: event.data })),
        nextCursor: last ? `cx.${last.cursor ?? last.seq}` : after,
        hasMore: matches.length > events.length,
      };
    },
    // FIXTURE DATA in Core's shape (runtime/context_graph.go): one of each group and an Experience with a counterexample.
    GetContextGraph: async (id) => visualContextGraph(id),
    GetSessionContextWindow: async (id) => ({
      scope: { workspaceId: workspace, sessionId: id }, capturedAt: at(45), observationId: "visual-window",
      sampleStatus: "available", answeredAt: id === session.id ? "2026-09-22T01:16:20Z" : at(44),
      step: id === session.id ? "3" : undefined, projectionMode: "compact", sampleRelation: "current_window",
      limitSource: "configured", modelContextLimit: { quality: "exact", tokens: 32_768 },
      outputReserve: { quality: "exact", tokens: 4_096 }, effectiveMargin: { quality: "exact", tokens: 672 },
      usableLimit: { quality: "exact", tokens: 28_000 }, used: { quality: "estimated", tokens: 14_000 },
      segments: [
        { kind: "system", quality: "estimated", tokens: 2_000 }, { kind: "state", quality: "estimated", tokens: 1_500 },
        { kind: "tools", quality: "estimated", tokens: 2_500 }, { kind: "history", quality: "estimated", tokens: 8_000 },
      ],
      occupancy: 0.5, lastReset: null, lastCompaction: null,
    }),
    GetVerification: async (id) => ({
      scope: { workspaceId: workspace, sessionId: id }, recordStatus: "passed", freshness: "stale", updatedAt: at(44),
      claims: { required: 2, confirmed: 1, stale: 1, unsettled: 0, rejected: 0, complete: false }, verifiedNow: false,
    }),
    ExecutionResources: async () => { throw new Error("Visual fixture has no live kernel resource probe"); },
    GetRuntimeEventDetails: async (id, eventId) => {
      const event = visualEvents.find(item => item.sessionId === id && item.id === eventId);
      if (!event) throw new Error("visual event not found");
      // Core matches the event's correlation (its tool call) against the transcript's tool calls.
      const call = event.correlationId ? visualToolTranscript[event.correlationId] : undefined;
      if (!call) return { contentStatus: "metadata_only" };
      return { contentStatus: "bounded_transcript", arguments: call.arguments, result: call.result };
    },
    PickWorkspace: async () => { open = true; return state(open); },
    // A recent entry under a removed folder is reported missing, so the greyed row can be seen.
    MissingDirectories: async (paths) => paths.filter((path) => path.includes("/Archive/")),
    // Counted so a test can see whether a project switch was performed or cancelled. A folder that
    // is gone fails to open, as Go's OpenWorkspace does.
    OpenWorkspace: async (path) => {
      if (path.includes("/Archive/")) throw new Error(`open workspace: ${path}: no such file or directory`);
      open = true;
      const w = window as unknown as { __lcxOpenWorkspaceCalls?: number };
      w.__lcxOpenWorkspaceCalls = (w.__lcxOpenWorkspaceCalls ?? 0) + 1;
      openProject(path);
      return state(open);
    },
    NoProjectDir: async () => noProjectDir,
    ListProjects: async (paths) => {
      listed = paths;
      window.setTimeout(() => listed.forEach(sendProject), 30);
    },
    ShowThread: async (id) => {
      seen.add(id);
      listed.forEach(sendProject);
    },
    UpdateListedSession: async (path, id, patch) => {
      const rows = threadsOf(path).map((row) => (row.id === id ? { ...row, ...patch } : row));
      if (path === openPath) sessions = rows;
      else shelf[path] = rows;
      sendProject(path);
      return { sessionId: id, written: true, session: rows.find((row) => row.id === id) };
    },
    StopListedSession: async (path, id) => {
      const rows = threadsOf(path).map((row) => (row.id === id ? { ...row, status: "interrupted" } : row));
      if (path === openPath) sessions = rows;
      else shelf[path] = rows;
      sendProject(path);
      return { requested: [id], elsewhere: [], changed: [], unknown: [], truncated: false };
    },
    ApproveListedGate: async (path, id) => {
      const rows = threadsOf(path).map((row) => (row.id === id ? { ...row, status: "running" } : row));
      if (path === openPath) sessions = rows;
      else shelf[path] = rows;
      sendProject(path);
      return { started: true };
    },
    ConfigureIsland: async () => undefined,
    GetState: async () => state(open),
    ListWorktreeVault: async () => ({ items: [], usage: { entries: 0, bytes: 0, maxEntries: 0, maxBytes: 0 } }),
    InspectWorktreeVault: async () => { throw new Error("NOT_FOUND: no vault entry"); },
    GetHealth: async () => health,
    ListSessions: async (limit, pageToken) => {
      const offset = Number(pageToken || 0);
      const page = sessions.slice(offset, offset + limit);
      return { sessions: page, nextPageToken: offset + limit < sessions.length ? String(offset + limit) : undefined };
    },
    ConfirmSessionMembership: async (_generation, ids) => ids.map((sessionId) => {
      const row = sessions.find((item) => item.id === sessionId);
      return row ? { sessionId, status: "present", resourceRevision: row.updatedAt } : { sessionId, status: "absent" };
    }),
    RecoveryChildCapabilityStatus: async () => {
      const unavailable = { supported: false, available: false, permitted: false, reason: "HP-P2: requires local daemon host" };
      return {
        transport: "embedded",
        inspect: { ...unavailable, name: "recovery.native-child.inspect.v1" },
        review: { ...unavailable, name: "recovery.native-child.review.v1" },
        reconcile: { ...unavailable, name: "recovery.native-child.reconcile.v1" },
        authorize: { ...unavailable, name: "recovery.native-child.authorize.v1" },
        recover: { ...unavailable, name: "recovery.native-child.recover.v1" },
      };
    },
    RecoveryChildPlan: async (_generation, parentId) => ({ entries: subagents.filter((child) => child.parentSessionId === parentId && child.mode !== "imported")
      .map((child) => ({ childId: child.sessionId, status: child.status, reason: child.status === "interrupted" ? "requires_inspection_or_repair" : "not_interrupted" })) }),
    RecoveryChildEffects: async () => { throw new Error("NOT_FOUND: no verified recovery subject in this fixture"); },
    RecoveryChildInspections: async () => { throw new Error("NOT_FOUND: no verified recovery subject in this fixture"); },
    RecoveryChildInspection: async () => { throw new Error("NOT_FOUND: no inspection record in this fixture"); },
    RecoveryChildReadObservation: async () => { throw new Error("NOT_FOUND: no verified recovery subject in this fixture"); },
    RecoveryChildDecision: async () => ({ state: "unknown" }),
  RecoveryChildInspectCommand: async () => { throw new Error("daemon-only"); },
  RecoveryChildReviewCommand: async () => { throw new Error("daemon-only"); },
  RecoveryChildReconcileCommand: async () => { throw new Error("daemon-only"); },
  RecoveryChildAuthorizeCommand: async () => { throw new Error("daemon-only"); },
  RecoveryChildRecoverCommand: async () => { throw new Error("daemon-only"); },
    GetSession: async (id) => find(id),
    UpdateSessionUI: async (id, patch) => ({ sessionId: id, written: true, session: replace({ ...find(id), ...patch }) }),
    CreateSession: async (goal) => createSession(goal, "local"),
    CreateSessionWithRuntime: async (goal, _paths, kind) => createSession(goal, kind),
    CreateHarnessSession: async (goal, _paths, kind, _base, harness, _generation) => replace({ ...createSession(goal, kind), modelRef: undefined, harness }),
    ListHarnesses: async () => registry(),
    HarnessCatalog: async (refresh, requested) => {
      if (requested !== generation) throw new Error("WORKSPACE_CHANGED");
      if (!trusted) return [];
      return registry().map<HarnessCatalogEntry>(({ id: harness, label }) => {
        if (!scenario || scenario === "missing" || (scenario === "large" && harness !== "omp")) return { harness, label, status: "missing" };
        if (scenario === "auth_required" || scenario === "setup_required" || scenario === "protocol_error") return { harness, label, status: scenario };
        if (!refresh && harness !== "omp") return { harness, label, status: "registered" };
        const { configOptions, version } = catalog(harness, []);
        return { harness, label, status: "ready", version, updatedAt: at(0), configOptions };
      });
    },
    DiscoverHarness: async (id, harness, settings, _generation) => {
      if (!trusted) return { harness, status: "untrusted" };
      if (!scenario || (scenario === "large" && harness !== "omp")) return { harness, status: "missing" };
      if (scenario === "missing" || scenario === "auth_required" || scenario === "setup_required" || scenario === "protocol_error") {
        return { harness, status: scenario };
      }
      return catalog(harness, selections(id, settings));
    },
    HarnessState: async (id) => views.get(id) ?? { harness: find(id).harness ?? "lcx", status: "idle" },
    AnswerHarnessPermission: async (id, runId, permissionId, choice) => {
      const view = views.get(id);
      if (!view || view.runId !== runId || view.permission?.id !== permissionId) throw new Error("Expired request");
      if (!choice) {
        replace({ ...find(id), status: "interrupted" });
        const cancelled: HarnessView = { harness: view.harness, runId, status: "interrupted", settings: view.settings };
        views.set(id, cancelled);
        return cancelled;
      }
      const content = choice === "allow" || choice === "allow-all" ? "Applied the edit." : "Skipped the edit.";
      const rows = transcripts[id];
      rows.push({ sessionId: id, seq: rows.length, role: "assistant", json: { content }, displayThought: "Reviewed the requested change." });
      replace({ ...find(id), status: "completed", final: content });
      const done: HarnessView = { harness: view.harness, runId, status: "completed", configOptions: view.configOptions, settings: view.settings };
      views.set(id, done);
      return done;
    },
    CancelSubtree: async (id) => {
      if (!views.has(id)) return visualAppStub().CancelSubtree(id);
      views.delete(id);
      replace({ ...find(id), status: "interrupted" });
      return { requested: [id], elsewhere: [], changed: [], unknown: [], truncated: false };
    },
    GetSessionRuntime: async (id) => ({ ...runtimeOf(id), path: "" }),
    InspectSessionWorktree: async (id) => {
      const binding = runtimeOf(id);
      if (binding.kind === "local") {
        return { sessionId: id, runtimeKind: "local", exists: false, registered: false, branchExists: false };
      }
      // The Host gives worktrees opaque, stable witnesses instead of local paths.
      const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(binding.path));
      const checkoutIdentity = `sha256:${Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("")}`;
      return {
        sessionId: id,
        runtimeKind: binding.kind,
        role: "owner",
        owner: id,
        checkoutIdentity,
        branch: binding.branch,
        exists: true,
        registered: true,
        branchExists: true,
        head: binding.head,
        targetHead: "0f6c33a",
        dirtyFiles: [],
        statusDigest: "sha256:clean",
        unappliedCommits: handoff(id).commits,
      };
    },
    RemoveSessionWorktree: async () => ({ result: { action: "removed", directoryRemoved: true, branchDeleted: true } }),
    DeleteSession: async (id) => {
      sessions = sessions.filter((item) => item.id !== id);
      return { result: { sessionId: id, worktree: { action: "none" } } };
    },
    WorktreeHandoffPlan: async (id) => handoff(id),
    ApplySessionWorktree: async (id) => ({ plan: handoff(id), action: ok("Fast-forwarded main to 98ab42f"), targetHead: "98ab42f" }),
    DeliveryAccess: async () => ({ workspaceId: "", commandNamespace: "", version: "1.20", apply: false, pending: false, resolveApply: false, holds: false, resolveHold: false, hub: false, respawn: false, history: false }),
    PendingWorktreeApply: async () => null,
    VerifyAndApplySessionWorktree: async () => { throw new Error("Visual fixture has no attached delivery checkout"); },
    DispatchHolds: async () => { throw new Error("No attached daemon in visual fixtures"); },
    ResolveDispatchHold: async () => { throw new Error("No attached daemon in visual fixtures"); },
    RespawnDriftedHubTask: async () => { throw new Error("No attached daemon in visual fixtures"); },
    ResolveWorktreeApply: async () => { throw new Error("Visual fixture has no attached delivery checkout"); },
    PickContextFiles: async () => ["docs/architecture.md"],
    PickContextDirectory: async () => ["internal/backend"],
    MessagePage: async (id, beforeSeq, limit) => {
      const rows = (transcripts[id] ?? []).filter((row) => beforeSeq <= 0 || row.seq < beforeSeq);
      const page = rows.slice(-limit);
      return { messages: page, hasMore: rows.length > page.length, nextBefore: page[0]?.seq ?? 0 };
    },
    GetConfigState: currentConfig,
    TrustWorkspace: async (_digest, expectedGeneration) => {
      if (expectedGeneration !== generation) throw new Error("WORKSPACE_CHANGED");
      trusted = true;
      return currentConfig();
    },
    SaveConcurrency: async (_digest, limits) => visualSaveConcurrency(limits),
    StartAgent: async (id, cfg) => start(id, cfg),
    ContinueAgent: async (id, content, cfg) => {
      const rows = transcripts[id] ?? [];
      transcripts[id] = [...rows, { sessionId: id, seq: (rows.at(-1)?.seq ?? -1) + 1, role: "user", json: { content } }];
      return start(id, cfg);
    },
    GetWorkflowSummary: async (id) => (id === gate.id ? gateSummary : null),
    ApproveWorkflowGate: async () => ({ ...gateSummary, status: "running", pendingGates: [] }),
    GetTaskState: async (id) => {
      const info = await (contextTaskStates[id]?.() ?? visualAppStub().GetTaskState(id));
      if (id !== tasks.id) return info;
      return { ...info, state: { ...info.state, tasks: visualTaskList() }, obligations: [...(info.obligations ?? []), "tasks"] };
    },
    // The harness's freshness: this fixture cite changed after its note was written, so the Context
    // page shows the stale marker (Core compares the main checkout's blobs).
    ThreadNotes: async (id) => {
      const info = await (contextTaskStates[id]?.() ?? visualAppStub().GetTaskState(id));
      return (info.state.notes ?? []).map((note) => {
        const cites = (note.cites ?? []).map((cite) => ({ path: cite.path, stale: staleFixtureCites[cite.path] === true }));
        return { id: note.id, by: note.by, text: note.text, cites, stale: cites.some((cite) => cite.stale) };
      });
    },
    SearchText: async (query, path, limit) => visualSearchText(query, path, limit),
    FindFiles: async (pattern, path, limit) => visualFindFiles(pattern, path, limit),
    // A worktree's search reads the same fixture tree: the fixture worktrees mirror the project.
    SessionSearchText: async (_sessionId, query, path, limit) => visualSearchText(query, path, limit),
    SessionFindFiles: async (_sessionId, pattern, path, limit) => visualFindFiles(pattern, path, limit),
    // A fresh object per answer, as the bridge's JSON decoding gives the app.
    GitHistory: gitHistory,
    GitCommitDetail: gitCommitDetail,
    GitStatus: async () => ({ files: mainStatus.files }),
    GitDiff: async (path, staged) => {
      const content = `diff --git a/${path} b/${path}\n@@ -1,3 +1,3 @@\n-old line\n+new line\n context\n`;
      return { path, content, bytes: content.length, truncated: false, staged };
    },
    GitStage: async (path) => {
      setStaged(path, true);
      return ok("Staged");
    },
    GitUnstage: async (path) => {
      setStaged(path, false);
      return ok("Unstaged");
    },
    GitRevert: async () => ok("Reverted"),
    GitCommit: async () => ok("[main 1a2b3c4] Update docs"),
    GitPush: async () => ok("Everything up-to-date"),
    RunShell: async (_id, command) => ({ command, exitCode: 0, duration: 1.2e9, stdout: { total: 0, truncated: false }, stderr: { total: 0, truncated: false }, cancelled: false }),
    StartLSP: async () => lspStatus,
    StopLSP: async () => undefined,
    // Core resolves the root from the session: a worktree has its own servers, none started there yet.
    GetLSPStatus: async (sessionId) => {
      const own = sessionId ? runtimeOf(sessionId) : localRuntime;
      return own.kind === "worktree"
        ? lspServers.map(({ pid: _pid, startedAt: _started, lastUsedAt: _used, ...server }) => ({ ...server, root: own.path, state: server.state === "unavailable" ? "unavailable" : "stopped" }))
        : lspServers;
    },
    // DESK-W3 LSP
    GetLSPDiagnosticsStatus: async () => ({ state: "clean", complete: true, diagnostics: [] }),
    GetSubagentTree: async (id) => ({ nodes: id === tasks.id ? visualTaskTree() : id === session.id ? subagents : [], incomplete: false }),
    GetSessionCheckpoints: async (id) => (id === session.id ? checkpoints : []),
    // Session import (ADR-0012): the running sources, the fixture list of the chosen one, its
    // previews, and an import that adds a session the thread view then opens. The imported row keeps
    // its final `imported` notice. Disabling the plugin in Settings → Plugins empties the sources.
    ImportSources: async () => (visualPlugins.some((plugin) => plugin.manifest.id === "omp-import" && plugin.enabled) ? visualImportSources : []),
    ListImportSessions: async (source, opts) => {
      const query = (opts.query ?? "").trim().toLowerCase();
      return visualOMPSessions
        .filter((row) => row.source === source && (opts.all || row.workspaceMatch) && (!query || `${row.title ?? ""}\n${row.id}\n${row.cwd}`.toLowerCase().includes(query)))
        .slice(0, opts.limit ?? 100);
    },
    PreviewImport: async (source, path) => {
      const found = visualOMPSessions.find((row) => row.source === source && row.path === path);
      if (!found) throw "session not found";
      return visualOMPPreview(found);
    },
    ImportSession: async (source, path) => {
      const found = visualOMPSessions.find((row) => row.source === source && row.path === path);
      if (!found) throw "session not found";
      const preview = visualOMPPreview(found);
      if (found.imported) {
        return { sessionId: found.imported.sessionId, alreadyImported: true, sourceChanged: found.imported.sourceChanged, sessions: 0, preview };
      }
      const now = new Date().toISOString();
      found.imported = { sessionId: preview.sessionId, importedAt: now, sourceChanged: false };
      const imported: Session = {
        id: preview.sessionId,
        createdAt: now,
        updatedAt: now,
        status: "completed",
        goal: preview.goal,
        title: preview.goal,
      };
      sessions = [imported, ...sessions];
      transcripts[preview.sessionId] = [
        { sessionId: preview.sessionId, seq: 0, role: "user", json: { content: preview.firstUser } },
        { sessionId: preview.sessionId, seq: 1, role: "assistant", json: { content: preview.lastAssistant } },
        { sessionId: preview.sessionId, seq: 2, role: "user", json: { content: "[runtime] The messages above were imported from a session of another agent runtime.", origin: "imported" } },
      ];
      return { sessionId: preview.sessionId, alreadyImported: false, sourceChanged: false, sessions: 4, preview };
    },
    Plugins: async () => ({
      apiVersion: 1,
      plugins: visualPlugins.map((plugin) => ({ ...plugin })),
      stateReadable: true,
      statePath: { kind: "global_plugins_file" },
    }),
    GetBuildInfo: async () => visualBuildInfo,
    // Execution notebook: one fixture notebook with a cell of each kind. Execution is off as on a
    // host without LCX_EVAL_ENABLED; ?notebook=on turns it on (visual-main.tsx). Only a cell's text
    // edit is kept; the other mutations are visual no-ops (the page is for layout QA).
    ExecutionNotebooks: async () => [visualNotebookInfo],
    ExecutionNotebook: async () => notebookCopy(),
    ExecutionRuntimes: async () => visualNotebookRuntimes,
    ExecutionKernels: async () => visualNotebookKernels,
    ExecutionNotebookRuns: async () => visualNotebookRuns,
    GetEvalConfig: async () => ({ enabled: false, python: "", javascript: "", pythonExplicit: false, javascriptExplicit: false }),
    CreateExecutionNotebook: async () => notebookCopy(),
    DeleteExecutionNotebook: async () => undefined,
    AddExecutionCell: async () => notebookCopy(),
    UpdateExecutionCell: async (_sessionId, _ref, cell, expectedVersion) => {
      if (expectedVersion !== notebookDoc.version) throw `execution notebook version conflict: have ${notebookDoc.version}, expected ${expectedVersion}`;
      notebookDoc = { ...notebookDoc, version: notebookDoc.version + 1, document: { ...notebookDoc.document, cells: notebookDoc.document.cells.map((entry) => (entry.id === cell.id ? cell : entry)) } };
      return notebookCopy();
    },
    DeleteExecutionCell: async () => notebookCopy(),
    MoveExecutionCell: async () => notebookCopy(),
    RunExecutionCell: async () => notebookCopy(),
    RunExecutionNotebook: async () => notebookCopy(),
    InterruptExecutionNotebook: async () => undefined,
    ResetExecutionKernel: async () => undefined,
    CloseExecutionKernel: async () => undefined,
    ExecutionArtifact: async () => ({
      artifactId: "art-visual", sessionId: "kernel-python", cellId: "py-2", mime: "image/png",
      size: 0, sha256: "", createdAt: "", data: "",
    }),
    StoredExecutionArtifact: async () => ({
      artifactId: "art-visual", sessionId: "kernel-python", cellId: "py-2", mime: "image/png",
      size: 0, sha256: "", createdAt: "", data: "",
    }),
    PickNotebookFile: async () => "",
    PickNotebookExportPath: async () => "",
    ImportExecutionNotebook: async () => notebookCopy(),
    ExportExecutionNotebook: async (_sessionId, _ref, path) => path,
    // DESK-W3 Plugins: the visual fixture models Embedded, not the opt-in daemon.
    PluginDeclarativeCatalog: async () => { throw "NOT_SUPPORTED: this action needs the daemon session"; },
    PluginDeclarativeData: async () => { throw "NOT_SUPPORTED: this action needs the daemon session"; },
    PluginDeclarativeAction: async () => { throw "NOT_SUPPORTED: this action needs the daemon session"; },
    SetPluginEnabled: async (id, enabled) => {
      const plugin = visualPlugins.find((row) => row.manifest.id === id);
      if (!plugin) throw `plugin not found: ${id}`;
      plugin.enabled = enabled;
      plugin.state = enabled ? "running" : "disabled";
    },
  };
}

function createSession(goal: string, kind: string): Session {
  const id = `session-new-${sessions.length}`;
  const created: Session = {
    id,
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
    status: "created",
    modelRef: "openai/gpt-5.6",
    goal,
    runtime: kind === "worktree" ? { kind: "worktree", branch: `lumencortex/${id}` } : { kind: "local" },
  };
  if (kind === "worktree") {
    createdRuntimes[id] = { kind: "worktree", path: `/Users/demo/Projects/.lumencortex-worktrees/${id}`, branch: `lumencortex/${id}`, base: "main", head: "0f6c33a" };
  }
  sessions = [created, ...sessions];
  transcripts[id] = [{ sessionId: id, seq: 0, role: "user", json: { content: goal } }];
  return created;
}

function visualContextGraph(sessionId: string): ContextGraphView {
  const node = (id: string, kind: string, summary: string, status: string, validation: string, freshness: string, sourceRef = id) => ({ id, kind, summary, sourceRef, status, validation, freshness });
  return {
    sessionId,
    stateVersion: 7,
    capturedAt: "2026-09-22T01:20:00Z",
    nodes: [
      node(sessionId, "session", "", "context", "record_checked", "current"),
      node("experience:x-sqlite", "experience", "SQLite driver upgrades break migrations that rely on implicit rowid", "needs_revision", "contested", "requires_condition_check", "cognition:x-sqlite@3"),
      node("experience:x-tests", "experience", "Run migration tests against a copy of the workspace database", "validated", "conditional", "requires_condition_check", "cognition:x-tests@1"),
      node("verification", "verification", "Verification: failed", "failed", "record_checked", "stale", "task_state:7:verification"),
      node("reference:r1", "reference", "path: internal/store/migrations", "included", "record_checked", "unknown", "internal/store/migrations"),
      node("note:n1", "note", "Keep the old driver behind a build tag until the release", "context", "unverified", "requires_condition_check", "note:n1"),
      node("event:e1", "tool", "shell: go test ./internal/store/...", "failed", "record_checked", "historical", "event:e1"),
      node("workflow", "workflow", "Workflow action: apply; status: waiting_gate", "waiting_gate", "record_checked", "current", "task_state:7:workflow"),
    ],
    links: [],
    attention: [
      { nodeId: "experience:x-sqlite", reason: "experience_counterexample", summary: "SQLite driver upgrades break migrations that rely on implicit rowid", sourceRef: "cognition:x-sqlite@3", validation: "contested", freshness: "requires_condition_check" },
      { nodeId: "verification", reason: "unresolved_verification", summary: "Verification: failed", sourceRef: "task_state:7:verification", validation: "record_checked", freshness: "stale" },
      { nodeId: "reference:r1", reason: "selected_reference", summary: "path: internal/store/migrations", sourceRef: "internal/store/migrations", validation: "record_checked", freshness: "unknown" },
    ],
    truncated: false,
    prunedThrough: 0,
    rejectedCandidates: 1,
  };
}
