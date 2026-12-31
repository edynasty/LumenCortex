import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { CredentialStatus, ModelInfo, ProviderDefinition } from "../../types";
import { ProviderMark } from "../brand/ServiceMark";
import { Button } from "../primitives/Button";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { ExpandList, ExpandRow } from "../settings/ExpandRow";
import { SettingSection } from "../settings/SettingRow";
import { candidates } from "./catalog-draft";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { ProviderCredentialSection } from "./ProviderCredentialSection";
import { ModelForm, ProviderForm } from "./ProviderForms";
import { ProviderModelRow } from "./ProviderModelRow";
import { ProviderPresets } from "./ProviderPresets";
import { useCredentialStates } from "./useCredentialStates";
import { noticeKey, type ProviderNotice } from "./useProviderRuntimeActions";
import type { ProviderSettingsController } from "./useProviderSettingsController";

type Props = {
  locale: ProviderLocale;
  // The effort levels' names live in the app copy; the provider copy only names the fields.
  labels: AppCopy;
  effectiveModel: string;
  /** The models Core offers, for what the file does not say about them. */
  known: readonly ModelInfo[];
  controller: ProviderSettingsController;
};

function hostOf(address?: string): string {
  if (!address) return "";
  try {
    return new URL(address).host;
  } catch {
    return address;
  }
}

const LOCAL_HOST = /^(localhost|127\.|0\.0\.0\.0|\[::1\])/;

/** Only flag missing keys when the provider cannot inherit one. A test result takes precedence. */
function providerState(t: (typeof providerCopy)[ProviderLocale], notice: ProviderNotice | undefined, key: CredentialStatus | undefined, host: string, global: boolean) {
  if (notice) return notice.ok ? { tone: "is-ok", text: t.stateConnected } : { tone: "is-bad", text: t.stateFailed };
  if (!key || key.set) return undefined;
  if (key.source === "none" && (!global || LOCAL_HOST.test(host))) return undefined;
  return { tone: "is-warn", text: t.stateNoKey };
}

