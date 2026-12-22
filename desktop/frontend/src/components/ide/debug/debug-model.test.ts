import { describe, expect, it } from "vitest";
import { checkoutBreakpoints, debugCheckoutKey, toggleBreakpoint } from "../../../lib/program-breakpoints";
import { breakpointStatus, framePath } from "./debug-model";
import { lastLaunch, rememberLaunch } from "./launch-memory";

it("uses a checkout-relative frame path and never opens an outside frame", () => {
  expect(framePath({ path: "src/main.c", outsideCheckout: false })).toBe("src/main.c");
  expect(framePath({ path: "src/main.c", outsideCheckout: true })).toBeNull();
  expect(framePath({ path: "../other/main.c", outsideCheckout: false })).toBeNull();
  expect(framePath({ path: "/outside/main.c", outsideCheckout: false })).toBeNull();
});

it("keeps worktree breakpoints and launches separate without reusing legacy path preferences", () => {
  localStorage.clear();
  const workspace = "/repo";
  const legacyWorktree = "/worktrees/old";
  const a = debugCheckoutKey(workspace, `sha256:${"a".repeat(64)}`);
  const b = debugCheckoutKey(workspace, `sha256:${"b".repeat(64)}`);
  try {
    toggleBreakpoint(legacyWorktree, "src/main.c", 20);
    rememberLaunch(legacyWorktree, { adapter: "lldb", program: "old", args: "" });
    toggleBreakpoint(a, "src/main.c", 42);
    rememberLaunch(a, { adapter: "lldb", program: "build/worktree-a", args: "" });
    rememberLaunch(workspace, { adapter: "lldb", program: "build/project", args: "" });
    expect(checkoutBreakpoints(a)["src/main.c"]).toEqual([{ line: 42, enabled: true }]);
    expect(lastLaunch(a).program).toBe("build/worktree-a");
    expect(checkoutBreakpoints(b)).toEqual({});
    expect(lastLaunch(b).program).toBe("");
    const unresolved = debugCheckoutKey(workspace, legacyWorktree);
    expect(checkoutBreakpoints(unresolved)).toEqual({});
    expect(lastLaunch(unresolved).program).toBe("");
    expect(lastLaunch(debugCheckoutKey(workspace, "")).program).toBe("build/project");
  } finally {
    localStorage.clear();
  }
});

// What a saved breakpoint's mark says (module-4-debug DESIGN §3.9): the gutter and the Breakpoints
// list both read this, so a hollow dot in one is never a filled dot in the other.
describe("breakpointStatus", () => {
  const on = { line: 12, enabled: true };

  it("is plain 'set' with no live session to verify against", () => {
    expect(breakpointStatus(on, undefined)).toEqual({ state: "set" });
  });

  it("is 'disabled' when turned off, whatever the adapter said", () => {
    expect(breakpointStatus({ line: 12, enabled: false }, [{ asked: 12, line: 12, verified: true }])).toEqual({ state: "disabled" });
  });

  it("stays 'set' for a line the adapter has not answered yet, rather than flashing hollow", () => {
    expect(breakpointStatus(on, [{ asked: 30, line: 30, verified: true }])).toEqual({ state: "set" });
  });

  it("carries the adapter's note for an unverified line", () => {
    expect(breakpointStatus(on, [{ asked: 12, line: 12, verified: false, message: "no code at this line" }]))
      .toEqual({ state: "unverified", message: "no code at this line" });
  });

  it("reports the line the adapter bound it to when that is another line", () => {
    expect(breakpointStatus(on, [{ asked: 12, line: 14, verified: true }])).toEqual({ state: "verified", boundLine: 14 });
    expect(breakpointStatus(on, [{ asked: 12, line: 12, verified: true }])).toEqual({ state: "verified" });
  });

  it("marks every line of a file the adapter refused as unverified, with the reason", () => {
    expect(breakpointStatus(on, { error: "source not found" })).toEqual({ state: "unverified", message: "source not found" });
  });
});
