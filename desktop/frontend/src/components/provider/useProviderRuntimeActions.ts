import { useState } from "react";
import { bridge } from "../../lib/bridge";
import { fill } from "../../lib/i18n/fill";
import type { ProviderCatalog, ProviderCatalogScope, ProviderProbeFailure } from "../../types";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { cloneCatalog, modelKeyFromUpstream } from "./provider-settings-model";

export type ProviderNotice = { ok: boolean; text: string };

/** The same provider id may be another address in the other scope, so each scope keeps its own answer. */
export const noticeKey = (scope: ProviderCatalogScope, providerId: string) => `${scope}:${providerId}`;

const failureCopy = {
  credential_missing: "probeCredentialMissing",
  unauthorized: "probeUnauthorized",
  upstream_status: "probeUpstreamStatus",
  timeout: "probeTimeout",
  unreachable: "probeUnreachable",
  invalid_response: "probeInvalidResponse",
} as const satisfies Record<ProviderProbeFailure["reason"], keyof (typeof providerCopy)["en"]>;

type Options = {
  scope: ProviderCatalogScope;
  catalog: ProviderCatalog;
  locale: ProviderLocale;
  onError: (message: string) => void;
  onSaveCatalog: (catalog: ProviderCatalog) => Promise<boolean>;
  onExpandedProvider: (providerId: string) => void;
};

export function useProviderRuntimeActions({
  scope,
  catalog,
  locale,
  onError,
  onSaveCatalog,
  onExpandedProvider,
}: Options) {
  const [providerAction, setProviderAction] = useState<string | null>(null);
  const [providerNotice, setProviderNotice] = useState<Record<string, ProviderNotice | undefined>>({});
  const t = providerCopy[locale];

  function begin(action: "test" | "discover", providerId: string) {
    setProviderAction(`${action}:${providerId}`);
    // The last answer may be about another key or address.
    setProviderNotice((current) => ({ ...current, [noticeKey(scope, providerId)]: undefined }));
  }

  function notify(providerId: string, ok: boolean, text: string) {
    setProviderNotice((current) => ({ ...current, [noticeKey(scope, providerId)]: { ok, text } }));
  }

  function reportError(providerId: string, err: unknown) {
    const message = String(err);
    if (message.includes("WORKSPACE_UNTRUSTED")) notify(providerId, false, t.probeUntrusted);
    else onError(message);
  }

  function notifyFailure(providerId: string, failure: ProviderProbeFailure | undefined) {
    const template = t[(failure && failureCopy[failure.reason]) ?? "probeUnreachable"];
    notify(providerId, false, fill(template, { status: failure?.httpStatus }));
  }

  /** draftApiKey is a key typed but not saved; "" tests the saved credential. */
  async function testConnection(providerId: string, draftApiKey = "") {
    begin("test", providerId);
    try {
      const result = await bridge.testProviderConnection(scope, providerId, draftApiKey);
      if (result.ok) notify(providerId, true, fill(t.connectionOk, { count: result.modelCount }));
      else notifyFailure(providerId, result.failure);
    } catch (err) {
      reportError(providerId, err);
    } finally {
      setProviderAction(null);
    }
  }

  async function discoverModels(providerId: string) {
    begin("discover", providerId);
    try {
      const discovered = await bridge.discoverProviderModels(scope, providerId);
      if (discovered.failure) {
        notifyFailure(providerId, discovered.failure);
        return;
      }
      if (discovered.models.length === 0) {
        notify(providerId, true, t.discoveredNone);
        return;
      }
      const next = cloneCatalog(catalog);
      const provider = next.providers[providerId];
      if (!provider) return;
      provider.models ||= {};
      for (const id of discovered.models) {
        const key = modelKeyFromUpstream(id, provider.models);
        provider.models[key] ||= { name: id, modelID: id };
      }
      if (!(await onSaveCatalog(next))) return;
      onExpandedProvider(providerId);
      notify(providerId, true, fill(discovered.truncated ? t.discoveredTruncated : t.discoveredModels, { count: discovered.models.length }));
    } catch (err) {
      reportError(providerId, err);
    } finally {
      setProviderAction(null);
    }
  }

  return {
    providerAction,
    providerNotice,
    testConnection,
    discoverModels,
  };
}