/** The providers of one file, each a row that opens to its key and its models. One is open at a time. */
export function ProviderCatalogList({ locale, labels, effectiveModel, known, controller }: Props) {
  const t = providerCopy[locale];
  const { catalog, scope, providers, editingProvider, editingModel, pending, pendingIn, saving, providerAction } = controller;
  const [folded, setFolded] = useState(false);
  const [menu, setMenu] = useState<{ providerId: string; at: { x: number; y: number; endX?: number; endY?: number } } | null>(null);
  const keys = useCredentialStates(scope, catalog);
  const infos = new Map(known.map((model) => [model.ref, model]));

  // A provider or model removed elsewhere while its form held unsaved edits keeps its form, shown as
  // a new entry, so the edits stay reachable.
  const orphanProvider = editingProvider !== null && editingProvider !== "new" && !catalog.providers[editingProvider];
  const missingModelProvider = editingModel !== null && !catalog.providers[editingModel.providerId];
  const adding = editingProvider === "new" || orphanProvider;
  // A single provider stands open: there is nothing to choose from.
  const selected = controller.selectedProvider ?? (providers.length === 1 ? providers[0][0] : null);
  // A question about unsaved edits is asked in their own form, so its row opens for it.
  const openId = folded && !pending ? null : selected;
  const localPrimary = candidates(catalog.roles?.default, catalog)[0]?.model ?? catalog.model;
  const rolesOf = (ref: string) => Object.entries(catalog.roles ?? {})
    .filter(([role, chain]) => role !== "default" && candidates(chain, catalog).some((item) => item.model === ref))
    .map(([role]) => role);

  // Whatever opens a form opens the row it stands in.
  const inOpenRow = (run: () => void) => () => {
    setFolded(false);
    run();
  };

  const providerForm = (
    <ProviderForm
      // The form keeps refused key text of its own; another provider starts without it.
      key={editingProvider ?? ""}
      t={t}
      labels={labels}
      draft={controller.providerDraft}
      onChange={controller.setProviderDraft}
      brief={editingProvider === "new"}
      dirty={controller.providerDirty}
      saving={saving}
      problem={controller.providerProblem}
      pending={pendingIn === "provider" ? pending : null}
      onSave={controller.commitProvider}
      onCancel={controller.closeProvider}
      reveal={controller.reveal?.form === "provider" ? controller.reveal.seq : 0}
    />
  );
  const modelForm = (
    <ModelForm
      t={t}
      pkg={controller.packageFor(editingModel?.providerId ?? "")}
      labels={labels}
      formats={controller.reasoningFormats}
      efforts={controller.reasoningEfforts}
      error={controller.modelError}
      draft={controller.modelDraft}
      onChange={controller.setModelDraft}
      dirty={controller.modelDirty}
      saving={saving}
      problem={controller.modelProblem}
      pending={pendingIn === "model" ? pending : null}
      onSave={controller.commitModel}
      onCancel={controller.closeModel}
      reveal={controller.reveal?.form === "model" ? controller.reveal.seq : 0}
    />
  );

  const actions = (providerId: string): Extract<ContextMenuItem, { id: string }>[] => [
    { id: "test", label: t.testConnection, icon: "retry", disabled: providerAction !== null, run: () => void controller.testConnection(providerId) },
    { id: "discover", label: t.discoverModels, icon: "search", disabled: providerAction !== null, run: () => void controller.discoverModels(providerId) },
    { id: "edit", label: t.edit, icon: "edit", run: inOpenRow(() => controller.startEditProvider(providerId)) },
    { id: "remove", label: t.remove, icon: "delete", danger: true, run: () => controller.setDeleteTarget({ kind: "provider", providerId }) },
  ];

  function row(providerId: string, provider: ProviderDefinition) {
    const open = openId === providerId;
    const models = Object.entries(provider.models || {}).sort(([a], [b]) => a.localeCompare(b));
    const host = hostOf(provider.settings?.endpoint || provider.settings?.baseURL);
    const notice = controller.providerNotice[noticeKey(scope, providerId)];
    const busy = providerAction?.endsWith(`:${providerId}`);
    const state = providerState(t, notice, keys.get(providerId), host, scope === "global");
    const holdsDraft = (editingProvider === providerId && controller.providerDirty) || (editingModel?.providerId === providerId && controller.modelDirty);
    const editingHere = editingModel?.providerId === providerId;
    const orphanModel = Boolean(editingHere && editingModel?.modelId && !provider.models?.[editingModel.modelId]);
    return (
      <ExpandRow
        key={providerId}
        open={open}
        onToggle={() => {
          setFolded(open);
          if (!open) controller.selectProvider(providerId);
        }}
        tile={<ProviderMark provider={providerId} name={provider.name} host={host} size={19} fallback={(provider.name || providerId)[0].toUpperCase()} />}
        title={provider.name || providerId}
        badges={providerId === localPrimary?.split("/", 1)[0] && <span className="tag">{t.default}</span>}
        meta={[t.protocols[controller.packageFor(providerId)], models.length === 1 ? t.modelCountOne : fill(t.modelCount, { count: models.length }), host].filter(Boolean).join(" · ")}
        state={busy
          ? <span className="setting-state"><LumenIndicator size={12} tone="neutral" />{providerAction?.startsWith("test") ? t.testing : t.discovering}</span>
          // Open, the result of the last test or lookup stands in full in the body.
          : state && !(open && notice) && <span className={`setting-state ${state.tone}`}>{state.text}</span>}
        unsaved={holdsDraft ? labels.draftUnsaved : undefined}
        onContextMenu={(event) => {
          event.preventDefault();
          setMenu({ providerId, at: { x: event.clientX, y: event.clientY } });
        }}
        actions={open
          ? actions(providerId).map((item) => (
              <IconButton key={item.id} size="sm" className={item.danger ? "is-danger" : ""} icon={<Icon name={item.icon!} size={14} />} label={item.label} disabled={item.disabled} onClick={item.run} />
            ))
          : (
              <span className="reveal-actions">
                <IconButton size="sm" icon={<Icon name="more" size={14} />} label={fill(t.actionsOf, { name: provider.name || providerId })}
                  aria-haspopup="menu" aria-expanded={menu?.providerId === providerId}
                  onClick={(event) => {
                    const box = event.currentTarget.getBoundingClientRect();
                    setMenu({ providerId, at: { x: box.left, y: box.bottom + 4, endX: box.right, endY: box.top - 4 } });
                  }} />
              </span>
            )}
      >
        {notice && <div className={`provider-action-notice${notice.ok ? "" : " is-error"}`} role="status">{notice.text}</div>}
        {editingProvider === providerId ? providerForm : (
          <>
            {/* API key management (env reference + direct input): view mode only — the form's env-name field
                covers the create/edit flow, and the section writes the file itself. Two controls at once
                would also let a draft opened before the section's save write its stale env name back over
                the reference the section just stored (S2R-IR-F02). */}
            <ProviderCredentialSection
              locale={locale}
              scope={scope}
              providerId={providerId}
              testing={providerAction === "test:" + providerId}
              onTestConnection={(draftApiKey) => void controller.testConnection(providerId, draftApiKey)}
              onCatalogChanged={() => void controller.reloadCatalog()}
            />
            <section className="provider-models" aria-label={t.modelsTitle}>
              <header>
                <h5 className="subhead">{t.modelsTitle}</h5>
                <Button size="sm" variant="ghost" icon={<Icon name="plus" size={13} />} onClick={() => controller.startAddModel(providerId)}>{t.addModel}</Button>
              </header>
              {models.length > 0 && (controller.advancedDirty || controller.modelDirty) && <small className="field-help">{t.fastDraft}</small>}
              {models.length > 0 && (
                <ul className="provider-model-list">
                  {models.map(([modelId, model]) => {
                    const ref = `${providerId}/${modelId}`;
                    return editingHere && editingModel?.modelId === modelId ? <li key={modelId}>{modelForm}</li> : (
                      <ProviderModelRow
                        key={modelId}
                        locale={locale}
                        labels={labels}
                        modelRef={ref}
                        modelId={modelId}
                        model={model}
                        info={infos.get(ref)}
                        isDefault={localPrimary === ref}
                        isEffectiveDefault={effectiveModel === ref}
                        roles={rolesOf(ref)}
                        fast={controller.modelFast(providerId, modelId)}
                        onSetDefault={() => void controller.setDefaultModel(providerId, modelId)}
                        onEdit={() => controller.startEditModel(providerId, modelId)}
                        onRemove={() => controller.setDeleteTarget({ kind: "model", providerId, modelId })}
                      />
                    );
                  })}
                </ul>
              )}
              {!models.length && !editingModel && <p className="provider-no-models">{t.noModels}</p>}
              {editingHere && (!editingModel?.modelId || orphanModel) && modelForm}
            </section>
          </>
        )}
      </ExpandRow>
    );
  }

  return (
    <>
      {missingModelProvider && <SettingSection title={t.addModel}>{modelForm}</SettingSection>}
      {adding && (
        <SettingSection title={t.addProvider}>
          <div className="provider-new">
            <ProviderPresets locale={locale} selected={controller.providerDraft.id} disabled={saving} onPick={controller.startAddProvider} />
            {providerForm}
          </div>
        </SettingSection>
      )}
      {providers.length > 0 ? (
        <SettingSection
          title={t.providers}
          count={providers.length}
          actions={!adding && <Button size="sm" variant="ghost" icon={<Icon name="plus" size={13} />} onClick={() => controller.startAddProvider()}>{t.addProvider}</Button>}
        >
          <ExpandList label={t.providers}>{providers.map(([providerId, provider]) => row(providerId, provider))}</ExpandList>
        </SettingSection>
      ) : !adding && !missingModelProvider && (
        <SettingSection>
          <div className="provider-empty">
            {scope === "global" && <strong>{t.noProviders}</strong>}
            <p>{scope === "global" ? t.noProvidersBody : t.emptyProjectScope}</p>
            <ProviderPresets locale={locale} disabled={saving} onPick={controller.startAddProvider} />
          </div>
        </SettingSection>
      )}
      <ContextMenu
        open={menu !== null}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={menu ? fill(t.actionsOf, { name: catalog.providers[menu.providerId]?.name || menu.providerId }) : ""}
        items={menu ? actions(menu.providerId) : []}
        onClose={() => setMenu(null)}
      />
    </>
  );
}
