import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FileRead, GitDiff, GitFileStatus } from "../../types";
import { ChangesLoader, type Changes, type ChangesSource } from "./changes-loader";

const patch = (path: string, to: string) => `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-old\n+${to}\n`;
const answer = (content: string, truncated = false): GitDiff => ({ path: "", content, bytes: content.length, truncated, staged: false });
const file = (path: string, index = " ", worktree = "M"): GitFileStatus => ({ path, index, worktree });
const text = (content: string, binary = false): FileRead => ({ file: { path: "", revision: "r", size: content.length, binary, content, bom: false, eol: "lf" } });

function setup(files: GitFileStatus[], diff: ChangesSource["git"]["diff"], readFile: ChangesSource["readFile"] = async () => text("")) {
  let state: Changes | undefined;
  const status = vi.fn(async () => ({ files }));
  const git = { status, diff: vi.fn(diff) };
  const loader = new ChangesLoader({ key: "s", git, readFile }, "worktree", (next) => { state = next; });
  return { loader, git, state: () => state!, at: (path: string) => state!.files.find((item) => item.path === path)! };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());
const settle = () => vi.advanceTimersByTimeAsync(60);

describe("ChangesLoader", () => {
  it("reads one patch for the whole scope and gives each file its part", async () => {
    const { loader, git, state, at } = setup([file("b/x.go"), file("a.go")], async () => answer(patch("a.go", "1") + patch("b/x.go", "2")));
    await loader.refresh();
    await settle();
    expect(git.diff.mock.calls).toEqual([["", false]]);
    expect(state()).toMatchObject({ phase: "ready", refreshing: false, counts: { worktree: 2, staged: 0 } });
    expect([at("a.go").added, at("b/x.go").text]).toEqual([1, patch("b/x.go", "2")]);
  });

  it("asks file by file when Core refuses the whole, and lets one bad file fail alone", async () => {
    const { loader, at } = setup([file("a.go"), file("i.png"), file("link"), file("big.ts")], async (path) => {
      if (path === "a.go") return answer(patch("a.go", "1"));
      if (path === "big.ts") return answer(patch("big.ts", "1"), true);
      throw new Error("PERMISSION_DENIED");
    }, async (path) => path === "i.png" ? text("", true) : { problem: "not_regular" });
    await loader.refresh();
    await settle();
    expect(["a.go", "i.png", "link", "big.ts"].map((path) => at(path).state)).toEqual(["text", "binary", "failed", "large"]);
  });

  it("keeps an unchanged file the same object and marks the one that changed", async () => {
    let now = "1";
    const { loader, state, at } = setup([file("a.go"), file("b.go")], async () => answer(patch("a.go", now) + patch("b.go", "same")));
    await loader.refresh();
    await settle();
    const [a, b] = [at("a.go"), at("b.go")];
    now = "2";
    await loader.refresh();
    await settle();
    expect(at("b.go")).toBe(b);
    expect(at("a.go")).not.toBe(a);
    expect([...state().fresh]).toEqual(["a.go"]);
    loader.seen("a.go");
    expect(state().fresh.size).toBe(0);
  });

  it("drops the answer of a read that a newer one has overtaken", async () => {
    const answers = [Promise.withResolvers<GitDiff>(), Promise.withResolvers<GitDiff>()];
    let call = 0;
    const { loader, at } = setup([file("a.go"), file("b.go")], () => answers[call++].promise);
    const first = loader.refresh();
    await settle();
    const second = loader.refresh();
    await settle();
    answers[1].resolve(answer(patch("a.go", "new") + patch("b.go", "new")));
    await second;
    answers[0].resolve(answer(patch("a.go", "stale") + patch("b.go", "stale")));
    await first;
    await settle();
    expect(at("a.go").text).toBe(patch("a.go", "new"));
  });

  it("keeps the files when a later read of the list fails, and says so", async () => {
    const { loader, git, state } = setup([file("a.go")], async () => answer(patch("a.go", "1")));
    await loader.refresh();
    await settle();
    git.status.mockRejectedValueOnce(new Error("locked"));
    await loader.refresh();
    expect(state()).toMatchObject({ phase: "ready", error: "Error: locked", refreshing: false });
    expect(state().files).toHaveLength(1);
  });

  it("answers many writes with one more read, also those that came while it was reading", async () => {
    const gate = Promise.withResolvers<GitDiff>();
    const { loader, git } = setup([file("a.go")], () => gate.promise);
    void loader.refresh();
    await settle();
    for (let i = 0; i < 20; i++) loader.nudge();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(git.status).toHaveBeenCalledTimes(1);
    gate.resolve(answer(patch("a.go", "1")));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(git.status).toHaveBeenCalledTimes(2);
  });

  it("stops at once when the view has gone", async () => {
    const { loader, git, state } = setup([file("a.go")], async () => answer(patch("a.go", "1")));
    loader.nudge();
    loader.dispose();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(git.status).not.toHaveBeenCalled();
    expect(state()).toBeUndefined();
  });
});
