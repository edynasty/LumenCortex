import { useEffect, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ProviderPackage, ReasoningEffortChoices } from "../../types";
import { ServiceTierField } from "./ServiceTierField";
import { cacheChoices, tierChoices } from "./catalog-draft";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import { DraftBar, draftBarLabels } from "../settings/DraftBar";
import type { PendingSwitch } from "../settings/draft-store";
import type { ProviderLocale } from "./provider-copy";
import { providerCopy } from "./provider-copy";
import {
  ADAPTIVE_FORMAT, effortDisabled, effortLabel, formatLabel, withEffort, withReasoningFormat,
} from "./provider-reasoning";
import { envNameValid, type ModelDraft, type ProviderDraft } from "./provider-settings-model";

/** What both forms' save bars take: the draft's state, its actions and a pending switch. */
type BarProps = {
  // The bar's labels and the effect note come from the app copy.
  labels: AppCopy;
  dirty: boolean;
  saving: boolean;
  /** Why the draft cannot be saved. */
  problem?: string;
  pending: PendingSwitch | null;
  onSave: () => Promise<boolean>;
  /** Discards the draft and closes the form. */
  onCancel: () => void;
  /** Grows each time the user opens this form (Edit, Add); 0 while it is only shown again. */
  reveal: number;
};

/**
 * A form the user opens is brought into view with its first field focused: it may open below the fold,
 * where its save bar, stuck to the scroll area's bottom, would cover its first row. A form shown again
 * on a remount (its draft restored) stays where it is and leaves the focus alone.
 */
function useReveal(reveal: number) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const form = ref.current;
    if (!reveal || !form) return;
    form.scrollIntoView?.({ block: "nearest" });
    form.querySelector<HTMLElement>("input:not(:disabled), textarea:not(:disabled)")?.focus({ preventScroll: true });
  }, [reveal]);
  return ref;
}

function PromptCacheField({ t, labels, pkg, value, disabled, onChange }: {
  t: (typeof providerCopy)[ProviderLocale];
  labels: AppCopy;
  pkg: ProviderPackage;
  value?: string;
  disabled: boolean;
  onChange: (value: string | undefined) => void;
}) {
  return (
    <div className="field provider-cache-field">
      <span className="field-label">{t.promptCache}</span>
      <DesktopSelect
        ariaLabel={t.promptCache}
        value={value ?? ""}
        placeholder={value || labels.serviceTierInherit}
        options={cacheChoices(pkg).map((policy) => ({
          value: policy,
          label: !policy ? labels.serviceTierInherit : policy === "off" ? t.cacheOff : policy,
        }))}
        disabled={disabled}
        onChange={(policy) => onChange(policy || undefined)}
      />
    </div>
  );
}

