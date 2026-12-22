import { useEffect, useState } from "react";

/** The current time, refreshed every `interval` ms: enough for relative times ("5 min ago") to stay true. */
export function useNow(interval: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), interval);
    return () => window.clearInterval(timer);
  }, [interval]);
  return now;
}
