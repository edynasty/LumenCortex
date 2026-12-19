import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { CheckInfo, CheckResult, ChecksInfo, TaskStateInfo, WorktreeHandoffPlan, WorktreeInspection } from "../../types";
import { conclusionCounts, deliveryItems, type DeliveryItem, type DeliverySources, type Read } from "./delivery-model";

const labels = copy.en;
const present = (error: string) => `presented(${error})`;
const ok = <T,>(value: T): Read<T> => ({ state: "ok", value });
const failed = <T,>(error: string): Read<T> => ({ state: "error", error });

const inspection = (patch: Partial<WorktreeInspection> = {}): WorktreeInspection => ({
  sessionId: "s1",
  role: "owner",
  exists: true,
  registered: true,
  branchExists: true,
  dirtyFiles: [],
  ...patch,
});

const plan = (patch: Partial<WorktreeHandoffPlan> = {}): WorktreeHandoffPlan => ({
  sessionId: "s1",
  runtime: { kind: "worktree", path: "/wt/s1", branch: "lumencortex/s1" },
  targetBranch: "main",
  commits: ["98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b"],
  sourceFiles: [],
  targetFiles: [],
  overlappingFiles: [],
  sourceDirty: false,
  targetDirty: false,
  canApply: true,
  ...patch,
});

const result = (patch: Partial<CheckResult> = {}): CheckResult => ({
  check: "go-test",
  kind: "test",
  status: "failed",
  provenance: "runtime",
  fingerprint: "fp",
  artifacts: [],
  at: "2026-11-27T00:00:00Z",
  ...patch,
});

const check = (id: string, required: boolean, patch: Partial<CheckInfo> = {}): CheckInfo => ({
  spec: { id, kind: "test", required, source: "global" },
  satisfied: false,
  ...patch,
});

const checks = (list: CheckInfo[], head = "abcdef1234567"): ChecksInfo => ({ sessionId: "s1", env: { head, dirtyHash: "" }, checks: list });

const task = (patch: Partial<TaskStateInfo> = {}, resolution = "open"): TaskStateInfo => ({
  sessionId: "s1",
  version: 1,
  pendingEdits: 0,
  state: { resolution: { state: resolution }, windowStartSeq: 0 },
  obligations: [],
  readyForReview: false,
  ...patch,
});

function sources(patch: Partial<DeliverySources> = {}): DeliverySources {
  return {
    sessionId: "s1",
    runtimeKind: "worktree",
    sessionStatus: "idle",
    worktree: ok(inspection()),
    checkout: ok({ files: [] }),
    conflicts: ok({ conflicts: [], incomplete: false }),
    handoff: ok(plan()),
    checks: ok(checks([check("go-test", true, { satisfied: true })])),
    task: ok(task()),
    ...patch,
  };
}

function items(patch: Partial<DeliverySources> = {}): Record<string, DeliveryItem> {
  return Object.fromEntries(deliveryItems(sources(patch), labels, present).map((entry) => [entry.id, entry]));
}

