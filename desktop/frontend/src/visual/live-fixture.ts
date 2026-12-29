import type { Message, ReplyNotice, RuntimeEvent } from "../types";

/*
 * ?live=1: the running thread of the harness writes an answer the way a daemon streams one (FIXTURE
 * DATA): a thought, text in uneven bursts, tool calls between two answers, a failed attempt that is taken
 * back, rows that are stored, and the end of the run. A thread that is opened again gets what is written
 * so far, as Core sends it.
 */
export type LivePorts = {
  sessionId: string;
  emit: (name: string, payload: unknown) => void;
  generation: () => number;
  store: (row: Message) => void;
  finish: (final: string) => void;
};

const THOUGHT = "The merge happens in two places: LoadConfig reads the global file first, then overlays the project file. If I move the overlay into its own function, the tests can drive it without touching disk.\n\nThe risk is the empty-map case: a project file with `providers: {}` must not erase the global providers. I should read the existing test before changing anything.";

const FIRST = "先看清现在的合并顺序：全局配置先读，项目配置再覆盖。我会把**覆盖这一步**单独拿出来，这样测试不用碰磁盘。";

const SECOND = `合并逻辑已经拆成独立函数，公开行为没有变化。

## 改动

- \`mergeProviders\` 只做覆盖：项目里写了的 Provider 替换全局的同名项，没写的保持原样
- 空的 \`providers: {}\` 不再清空全局配置，这是之前**没有测试覆盖**的一个边界
- 设置页读取的仍是 [ProvidersView](https://example.com/providers-view)，前端不用改

\`\`\`go
// mergeProviders overlays the project's providers on the global ones.
func mergeProviders(global, project map[string]Provider) map[string]Provider {
	merged := maps.Clone(global)
	for id, provider := range project {
		merged[id] = provider
	}
	return merged
}
\`\`\`

| 场景 | 之前 | 现在 |
| --- | --- | --- |
| 项目覆盖同名 Provider | 生效 | 生效 |
| 项目写了空的 providers | 全局被清空 | 保留全局 |

新增 6 个用例，\`go test ./internal/backend/...\` 全部通过。还有一处可以继续收紧：\`LoadConfig\` 仍然会把未知字段静默丢掉，建议下一步改成警告。`;

const call = (id: string, name: string, target: string, moreTargets?: number) => ({ id, type: "function", function: { name }, target, ...(moreTargets ? { moreTargets } : {}) });

/** What the thread already holds: a finished turn, and the request the run works on. */
export function liveTranscript(sessionId: string): Message[] {
  const rows: [string, unknown][] = [
    ["user", { content: "Provider 设置现在是怎么加载的？先给我讲清楚，不要改代码。" }],
    ["assistant", { content: "", tool_calls: [call("a1", "search_text", "LoadConfig"), call("a2", "read_file", "internal/backend/provider_config.go"), call("a3", "read_file", "frontend/src/lib/provider.ts")] }],
    ["tool", { tool_call_id: "a1", name: "search_text", content: "", outcome: "ok", durationMs: 140 }],
    ["tool", { tool_call_id: "a2", name: "read_file", content: "", outcome: "ok", durationMs: 12 }],
    ["tool", { tool_call_id: "a3", name: "read_file", content: "", outcome: "ok", durationMs: 9 }],
    ["assistant", { content: "", tool_calls: [call("a4", "shell", "go test ./internal/backend -run TestProviderScopes")] }],
    ["tool", { tool_call_id: "a4", name: "shell", content: "", outcome: "failed", exitCode: 1, durationMs: 8400 }],
    ["assistant", { content: "加载分两步：`LoadConfig` 先读全局文件，再把项目文件里的 `providers` 覆盖上去。前端拿到的已经是合并后的结果，所以设置页不知道某一项来自哪里。\n\n现有的 `TestProviderScopes` 依赖真实的用户目录，在干净环境里会失败。" }],
    ["user", { content: "把合并逻辑拆出来并补上测试，公开行为不要变。" }],
  ];
  return rows.map(([role, json], seq) => ({ sessionId, seq, role, json }));
}

