// Desktop view of Core's editing: write leases, the revisions a commit reports, and the diff of a
// committed change. Revisions are Core's; this module only projects the live edit.* events.

export type WriteLease = {
  root: string;
  target: string;
  holder: string;
  prefix: boolean;
  acquiredAt: string;
  expires: string;
};

export type WriteLeaseRequest = { root?: string; path: string; holder: string; prefix?: boolean; ttlSeconds?: number };
export type ReleaseWriteLeaseRequest = { sessionId: string; leaseId: string };

// EditSnapshot is what the host verified about editing: the live lease count Core answered. There is no
// workspace-wide "diff available" flag: Core's diff needs a revision it still holds for one path, so the
// call reports its own refusal (unknown_rev) instead of a flag the host never checked.
export type EditSnapshot = { leaseCount: number };

// One live edit.committed or edit.conflict event.
// committed: path, oldRev, newRev, actor, runId, tool, created, deleted.
// conflict:  path, rev, currentRev, actor, runId, tool, code, error, hint, holder.
export type EditEvent = {
  kind: "edit.committed" | "edit.conflict";
  sessionId: string;
  path?: string;
  oldRev?: string;
  newRev?: string;
  rev?: string;
  currentRev?: string;
  actor?: string;
  tool?: string;
  runId?: string;
  code?: string;
  error?: string;
  hint?: string;
  holder?: string;
  created?: boolean;
  deleted?: boolean;
  at: string;
};

type RawEvent = { type?: string; sessionId?: string; at?: string; data?: Record<string, unknown> };

function text(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined;
}

// editEventOf projects a runtime event into an EditEvent, or undefined for every other type.
export function editEventOf(event: RawEvent): EditEvent | undefined {
  if (event.type !== "edit.committed" && event.type !== "edit.conflict") return undefined;
  const data = event.data ?? {};
  return {
    kind: event.type,
    sessionId: event.sessionId ?? "",
    path: text(data.path),
    oldRev: text(data.oldRev),
    newRev: text(data.newRev),
    rev: text(data.rev),
    currentRev: text(data.currentRev),
    actor: text(data.actor),
    tool: text(data.tool),
    runId: text(data.runId),
    code: text(data.code),
    error: text(data.error),
    hint: text(data.hint),
    holder: text(data.holder),
    created: data.created === true,
    deleted: data.deleted === true,
    at: event.at ?? new Date().toISOString(),
  };
}