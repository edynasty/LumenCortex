import { describe, expect, it } from "vitest";
import { breakpointStatus } from "./debug-model";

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
