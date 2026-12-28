import { AGENT_LIMITS, builtinAgents } from "../app/agent-catalog";
import type { AppAPI } from "../lib/bridge";
import type { HubAgent, HubView } from "../lib/hub-types";
import type {
  AgentDebugSnapshot,
  ExecutionKernel,
  ExecutionNotebook,
  ExecutionNotebookInfo,
  ExecutionNotebookRun,
  ExecutionRuntimeInfo,
  CheckArtifact,
  CheckResult,
  ChecksInfo,
  Health,
  LSPServerStatus,
  LSPStatus,
  Message,
  ConfigState,
  CredentialStatus,
  DirListing,
  FileRead,
  EffectivePrompt,
  FileResult,
  ProviderCatalog,
  RuntimeEvent,
  SearchMatch,
  SearchResult,
  Session,
  SessionCheckpoint,
  SessionRuntime,
  SubagentNode,
  TaskStateInfo,
  AgentCatalog,
  AgentEntry,
  BuildInfo,
  ImportPreview,
  ImportSessionSummary,
  ImportSource,
  PluginInfo,
} from "../types";
import { cancelVisualSubtree, startVisualTask, taskSession } from "./task-fixture";
import {
  visualDeleteSkill,
  visualSaveSkill,
  visualSetSkillEnabled,
  visualSkillContent,
  visualSkillList,
} from "./skill-fixture";

export const workspace = "/Users/demo/Projects/lumencortex";

// OMP session import fixtures (ADR-0012): one session of this workspace, one of another, and one
// imported before whose source changed. The preview of the first mirrors Core's counts for a real
// session with thinking blocks, images and subagents.
export const visualImportSources: ImportSource[] = [
  { id: "omp", name: "OMP", converter: 1, defaultRoot: "/Users/demo/.omp/agent/sessions" },
];

// The built-in OMP import plugin as the Settings → Plugins pane lists it.
export const visualPlugins: PluginInfo[] = [
  {
    manifest: {
      id: "omp-import",
      name: "OMP session import",
      version: "1.0.0",
      description: "Reads oh-my-pi (OMP) JSONL sessions read-only and imports their visible history, including subagent sessions.",
      apiVersion: 1,
      capabilities: ["session-import"],
      icon: "import",
    },
    builtin: true,
    enabled: true,
    state: "running",
    failures: 0,
    // The Host's catalog row names the source without its directory (DT04-CR-04).
    importSource: { id: "omp", name: "OMP", converter: 1 },
  },
];

// The build identity GetBuildInfo reports: a released Desktop over a pinned Core module.
export const visualBuildInfo: BuildInfo = {
  app: "LumenCortex Desktop",
  appVersion: "0.1.0",
  commit: "0f6d9214c2ab7c1d5e8f3a9b6d4c2e1f0a9b8c7d",
  commitSource: "ldflags",
  builtAt: "2026-10-22T18:04:00Z",
  coreModule: "github.com/edynasty/LumenCortex",
  coreVersion: "v0.1.2",
  coreLocal: false,
  coreRuntimeVersion: "0.1.2-preview",
  goVersion: "go1.24.3",
  goos: "darwin",
  goarch: "arm64",
};

export const visualOMPSessions: ImportSessionSummary[] = [
  {
    source: "omp",
    path: "/Users/demo/.omp/agent/sessions/-Users-demo-Projects-lumencortex/2026-10-21T09-12-00-000Z_01a2b3c4-0000-7000-8000-000000000001.jsonl",
    id: "01a2b3c4-0000-7000-8000-000000000001",
    title: "Fix the parser bug",
    cwd: workspace,
    createdAt: "2026-10-21T09:12:00.000Z",
    updatedAt: "2026-10-21T10:04:00.000Z",
    size: 284_113,
    children: 3,
    workspaceMatch: true,
  },
  {
    source: "omp",
    path: "/Users/demo/.omp/agent/sessions/-Users-demo-Projects-runtime/2026-10-20T07-40-00-000Z_01a2b3c4-0000-7000-8000-000000000002.jsonl",
    id: "01a2b3c4-0000-7000-8000-000000000002",
    title: "Retire the old indexer",
    cwd: "/Users/demo/Projects/runtime",
    createdAt: "2026-10-20T07:40:00.000Z",
    updatedAt: "2026-10-20T08:15:00.000Z",
    size: 91_204,
    children: 0,
    workspaceMatch: false,
  },
  {
    source: "omp",
    path: "/Users/demo/.omp/agent/sessions/-Users-demo-Projects-lumencortex/2026-10-18T12-00-00-000Z_01a2b3c4-0000-7000-8000-000000000003.jsonl",
    id: "01a2b3c4-0000-7000-8000-000000000003",
    title: "Migration notes",
    cwd: workspace,
    createdAt: "2026-10-18T12:00:00.000Z",
    updatedAt: "2026-10-19T09:30:00.000Z",
    size: 41_882,
    children: 1,
    workspaceMatch: true,
    imported: { sessionId: "session-omp-imported", importedAt: "2026-10-19T10:00:00.000Z", sourceChanged: true },
  },
];

export function visualOMPPreview(session: ImportSessionSummary): ImportPreview {
  const imported = session.imported;
  return {
    source: session,
    sessionId: imported?.sessionId ?? "session-omp-fix-parser",
    goal: session.title ?? session.id,
    model: "deepseek/coder",
    firstUser: "Fix the parser bug in src/parse.go.",
    lastAssistant: "Fixed the off-by-one; tests pass.",
    stats: {
      rows: 24, userMessages: 3, assistantMessages: 5, toolCalls: 7, toolResults: 7,
      notices: 1, markers: 1, thinkingBlocks: 11, hiddenMessages: 4, retriedTurns: 1,
      images: 2, compactions: 1, branchReturns: 0, interruptedCalls: 1,
      orphanResults: 0, duplicateCalls: 0, truncatedRows: 0,
    },
    offBranch: 1,
    malformed: 0,
    children: session.children > 0
      ? [
          { key: "Scout1", sessionId: "session-omp-child-scout", agent: "scout", goal: "Scout1 (scout)", rows: 6 },
          { key: "Scout1/Inner", sessionId: "session-omp-child-inner", agent: "scout", goal: "Inner (scout)", rows: 3 },
          { key: "Killed", sessionId: "session-omp-child-killed", agent: "scout", goal: "Killed (scout)", rows: 2, aborted: true },
        ].slice(0, session.children)
      : undefined,
    sha256: `sha256:${session.id}`,
    warnings: session.workspaceMatch
      ? [{ code: "open_tool_calls", message: "The source ended with tool calls that have no result." }]
      : [{ code: "workspace_mismatch", message: "The session ran in another directory." }],
  };
}


// This legacy catalog has a custom copy under the specialist ID "reviewer".
// Mutable, so create/edit/delete flows behave like the Desktop backend without a file.
const visualAgents: AgentEntry[] = [
  {
    id: "ask", name: "Ask", description: "Answers questions about the workspace without changing anything.",
    use: "conversation", policy: "read-only", delegation: "none", instructions: "", models: null,
    builtin: true, source: "builtin", digest: "sha256:ask", forConversation: true, editable: true,
  },
  {
    id: "agent", name: "Agent", description: "Works on the task with the access the thread grants.",
    use: "conversation", policy: "full", delegation: "isolated", instructions: "", models: null,
    builtin: true, source: "builtin", digest: "sha256:agent", forConversation: true, editable: true,
  },
  {
    id: "explore", name: "Explore", description: "Read-only research: searches and reads the workspace and reports what it found.",
    use: "delegation", policy: "read-only", delegation: "none", instructions: "", models: null,
    builtin: true, source: "builtin", digest: "sha256:explore", forConversation: false, editable: true,
  },
  {
    id: "worker", name: "Worker", description: "Changes files in its own isolated worktree to finish one bounded objective; the user applies the result.",
    use: "delegation", policy: "workspace", delegation: "none", instructions: "", models: null,
    builtin: true, source: "builtin", digest: "sha256:worker", forConversation: false, editable: true,
  },
  ...builtinAgents().filter((agent) => ["sonic", "security-reviewer", "thread-historian"].includes(agent.id)),
  {
    id: "reviewer", name: "Code reviewer", description: "Reads diffs and names risks.",
    use: "conversation", policy: "read-only", delegation: "none",
    instructions: "Lead with the risk, then the evidence.", effort: "high",
    models: [{ model: "openai/gpt-5.6", effort: "high" }],
    builtin: false, source: "global", digest: "sha256:reviewer", forConversation: true, editable: true,
  },
];
const visualAgentCatalog = (): AgentCatalog => ({
  agents: structuredClone(visualAgents),
  limits: AGENT_LIMITS,
  globalPath: "/home/.config/lumencortex/lumencortex.json",
  globalDigest: "sha256:visual",
});

