import { describe, expect, it, vi } from "vitest";
import {
  HostEventsHistoryError,
  isHostEventsHistoryError,
  isTerminalHostEventsHistoryError,
  type HostEventsHistoryRefusal,
} from "./host-events-history-error";
import { bridge, type AppAPI } from "./bridge";

// R5-B3: a refused history read crosses the bridge as structure (stable code + retry class) with a
// readable message attached. Nothing here matches prose: the two refusals below share almost no words
// with the classes that follow them.

function refusal(patch: Partial<HostEventsHistoryRefusal> = {}): HostEventsHistoryRefusal {
  return { code: "NOT_SUPPORTED", retry: "never", message: "event type unsupported by this Desktop", ...patch };
}

// The bridge reads the Wails surface off `window.go`; a test supplies the one method under test. The
// cast is structural: the fixture answers only the history method under test.
function wailsApp(read: (sessionId: string, after: string, limit: number) => Promise<unknown>) {
  return mockApp({ GetEventsHistory: read });
}

function mockApp(methods: Partial<Record<"GetEventsHistory" | "ResumeRuntimeEvents", unknown>>) {
  const app = methods as unknown as AppAPI;
  window.go = { main: { App: app } };
  return () => delete window.go;
}

describe("HostEventsHistoryError", () => {
  it("keeps the Host's code, retry class and details and shows a readable CODE: message", () => {
    const error = new HostEventsHistoryError(refusal({ details: { reason: "retention" } }));
    expect(error).toBeInstanceOf(Error);
    expect(error.name).toBe("HostEventsHistoryError");
    expect(error.code).toBe("NOT_SUPPORTED");
    expect(error.retry).toBe("never");
    expect(error.details).toEqual({ reason: "retention" });
    expect(error.message).toBe("NOT_SUPPORTED: event type unsupported by this Desktop");
  });

  it("is terminal from the retry class alone, never from the code's words", () => {
    expect(isTerminalHostEventsHistoryError(new HostEventsHistoryError(refusal({ code: "SOMETHING_NEW", retry: "never" })))).toBe(true);
    // The transient refusal whose prose names a permission denial stays retryable.
    const transient = new HostEventsHistoryError(
      refusal({ code: "UNAVAILABLE", retry: "after_reconcile", message: "recovering after a permission denied response from storage" }),
    );
    expect(isTerminalHostEventsHistoryError(transient)).toBe(false);
    // A code that used to be matched as terminal prose is retryable when the Host says so.
    expect(isTerminalHostEventsHistoryError(new HostEventsHistoryError(refusal({ code: "CURSOR_EXPIRED", retry: "after_refresh" })))).toBe(false);
  });

  it("does not classify anything else as a history refusal", () => {
    expect(isHostEventsHistoryError(new Error("NOT_SUPPORTED: event type unsupported by this Desktop"))).toBe(false);
    expect(isTerminalHostEventsHistoryError("NOT_SUPPORTED: the operation is not supported")).toBe(false);
    expect(isTerminalHostEventsHistoryError(undefined)).toBe(false);
  });
});

describe("bridge.eventsHistory", () => {
  it("resolves a successful page unchanged", async () => {
    const page = { events: [], nextCursor: "c2", hasMore: true };
    const restore = wailsApp(async () => page);
    try {
      await expect(bridge.eventsHistory("s1", "c1", 200)).resolves.toEqual(page);
    } finally {
      restore();
    }
  });

  it("throws the typed error for a refusal instead of returning a page", async () => {
    const restore = wailsApp(async () => ({ events: [], hasMore: false, refusal: refusal() }));
    try {
      const failure = await bridge.eventsHistory("s1", "c1", 200).catch((cause: unknown) => cause);
      expect(isHostEventsHistoryError(failure)).toBe(true);
      const error = failure as HostEventsHistoryError;
      expect({ code: error.code, retry: error.retry }).toEqual({ code: "NOT_SUPPORTED", retry: "never" });
      // The readable string is preserved for the UI's error line.
      expect(String(error)).toContain("NOT_SUPPORTED: event type unsupported by this Desktop");
      expect(isTerminalHostEventsHistoryError(error)).toBe(true);
    } finally {
      restore();
    }
  });

  it("keeps a cursor reset a resolved page, not an error", async () => {
    const reset = { events: [], hasMore: false, reset: "instance_changed" };
    const restore = wailsApp(async () => reset);
    try {
      await expect(bridge.eventsHistory("s1", "c1", 200)).resolves.toEqual(reset);
    } finally {
      restore();
    }
  });

  it("passes the read's arguments through unchanged", async () => {
    const read = vi.fn(async () => ({ events: [], hasMore: false }));
    const restore = wailsApp(read);
    try {
      await bridge.eventsHistory("s1", "c1", 200);
      expect(read).toHaveBeenCalledWith("s1", "c1", 200);
    } finally {
      restore();
    }
  });
});

describe("bridge.resumeRuntimeEvents", () => {
  it("preserves the Host error code for a cursor from another search", async () => {
    const restore = mockApp({ ResumeRuntimeEvents: async () => ({
      events: [], hasMore: false, refusal: refusal({ code: "CURSOR_SCOPE_MISMATCH" }),
    }) });
    try {
      await expect(bridge.resumeRuntimeEvents({ sessionId: "s1", search: "bash", after: "opaque.1" })).rejects.toMatchObject({
        name: "HostEventsHistoryError", code: "CURSOR_SCOPE_MISMATCH", retry: "never",
      });
    } finally {
      restore();
    }
  });
});
