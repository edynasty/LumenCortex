import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { ModelFast } from "./ModelFast";
import { ModelForm, ProviderForm } from "./ProviderForms";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { effortLabel } from "./provider-reasoning";
import { candidates } from "./catalog-draft";
import { ProviderCredentialSection } from "./ProviderCredentialSection";
import { noticeKey } from "./useProviderRuntimeActions";
import type { ProviderSettingsController } from "./useProviderSettingsController";

type Props = {
  locale: ProviderLocale;
  // The effort levels' names live in the app copy; the provider copy only names the fields.
  labels: AppCopy;
  effectiveModel: string;
  controller: ProviderSettingsController;
};

/** The provider list + the selected provider's editor, per the Demo Providers pane layout. */
export function ProviderCatalogList({ locale, labels, effectiveModel, controller }: Props) {
  const t = providerCopy[locale];
  const {
    catalog,
    saving,
    providers,
    selectedProvider,
    selectProvider,
    editingProvider,
    editingModel,
    reasoningFormats,
    reasoningEfforts,
    modelError,
    setDeleteTarget,
    providerAction,
    providerNotice,
    pending,
    pendingIn,
    startAddProvider,
    startEditProvider,
    startAddModel,
    startEditModel,
    setDefaultModel,
    testConnection,
    discoverModels,
  } = controller;

  const selected = providers.find(([providerId]) => providerId === selectedProvider) ?? providers[0];
  const [selectedProviderId, provider] = selected ?? ["", undefined];
  const notice = providerNotice[noticeKey(controller.scope, selectedProviderId)];
  const models = Object.entries(provider?.models || {}).sort(([a], [b]) => a.localeCompare(b));
  // A provider or model removed elsewhere while its form held unsaved edits keeps its form, shown as
  // a new entry, so the edits stay reachable.
  const orphanProvider = editingProvider !== null && editingProvider !== "new" && !catalog.providers[editingProvider];
  const orphanModel = Boolean(editingModel?.modelId) && !provider?.models?.[editingModel?.modelId ?? ""];
  const missingModelProvider = editingModel && !catalog.providers[editingModel.providerId];

  const providerForm = (
    <ProviderForm
      // The form keeps refused key text of its own; another provider starts without it.
      key={editingProvider ?? ""}
      t={t}
      labels={labels}
      draft={controller.providerDraft}
      onChange={controller.setProviderDraft}
      dirty={controller.providerDirty}
      saving={saving}
      problem={controller.providerProblem}
      pending={pendingIn === "provider" ? pending : null}
      onSave={controller.commitProvider}
      onCancel={controller.closeProvider}
      reveal={controller.reveal?.form === "provider" ? controller.reveal.seq : 0}
    />
  );
  const localPrimary = candidates(catalog.roles?.default, catalog)[0]?.model ?? catalog.model;
  const modelForm = (
    <ModelForm
      t={t}
      pkg={controller.packageFor(editingModel?.providerId ?? selectedProviderId)}
      labels={labels}
      formats={reasoningFormats}
      efforts={reasoningEfforts}
      error={modelError}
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

  return (
    <div className="provider-layout">
      <ul className="provider-list">
        {providers.map(([providerId, entry]) => (
          <li key={providerId}>
            <button
              type="button"
              className={`provider-row ${selectedProviderId === providerId && editingProvider !== "new" && !orphanProvider ? "is-selected" : ""}`}
              onClick={() => selectProvider(providerId)}
            >
              <span className="provider-row-name">{entry.name || providerId}</span>
              <span className="provider-row-sub mono">
                {providerId} · {Object.keys(entry.models || {}).length} {t.models}
              </span>
            </button>
          </li>
        ))}
        <li>
          <button
            type="button"
            className={`provider-row is-add ${editingProvider === "new" || orphanProvider ? "is-selected" : ""}`}
            onClick={() => startAddProvider()}
          >
            <Icon name="create" size={14} />
            {t.addProvider}
          </button>
        </li>
      </ul>

      <div className="provider-editor">
        {missingModelProvider ? (
          modelForm
        ) : editingProvider === "new" || orphanProvider ? (
          providerForm
        ) : !provider ? (
          <div className="provider-empty">
            <Icon name="model" size={22} />
            <strong>{t.noProviders}</strong>
            <p>{t.noProvidersBody}</p>
            <Button variant="secondary" size="sm" icon={<Icon name="create" size={14} />} onClick={() => startAddProvider()}>
              {t.addProvider}
            </Button>
          </div>
        ) : (
          <>
            <div className="provider-editor-head">
              <div className="provider-editor-id">
                <strong>{provider.name || selectedProviderId}</strong>
                <span className="mono">
                  {selectedProviderId} · {provider.settings?.baseURL || t.protocols[controller.packageFor(selectedProviderId)]}
                </span>
              </div>
              <div className="provider-editor-actions">
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t.testConnection}
                  title={t.testConnection}
                  disabled={providerAction !== null}
                  onClick={() => void testConnection(selectedProviderId)}
                >
                  <Icon name="retry" size={13} />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t.discoverModels}
                  title={t.discoverModels}
                  disabled={providerAction !== null}
                  onClick={() => void discoverModels(selectedProviderId)}
                >
                  <Icon name="search" size={13} />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t.edit}
                  title={t.edit}
                  onClick={() => startEditProvider(selectedProviderId)}
                >
                  <Icon name="edit" size={13} />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="is-danger"
                  aria-label={t.remove}
                  title={t.remove}
                  onClick={() => setDeleteTarget({ kind: "provider", providerId: selectedProviderId })}
                >
                  <Icon name="delete" size={13} />
                </Button>
              </div>
            </div>

            {notice && (
              <div className={`provider-action-notice${notice.ok ? "" : " is-error"}`} role="status">{notice.text}</div>
            )}

            {/* API key management (env reference + direct input): view mode only — the form's env-name field
                covers the create/edit flow, and the section writes the file itself. Two controls at once
                would also let a draft opened before the section's save write its stale env name back over
                the reference the section just stored (S2R-IR-F02). */}
            {editingProvider !== selectedProviderId && (
              <ProviderCredentialSection
                locale={locale}
                scope={controller.scope}
                providerId={selectedProviderId}
                testing={providerAction === "test:" + selectedProviderId}
                onTestConnection={(draftApiKey) => void testConnection(selectedProviderId, draftApiKey)}
                onCatalogChanged={() => void controller.reloadCatalog()}
              />
            )}

            {editingProvider === selectedProviderId ? (
              providerForm
            ) : (
              <>
                <h5 className="subhead">{t.models}</h5>
                {models.length > 0 && (controller.advancedDirty || controller.modelDirty) && (
                  <small className="field-help">{t.fastDraft}</small>
                )}
                <ul className="provider-model-list">
                  {models.map(([modelId, model]) => {
                    const ref = `${selectedProviderId}/${modelId}`;
                    const localDefault = localPrimary === ref;
                    const effectiveDefault = effectiveModel === ref;
                    const fast = controller.modelFast(selectedProviderId, modelId);
                    const editing =
                      editingModel?.providerId === selectedProviderId && editingModel.modelId === modelId;
                    return (
                      <li className="provider-model-row" key={modelId}>
                        {editing ? (
                          modelForm
                        ) : (
                          <>
                            <div className="provider-model-row-head">
                              <span className="provider-model-row-name" title={model.name || modelId}>{model.name || modelId}</span>
                              {localDefault ? (
                                <span className="tag">{t.default}</span>
                              ) : (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  title={t.setDefault}
                                  aria-label={t.setDefault}
                                  onClick={() => void setDefaultModel(selectedProviderId, modelId)}
                                >
                                  {t.setDefault}
                                </Button>
                              )}
                              {effectiveDefault && !localDefault && (
                                <span className="badge tone-accent">{t.effectiveDefault}</span>
                              )}
                              <Button
                                variant="ghost"
                                size="sm"
                                className="is-row-end is-danger"
                                aria-label={t.edit}
                                title={t.edit}
                                onClick={() => startEditModel(selectedProviderId, modelId)}
                              >
                                <Icon name="edit" size={13} />
                              </Button>
                              <Button
                                variant="ghost"
                                size="sm"
                                className="is-row-end is-danger"
                                aria-label={t.remove}
                                title={t.remove}
                                onClick={() => setDeleteTarget({ kind: "model", providerId: selectedProviderId, modelId })}
                              >
                                <Icon name="delete" size={13} />
                              </Button>
                            </div>
                            <div className="provider-model-policy">
                              <code className="mono provider-model-row-ref" title={ref}>{ref}</code>
                              <ModelFast locale={locale} state={fast} />
                            </div>
                            {fast?.blocked && fast.blocked !== t.fastDraft && <small className="field-help">{fast.blocked}</small>}
                            <dl className="provider-model-row-meta">
                              <div>
                                <dt>{t.upstreamModelId}</dt>
                                <dd className="mono" title={model.modelID || modelId}>{model.modelID || modelId}</dd>
                              </div>
                              {model.limit?.context ? (
                                <div>
                                  <dt>{t.context}</dt>
                                  <dd>{Math.round(model.limit.context / 1024)}K</dd>
                                </div>
                              ) : null}
                              {model.limit?.output ? (
                                <div>
                                  <dt>{t.output}</dt>
                                  <dd>{Math.round(model.limit.output / 1024)}K</dd>
                                </div>
                              ) : null}
                              <div>
                                <dt>{t.reasoningFormat}</dt>
                                <dd>
                                  {model.reasoning?.format || t.reasoningFormatDefault}
                                  {model.reasoning?.efforts?.length
                                    ? " · " + model.reasoning.efforts.map((level) => effortLabel(level, labels)).join(" / ")
                                    : ""}
                                </dd>
                              </div>
                            </dl>
                          </>
                        )}
                      </li>
                    );
                  })}
                </ul>

                {!models.length && !editingModel && <p className="provider-no-models">{t.noModels}</p>}

                {editingModel?.providerId === selectedProviderId && (!editingModel.modelId || orphanModel) && modelForm}

                <button className="provider-add-model" type="button" onClick={() => startAddModel(selectedProviderId)}>
                  <Icon name="create" size={13} />
                  {t.addModel}
                </button>
              </>
            )}
          </>
        )}
      </div>
    </div>
  );
}
