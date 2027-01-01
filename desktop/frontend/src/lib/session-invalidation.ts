// A missed page invalidates mounted readers of this session, not the entire workspace.
// Callers verify the workspace generation first. These notices are never timeline rows.
const listeners = new Map<string, Set<() => void>>();

export function onSessionInvalidated(sessionId: string, refresh: () => void) {
  const group = listeners.get(sessionId) ?? new Set<() => void>();
  group.add(refresh);
  listeners.set(sessionId, group);
  return () => {
    group.delete(refresh);
    if (!group.size) listeners.delete(sessionId);
  };
}

export function invalidateSession(sessionId: string) {
  listeners.get(sessionId)?.forEach(refresh => refresh());
}
