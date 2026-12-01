import { describe, expect, it } from "vitest";
import type { EditEvent, WriteLease } from "./editing-types";
import { MAX_TRACKED_CONFLICTS, leaseRemaining, leasesOn, noteEdit, placeLease } from "./file-edit-state";

const lease = (target: string, prefix = false, root = "/w"): WriteLease => ({ root, target, holder: "s1", prefix, acquiredAt: "", expires: "" });

describe("placeLease", () => {
  it("places this workspace's leases and leaves others and symlink-canonical targets unplaced", () => {
    expect(placeLease(lease("/w/src/a.go"), "/w")?.rel).toBe("src/a.go");
    expect(placeLease(lease("/w", true), "/w")?.rel).toBe("");
    expect(placeLease(lease("/w/src/", true), "/w")?.rel).toBe("src");
    expect(placeLease(lease("/x/a.go", false, "/x"), "/w")).toBeUndefined();
    expect(placeLease(lease("/private/w/a.go"), "/w")).toBeUndefined();
    expect(placeLease(lease("/wide/a.go"), "/w")).toBeUndefined();
  });
});

describe("leasesOn", () => {
  it("covers a path by its own lease or a directory lease above it, not a sibling prefix", () => {
    const placed = [placeLease(lease("/w/src", true), "/w")!, placeLease(lease("/w/docs/a.md"), "/w")!];
    expect(leasesOn("src/a.go", placed)).toHaveLength(1);
    expect(leasesOn("src", placed)).toHaveLength(1);
    expect(leasesOn("srcx/a.go", placed)).toHaveLength(0);
    expect(leasesOn("docs/a.md", placed)).toHaveLength(1);
    expect(leasesOn("docs/a.md.bak", placed)).toHaveLength(0);
    expect(leasesOn("any/thing", [placeLease(lease("/w", true), "/w")!])).toHaveLength(1);
  });
});

describe("leaseRemaining", () => {
  it("is coarse and ends at expiry", () => {
    const now = Date.parse("2026-12-01T00:00:00Z");
    expect(leaseRemaining("2026-12-01T00:00:42Z", now)).toBe("42s");
    expect(leaseRemaining("2026-12-01T00:05:00Z", now)).toBe("5m");
    expect(leaseRemaining("2026-12-01T02:00:00Z", now)).toBe("2h");
    expect(leaseRemaining("2026-12-01T00:00:00Z", now)).toBeUndefined();
    expect(leaseRemaining("", now)).toBeUndefined();
  });
});

describe("noteEdit", () => {
  const event = (kind: EditEvent["kind"], path: string): EditEvent => ({ kind, path, sessionId: "s", at: "" });
  it("keeps the latest conflict per path, clears it on a commit, and stays bounded", () => {
    let map = noteEdit(new Map(), event("edit.conflict", "a"));
    expect(map.has("a")).toBe(true);
    map = noteEdit(map, event("edit.committed", "a"));
    expect(map.has("a")).toBe(false);
    for (let i = 0; i < MAX_TRACKED_CONFLICTS + 5; i += 1) map = noteEdit(map, event("edit.conflict", `p${i}`));
    expect(map.size).toBe(MAX_TRACKED_CONFLICTS);
    expect(map.has("p0")).toBe(false);
    expect(map.has(`p${MAX_TRACKED_CONFLICTS + 4}`)).toBe(true);
  });
});