// The compiled-in specialists the page opens drafts from. They are not part of the catalog until
// the user saves one; the reviewer's models stand in for an oh-my-pi model role.
const visualAgentPresets: AgentEntry[] = [
  {
    id: "reviewer", name: "Reviewer",
    description: "Read-only review of the current change: verdict, confidence and findings with priority and file:line.",
    use: "both", policy: "read-only", delegation: "none",
    instructions: "Review the current change for defects the author would want fixed before merge.",
    effort: "high", models: [{ model: "openai/gpt-5.6", effort: "high" }],
    builtin: false, source: "preset", digest: "", forConversation: true, editable: true,
    origin: "reviewer", ompRole: "slow",
  },
  {
    id: "sonic", name: "Sonic",
    description: "Strictly mechanical edits or data collection with explicit instructions; it makes no scope decisions.",
    use: "delegation", policy: "workspace", delegation: "none",
    instructions: "Worker agent for strictly mechanical edits or data collection.",
    effort: "low", models: null,
    builtin: false, source: "preset", digest: "", forConversation: false, editable: true,
    origin: "sonic", ompRole: "smol",
  },
];
export const localRuntime: SessionRuntime = { kind: "local", path: workspace, branch: "main", head: "0f6c33a" };
export const runtime: SessionRuntime = {
  kind: "worktree",
  path: "/Users/demo/Projects/.lumencortex-worktrees/session-demo",
  branch: "lumencortex/demo",
  base: "main",
  head: "98ab42f",
};

export const session: Session = {
  id: "session-demo",
  createdAt: "2026-09-22T01:00:00Z",
  updatedAt: "2026-09-22T02:00:00Z",
  status: "running",
  provider: "openai",
  model: "gpt-5.6",
  goal: "Refactor provider settings and add tests without changing public behavior",
  modelRef: "openai/gpt-5.6",
  runtime: { kind: "worktree", branch: runtime.branch },
  title: "Provider settings refactor",
};

export const messages: Message[] = [
  { sessionId: session.id, seq: 0, role: "user", json: { content: "Refactor provider settings and add tests." } },
  { sessionId: session.id, seq: 1, role: "assistant", json: { content: "I’ll inspect the provider configuration and existing tests first." } },
  { sessionId: session.id, seq: 2, role: "tool", json: { name: "search_text", content: JSON.stringify({ path: "internal/backend/provider_config.go", ok: true }) } },
  { sessionId: session.id, seq: 3, role: "assistant", json: { content: `The project already separates global and project scopes. I’ll preserve that contract.\n\n\`\`\`ts\nexport const scopeOrder = ["global", "project"] as const; // ${"precedence ".repeat(24)}\n\`\`\`` } },
];

// Runtime-authored rows (origin) render as notices; the thread scene shows each kind.
export const threadMessages: Message[] = [
  ...messages,
  { sessionId: session.id, seq: 4, role: "tool", json: { tool_call_id: "call_1", origin: "tool_interrupted", content: "run ended before the tool result was saved; re-check workspace state before repeating side effects" } },
  { sessionId: session.id, seq: 5, role: "user", json: { origin: "completion_blocked", content: "Workflow contract rejected completion: the verify action has not passed. Continue the current action and obtain the required evidence." } },
];

export const visualConfigState: ConfigState = {
  workspace: "/repo/lumencortex",
  trusted: true,
  model: "openai/gpt-5.6",
  failover: [],
  models: [
    { ref: "openai/gpt-5.6", providerName: "OpenAI", modelName: "GPT-5.6", modelID: "gpt-5.6", context: 128000, output: 32000, toolCalling: true, inputModalities: ["text"], reasoningFormat: "", apiKeyEnv: "OPENAI_API_KEY", apiKeySet: true, efforts: ["low", "medium", "high"] },
    { ref: "openai/gpt-5.6-mini", providerName: "OpenAI", modelName: "GPT-5.6 Mini", modelID: "gpt-5.6-mini", context: 64000, output: 16000, toolCalling: true, inputModalities: ["text"], reasoningFormat: "", apiKeyEnv: "OPENAI_API_KEY", apiKeySet: true },
    { ref: "openai/embed-text", providerName: "OpenAI", modelName: "Embed Text", modelID: "embed-text", context: 8192, output: 512, toolCalling: false, inputModalities: ["text"], reasoningFormat: "", apiKeyEnv: "OPENAI_API_KEY", apiKeySet: true },
    { ref: "deepseek/deepseek-chat", providerName: "DeepSeek", modelName: "DeepSeek Chat", modelID: "deepseek-chat", context: 64000, output: 8000, toolCalling: true, inputModalities: ["text"], reasoningFormat: "", apiKeyEnv: "DEEPSEEK_API_KEY", apiKeySet: false },
  ],
  warnings: [
    { code: "untrusted_override", path: "/repo/lumencortex.json", key: "providers.local", trustEntry: "/repo/lumencortex", trustFile: "/home/.config/lumencortex/lumencortex.json", message: "ignored providers.local" },
    { code: "default_limit", key: "deepseek/deepseek-chat.output", message: "model deepseek/deepseek-chat sets no output; using 4096" },
  ],
  globalPath: "/home/.config/lumencortex/lumencortex.json",
  globalDigest: "sha256:visual",
  concurrency: {
    current: { maxAgents: 16, maxChildrenPerParent: 8 },
    default: { maxAgents: 16, maxChildrenPerParent: 8 },
    max: { maxAgents: 64, maxChildrenPerParent: 32 },
  },
};

// Core writes saved limits to the global file, so a reload returns them; the object changes only on a
// save, as Core's reply would.
let configState = visualConfigState;
export function visualSaveConcurrency(limits: ConfigState["concurrency"]["current"]): ConfigState {
  configState = { ...configState, concurrency: { ...configState.concurrency, current: { ...limits } } };
  return configState;
}

// The visual harness's effective prompt: the shape Core returns for a trusted workspace with one
// project instruction file, one skill and a read-only grant.
export const visualEffectivePrompt: EffectivePrompt = {
  workspace: "/repo/lumencortex",
  trusted: true,
  agent: "agent",
  policy: "workspace",
  delegation: "propose",
  layers: [
    { kind: "builtin", source: "core", scope: "core", included: true, bytes: 1480, text: "You are LumenCortex...\n\nYou may change files inside the workspace." },
    { kind: "global-instructions", source: "/home/.config/lumencortex/AGENTS.md", scope: "global", included: true, bytes: 132, text: "## Global instructions (from /home/.config/lumencortex/AGENTS.md)\n\nAnswer in Chinese." },
    { kind: "project-instructions", source: "/repo/lumencortex/AGENTS.md", scope: "project", included: true, bytes: 96, text: "## Project instructions (from /repo/lumencortex/AGENTS.md)\n\nRun gofmt before committing." },
    { kind: "skills", source: "/home/.config/lumencortex/skills, /repo/lumencortex/.lumencortex/skills", scope: "project", included: true, bytes: 210, text: "## Skills (from /home/.config/lumencortex/skills)\n\n### go-test\nRun go test ./..." },
    { kind: "agent-instructions", source: "agent:agent (global)", scope: "agent", included: false, reason: "none", bytes: 0 },
  ],
  tools: [
    { name: "read_file", permission: "read", source: "builtin", included: true },
    { name: "search_text", permission: "read", source: "builtin", included: true },
    { name: "write_file", permission: "write", source: "builtin", included: true },
    { name: "shell", permission: "exec", source: "builtin", included: false, reason: "policy" },
    { name: "lsp_diagnostics", permission: "read", source: "lsp", included: true },
    { name: "recall", permission: "read", source: "task", included: true },
  ],
  warnings: [],
};