export function liveReplies(ports: LivePorts) {
  const { sessionId } = ports;
  let followed = false;
  let started = false;
  let eventSeq = 10_000;
  let seq = liveTranscript(sessionId).length;
  let attempt = 0;
  let text = "";
  let thought = "";
  const notice = (item: Omit<ReplyNotice, "sessionId">) => { if (followed) ports.emit("session:reply", { sessionId, ...item }); };
  const wait = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));
  const event = (type: string, data?: Record<string, unknown>) => ports.emit("runtime:event", {
    seq: ++eventSeq, at: new Date().toISOString(), type, sessionId, data, workspaceGeneration: ports.generation(),
  } satisfies RuntimeEvent);
  const store = (role: string, json: unknown, displayThought?: string) => {
    ports.store({ sessionId, seq, role, json, ...(displayThought ? { displayThought } : {}) });
    event("session.message", { seq, role });
    return seq++;
  };

  function begin() { attempt += 1; text = ""; thought = ""; }
  /** Networks deliver in clumps: a few small pieces, then a pause, then a large one. */
  async function write(part: "text" | "thought", whole: string) {
    const sizes = [6, 14, 3, 48, 9, 22, 70, 5, 31];
    const pauses = [40, 90, 30, 260, 60, 120, 380, 50, 150];
    for (let at = 0, turn = 0; at < whole.length; turn += 1) {
      const piece = whole.slice(at, at + sizes[turn % sizes.length]);
      at += piece.length;
      if (part === "text") text += piece; else thought += piece;
      notice({ kind: "append", attempt, [part]: piece });
      await wait(pauses[turn % pauses.length]);
    }
  }
  function land(json: Record<string, unknown>) {
    const row = store("assistant", { content: text, ...json }, thought || undefined);
    notice({ kind: "stored", attempt, seq: row });
    text = ""; thought = "";
  }
  async function use(id: string, name: string, ms: number, result: Record<string, unknown> = {}) {
    event("tool.start", { toolCallId: id, name });
    await wait(ms);
    store("tool", { tool_call_id: id, name, content: "", outcome: "ok", durationMs: ms, ...result });
    event("tool.end", { toolCallId: id, name });
  }

  async function play() {
    // The harness hands out its older events once, shortly after start; this run begins after them.
    while (!("__lcxEventsDelivered" in window)) await wait(50);
    event("run.started");
    await wait(700);
    begin();
    await write("thought", THOUGHT);
    await write("text", FIRST);
    land({ tool_calls: [call("c1", "read_file", "internal/backend/provider_config.go"), call("c2", "read_file", "internal/backend/provider_config_test.go"), call("c3", "search_text", "mergeProviders")] });
    event("budget.spend", { modelRequests: 1, knownTokens: 24_800 });
    await use("c1", "read_file", 500);
    await use("c2", "read_file", 700);
    await use("c3", "search_text", 900);
    begin();
    for (const toolBytes of [400, 1800, 4200]) { notice({ kind: "append", attempt, tool: "edit_file", toolBytes }); await wait(350); }
    land({ tool_calls: [call("c4", "edit_file", "internal/backend/provider_config.go"), call("c5", "write_file", "internal/backend/provider_merge_test.go")] });
    await use("c4", "edit_file", 500);
    await use("c5", "write_file", 500);
    begin();
    land({ tool_calls: [call("c6", "shell", "go test ./internal/backend/...")] });
    await use("c6", "shell", 3200, { outcome: "failed", exitCode: 1 });
    begin();
    land({ tool_calls: [call("c7", "edit_file", "internal/backend/provider_merge_test.go"), call("c8", "shell", "go test ./internal/backend/...")] });
    await use("c7", "edit_file", 500);
    await use("c8", "shell", 2600);
    event("budget.spend", { modelRequests: 4, knownTokens: 46_900 });
    begin();
    await write("text", "合并逻辑已经拆成独立函数，现在运行全部测试确认公开行为没有变化。");
    notice({ kind: "reset", attempt });
    await wait(900);
    begin();
    await write("text", SECOND);
    const final = text;
    land({});
    ports.finish(final);
    event("run.stopped", { status: "completed" });
  }

  return async (ids: string[]) => {
    const follows = ids.includes(sessionId);
    if (follows && !followed) {
      followed = true;
      notice({ kind: "open" });
      if (text || thought) notice({ kind: "append", attempt, text, thought });
      if (!started) { started = true; void play(); }
    }
    followed = follows;
  };
}
