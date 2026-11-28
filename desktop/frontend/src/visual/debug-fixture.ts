/*
 * Program debugging for the visual harness (?debug=paused): a project opened with debugger discovery,
 * every conversation granted, and one debug session paused at a breakpoint in
 * internal/backend/runtime.go. FIXTURE DATA: it shows Run and Debug's layout in every state a paused
 * program reaches; it is not a debugger. Launching, stepping and stopping still fail as in the plain
 * fixture, so a screenshot can never pass for a real run.
 */
import type { AppAPI } from "../lib/bridge";
import type { ProgramDebugSession, ProgramDebugView } from "../lib/program-debug-types";
import { runtime } from "./fixture-data";

// The conversations the fixture pauses in run in the demo worktree, so its frames point there.
const ROOT = runtime.path;

const session = (sessionId: string): ProgramDebugSession => ({
  id: "dbg-fixture", sessionId, adapterId: "lldb", state: "stopped", owner: "human", epoch: 3,
  threadId: 1, stopEpoch: 2, stopReason: "breakpoint", startedAt: "2026-11-28T05:20:00Z",
  deadline: "2026-11-28T05:35:00Z", droppedOutput: 0,
  // lldb-dap's own exception filter ids.
  exceptionFilters: ["cpp_throw", "cpp_catch"],
});

// The top frame is a line the fixture's runtime.go really has, so the editor's paused line is honest.
const frames = [
  { id: 1001, name: "backend.(*Backend).Open", line: 34, source: { name: "runtime.go", path: `${ROOT}/internal/backend/runtime.go` } },
  { id: 1002, name: "main.(*App).OpenWorkspace", line: 88, source: { name: "app.go", path: `${ROOT}/app.go` } },
  { id: 1003, name: "runtime.goexit", line: 1700, source: { name: "asm_arm64.s", path: "/usr/local/go/src/runtime/asm_arm64.s" } },
];

function inspect(kind: string, reference: number): ProgramDebugView {
  switch (kind) {
    case "threads": return { threads: [{ id: 1, name: "main" }, { id: 7, name: "worker 7" }], truncated: false };
    case "stackTrace": return { stackFrames: reference === 1 ? frames : frames.slice(2), truncated: false };
    case "scopes": return { scopes: [{ name: "Locals", variablesReference: 11 }, { name: "Arguments", variablesReference: 12 }], truncated: false };
    case "variables":
      if (reference === 11) {
        return {
          variables: [
            { name: "path", value: "\"/Users/demo/Projects/payments-api\"", type: "string", variablesReference: 0 },
            { name: "engine", value: "*lcx.Engine {workspace: \"/Users/demo/Projects/lumencortex\", sessions: 6}", type: "*lcx.Engine", variablesReference: 21 },
            { name: "err", value: "error nil", type: "error", variablesReference: 0 },
          ],
          truncated: false,
        };
      }
      if (reference === 21) return { variables: [{ name: "workspace", value: "\"/Users/demo/Projects/lumencortex\"", type: "string", variablesReference: 0 }, { name: "sessions", value: "6", type: "int", variablesReference: 0 }], truncated: false };
      return { variables: [{ name: "r", value: "*backend.Runtime 0x14000126000", type: "*backend.Runtime", variablesReference: 0 }], truncated: false };
    default: return { truncated: false };
  }
}

/** Replaces the plain fixture's debugger answers with a paused session's. */
export function pausedDebugging(app: AppAPI): void {
  app.GetProgramDebugHost = async () => ({
    environment: false, discover: true, source: "setting",
    adapters: [
      // What Xcode's lldb-dap reports as its version (packaged run m4-d2): long enough to test the Launch form's width.
      { id: "lldb", language: "c", available: true, version: "lldb-dap: LLVM (http://llvm.org/):", preset: true },
      { id: "delve", language: "go", available: false, reason: "exec: \"dlv\": executable file not found in $PATH", preset: true },
      { id: "debugpy", language: "python", available: false, reason: "python3 -m debugpy: No module named debugpy", preset: true },
    ],
  });
  app.GetProgramDebugState = async (id) => ({ adapters: [], sessions: [session(id)], grant: { enabled: true, allowAttach: false, allowEvaluate: false } });
  app.InspectProgramDebug = async (_control, kind, reference) => inspect(kind, reference);
  // Evaluation without side effects as Core does it (internal/debugger/manager.go Evaluate): a name is
  // looked up in the frame's scopes, anything else is refused. The values are this fixture's.
  app.EvaluateProgramDebug = async (_control, _frame, expression, sideEffects) => {
    if (sideEffects) return { expression, value: "", notGranted: true };
    if (!/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(expression)) throw new Error("debug operation denied");
    const found = [11, 12].flatMap((reference) => inspect("variables", reference).variables ?? []).find((item) => item.name === expression);
    if (!found) throw new Error(`variable "${expression}" not in bounded visible scopes`);
    return { expression, value: found.value };
  };
}
