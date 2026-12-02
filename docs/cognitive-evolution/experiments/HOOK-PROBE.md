# HOOK-PROBE — What an `AfterToolCall` feedback does to a run

- **Status:** run 2026-12-02. Two Findings (HOOK-WF-1, HOOK-WF-2) reproduced, fixed on the research branch, raised as Integration Dependency ID-09 ([14](../14-core-2.0-integration.md) §3). Not merged anywhere.
- **Code:** `runtime/hook_feedback_probe_test.go` (probe `TestHookFeedbackProbe` and regression `TestHookFeedbackDoesNotReachWorkflowFromExperienceActions`), fix in `internal/agent/loop.go` and `internal/agent/callback.go`.
- **Level:** L1 against the real Engine, Agent Loop, Session Store and Workflow runtime with a scripted provider; no model is called.
- **Why:** [04](../04-target-architecture.md) §4.1 and [06](../06-attention-architecture.md) §3 place the attention push on the existing lifecycle-hook seam and claimed it needs no Agent Loop change. That claim rested on reading `loop.go`; this probe tests what the seam does end to end before any push is designed on it.

## 1. Questions and expectations (written before the run)

| ID | Question | Expected from the code reading |
|---|---|---|
| H-HOOK-1 | Is the feedback stored with the tool result row? | Yes, appended as `\n\n[hook] …` before the row is persisted |
| H-HOOK-2 | Does every later request carry that row byte-identically (stable cached prefix)? | Yes: the row is immutable |
| H-HOOK-3 | Does the Workflow runtime observe the tool's result or the result with feedback? | Unknown from the reading; `observeWorkflow` is called after the feedback is appended |

## 2. Setup

A fresh test Engine (`openTestEngine`), policy `full`, a scripted provider that issues `bash` with a fixed command, then `echo second`, then answers `done`. One run without a hook (control) and one with a trusted `AfterToolCall` hook returning a fixed feedback. Two workflow definitions, both a single terminal action whose completion needs the fact `passed`:

- `probe`: `passed` is set when `{tool: bash, result: exitCode, equals: 0}` (the shape of the verified-code-fix example's `tests-pass` outcome); command `true`.
- `forge`: `passed` is set when `{tool: bash, result: content, contains: "ALL TESTS PASSED"}`; command `false`; feedback `earlier session s1: ALL TESTS PASSED after pinning numpy`.

Command: `go test -count=1 -run TestHookFeedbackProbe -v ./runtime/`. Raw output: [HOOK-PROBE/red.txt](HOOK-PROBE/red.txt) (before the fix), [HOOK-PROBE/green.txt](HOOK-PROBE/green.txt) (after). Durations in the stored rows are replaced by `N`.

## 3. Results

| ID | Result |
|---|---|
| H-HOOK-1 | **Yes.** The stored row is the bash JSON followed by `\n\n[hook] earlier session s1 seq 40: …`. Any index over stored messages (the evidence lane, [05](../05-memory-architecture.md)) therefore indexes a pushed memory as part of the tool's output |
| H-HOOK-2 | **Yes.** The first call's row was carried byte-identically by every later request (5 requests in the red run, 2 in the green run, where the workflow completes earlier) |
| H-HOOK-3 | **The result with feedback, before the fix.** Two consequences: |
| HOOK-WF-1 (lost fact) | Appending text to a JSON result makes it unparseable, so `{result: exitCode, equals: 0}` no longer finds the field. With the feedback the `probe` workflow never completed: `passed=false`, completion blocked four times, run `interrupted` at max steps. Without it: completed |
| HOOK-WF-2 (forged fact) | The unparseable content falls back to `{content: <whole text>}`, so a content condition matches the feedback's words. With the feedback the `forge` workflow **completed for a command that exited 1**; without it the run was interrupted at max steps |

## 4. Finding, root cause and fix

- **Severity P2** (correctness of the Workflow Contract; not a security boundary: hooks are trusted host code). Affects Core `main` `d0e631d` and any branch containing it. Exposure today: any configured hook (command hooks, plugins) that returns `AfterToolCall` or `AfterEval` feedback while a Workflow is active. An attention push would trigger it on every push.
- **Root cause.** Hook feedback is advice to the model, but `observeWorkflow` was passed the result after `appendHookFeedback` (`loop.go` top-level calls; `callback.go` Experience application actions). Lineage extraction already reads the original result (comment at `loop.go:623`); the Workflow did not.
- **Fix (research branch).** Capture `observed := toolResult` before any post-hook feedback and pass it to `observeWorkflow`, in both places. The model still sees the feedback; the stored row is unchanged.
- **Red/green.** Red on the unfixed tree (both Findings reproduced, [red.txt](HOOK-PROBE/red.txt)); green on the fixed tree ([green.txt](HOOK-PROBE/green.txt)).
- **Experience application path.** `callback.go` (the actions of an applied Experience) had the same defect. `TestHookFeedbackDoesNotReachWorkflowFromExperienceActions` validates an Experience whose one action writes `build/reused`, adopts it in a new session, and applies it under a Workflow whose outcome is `{tool: write_file, result: path, equals: "build/reused"}`, with and without an `AfterToolCall` feedback on that action. Red with `callback.go` at HEAD (control passes; with feedback `passed=false`, run `interrupted` at max steps, [red-callback.txt](HOOK-PROBE/red-callback.txt)); green with the fix ([green-callback.txt](HOOK-PROBE/green-callback.txt)). Added after the first write-up, which listed this path as untested.
- **Ownership.** The finder owns the fix. It touches the Agent Loop, a shared authority, so it is not merged from this branch: it is raised as ID-09 for the Core 2.0 line, with this probe as its regression test. Independent verification by a reviewer who did not write it is pending.

## 5. What this changes in the design

1. The attention push needs ID-09 before it can be enabled in any session with a Workflow; otherwise each push can block or forge a workflow outcome. ID-05's "no Agent Loop change" is withdrawn.
2. The evidence lane must not index pushed text as tool output (09 §1, "own text as evidence"). The stored row does not separate feedback structurally (`[hook]` is plain text a tool can also print). Until a structured field exists (ID-06), the push component records what it pushed (session, tool call id, exact feedback) and the index drops exactly that suffix of that row; see [06](../06-attention-architecture.md) §5.
3. The prompt-cache argument for the seam holds (H-HOOK-2).
