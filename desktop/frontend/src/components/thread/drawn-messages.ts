import { useState } from "react";

/**
 * The last row that was there when the thread was opened: rows up to it are history and stay still, what
 * arrives after it rises in. `last` is the newest loaded row, `undefined` while none is.
 */
export function useSettledThrough(sessionId: string, last: number | undefined): number {
  const [opened, setOpened] = useState<{ id: string; through: number }>();
  if (last !== undefined && opened?.id !== sessionId) setOpened({ id: sessionId, through: last });
  return opened?.id === sessionId ? opened.through : last ?? -1;
}
