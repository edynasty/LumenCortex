import { describe, expect, it } from "vitest";
import { presentError, startRefusalLabelKey } from "./error-presentation";
import { copy } from "./i18n/app-copy";
import { errorRecoveryKind } from "../app/error-recovery";
import refusals from "./start-refusals.json";

const cases: Array<[string, string, keyof typeof copy.en]> = [
  ["Error: database is open in another process; close it to change the schema: /repo/.lumencortex", "databaseInUse", "errDatabaseInUse"],
  ["Error: database schema is newer than this binary: have user_version 9, binary knows 2", "schemaTooNew", "errSchemaTooNew"],
  ["Error: database was created by the legacy Node runtime and is not supported: /repo has Node tables", "legacyNodeDatabase", "errLegacyNodeDatabase"],
  ["Error: model is not in the provider catalog: nope/x", "unknownModel", "errUnknownModel"],
  ["Error: model does not support tool calling: test/chat", "modelWithoutToolCalls", "errModelWithoutToolCalling"],
  ["Error: effort must be one of none, minimal, low, medium, high, xhigh, max, auto", "invalidEffort", "errInvalidEffort"],
  ["Error: config file changed since it was read: /home/lumencortex.json", "conflict", "errConflict"],
  ["Error: run is active in another process or engine", "runHeld", "runningElsewhereError"],
  ["Error: session worktree is in use: /repo/.lumencortex-worktrees/session_1 (wt_session_1)", "worktreeBusy", "errWorktreeBusy"],
  ["Error: agent is not in the catalog: removed", "unknownAgent", "errUnknownAgent"],
  ["Error: agent runs only as a delegated child: explore", "agentNotForConversation", "errAgentNotForConversation"],
  [
    'Error: invalid configuration: /home/lumencortex.json: subagentModel is retired: set "agents": {"explore": {"models": [{"model": "<ref>"}]}, "worker": {"models": [{"model": "<ref>"}]}} instead',
    "subagentModelRetired",
    "errSubagentModelRetired",
  ],
];

