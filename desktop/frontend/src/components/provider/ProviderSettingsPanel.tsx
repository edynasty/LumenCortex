import { Dialog } from "../primitives/Dialog";
import { copy } from "../../lib/i18n/app-copy";
import type { ConfigState, ModelInfo } from "../../types";
import { ConfigWarnings } from "../config/ConfigWarnings";
import { Button } from "../primitives/Button";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DraftBar, draftBarLabels } from "../settings/DraftBar";
import { Held } from "../settings/Held";
import { ProviderCatalogList } from "./ProviderCatalogList";
import { RoleEditor } from "./RoleEditor";
import { catalogText } from "./catalog-draft";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { useProviderSettingsController } from "./useProviderSettingsController";
import "./provider-settings.css";

const NO_MODELS: readonly ModelInfo[] = [];

type Props = {
  locale: ProviderLocale;
  workspace: string;
  config: ConfigState;
  trusting: boolean;
  onTrust: () => void;
  onConfigChanged: () => void;
  onError: (message: string) => void;
};

export function ProviderSettingsPanel({
  locale,
  workspace,
  config,
  trusting,
  onTrust,
  onConfigChanged,
  onError,
}: Props) {
  const t = providerCopy[locale];
  const controller = useProviderSettingsController({
    locale,
    workspace,
    config,
    onConfigChanged,
    onError,
  });

  const {
    scope,
    setScope,
    loading,
    saving,
    advancedOpen,
    setAdvancedOpen,
    advancedText,
    setAdvancedText,
    advancedDirty,
    advancedStale,
    discardAdvanced,
    deleteTarget,
    setDeleteTarget,
    removeProvider,
    removeModel,
    saveAdvanced,
  } = controller;
  const labels = copy[locale];

  return (
    <div className="pane provider-pane">
      <div className="pane-toolbar">
        <SegmentedControl
          ariaLabel={t.title}
          value={scope}
          onChange={setScope}
          options={[
            { value: "global", label: t.global, title: t.global },
            { value: "workspace", label: t.project, title: t.project, disabled: !workspace },
          ]}
        />
        <span className="pane-hint" title={controller.path || undefined}>{scope === "global" ? t.globalHint : t.projectHint}</span>
      </div>

      <ConfigWarnings labels={labels} warnings={config.warnings} trusting={trusting} onTrust={onTrust} />

      {controller.loadFailed ? (
        <div className="provider-action-notice is-error" role="alert">
          {t.loadFailed} <Button size="sm" variant="ghost" onClick={controller.retry}>{labels.retry}</Button>
        </div>
      ) : (
        <Held ready={!loading} waiting={t.loading}>
          <ProviderCatalogList
            locale={locale}
            labels={labels}
            effectiveModel={config.model}
            known={config.models ?? NO_MODELS}
            controller={controller}
          />

          <div className="setting-card provider-advanced">
            <button
              type="button"
              className="provider-advanced-toggle"
              aria-expanded={advancedOpen}
              onClick={() => setAdvancedOpen((value) => !value)}
            >
              <span>{t.advanced} · {controller.yaml ? "YAML" : "JSON"}</span>
              {/* Folded with unsaved edits: the mark stays on the toggle. */}
              {!advancedOpen && advancedDirty && <span className="draft-mark" role="img" aria-label={labels.draftUnsaved} title={labels.draftUnsaved} />}
              <Icon name="expand" size={14} />
            </button>

            <Fold open={advancedOpen}>
              <div className="provider-advanced-body">
                {controller.advancedCatalog && (
                  <RoleEditor
                    key={scope}
                    locale={locale}
                    catalog={controller.advancedCatalog}
                    models={config.models ?? []}
                    workspace={scope === "workspace"}
                    labels={labels}
                    disabled={saving || advancedStale}
                    onChange={(next) => setAdvancedText(catalogText(next, controller.yaml))}
                  />
                )}
                <p>{t.advancedHint}</p>
                {controller.path && <p className="mono provider-path">{controller.path}</p>}
                <textarea
                  aria-label={t.advanced}
                  aria-invalid={!controller.advancedCatalog}
                  disabled={saving}
                  value={advancedText}
                  onChange={(event) => setAdvancedText(event.target.value)}
                  spellCheck={false}
                />
                <p>{t.inherited}</p>
                <DraftBar
                  labels={draftBarLabels(labels)}
                  dirty={advancedDirty}
                  saving={saving}
                  invalid={advancedStale ? t.advancedStale : !controller.advancedCatalog ? t.invalidDraft : undefined}
                  effect={labels.effectNextRun}
                  onSave={saveAdvanced}
                  onDiscard={discardAdvanced}
                  pending={controller.pendingIn === "advanced" ? controller.pending : null}
                />
              </div>
            </Fold>
          </div>
        </Held>
      )}

      <Dialog
        open={deleteTarget !== null}
        title={t.remove}
        description={deleteTarget?.kind === "provider" ? t.deleteProviderConfirm : t.deleteModelConfirm}
        closeLabel={t.close}
        onOpenChange={(open) => {
          if (!open && !saving) setDeleteTarget(null);
        }}
        footer={
          <>
            <Button variant="secondary" size="sm" disabled={saving} onClick={() => setDeleteTarget(null)}>
              {t.cancel}
            </Button>
            <Button
              variant="danger"
              size="sm"
              disabled={saving}
              onClick={() => {
                if (!deleteTarget) return;
                const target = deleteTarget;
                setDeleteTarget(null);
                if (target.kind === "provider") {
                  void removeProvider(target.providerId);
                } else {
                  void removeModel(target.providerId, target.modelId);
                }
              }}
            >
              {t.remove}
            </Button>
          </>
        }
      />
    </div>
  );
}