export function ProviderForm({
  t,
  draft,
  onChange,
  brief,
  labels,
  dirty,
  saving,
  problem,
  pending,
  onSave,
  onCancel,
  reveal,
}: BarProps & {
  t: (typeof providerCopy)[ProviderLocale];
  draft: ProviderDraft;
  onChange: (draft: ProviderDraft) => void;
  /** A new provider: what it needs to work, with the rest behind one button. */
  brief: boolean;
}) {
  const formRef = useReveal(reveal);
  const protocol = {
    "openai-compatible": {
      hint: t.protocolHintOpenai, baseURL: "https://api.deepseek.com/v1",
      endpoint: "https://example.com/v1/chat/completions", endpointHint: "",
    },
    "openai-responses": {
      hint: t.protocolHintResponses, baseURL: "https://api.openai.com/v1",
      endpoint: "https://api.openai.com/v1/responses", endpointHint: t.endpointDefaultResponses,
    },
    "anthropic-messages": {
      hint: t.protocolHintAnthropic, baseURL: t.anthropicBasePlaceholder,
      endpoint: t.anthropicEndpointPlaceholder, endpointHint: t.endpointDefaultAnthropic,
    },
  }[draft.package];
  // Text that is not an env name (a pasted key, most likely) stays in this field: the draft outlives
  // the form, so it keeps the last valid name and no key ever reaches it (DESIGN §7.3). It is refused.
  const [rawKey, setRawKey] = useState<string | null>(null);
  const envInvalid = rawKey !== null;
  const [more, setMore] = useState(!brief || Boolean(draft.endpoint || draft.serviceTier || draft.promptCache));
  return (
    <div ref={formRef} className="provider-form">
      <div className="form-grid">
        <label className="field">
          <span className="field-label">{t.providerId}</span>
          <input className="input" value={draft.id} onChange={(event) => onChange({ ...draft, id: event.target.value })} placeholder="deepseek" />
        </label>
        <label className="field">
          <span className="field-label">{t.providerName}</span>
          <input className="input" value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value })} placeholder="DeepSeek" />
        </label>
        <div className="field span-2">
          <span className="field-label">{t.package}</span>
          <SegmentedControl
            ariaLabel={t.package}
            size="sm"
            value={draft.package}
            onChange={(value) => onChange({
              ...draft, package: value,
              serviceTier: tierChoices(value).includes(draft.serviceTier ?? "") ? draft.serviceTier : undefined,
            })}
            options={(Object.keys(t.protocols) as ProviderDraft["package"][]).map((value) => ({
              value, label: t.protocols[value], title: t.protocols[value],
            }))}
          />
          <span className="field-help">{protocol.hint}</span>
        </div>
        <label className="field span-2">
          <span className="field-label">{t.baseUrl}</span>
          <input className="input mono" value={draft.baseURL} onChange={(event) => onChange({ ...draft, baseURL: event.target.value })} placeholder={protocol.baseURL} />
        </label>
        <label className="field span-2">
          <span className="field-label">{t.apiKey}</span>
          <input
            className={`input mono${envInvalid ? " is-invalid" : ""}`}
            value={rawKey ?? draft.apiKey}
            onChange={(event) => {
              const text = event.target.value;
              if (!envNameValid(text)) {
                setRawKey(text);
                return;
              }
              setRawKey(null);
              onChange({ ...draft, apiKey: text });
            }}
            placeholder={t.apiKeyPlaceholder}
            autoComplete="off"
            aria-invalid={envInvalid || undefined}
          />
          {envInvalid ? (
            <span className="field-help is-error" role="alert">{t.invalidEnvName}</span>
          ) : (
            <span className="field-help">{t.envHint}</span>
          )}
        </label>
      </div>
      {brief && (
        <button type="button" className="fold-toggle" aria-expanded={more} onClick={() => setMore((value) => !value)}>
          <Icon name="expand" size={13} />{t.moreOptions}
        </button>
      )}
      <Fold open={more}>
        <div className="form-grid">
          <label className="field span-2">
            <span className="field-label">{t.endpoint}</span>
            <input className="input mono" value={draft.endpoint} onChange={(event) => onChange({ ...draft, endpoint: event.target.value })} placeholder={protocol.endpoint} />
            {protocol.endpointHint && <span className="field-help">{protocol.endpointHint}</span>}
          </label>
          <ServiceTierField labels={labels} pkg={draft.package} value={draft.serviceTier} disabled={saving}
            onChange={(serviceTier) => onChange({ ...draft, serviceTier })} />
          <PromptCacheField t={t} labels={labels} pkg={draft.package} value={draft.promptCache} disabled={saving}
            onChange={(promptCache) => onChange({ ...draft, promptCache })} />
        </div>
      </Fold>
      <DraftBar
        labels={draftBarLabels(labels)}
        dirty={dirty}
        saving={saving}
        // The typed text is not in the draft, so saving now would keep the old name. The field says
        // why; the bar only points at it, so the sentence is neither shown nor announced twice.
        invalid={envInvalid ? t.invalidEnvNameFix : problem}
        effect={labels.effectNextRun}
        closes
        onSave={onSave}
        onDiscard={onCancel}
        pending={pending}
      />
    </div>
  );
}