export const providerCatalog: ProviderCatalog = {
  model: "openai/gpt-5.6",
  providers: {
    openai: {
      name: "OpenAI",
      package: "openai-compatible",
      settings: {
        baseURL: "https://api.openai.com/v1",
        apiKey: "{env:OPENAI_API_KEY}",
      },
      models: {
        "gpt-5.6": {
          name: "GPT-5.6",
          modelID: "gpt-5.6",
          limit: { context: 128000, output: 32000 },
        },
        "gpt-5.6-mini": {
          name: "GPT-5.6 mini",
          modelID: "gpt-5.6-mini",
          limit: { context: 128000, output: 16000 },
        },
      },
    },
    deepseek: {
      name: "DeepSeek",
      package: "openai-compatible",
      settings: {
        baseURL: "https://api.deepseek.com/v1",
        apiKey: "{env:DEEPSEEK_API_KEY}",
      },
      models: {
        "deepseek-chat": {
          name: "DeepSeek Chat",
          modelID: "deepseek-chat",
          limit: { context: 64000, output: 8000 },
        },
      },
    },
    anthropic: {
      name: "Anthropic",
      package: "anthropic-messages",
      settings: {
        baseURL: "https://api.anthropic.com",
        apiKey: "{env:ANTHROPIC_API_KEY}",
      },
      models: {
        "claude-4-5": {
          name: "the model",
          modelID: "claude-4-5",
          limit: { context: 200000, output: 16000 },
        },
      },
    },
  },
};

const reviewDiff = [
  "diff --git a/frontend/src/components/provider/ProviderSettingsPanel.tsx b/frontend/src/components/provider/ProviderSettingsPanel.tsx",
  "index 201af11..312bc44 100644",
  "--- a/frontend/src/components/provider/ProviderSettingsPanel.tsx",
  "+++ b/frontend/src/components/provider/ProviderSettingsPanel.tsx",
  "@@ -18,7 +18,13 @@ export function ProviderSettingsPanel({",
  "   const t = providerCopy[locale];",
  "-  const controller = useProviderSettingsController(options);",
  "+  const controller = useProviderSettingsController({",
  "+    locale,",
  "+    workspace,",
  "+    selectedModelRef,",
  "+    onSelectedModelRef,",
  "+  });",
  `+  const longLine = "${"0123456789".repeat(30)}";`,
  " ",
  "   return (",
  "     <div className=\"provider-settings\">",
].join("\n");

const visualMCPConfig = {
  id: "filesystem",
  name: "Filesystem Tools",
  command: "npx",
  args: ["-y", "@modelcontextprotocol/server-filesystem", workspace],
  protocolMode: "modern" as const,
  disabled: false,
  scope: "global" as const,
};

// Core's event shapes (internal/agent emit and runtime publish). The demo session has an ended run and a
// run in progress with a failed test, a steer and a tool still running; its subagent has its own session.
// Each carries the id, cursor and reliability Core's bus gives a stored event, the same on the live
// delivery (visual-main.tsx) as on a history read (app-stub.ts), as in runtime/events.go publish. A stored
// event is Core's metadata projection (internal/session AppendRuntimeEvent): a tool call's arguments and
// result are not in it; Core reads them from the transcript (GetRuntimeEventDetails, visualToolTranscript).
const run1 = "run-demo-1";
const run2 = "run-demo-2";
const subRun = "run-subagent-1";
const recorded = (event: RuntimeEvent): RuntimeEvent => ({
  ...event, id: `visual-${event.seq}`, cursor: event.seq, sequence: event.seq, schemaVersion: 1, reliability: "durable",
  // Core's correlation is the payload's tool call id (runtime/events.go publish).
  ...(typeof event.data?.toolCallId === "string" ? { correlationId: event.data.toolCallId } : {}),
});
export const visualEvents: RuntimeEvent[] = ([
  { seq: 1, at: "2026-09-22T01:02:00Z", type: "run.started", sessionId: session.id, runId: run1, data: {} },
  { seq: 2, at: "2026-09-22T01:02:01Z", type: "worktree.created", sessionId: session.id, runId: run1, data: {} },
  { seq: 3, at: "2026-09-22T01:02:05Z", type: "tool.start", sessionId: session.id, runId: run1, data: { toolCallId: "call_1", name: "search_text", step: 1 } },
  { seq: 4, at: "2026-09-22T01:02:06Z", type: "tool.end", sessionId: session.id, runId: run1, data: { toolCallId: "call_1", name: "search_text", ok: true, step: 1 } },
  { seq: 5, at: "2026-09-22T01:08:00Z", type: "workflow.transition", sessionId: session.id, runId: run1, data: { step: 2 } },
  { seq: 6, at: "2026-09-22T01:08:02Z", type: "run.stopped", sessionId: session.id, runId: run1, data: {} },
  // The task thread's last run fell back down its agent's model list (ADR-0009).
  { seq: 7, at: "2026-09-22T01:50:00Z", type: "run.started", sessionId: taskSession.id, data: {} },
  { seq: 8, at: "2026-09-22T01:50:02Z", type: "provider.failover", sessionId: taskSession.id, data: { step: 1, modelRef: "openai/gpt-5.6", nextModelRef: "deepseek/deepseek-v4", class: "availability" } },
  { seq: 9, at: "2026-09-22T01:50:09Z", type: "llm.complete", sessionId: taskSession.id, data: { step: 1, modelRef: "deepseek/deepseek-v4" } },
  { seq: 10, at: "2026-09-22T01:10:00Z", type: "run.started", sessionId: session.id, runId: run2, data: {} },
  { seq: 11, at: "2026-09-22T01:10:01Z", type: "llm.request", sessionId: session.id, runId: run2, data: { step: 1, provider: "openai", model: "gpt-5.6", messages: 8 } },
  { seq: 12, at: "2026-09-22T01:10:09Z", type: "llm.complete", sessionId: session.id, runId: run2, data: { step: 1, model: "gpt-5.6", elapsedMs: 8200 } },
  { seq: 13, at: "2026-09-22T01:11:00Z", type: "subagent.spawned", sessionId: session.id, runId: run2, data: { agent: "reviewer", childSessionId: "subagent-1" } },
  { seq: 14, at: "2026-09-22T01:15:30Z", type: "tool.start", sessionId: session.id, runId: run2, data: { toolCallId: "call_2", name: "shell", step: 2 } },
  { seq: 15, at: "2026-09-22T01:16:12Z", type: "tool.end", sessionId: session.id, runId: run2, data: { toolCallId: "call_2", name: "shell", ok: false, step: 2 } },
  { seq: 16, at: "2026-09-22T01:16:13Z", type: "llm.request", sessionId: session.id, runId: run2, data: { step: 3, provider: "openai", model: "gpt-5.6", messages: 12 } },
  { seq: 17, at: "2026-09-22T01:16:20Z", type: "llm.complete", sessionId: session.id, runId: run2, data: { step: 3, model: "gpt-5.6", elapsedMs: 6900 } },
  { seq: 18, at: "2026-09-22T01:16:21Z", type: "tool.start", sessionId: session.id, runId: run2, data: { toolCallId: "call_3", name: "edit_file", step: 3 } },
  { seq: 19, at: "2026-09-22T01:16:22Z", type: "tool.end", sessionId: session.id, runId: run2, data: { toolCallId: "call_3", name: "edit_file", ok: true, step: 3 } },
  { seq: 20, at: "2026-09-22T01:17:00Z", type: "agent.steer.queued", sessionId: session.id, runId: run2, data: { commandId: "steer-1", steerSeq: 1 } },
  { seq: 21, at: "2026-09-22T01:17:04Z", type: "agent.steer.applied", sessionId: session.id, runId: run2, data: { commandId: "steer-1", steerSeq: 1, step: 4 } },
  { seq: 22, at: "2026-09-22T01:17:10Z", type: "tool.start", sessionId: session.id, runId: run2, data: { toolCallId: "call_4", name: "shell", step: 4 } },
  { seq: 23, at: "2026-09-22T01:11:02Z", type: "run.started", sessionId: "subagent-1", runId: subRun, data: {} },
  { seq: 24, at: "2026-09-22T01:11:03Z", type: "llm.request", sessionId: "subagent-1", runId: subRun, data: { step: 1, provider: "openai", model: "gpt-5.6-mini", messages: 3 } },
  { seq: 25, at: "2026-09-22T01:11:07Z", type: "tool.start", sessionId: "subagent-1", runId: subRun, data: { toolCallId: "call_s1", name: "read_file", step: 1 } },
  { seq: 26, at: "2026-09-22T01:11:07.400Z", type: "tool.end", sessionId: "subagent-1", runId: subRun, data: { toolCallId: "call_s1", name: "read_file", ok: true, step: 1 } },
] as RuntimeEvent[]).map(recorded);