describe("Core error presentation", () => {
  it("keeps both conflict paths and actionable parse detail, not the RPC envelope", () => {
    const zh = copy["zh-CN"];
    const conflict = "Error: INVALID_ARGUMENT: invalid configuration: ambiguous configuration: found both /home/My Files/lumencortex.yaml and /home/My Files/lumencortex.json; keep only one format (YAML or JSON)";
    expect(presentError(zh, conflict)).toBe(`${zh.errConfigFormats}\n/home/My Files/lumencortex.yaml\n/home/My Files/lumencortex.json`);
    expect(presentError(zh, "Error: INVALID_ARGUMENT: invalid configuration: /home/lumencortex.yml: line 7")).toBe(`${zh.errInvalidConfig}/home/lumencortex.yml: line 7`);
    expect(presentError(zh, "Error: INVALID_ARGUMENT: config /home/lumencortex.yml: invalid configuration: invalid YAML at line 7, column 2: duplicate mapping key")).toBe(
      `${zh.errConfigSyntax}\n/home/lumencortex.yml\ninvalid YAML at line 7, column 2: duplicate mapping key`);
    expect(presentError(zh, "Error: SCHEMA_TOO_NEW: database schema is newer")).toBe(zh.errSchemaTooNew);
    expect(presentError(zh, "Error: NOT_FOUND: workspace is not open")).toBe(zh.errNoWorkspace);
  });

  it.each(["zh-CN", "en"] as const)("presents a Host trust refusal without exposing its detail or blaming MCP in %s", (locale) => {
    const labels = copy[locale];
    const message = presentError(labels, "Error: WORKSPACE_UNTRUSTED: /private/source");
    expect(message).toBe(labels.hostErrors.WORKSPACE_UNTRUSTED);
    expect(message).not.toMatch(/private|MCP|WORKSPACE_UNTRUSTED/);
  });

  it.each(["zh-CN", "en"] as const)("explains every Core sentinel in %s", (locale) => {
    for (const [raw, , key] of cases) {
      expect(presentError(copy[locale], raw), raw).toBe(copy[locale][key]);
    }
  });

  it.each(["zh-CN", "en"] as const)("explains every Start refusal reason Core types in %s", (locale) => {
    const labels = copy[locale];
    expect(Object.keys(startRefusalLabelKey).sort()).toEqual([...refusals.reasons].sort());
    for (const reason of refusals.reasons) {
      const text = presentError(labels, `Error: start refused: ${reason}`);
      expect(text, reason).toBe(labels[startRefusalLabelKey[reason]]);
      expect(text, reason).toBeTruthy();
    }
    expect(presentError(labels, `Error: ${refusals.outcomeUnknown}`)).toBe(labels.errStartOutcomeUnknown);
  });

  it("keeps the text of a Start refusal reason this build does not know", () => {
    expect(presentError(copy.en, "Error: start refused: quota_exhausted")).toBe("Error: start refused: quota_exhausted");
    expect(errorRecoveryKind("Error: start refused: quota_exhausted")).toBeNull();
  });

  it("offers the recovery of a Start refusal by its reason, not by words in it", () => {
    expect(errorRecoveryKind("Error: start refused: credential_missing")).toBe("provider");
    expect(errorRecoveryKind("Error: start refused: retired_configuration")).toBeNull();
    expect(errorRecoveryKind("Error: start refused: tool_policy_source_changed")).toBe("permissions");
    expect(errorRecoveryKind("Error: start refused: unknown_agent")).toBeNull();
  });

  it("keeps Core's detail for an invalid configuration, because it names the entry to fix", () => {
    const raw = "Error: invalid configuration: /home/lumencortex.json: model \"a/b\" is not defined";
    expect(presentError(copy.en, raw)).toBe(copy.en.errInvalidConfig + "/home/lumencortex.json: model \"a/b\" is not defined");
  });

  it("does not take an unknown model inside an invalid file for the picker error", () => {
    const raw = "Error: invalid configuration: model: model is not in the provider catalog";
    expect(presentError(copy.en, raw).startsWith(copy.en.errInvalidConfig)).toBe(true);
  });

  it("leaves any other error as Core wrote it", () => {
    expect(presentError(copy.en, "Error: something new")).toBe("Error: something new");
  });

  it("words the bridge's archive and too-large refusals, and a Host RUN_HELD on another patch as run-held", () => {
    for (const locale of ["zh-CN", "en"] as const) {
      const labels = copy[locale];
      expect(presentError(labels, "Error: cannot archive an active agent run (RUN_HELD: the session already has an active run)")).toBe(labels.errArchiveActive);
      expect(presentError(labels, "Error: run is active in another process or engine (RUN_HELD: the session already has an active run)")).toBe(labels.runningElsewhereError);
      const tooLarge = presentError(labels, "Error: the message is larger than Core accepts");
      expect(tooLarge).toBe(labels.errGoalTooLarge.replace("{limit}", "1024 KB"));
      expect(tooLarge).not.toContain("{limit}");
    }
  });

  it("offers recovery that matches the problem", () => {
    expect(errorRecoveryKind(cases[0][0])).toBe("workspace");
    expect(errorRecoveryKind(cases[1][0])).toBeNull();
    expect(errorRecoveryKind(cases[2][0])).toBeNull();
    expect(errorRecoveryKind(cases[3][0])).toBe("provider");
    expect(errorRecoveryKind(cases[4][0])).toBe("provider");
    expect(errorRecoveryKind(cases[6][0])).toBe("provider");
    expect(errorRecoveryKind(cases[7][0])).toBeNull();
  });

  it("offers no recovery action for a retired subagentModel: the file has to be edited", () => {
    const retired = cases.find(([, marker]) => marker === "subagentModelRetired")![0];
    expect(errorRecoveryKind(retired)).toBeNull();
  });

  it("tells the user to pick an agent when Core refuses the one the thread names", () => {
    for (const locale of ["zh-CN", "en"] as const) {
      for (const marker of ["unknownAgent", "agentNotForConversation"] as const) {
        const raw = cases.find(([, name]) => name === marker)![0];
        expect(presentError(copy[locale], raw), marker).toMatch(/agent|智能体/);
        // Neither refusal offers a misleading settings detour.
        expect(errorRecoveryKind(raw)).toBeNull();
      }
    }
  });
});