export function ModelForm({
  t,
  labels,
  pkg,
  formats,
  efforts,
  error,
  draft,
  onChange,
  dirty,
  saving,
  problem,
  pending,
  onSave,
  onCancel,
  reveal,
}: BarProps & {
  t: (typeof providerCopy)[ProviderLocale];
  // Core's values for this provider's package: the format choices and the level list. Never a
  // hard-coded list here. The effort levels' names come from the app copy, so a level is never
  // spelled twice.
  pkg: ProviderPackage;
  formats: string[];
  efforts: ReasoningEffortChoices;
  // Core's refusal, shown where the edit happened instead of only in the app's error banner.
  error?: string;
  draft: ModelDraft;
  onChange: (draft: ModelDraft) => void;
}) {
  const formRef = useReveal(reveal);
  return (
    <div ref={formRef} className="provider-model-form">
      <div className="form-grid">
        <label className="field">
          <span className="field-label">{t.modelId}</span>
          <input className="input" value={draft.id} onChange={(event) => onChange({ ...draft, id: event.target.value })} placeholder="coder" />
        </label>
        <label className="field">
          <span className="field-label">{t.modelName}</span>
          <input className="input" value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value })} placeholder="DeepSeek Coder" />
        </label>
        <label className="field span-2">
          <span className="field-label">{t.upstreamModelId}</span>
          <input className="input mono" value={draft.modelID} onChange={(event) => onChange({ ...draft, modelID: event.target.value })} placeholder="deepseek-chat" />
        </label>
        <label className="field">
          <span className="field-label">{t.context}</span>
          <input className="input" inputMode="numeric" value={draft.context} onChange={(event) => onChange({ ...draft, context: event.target.value })} placeholder="65536" />
        </label>
        <label className="field">
          <span className="field-label">{t.output}</span>
          <input className="input" inputMode="numeric" value={draft.output} onChange={(event) => onChange({ ...draft, output: event.target.value })} placeholder="8192" />
        </label>
        <ServiceTierField labels={labels} pkg={pkg} value={draft.serviceTier} disabled={saving}
          onChange={(serviceTier) => onChange({ ...draft, serviceTier })} />
        <PromptCacheField t={t} labels={labels} pkg={pkg} value={draft.promptCache} disabled={saving}
          onChange={(promptCache) => onChange({ ...draft, promptCache })} />
        <div className="field span-2">
          <span className="field-label">{t.reasoningFormat}</span>
          {formats.length === 0 ? (
            <span className="field-help">{t.reasoningNoOptions}</span>
          ) : (
            <DesktopSelect
              ariaLabel={t.reasoningFormat}
              value={draft.format}
              placeholder={t.reasoningFormatDefault}
              options={formats.map((format) => ({ value: format, label: formatLabel(format, t) }))}
              onChange={(format) => onChange(withReasoningFormat(draft, format, efforts))}
            />
          )}
          <span className="field-help">{t.reasoningFormatHint}</span>
        </div>
        <div className="field span-2">
          <span className="field-label">{t.reasoningEfforts}</span>
          <div className="provider-efforts" role="group" aria-label={t.reasoningEfforts}>
            {efforts.levels.map((level) => (
              <label className="provider-effort" key={level}>
                <input
                  type="checkbox"
                  checked={draft.efforts.includes(level)}
                  disabled={effortDisabled(draft.format, level, efforts)}
                  onChange={(event) => onChange(withEffort(draft, level, event.target.checked, efforts.levels))}
                />
                <span>{effortLabel(level, labels)}</span>
              </label>
            ))}
          </div>
          <span className="field-help">
            {draft.format === ADAPTIVE_FORMAT ? t.reasoningAdaptiveNoNone : t.reasoningEffortsHint}
          </span>
        </div>
      </div>
      {error && <p className="field-help is-error" role="alert">{error}</p>}
      <DraftBar
        labels={draftBarLabels(labels)}
        dirty={dirty}
        saving={saving}
        invalid={problem}
        effect={labels.effectNextRun}
        closes
        onSave={onSave}
        onDiscard={onCancel}
        pending={pending}
      />
    </div>
  );
}