/**
 * What Core's transcript holds for each tool call (GetRuntimeEventDetails: the assistant message's call
 * arguments and the tool message's content). The running call has its arguments and no result yet.
 */
export const visualToolTranscript: Record<string, { arguments: unknown; result?: unknown }> = {
  call_1: { arguments: { pattern: "ProviderConfig", path: "internal/backend" }, result: { content: "internal/backend/provider_config.go:14: type ProviderConfig struct {\ninternal/backend/provider_config.go:52: func (c ProviderConfig) Merge(project ProviderConfig) ProviderConfig {" } },
  call_2: { arguments: { command: "npm test -- provider" }, result: { content: "FAIL src/lib/provider.test.ts > merges the project scope over the global one\n  expected 3 providers, received 2\nTests: 1 failed, 11 passed" } },
  call_3: { arguments: { path: "internal/backend/provider_config.go" }, result: { content: "edited internal/backend/provider_config.go (+12 -4)" } },
  call_4: { arguments: { command: "go test ./internal/backend/..." } },
  call_s1: { arguments: { path: "frontend/src/lib/provider.test.ts" }, result: { content: "import { describe, expect, it } from \"vitest\";\nimport { mergeProviders } from \"./provider\";" } },
};

/** The reviewer's pause point, as its run's debug controller holds it (the stub's GetAgentDebugSnapshot). */
export const visualReviewerPausePoint = { id: "pp-review", event: "BeforeToolCall", tool: "read_file", enabled: true };

export function visualAgentDebugSnapshot(sessionId: string): AgentDebugSnapshot {
  if (sessionId !== "subagent-1") return { runId: "", state: "inactive", revision: 0, boundary: { event: "", step: 0 }, breakpoints: [] };
  return { runId: subRun, state: "paused", revision: 5, boundary: { event: "BeforeToolCall", step: 2, tool: "read_file" }, breakpoints: [visualReviewerPausePoint], reason: visualReviewerPausePoint.id };
}

/** Core's Hub projection of a root: the demo session runs with its reviewer subagent and a small task DAG. */
export function visualHubView(rootId: string, root: Session): HubView {
  const live = root.status === "running";
  const main: HubAgent = {
    sessionId: rootId, role: "main", agent: "build", model: root.modelRef ?? root.model, state: live ? "running" : "completed", live,
    runId: live ? run2 : undefined, boundary: live ? { event: "BeforeToolCall", step: 4, tool: "shell" } : { event: "" },
    currentTool: live ? { name: "shell", toolCallId: "call_4" } : undefined, startedAt: live ? "2026-09-22T01:10:00Z" : root.createdAt,
    spend: { requests: 3, promptTokens: 18240, completionTokens: 2310, totalTokens: 20550, costKnown: false },
    jobs: live ? [{ jobId: "job-1", source: "shell", state: "running", command: "go test ./internal/backend/..." }] : [], revision: 14,
  };
  if (rootId !== session.id) return { root: rootId, generatedAt: "2026-09-22T01:17:30Z", eventCursor: { state: "withheld" }, agents: [main], tasks: [] };
  const lease = { rootId, unitId: "review-tests", holder: "subagent-1", leaseId: "lease-1", expiresAt: "2026-09-22T01:41:00Z", updatedAt: "2026-09-22T01:11:00Z" };
  return {
    root: rootId,
    generatedAt: "2026-09-22T01:17:30Z",
    eventCursor: { state: "withheld" },
    agents: [main, {
      // Held by a pause point before its second tool call (module-4-debug DESIGN §2.1).
      sessionId: "subagent-1", parentSessionId: rootId, role: "subagent", agent: "reviewer", model: "openai/gpt-5.6-mini", state: "paused", live: true,
      runId: subRun, boundary: { event: "BeforeToolCall", step: 2, tool: "read_file" }, startedAt: "2026-09-22T01:11:02Z",
      paused: { runId: subRun, reason: visualReviewerPausePoint.id, boundary: "BeforeToolCall", step: 2, pausedAt: "2026-09-22T01:12:40Z" },
      spend: { requests: 1, promptTokens: 4100, completionTokens: 380, totalTokens: 4480, costKnown: false }, holdings: [lease], revision: 5,
    }],
    tasks: [
      { id: "map-scopes", taskId: "task-1", goal: "Map where global and project provider scopes merge", state: "completed", workerId: rootId },
      { id: "review-tests", taskId: "task-2", goal: "Review the provider tests for scope precedence", state: "running", workerId: "subagent-1", dependsOn: ["map-scopes"], lease },
      { id: "update-docs", taskId: "task-3", goal: "Update the configuration docs once the refactor lands", state: "pending", dependsOn: ["review-tests"] },
    ],
    leases: [lease],
  };
}

export const health: Health = {
  database: { kind: "workspace_store" },
  budget: { softBytes: 67108864, hardBytes: 134217728, maxAgents: 16 },
  usedBytes: 24117248,
  activeAgents: 1,
  pressure: false,
};

export const lspStatus: LSPStatus = {
  running: true,
  name: "typescript-language-server",
  command: "typescript-language-server",
  pid: 42117,
  pendingRequests: 0,
  diagnostics: 2,
};

// Core's built-in catalogue as a workspace sees it: one server woken by the agent, the rest not started
// or without their command on PATH.
export const lspServers: LSPServerStatus[] = [
  {
    language: "go",
    name: "gopls",
    command: "gopls",
    root: workspace,
    state: "stopped",
  },
  {
    language: "typescript",
    name: "typescript-language-server",
    command: "typescript-language-server",
    root: workspace,
    state: "idle",
    pid: 42117,
    startedAt: "2026-10-21T08:12:04.000Z",
    lastUsedAt: "2026-10-21T08:40:31.000Z",
  },
  {
    language: "python",
    name: "pyright",
    command: "pyright-langserver",
    root: workspace,
    state: "unavailable",
    lastError: "server command not found: pyright-langserver",
  },
  {
    language: "rust",
    name: "rust-analyzer",
    command: "rust-analyzer",
    root: workspace,
    state: "stopped",
  },
];

export const subagents: SubagentNode[] = [{
  sessionId: "subagent-1",
  parentSessionId: session.id,
  kind: "subagent",
  goal: "Review provider tests",
  status: "running",
  active: true,
  createdAt: "2026-09-22T01:11:00Z",
  updatedAt: "2026-09-22T01:16:00Z",
  runtime,
  children: [],
}];

export const checkpoints: SessionCheckpoint[] = [{
  sessionId: session.id,
  seq: 4,
  at: "2026-09-22T01:08:00Z",
  reason: "workflow",
  json: { action: "refactor-provider" },
}];

