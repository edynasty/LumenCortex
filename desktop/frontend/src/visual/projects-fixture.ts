/*
 * The projects the sidebar lists beside the open one (FIXTURE DATA): one with a run at work and one that
 * ended unseen, one that waits for the user and has more threads than are shown, and the conversations
 * that belong to no project.
 */
import type { Message, ProjectState, Session } from "../types";

export const noProjectDir = "/Users/demo/Library/Application Support/LumenCortex/conversations";

const at = (minutes: number) => new Date(Date.parse("2026-09-22T01:00:00Z") + minutes * 60_000).toISOString();

function thread(id: string, title: string, minutes: number, more: Partial<Session> = {}): Session {
  return { id, title, goal: title, createdAt: at(minutes - 6), updatedAt: at(minutes), status: "completed", modelRef: "openai/gpt-5.6", ...more };
}

type Fixture = { sessions: Session[]; doing?: ProjectState["doing"]; unseen?: string[] };

export const otherProjects: Record<string, Fixture> = {
  "/Users/demo/Projects/runtime": {
    sessions: [
      thread("rt-indexer", "Retire the old indexer", 44, { status: "running" }),
      thread("rt-evict", "Cache eviction benchmarks", 38, { final: "Eviction is 3.1× faster at 10k entries." }),
      thread("rt-lease", "Document lease expiry", -1500),
    ],
    doing: { "rt-indexer": { tool: "shell", target: "go test ./indexer/..." } },
    unseen: ["rt-evict"],
  },
  "/Users/demo/Projects/payments-api": {
    sessions: [
      thread("pay-refund", "Idempotency keys for refunds", 41, { status: "waiting_gate" }),
      thread("pay-webhook", "Webhook retry schedule", -190),
      thread("pay-ledger", "Ledger rounding audit", -1300),
      thread("pay-3ds", "3DS challenge fallback", -2900),
      thread("pay-fx", "FX rate cache warm-up", -4400),
      thread("pay-stripe", "Stripe API version bump", -7300),
      thread("pay-dispute", "Dispute evidence upload", -10200),
      thread("pay-sandbox", "Sandbox seed data", -14600),
    ],
  },
  [noProjectDir]: {
    sessions: [
      thread("np-duckdb", "Compare SQLite and DuckDB for logs", -70),
      thread("np-note", "Draft the release note", -2800),
    ],
  },
};

export function otherTranscript(row: Session): Message[] {
  return [
    { sessionId: row.id, seq: 0, role: "user", json: { content: row.goal } },
    { sessionId: row.id, seq: 1, role: "assistant", json: { content: row.final ?? "Done. The change is small and its tests pass." } },
  ];
}
