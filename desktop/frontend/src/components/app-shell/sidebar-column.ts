import { useEffect, useLayoutEffect, useRef, useState } from "react";

// Settings has its own navigation. Revealing the thread column there must not change the
// normal workspace preference, even when a keyboard shortcut or a rail action reveals it.
export function useSidebarColumn({ docks, scope, settings, collapsed, onCollapse, drawer, onDrawer, reveal }: {
  docks: boolean;
  scope: string;
  settings: boolean;
  collapsed: boolean;
  onCollapse: (collapsed: boolean) => void;
  drawer: boolean;
  onDrawer: (open: boolean) => void;
  reveal: number;
}) {
  const [temporary, setTemporary] = useState(false);
  useLayoutEffect(() => {
    setTemporary(false);
    if (settings || docks) onDrawer(false);
  }, [settings, scope, docks]);
  const open = docks ? (settings ? temporary : !collapsed) : drawer;
  const setOpen = (next: boolean) => {
    if (!docks) onDrawer(next);
    else if (settings) setTemporary(next);
    else onCollapse(!next);
  };
  const seen = useRef(reveal);
  useEffect(() => {
    if (seen.current === reveal) return;
    seen.current = reveal;
    if (!open) setOpen(true);
  }, [reveal]);
  return { open, setOpen };
}
