import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import { inspectedCheckout } from "../../lib/checkout-identity";
import type { Session, SessionRuntime } from "../../types";

type ResolvedRuntime = SessionRuntime & { checkoutIdentity?: string };

/** A worktree's display metadata and its opaque identity, read from the Host. */
export function useResolvedRuntime(session: Session | undefined): ResolvedRuntime | undefined {
  const id = session?.runtime?.kind === "worktree" ? session.id : "";
  const branch = session?.runtime?.branch ?? "";
  const [resolved, setResolved] = useState<{ key: string; runtime: ResolvedRuntime } | null>(null);
  const key = id ? `${id}\n${branch}` : "";
  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    void (async () => {
      try {
        const runtime = await bridge.sessionRuntime(id);
        if (cancelled) return;
        setResolved({ key, runtime });
        if (runtime.kind !== "worktree" || runtime.provisioning) return;
        const inspection = await bridge.inspectSessionWorktree(id);
        const checkout = await inspectedCheckout(inspection);
        if (!cancelled && checkout.role === "owner" && checkout.branch === runtime.branch) {
          setResolved({ key, runtime: { ...runtime, checkoutIdentity: checkout.checkoutIdentity } });
        }
      } catch {
        // A refused inspection never supplies an identity; keep any authorized runtime metadata.
      }
    })();
    return () => { cancelled = true; };
  }, [id, key]);
  return key && resolved?.key === key ? resolved.runtime : undefined;
}