// The Task State the inspector's Task tab shows; edits change this copy, as Core's host view would.
let visualTaskState: TaskStateInfo = {
  sessionId: session.id,
  version: 4,
  pendingEdits: 0,
  state: {
    brief: "Refactor provider settings without changing the saved file format.",
    references: [
      { id: "ref_a", kind: "path", target: "internal/backend/provider_config.go", note: "scope merge lives here", state: "included", by: "user", at: "2026-09-22T01:04:00Z" },
      { id: "ref_b", kind: "path", target: "frontend/src/components/provider/ProvidersPane.tsx", state: "suggested", by: "agent", at: "2026-09-22T01:09:00Z" },
      { id: "ref_c", kind: "path", target: "docs/legacy-provider-notes.md", state: "excluded", by: "user", at: "2026-09-22T01:10:00Z" },
    ],
    notes: [
      { id: "n1", text: "Provider scopes merge field by field; a workspace file never replaces a global provider's apiKey.", by: "agent", at: "2026-09-22T01:12:00Z", cites: [{ path: "internal/backend/provider_config.go", blob: "3f1c2a" }] },
      { id: "u7c41e2", text: "Keep the saved file format: no migration in this change.", by: "user", at: "2026-09-22T01:14:00Z" },
    ],
    resolution: { state: "open", by: "reopen", actor: "runtime" },
    windowStartSeq: 0,
  },
  obligations: ["work_units", "pending_application"],
  readyForReview: false,
};

function editVisualTaskState(change: (state: TaskStateInfo["state"]) => void): TaskStateInfo {
  const next: TaskStateInfo = structuredClone(visualTaskState);
  change(next.state);
  next.pendingEdits += 1;
  visualTaskState = next;
  return structuredClone(next);
}

const logHash = `sha256:${"1a".repeat(32)}`;
const diffHash = `sha256:${"2b".repeat(32)}`;
const earlierLogHash = `sha256:${"3c".repeat(32)}`;
const failedTest: CheckResult = { seq: 2, check: "go-test", kind: "test", status: "failed", provenance: "runtime", fingerprint: "sha256:current", artifacts: [logHash, diffHash], at: "2026-09-22T01:12:00Z" };
const acceptedBuild: CheckResult = { seq: 3, check: "frontend-build", kind: "build", status: "passed", provenance: "human:desktop-user", fingerprint: "sha256:current", artifacts: [], at: "2026-09-22T01:14:00Z" };

// The Checks tab's view: one failing required test with its log and diff, one build the user accepted,
// one optional check never run, and a project check dropped because the project is not trusted.
const visualAcceptance = { specDigest: "fixture-spec", approvalEpoch: 1, fingerprint: `sha256:${"a".repeat(64)}` };
let visualChecks: ChecksInfo = {
  sessionId: session.id,
  env: { head: "5f3c2a9e1b7d4c60a8e2f91b3d5c7a9e0f1b2c3d", dirtyHash: "sha256:dirty" },
  checks: [
    { spec: { id: "go-test", kind: "test", commandSummary: "configured command", required: true, source: "global" }, satisfied: false, newest: failedTest, acceptance: visualAcceptance },
    { spec: { id: "frontend-build", kind: "build", commandSummary: "configured command", required: true, source: "global" }, satisfied: true, deciding: acceptedBuild, newest: acceptedBuild },
    { spec: { id: "lint", kind: "test", commandSummary: "configured command", required: false, source: "global" }, satisfied: false, acceptance: visualAcceptance },
  ],
  warningCodes: ["untrusted_override"],
  trustActionAllowed: true,
};
let visualCheckResults: CheckResult[] = [
  acceptedBuild,
  failedTest,
  { seq: 1, check: "go-test", kind: "test", status: "passed", provenance: "runtime", fingerprint: "sha256:earlier", artifacts: [earlierLogHash], at: "2026-09-22T00:58:00Z" },
];
const visualArtifacts: Record<string, CheckArtifact> = {
  [logHash]: {
    hash: logHash,
    kind: "log",
    size: 412,
    truncated: false,
    text: "--- FAIL: TestProviderScopeMerge (0.02s)\n    provider_config_test.go:88: headers = map[], want map[X-Org:acme]\nFAIL\nFAIL\tgithub.com/edynasty/LumenCortex-Desktop/internal/backend\t1.204s\n",
  },
  [diffHash]: {
    hash: diffHash,
    kind: "diff",
    size: 318,
    truncated: false,
    text: "diff --git a/internal/backend/provider_config.go b/internal/backend/provider_config.go\n@@ -112,7 +112,6 @@ func mergeScope(global, workspace Catalog) Catalog {\n-\tout.Headers = maps.Clone(workspace.Headers)\n+\tout.Headers = workspace.Headers\n",
  },
  [earlierLogHash]: { hash: earlierLogHash, kind: "log", size: 64, truncated: false, text: "ok  \tgithub.com/edynasty/LumenCortex-Desktop/internal/backend\t1.118s\n" },
};

function acceptVisualCheck(checkId: string, fingerprint: string): CheckResult {
  const check = visualChecks.checks?.find((item) => item.spec.id === checkId);
  if (!check) throw "check is not configured";
  if (check.acceptance?.fingerprint !== fingerprint) throw "PRECONDITION_FAILED: the workspace changed since the acceptance was prepared";
  const result: CheckResult = { seq: visualCheckResults[0].seq! + 1, check: checkId, kind: check.spec.kind, status: "passed", provenance: "human:desktop-user", fingerprint, artifacts: [], at: new Date().toISOString() };
  visualCheckResults = [result, ...visualCheckResults];
  visualChecks = {
    ...visualChecks,
    checks: (visualChecks.checks ?? []).map((item) => (item.spec.id === checkId ? { ...item, satisfied: true, deciding: result, newest: result } : item)),
  };
  return result;
}

// The harness's credential file: keys live only in this map, and no stub answer ever
// contains a value from it — SaveProviderCredential's response is built from fixed strings.
const visualStoredKeys = new Map<string, string>();

// SaveProviderCredential classifies its value like the backend: an environment placeholder
// (${NAME} or {env:NAME}) becomes an {env:NAME} reference in config (any stored key removed);
// anything else is a literal stored in the credentials file under a {secret:NAME} reference.
// Spring-style ${NAME:default} placeholders are refused.
const ENV_VALUE = /^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$|^\{env:([A-Za-z_][A-Za-z0-9_]*)\}$/;

// Which names the stub's fake environment happens to have set (mirrors visualConfigState).
const visualEnvSet: Record<string, boolean> = { OPENAI_API_KEY: true, DEEPSEEK_API_KEY: false, ANTHROPIC_API_KEY: false };

function storedSecretName(scope: string, providerId: string): string {
  return `lumencortex-${scope}-${providerId}`.replace(/[^A-Za-z0-9._-]+/g, "-").slice(0, 128);
}

function credentialStatusFor(scope: "global" | "workspace", providerId: string): CredentialStatus {
  const ref = providerCatalog.providers[providerId]?.settings?.apiKey || "";
  const secret = ref.startsWith("{secret:") && ref.endsWith("}");
  const envMatch = /^\{env:([A-Za-z_][A-Za-z0-9_]*)\}$/.exec(ref);
  return {
    providerId,
    scope,
    source: secret ? "stored" : envMatch ? "env" : "none",
    ref: ref || undefined,
    set: secret
      ? visualStoredKeys.has(`${scope}/${providerId}`)
      : envMatch
        ? Boolean(visualEnvSet[envMatch[1]])
        : false,
  };
}

const visualReasoningFormats = (pkg: string) => {
  if (pkg === "anthropic-messages") return ["", "adaptive"];
  if (pkg === "openai-responses") return ["", "reasoning-object", "reasoning-effort"];
  return ["", "none", "reasoning-object", "reasoning-effort", "deepseek"];
};
const visualEffortLevels = ["none", "minimal", "low", "medium", "high", "xhigh", "max"];

