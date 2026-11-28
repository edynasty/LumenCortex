/*
 * The last launch of each checkout (module-4-debug DESIGN §3.4). Independent review D4-2a (D42a-IR-F09).
 */
import { beforeEach, describe, expect, it } from "vitest";
import { lastLaunch, rememberLaunch } from "./launch-memory";

beforeEach(() => localStorage.clear());

describe("launch memory", () => {
  // The form accepts an argument line up to 16384 characters (DebugLaunch maxLength); one it accepted
  // and launched with is remembered whole, not read back as empty.
  it("remembers an argument line as long as the form accepts", () => {
    const args = "x".repeat(16384);
    rememberLaunch("/repo", { adapter: "lldb", program: "build/app", args });
    expect(lastLaunch("/repo")).toEqual({ adapter: "lldb", program: "build/app", args });
  });

  it("ignores stored values that are not text or longer than the form takes", () => {
    localStorage.setItem("lcx-debug-launch", JSON.stringify({ "/repo": { adapter: 7, program: "p".repeat(4097), args: "a".repeat(16385), usedAt: 1 } }));
    expect(lastLaunch("/repo")).toEqual({ adapter: "", program: "", args: "" });
  });
});