describe("delivery checklist conclusions", () => {
  it("cannot conclude that everything is committed from an incomplete empty Git status", () => {
    expect(items({ runtimeKind: "local", checkout: ok({ files: [], incomplete: true }) }).committed)
      .toMatchObject({ conclusion: "unknown", text: labels.gitStatusIncomplete });
  });

  it("does not mistake withheld handoff data for a plan with no commits", () => {
    expect(items({ handoff: ok(plan({ commits: [], canApply: false, blockedReason: "incomplete" })) }).handoff)
      .toMatchObject({ conclusion: "unknown", text: labels.handoffIncomplete });
  });

  it("says met only where Core's report shows the condition holds", () => {
    const all = items();
    expect(Object.values(all).map((entry) => entry.conclusion)).toEqual(["met", "met", "met", "met", "met"]);
    expect(all.handoff.text).toBe("Commits ready for main: 1");
    // Core gives full hashes (`git cherry`): the detail shows the prefix, the full hash on hover.
    expect(all.handoff.details).toEqual([{ key: "c:98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b", tone: "muted", text: "98ab42f", title: "98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b", mono: true }]);
    expect(all.checks.source).toBe("Core check results · HEAD abcdef1");
  });

  it("says not applicable, never met, where a condition would hold vacuously", () => {
    const all = items({
      handoff: ok(plan({ commits: [], canApply: false, blockedReason: "no commits" })),
      checks: ok(checks([check("lint", false)])),
      sessionStatus: "created",
    });
    expect(all.handoff).toMatchObject({ conclusion: "na", text: labels.deliveryHandoffNothing });
    expect(all.checks).toMatchObject({ conclusion: "na", text: "No required checks; 1 optional" });
    expect(all.obligations).toMatchObject({ conclusion: "na", text: labels.deliveryNotStarted });
    expect(items({ task: ok(task({}, "dropped")) }).obligations.conclusion).toBe("na");
    // A borrowed worktree is not applicable on the committed row too, whatever its files say.
    expect(items({ worktree: ok(inspection({ role: "borrower" })) }).committed).toMatchObject({ conclusion: "na", text: labels.deliveryBorrowed });
  });

  it("makes one failed read one unknown item and writes Core's reason, presented", () => {
    const all = items({ conflicts: failed("Error: database is locked") });
    expect(all.conflicts).toMatchObject({ conclusion: "unknown", text: "Could not read: presented(Error: database is locked)", details: [] });
    expect(all.committed.conclusion).toBe("met");
  });

  it("has no conclusion while a read is in flight", () => {
    const all = items({ checks: { state: "loading" } });
    expect(all.checks).toMatchObject({ conclusion: null, text: labels.deliveryLoading });
    expect(conclusionCounts(Object.values(all))).toEqual({ met: 4, unmet: 0, na: 0, unknown: 0 });
  });

  it("does not count files in a worktree it cannot see or cannot attribute", () => {
    expect(items({ worktree: ok(inspection({ exists: false })) }).committed).toMatchObject({ conclusion: "unknown", text: labels.deliveryWorktreeMissing });
    expect(items({ worktree: ok(inspection({ role: "uncertain", uncertain: "two sessions claim it" })) }).committed).toMatchObject({
      conclusion: "unknown",
      text: "Worktree ownership unclear: two sessions claim it",
    });
    expect(items({ worktree: ok(inspection({ dirtyFiles: ["a.go", "b.go"] })) }).committed).toMatchObject({ conclusion: "unmet", text: "Uncommitted files: 2" });
  });

  it("leaves a borrowed worktree's files to the session that owns them, as Core reports it without a stat", () => {
    // Core returns a borrower before it touches the disk (`worktree_safety.go`): `exists` is false and
    // there are no dirty files, so "not applicable" must win over "the directory does not exist".
    const all = items({ worktree: ok(inspection({ role: "borrower", exists: false, dirtyFiles: undefined })) });
    expect(all.committed).toMatchObject({ conclusion: "na", text: labels.deliveryBorrowed });
  });

  it("leaves a borrowed worktree's handoff to the session that owns it, whatever Core's plan says", () => {
    // Core's plan has no role check (v0.1.4), so a borrower can get canApply; Apply always refuses it
    // (ErrWorktreeBorrowed). The inspection decides, and it names the report the conclusion came from.
    const all = items({
      worktree: ok(inspection({ role: "borrower", exists: false, dirtyFiles: undefined })),
      handoff: ok(plan({ canApply: true })),
    });
    expect(all.handoff).toMatchObject({ conclusion: "na", text: labels.deliveryBorrowed, source: labels.deliverySourceWorktree });
    // While the inspection is still in flight the plan speaks for itself; no conclusion is invented.
    expect(items({ worktree: { state: "loading" }, handoff: ok(plan({ canApply: true })) }).handoff.conclusion).toBe("met");
  });

  it("reads a local session's uncommitted files from the project checkout and says they may not all be its own", () => {
    const all = items({ runtimeKind: "local", checkout: ok({ files: [{ path: "a.go", index: " ", worktree: "M" }] }), worktree: { state: "loading" } });
    expect(all.committed).toMatchObject({ conclusion: "unmet", source: labels.deliverySourceGit });
    expect(all.committed.text).toContain("not necessarily this session's");
    expect(all.handoff).toBeUndefined();
  });

  it("does not treat an empty incomplete report as proof of no conflicts", () => {
    expect(items({ conflicts: ok({ conflicts: [], incomplete: true }) }).conflicts)
      .toMatchObject({ conclusion: "unknown", text: labels.worktreeConflictsIncomplete });
  });

  it("keeps only the conflicts that concern this session and names the other checkouts", () => {
    const conflicts = ok({ incomplete: true, conflicts: [
      { path: "mine.go", owners: [{ sessionId: "s1", kind: "worktree" as const, path: "/wt/s1", branch: "lumencortex/s1" }, { kind: "local" as const, path: "/repo" }] },
      { path: "theirs.go", owners: [{ sessionId: "s2", kind: "worktree" as const, path: "", branch: "lumencortex/s2" }, { kind: "local" as const, path: "" }] },
    ] });
    const worktree = items({ conflicts }).conflicts;
    expect(worktree).toMatchObject({ conclusion: "unmet" });
    expect(worktree.text).toContain(labels.worktreeConflictsIncomplete);
    expect(worktree.details).toEqual([{ key: "mine.go", tone: "bad", text: "mine.go", mono: true, meta: labels.localRuntime }]);

    const local = items({ runtimeKind: "local", conflicts }).conflicts;
    expect(local.details.map((detail) => [detail.text, detail.meta])).toEqual([
      ["mine.go", "lumencortex/s1"],
      ["theirs.go", "lumencortex/s2"],
    ]);
  });

  it("gives the handoff's refusal in the order a person fixes it, and Core's own reason presented", () => {
    expect(items({ handoff: ok(plan({ canApply: false, sourceDirty: true, targetDirty: true })) }).handoff).toMatchObject({ conclusion: "unmet", text: labels.handoffSourceDirty });
    const overlap = items({ handoff: ok(plan({ canApply: false, overlappingFiles: ["x.go"] })) }).handoff;
    expect(overlap).toMatchObject({ conclusion: "unmet", text: labels.handoffOverlap });
    expect(overlap.details[0]).toMatchObject({ text: "x.go", tone: "bad" });
    expect(items({ handoff: ok(plan({ canApply: false, blockedReason: "target branch moved" })) }).handoff.text).toBe("presented(target branch moved)");
    expect(items({ handoff: ok(plan({ canApply: false })) }).handoff.text).toBe(labels.deliveryHandoffBlocked);
  });

  it("decides checks by Core's satisfied flag at the current state, never by a command exit code", () => {
    const accepted = result({ check: "build", status: "passed", provenance: "human:u" });
    const all = items({
      checks: ok(
        checks([
          check("go-test", true, { newest: result() }),
          check("build", true, { satisfied: true, deciding: accepted, newest: accepted }),
          check("lint", false, { newest: result({ check: "lint", status: "passed" }) }),
          check("schema", false),
        ]),
      ),
    });
    expect(all.checks).toMatchObject({ conclusion: "unmet", text: "1 of 2 required met" });
    const meta = Object.fromEntries(all.checks.details.map((detail) => [detail.text, [detail.tone, detail.meta]]));
    expect(meta["go-test"][0]).toBe("bad");
    expect(meta["go-test"][1]).toContain(labels.checksStatusFailed);
    expect(meta.build[0]).toBe("ok");
    expect(meta.build[1]).toContain(labels.checksSatisfied);
    expect(meta.lint[1]).toContain(labels.checksStale);
    expect(meta.schema).toEqual(["muted", `${labels.checksOptional} · ${labels.checksNeverRun}`]);
  });

  it("says outside git that check results are not accepted", () => {
    expect(items({ checks: ok(checks([check("go-test", true)], "")) }).checks.source).toBe(labels.deliverySourceChecksNoGit);
  });

  it("names the check results report, not a workspace outside git, before Core answers or when the read fails", () => {
    // "Outside git" is Core's finding, not a placeholder: a read still in flight or one that failed
    // must not claim it.
    expect(items({ checks: { state: "loading" } }).checks.source).toBe(labels.deliverySourceChecksBase);
    expect(items({ checks: failed("database is locked") }).checks.source).toBe(labels.deliverySourceChecksBase);
    expect(items({ checks: ok(checks([check("go-test", true)], "")) }).checks.source).toBe(labels.deliverySourceChecksNoGit);
  });

  it("names the open obligations and treats unreadable evidence as unknown", () => {
    const open = items({ task: ok(task({ obligations: ["checks", "pending_application"] })) }).obligations;
    expect(open).toMatchObject({ conclusion: "unmet", text: "Open obligations: 2" });
    expect(open.details.map((detail) => detail.text)).toEqual([labels.taskObligationChecks, labels.taskObligationPendingApplication]);
    expect(items({ task: ok(task({ evidenceError: "decode failed" })) }).obligations).toMatchObject({
      conclusion: "unknown",
      text: "Evidence unreadable: presented(decode failed)",
    });
    expect(items({ task: ok(task({ obligations: ["checks"] }, "done")) }).obligations.conclusion).toBe("met");
  });
});

describe("delivery checklist copy", () => {
  it("never claims verification: that is VerifyDelivery's verdict, not this checklist's", () => {
    for (const locale of Object.values(copy)) {
      const text = Object.entries(locale)
        .filter(([key]) => key.startsWith("delivery"))
        .map(([, value]) => value)
        .join("\n");
      expect(text).not.toMatch(/verif|已验证|验证通过/i);
    }
  });
});