// The Files pane's workspace tree: one level per call, ordered the way Core orders it.
const visualDirs: Record<string, DirListing> = {
  "": {
    path: "",
    truncated: false,
    entries: [
      { name: "docs", path: "docs", kind: "dir", size: 96 },
      { name: "frontend", path: "frontend", kind: "dir", size: 128 },
      { name: "internal", path: "internal", kind: "dir", size: 96 },
      { name: ".gitignore", path: ".gitignore", kind: "file", size: 41 },
      { name: "go.mod", path: "go.mod", kind: "file", size: 320 },
      { name: "README.md", path: "README.md", kind: "file", size: 1820 },
      { name: "release-link", path: "release-link", kind: "symlink", size: 9 },
    ],
  },
  internal: {
    path: "internal",
    truncated: false,
    entries: [
      { name: "backend", path: "internal/backend", kind: "dir", size: 64 },
      { name: "store", path: "internal/store", kind: "dir", size: 64 },
    ],
  },
  "internal/backend": {
    path: "internal/backend",
    truncated: false,
    entries: [
      { name: "runtime.go", path: "internal/backend/runtime.go", kind: "file", size: 18432 },
      { name: "worktree.go", path: "internal/backend/worktree.go", kind: "file", size: 9216 },
    ],
  },
  frontend: {
    path: "frontend",
    truncated: false,
    entries: [
      { name: "src", path: "frontend/src", kind: "dir", size: 64 },
      { name: "package.json", path: "frontend/package.json", kind: "file", size: 640 },
    ],
  },
  "frontend/src": {
    path: "frontend/src",
    truncated: false,
    entries: [
      { name: "App.tsx", path: "frontend/src/App.tsx", kind: "file", size: 8192 },
      { name: "logo.png", path: "frontend/src/logo.png", kind: "file", size: 4096 },
      { name: "types.ts", path: "frontend/src/types.ts", kind: "file", size: 20480 },
    ],
  },
};

/** The visual harness's Core listing: the fixture tree, an empty directory for anything else. */
export function visualDirListing(path: string): DirListing {
  return visualDirs[path] ?? { path, entries: [], truncated: false };
}

/** Every non-directory entry under `path`, in the order Core's walk visits them (names byte-ordered). */
function visualFiles(path: string): string[] {
  const entries = [...(visualDirs[path]?.entries ?? [])].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  return entries.flatMap((entry) => (entry.kind === "dir" ? visualFiles(entry.path) : [entry.path]));
}

/** Go's filepath.Match over one name: `*`, `?`, `[…]` classes and `\` escapes; nothing crosses a `/`. */
function globPattern(pattern: string): RegExp {
  const literal = (ch: string) => ch.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");
  let source = "";
  for (let i = 0; i < pattern.length; i += 1) {
    const ch = pattern[i];
    const close = ch === "[" ? pattern.indexOf("]", i + 1) : -1;
    if (ch === "\\" && i + 1 < pattern.length) source += literal(pattern[++i]);
    else if (ch === "*") source += "[^/]*";
    else if (ch === "?") source += "[^/]";
    else if (close > i + 1) {
      source += `[${pattern.slice(i + 1, close).replace(/\\/g, "\\\\")}]`;
      i = close;
    } else source += literal(ch);
  }
  return new RegExp(`^${source}$`);
}

/** Core's FindFiles over the fixture tree: the pattern matches a file's name, or its path when it has a `/`. */
export function visualFindFiles(pattern: string, path: string, limit: number): FileResult {
  const match = globPattern(pattern.trim() || "*");
  const found = visualFiles(path).filter((file) => match.test(file.slice(file.lastIndexOf("/") + 1)) || (pattern.includes("/") && match.test(file)));
  return { paths: found.slice(0, limit), truncated: found.length > limit };
}

/** The fixture files' text: what Core's ReadWorkspaceFile returns and SearchText searches. */
const visualFileTexts: Record<string, string> = {
  "README.md": [
    "# LumenCortex Desktop",
    "",
    "A local-first workspace for coding agents: threads, worktrees, review and an IDE over one Core runtime.",
    "",
    "## Requirements",
    "",
    "- Go 1.24 with CGO enabled (SQLite)",
    "- Node 22 and npm for the frontend",
    "- Wails v2.10",
    "",
    "## Development",
    "",
    "Run the desktop app with `wails dev` from the repository root.",
    "The frontend alone runs with `npm run dev` in `frontend/`; it talks to a stub Core.",
    "",
    "```sh",
    "wails dev",
    "go test ./...",
    "```",
    "",
  ].join("\n"),
  "go.mod": [
    "module github.com/demo/lumencortex",
    "",
    "go 1.24",
    "",
    "require (",
    "\tgithub.com/edynasty/LumenCortex v0.1.4",
    "\tgithub.com/wailsapp/wails/v2 v2.10.1",
    ")",
    "",
  ].join("\n"),
  ".gitignore": ["build/bin", "frontend/dist", "frontend/node_modules", ".DS_Store", ""].join("\n"),
  "frontend/package.json": JSON.stringify({ name: "lumencortex-desktop", private: true, type: "module", scripts: { dev: "vite", build: "tsc && vite build", test: "vitest run" } }, null, 2) + "\n",
  "internal/backend/runtime.go": [
    "// Package backend adapts Core's runtime to the desktop window.",
    "package backend",
    "",
    "import (",
    "\t\"context\"",
    "\t\"errors\"",
    "\t\"sync\"",
    "",
    "\tlcx \"github.com/edynasty/LumenCortex/runtime\"",
    ")",
    "",
    "// ErrNoWorkspace is returned by every call that needs an open project.",
    "var ErrNoWorkspace = errors.New(\"no workspace is open\")",
    "",
    "// Backend owns one Core engine for the open project.",
    "type Backend struct {",
    "\tmu      sync.Mutex",
    "\truntime *lcx.Engine",
    "\troot    string",
    "}",
    "",
    "// New returns a backend with no project open.",
    "func New() *Backend {",
    "\treturn &Backend{}",
    "}",
    "",
    "// Open starts Core for root, closing the previous project first.",
    "func (b *Backend) Open(ctx context.Context, root string) error {",
    "\tb.mu.Lock()",
    "\tdefer b.mu.Unlock()",
    "\tif b.runtime != nil {",
    "\t\tb.runtime.Close()",
    "\t}",
    "\tengine, err := lcx.OpenWorkspace(ctx, root)",
    "\tif err != nil {",
    "\t\treturn err",
    "\t}",
    "\tb.runtime, b.root = engine, root",
    "\treturn nil",
    "}",
    "",
    "// StartRuntime runs the engine's background work until ctx ends.",
    "func (b *Backend) StartRuntime(ctx context.Context) error {",
    "\tb.mu.Lock()",
    "\tdefer b.mu.Unlock()",
    "\tif b.runtime == nil {",
    "\t\treturn ErrNoWorkspace",
    "\t}",
    "\treturn b.runtime.Start(ctx) // the runtime owns its own goroutines",
    "}",
    "",
  ].join("\n"),
  "internal/backend/worktree.go": [
    "package backend",
    "",
    "import \"context\"",
    "",
    "// RemoveWorktree asks Core to clean up a session's worktree.",
    "// Worktree cleanup keeps the branch until the handoff is verified.",
    "func (b *Backend) RemoveWorktree(ctx context.Context, sessionID string, keepBranch bool) error {",
    "\tb.mu.Lock()",
    "\tdefer b.mu.Unlock()",
    "\tif b.runtime == nil {",
    "\t\treturn ErrNoWorkspace",
    "\t}",
    "\treturn b.runtime.RemoveSessionWorktree(ctx, sessionID, keepBranch)",
    "}",
    "",
  ].join("\n"),
  "frontend/src/App.tsx": [
    "import { useEffect, useState } from \"react\";",
    "import { bridge } from \"./lib/bridge\";",
    "import { Workspace } from \"./app/Workspace\";",
    "import { Welcome } from \"./app/Welcome\";",
    "",
    "type Project = { root: string; name: string };",
    "",
    "/** The window: the welcome page until a project is open, then its workspace. */",
    "export default function App() {",
    "  const [project, setProject] = useState<Project | null>(null);",
    "",
    "  useEffect(() => {",
    "    void bridge.currentWorkspace().then((root) => {",
    "      if (root) setProject({ root, name: root.split(\"/\").pop() ?? root });",
    "    });",
    "  }, []);",
    "",
    "  return project ? <Workspace project={project} /> : <Welcome onOpen={setProject} />;",
    "}",
    "",
  ].join("\n"),
};

