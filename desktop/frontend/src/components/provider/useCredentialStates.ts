import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { CredentialStatus, ProviderCatalog, ProviderCatalogScope } from "../../types";

/**
 * Whether each listed provider has a key, for the list's state at a glance. Read again with every new
 * catalog, since saving or removing a key rereads it. A provider whose state cannot be read has none here:
 * its open card says so (ProviderCredentialSection).
 */
export function useCredentialStates(scope: ProviderCatalogScope, catalog: ProviderCatalog): ReadonlyMap<string, CredentialStatus> {
  const [states, setStates] = useState<{ scope: ProviderCatalogScope; byId: ReadonlyMap<string, CredentialStatus> }>();
  useEffect(() => {
    let cancelled = false;
    const ids = Object.keys(catalog.providers);
    void Promise.allSettled(ids.map((id) => bridge.providerCredentialStatus(scope, id))).then((results) => {
      if (cancelled) return;
      const byId = new Map<string, CredentialStatus>();
      results.forEach((result, index) => { if (result.status === "fulfilled") byId.set(ids[index], result.value); });
      setStates({ scope, byId });
    });
    return () => { cancelled = true; };
  }, [scope, catalog]);
  return states?.scope === scope ? states.byId : NONE;
}

const NONE: ReadonlyMap<string, CredentialStatus> = new Map();