/** Lines of the fixture files, for text search: what `rg --fixed-strings` would find in them. */
const visualFileLines: Record<string, Record<number, string>> = Object.fromEntries(
  Object.entries(visualFileTexts).map(([file, text]) => [file, Object.fromEntries(text.split("\n").map((line, i) => [i + 1, line]))]),
);

/** A revision that changes with the text, in the shape of Core's (hex digest). */
function visualRevision(text: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < text.length; i += 1) hash = Math.imul(hash ^ text.charCodeAt(i), 0x01000193);
  return (hash >>> 0).toString(16).padStart(8, "0").repeat(8);
}

/** Host-style reads over the fixture tree: text, a binary, a refused path, or a missing file. */
export function visualReadFile(path: string): FileRead {
  if (path === ".lumencortex" || path.startsWith(".lumencortex/")) return { problem: "refused" };
  const parent = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
  const entry = visualDirs[parent]?.entries.find((candidate) => candidate.path === path);
  if (!entry) return { problem: "not_found" };
  if (entry.kind !== "file") return { problem: "not_regular" };
  if (path.endsWith(".png")) return { file: { path, revision: visualRevision(path), size: entry.size ?? 0, binary: true, content: "", bom: false, eol: "" } };
  // A listed file without fixture text says so in its own language's comment.
  const content = visualFileTexts[path] ?? `${path.endsWith(".md") ? "<!--" : "//"} visual fixture: ${path}${path.endsWith(".md") ? " -->" : ""}\n`;
  return { file: { path, revision: visualRevision(content), size: content.length, binary: false, content, bom: false, eol: "lf" } };
}

/** Core's SearchText over the fixture lines: case-sensitive, fixed strings, under `path`. */
export function visualSearchText(query: string, path: string, limit: number): SearchResult {
  const text = query.trim();
  const matches: SearchMatch[] = [];
  for (const [file, lines] of Object.entries(visualFileLines)) {
    if (path && file !== path && !file.startsWith(`${path}/`)) continue;
    for (const [line, content] of Object.entries(lines)) {
      const column = content.indexOf(text);
      if (text && column >= 0) matches.push({ path: file, line: Number(line), column: column + 1, text: content });
    }
  }
  return { matches: matches.slice(0, limit), truncated: matches.length > limit, engine: "visual" };
}

/** Core answers for the configuration, Git, MCP, skills, Task State and checks surfaces. */
export function visualAppStub() {
  return {
    GetConfigState: async () => configState,
    GetReasoningFormats: async (pkg: string) => visualReasoningFormats(pkg),
    // Core's rule: adaptive thinking accepts low … max, every other format the whole ladder.
    GetReasoningEfforts: async (pkg: string) => ({
      levels: visualEffortLevels,
      accepted: Object.fromEntries(visualReasoningFormats(pkg).map((format) => [
        format,
        format === "adaptive" ? visualEffortLevels.slice(2) : visualEffortLevels,
      ])),
    }),
    GetEffectivePrompt: async () => visualEffectivePrompt,
    GetProviderCatalogScope: async (scope) => ({
      scope,
      path: visualConfigState.globalPath,
      digest: visualConfigState.globalDigest,
      catalog: providerCatalog,
    }),
    SaveProviderCatalogScope: async (_scope, doc) => doc,
    GetProviderCredentialStatus: async (scope, providerId) => credentialStatusFor(scope, providerId),
    SaveProviderCredential: async (scope, providerId, value) => {
      const provider = providerCatalog.providers[providerId] ?? (providerCatalog.providers[providerId] = {});
      provider.settings ??= {};
      const match = ENV_VALUE.exec(value.trim());
      if (value.trim().startsWith("$") || value.trim().startsWith("{env:")) {
        if (!match) throw "invalid environment placeholder: ${NAME:default} defaults are not supported";
        // Placeholder: keep the reference in config, drop any stored literal.
        visualStoredKeys.delete(`${scope}/${providerId}`);
        provider.settings!.apiKey = `{env:${match[1] || match[2]}}`;
      } else {
        // Literal: stored in the in-memory credential file only; every response is key-free.
        visualStoredKeys.set(`${scope}/${providerId}`, value);
        const name = storedSecretName(scope, providerId);
        provider.settings!.apiKey = `{secret:${name}}`;
      }
      return credentialStatusFor(scope, providerId);
    },
    RemoveProviderCredential: async (scope, providerId) => {
      visualStoredKeys.delete(`${scope}/${providerId}`);
      const settings = providerCatalog.providers[providerId]?.settings;
      if (settings?.apiKey?.startsWith("{secret:")) settings.apiKey = undefined;
      return credentialStatusFor(scope, providerId);
    },
    TestProviderConnection: async () => ({ ok: true, modelCount: 2 }),
    DiscoverProviderModels: async () => ({ models: ["gpt-5.6", "gpt-5.6-mini"] }),

    ListDir: async (path: string) => visualDirListing(path),
    SessionListDir: async (_sessionId: string, path: string) => visualDirListing(path),
    ReadWorkspaceFile: async (path: string) => visualReadFile(path),
    SessionReadWorkspaceFile: async (_sessionId: string, path: string) => visualReadFile(path),
    RevealInFinder: async () => undefined,
    SessionRevealInFinder: async () => undefined,
    // The harness has no pty: a started terminal stays blank and a closed one is simply gone.
    TerminalStart: async () => "term-visual",
    SessionTerminalStart: async () => "term-visual",
    TerminalWrite: async () => undefined,
    TerminalResize: async () => undefined,
    TerminalClose: async () => undefined,
    SessionGitStatus: async () => ({
      files: [
        { path: "frontend/src/components/provider/ProviderSettingsPanel.tsx", index: " ", worktree: "M" },
        { path: "frontend/src/components/provider/provider-settings.css", index: " ", worktree: "M" },
        { path: "frontend/src/components/provider/ProviderSettingsPanel.test.tsx", index: "A", worktree: " " },
      ],
    }),
    WorktreeConflicts: async () => ({ conflicts: [], incomplete: false }),
    SessionGitDiff: async (_sessionId, path, staged) => ({
      path,
      content: reviewDiff,
      bytes: reviewDiff.length,
      truncated: false,
      staged,
    }),
    SessionGitStage: async () => ({ output: "Staged", truncated: false }),
    SessionGitUnstage: async () => ({ output: "Unstaged", truncated: false }),
    SessionGitRevert: async () => ({ output: "Reverted", truncated: false }),
    SessionGitCommit: async () => ({ output: "[main 98ab42f] UI refinement", truncated: false }),
    SessionGitPush: async () => ({ output: "Everything up-to-date", truncated: false }),

    GetMCPConfigsScope: async (scope) =>
      scope === "project" ? [] : [visualMCPConfig],
    GetMCPStatuses: async () => [{
      id: visualMCPConfig.id,
      name: visualMCPConfig.name,
      command: visualMCPConfig.command,
      workspace,
      protocolMode: "modern",
      protocolVersion: "2026-07-28",
      running: true,
      pid: 53121,
      pendingRequests: 0,
      tools: 2,
      scope: "global" as const,
    }],
    GetMCPTools: async () => [
      {
        name: "mcp__filesystem__read_file",
        description: "Read a text file in the project",
        inputSchema: { type: "object" },
        serverId: visualMCPConfig.id,
        toolName: "read_file",
        readOnly: true,
        permission: "read" as const,
        permissionSource: "annotation" as const,
        scope: "global" as const,
      },
      {
        name: "mcp__filesystem__write_file",
        description: "Write a text file in the project",
        inputSchema: { type: "object" },
        serverId: visualMCPConfig.id,
        toolName: "write_file",
        readOnly: false,
        permission: "exec" as const,
        permissionSource: "annotation" as const,
        scope: "global" as const,
      },
    ],
    SaveMCPConfigScope: async () => undefined,
    DeleteMCPConfigScope: async () => undefined,
    StartMCP: async () => ({
      id: visualMCPConfig.id,
      protocolMode: "modern",
      running: true,
      pendingRequests: 0,
      tools: 2,
    }),
    StopMCP: async () => undefined,
    RefreshMCPTools: async () => undefined,
    MCPConfigScopeView: async () => null,
    ApplyMCPConfigChange: async () => ({ persisted: { digest: "", configGeneration: "" }, reload: { required: false, reconciledWorkspaces: [] } }),

    GetSkills: async (scope) => visualSkillList(scope),
    GetSkillContent: async (identity) => visualSkillContent(identity),
    SaveSkill: async (scope, id, content) => visualSaveSkill(scope, id, content),
    DeleteSkill: async (scope, id) => visualDeleteSkill(scope, id),
    SetSkillEnabled: async (scope, id, enabled) => visualSetSkillEnabled(scope, id, enabled),
    GetToolPermissions: async () => ({ scope: "workspace", disabled: ["bash"], revision: 1, globalDisabled: ["lsp_rename"], globalDigest: "sha256:visual" }),
    SaveToolPermissions: async (value) => value,
    GetAgents: async () => visualAgentCatalog(),
    GetAgentPresets: async () => structuredClone(visualAgentPresets),
    SaveAgent: async (_digest, agent) => {
      const saved: AgentEntry = {
        ...agent,
        id: agent.id || agent.name.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, ""),
        builtin: agent.builtin,
        disabled: agent.enabled === undefined ? builtinAgents().find((item) => item.id === agent.id)?.disabled : !agent.enabled,
        source: agent.source,
        digest: `sha256:${agent.name}`,
      };
      const index = visualAgents.findIndex((item) => item.id === saved.id);
      if (index >= 0) visualAgents[index] = saved;
      else visualAgents.push(saved);
      return visualAgentCatalog();
    },
    DeleteAgent: async (_digest, id) => {
      const index = visualAgents.findIndex((item) => item.id === id && !item.builtin);
      if (index >= 0) visualAgents.splice(index, 1);
      return visualAgentCatalog();
    },
    TitleBarDoubleClick: async () => undefined,
    // No native menu in the visual harness: the webview handles its own shortcuts.
    SetMenuLocale: async () => false,

    GetTaskState: async (sessionId) => ({ ...structuredClone(visualTaskState), sessionId }),
    StartProposedTask: async (_parentId, taskId) => startVisualTask(taskId),
    CancelSubtree: async (sessionId) => cancelVisualSubtree(sessionId),
    SetTaskBrief: async (_id, brief) => editVisualTaskState((state) => { state.brief = brief; }),
    EditTaskReference: async (_id, edit) =>
      editVisualTaskState((state) => {
        const kept = (state.references ?? []).filter((ref) => ref.target !== edit.target);
        if (edit.state !== "removed") {
          kept.push({ id: `ref_${edit.target}`, kind: edit.kind, target: edit.target, note: edit.note, state: edit.state, by: "user", at: new Date().toISOString() });
        }
        state.references = kept;
      }),
    EditTaskNote: async (_id, edit) =>
      editVisualTaskState((state) => {
        const notes = state.notes ?? [];
        if (edit.remove) {
          state.notes = notes.filter((note) => note.id !== edit.id);
        } else if (edit.id) {
          state.notes = notes.map((note) => (note.id === edit.id ? { ...note, text: edit.text ?? note.text, by: "user" } : note));
        } else {
          state.notes = [...notes, { id: `u${Date.now().toString(16)}`, text: edit.text ?? "", by: "user", at: new Date().toISOString() }];
        }
      }),
    ResolveThread: async (_id, resolution) =>
      editVisualTaskState((state) => { state.resolution = { state: resolution, by: "user", actor: "desktop-user" }; }),
    ResetContext: async () => { throw "run is active in another process or engine"; },
    GetSessionChecks: async () => structuredClone(visualChecks),
    GetCheckResults: async (_id, beforeSeq, limit) =>
      structuredClone(visualCheckResults.filter((row) => beforeSeq <= 0 || row.seq! < beforeSeq).slice(0, limit)),
    GetCheckArtifact: async (_id, hash) => {
      const artifact = visualArtifacts[hash];
      if (!artifact) throw "artifact not found";
      return structuredClone(artifact);
    },
    AcceptCheck: async (_id, checkId, target) => acceptVisualCheck(checkId, target.fingerprint),
  } satisfies Partial<AppAPI>;
}

// —— Execution notebook (the session's multi-language .ipynb) ——
// One cell of each kind and each output kind, so the page's states are all visible in the visual
// harness: markdown, a text result, an image, a failure, and a second language.
const visualPixel =
  "iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAYAAACqaXHeAAAAJUlEQVR4nO3BAQ0AAADCoPdPbQ43oAAAAAAAAAAAAAAAAAB4G1kAAAFWl6WsAAAAAElFTkSuQmCC";

export const visualNotebookSessionId = session.id;

export const visualNotebook: ExecutionNotebook = {
  id: "nb-visual",
  sessionId: session.id,
  title: "Load profile",
  version: 7,
  updatedAt: "2026-11-07T01:11:00.000Z",
  updatedBy: "host",
  document: {
    nbformat: 4,
    nbformat_minor: 5,
    metadata: {
      kernelspec: { name: "lc-python", display_name: "python (LumenCortex)", language: "python" },
      language_info: { name: "python" },
      lc: { defaultLanguage: "python", executionCount: 3 },
    },
    cells: [
      {
        cell_type: "markdown",
        id: "md-1",
        metadata: {},
        source: "# Load profile\n\nRead the exported trace, then chart the latency distribution.",
      },
      {
        cell_type: "code",
        id: "py-1",
        metadata: { lc: { language: "python", status: "ok", durationMs: 412, kernel: "kernel-python", generation: 2, requestId: "req-1" } },
        source: "import json\nrows = json.load(open('trace.json'))\nprint(len(rows), 'rows')",
        execution_count: 1,
        outputs: [{ output_type: "stream", name: "stdout", text: "128 rows\n" }],
      },
      {
        cell_type: "code",
        id: "py-2",
        metadata: { lc: { language: "python", status: "ok", durationMs: 186, kernel: "kernel-python", generation: 2, requestId: "req-2" } },
        source: "chart(rows)",
        execution_count: 2,
        outputs: [
          { output_type: "display_data", data: { "image/png": visualPixel } },
          { output_type: "stream", name: "stderr", text: "warning: 2 samples below the floor\n" },
        ],
      },
      {
        cell_type: "code",
        id: "js-1",
        metadata: { lc: { language: "javascript", status: "error", durationMs: 12, kernel: "kernel-js", generation: 1, exitCode: 1 } },
        source: "const total = rows.reduce((sum, row) => sum + row.ms, 0)\nthrow new Error('rows is not defined')",
        execution_count: 3,
        outputs: [
          {
            output_type: "error",
            ename: "ReferenceError",
            evalue: "rows is not defined",
            traceback: ["ReferenceError: rows is not defined", "    at <anonymous>:1:15"],
          },
        ],
      },
    ],
  },
};

export const visualNotebookInfo: ExecutionNotebookInfo = {
  id: visualNotebook.id,
  sessionId: visualNotebook.sessionId,
  title: visualNotebook.title,
  version: visualNotebook.version,
  bytes: 2048,
  updatedAt: visualNotebook.updatedAt,
  updatedBy: visualNotebook.updatedBy,
};

export const visualNotebookRuntimes: ExecutionRuntimeInfo[] = [
  { id: "javascript", language: "javascript", version: "1.0", runtimeVersion: "22" },
  { id: "python", language: "python", version: "1.0", runtimeVersion: "3.12" },
];

export const visualNotebookKernels: ExecutionKernel[] = [
  {
    language: "python", runtimeId: "python", sessionId: "kernel-python", state: "READY", generation: 2, alive: true,
    createdAt: "2026-11-07T00:00:01Z",
  },
  {
    language: "javascript", runtimeId: "javascript", sessionId: "kernel-js", state: "IDLE", generation: 1, alive: true,
    createdAt: "2026-11-07T00:00:02Z",
  },
];

/** No run is in flight in the visual fixtures. */
export const visualNotebookRuns: ExecutionNotebookRun[] = [];
