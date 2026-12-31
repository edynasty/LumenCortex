import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ModelInfo, ProviderModel } from "../../types";
import { ModelMark } from "../brand/ServiceMark";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { ModelFast } from "./ModelFast";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { effortLabel } from "./provider-reasoning";
import type { ModelFastState } from "./useProviderSettingsController";

type Props = {
  locale: ProviderLocale;
  labels: AppCopy;
  modelRef: string;
  modelId: string;
  model: ProviderModel;
  /** What Core reports about the model once it is configured; absent for one it does not offer. */
  info?: ModelInfo;
  /** The default of the file being edited, and of the run when that is another one. */
  isDefault: boolean;
  isEffectiveDefault: boolean;
  /** The roles whose chain names this model. */
  roles: string[];
  fast?: ModelFastState;
  onSetDefault: () => void;
  onEdit: () => void;
  onRemove: () => void;
};

/** One configured model: what it is and serves as, then what it can do; its actions show on hover. */
export function ProviderModelRow({ locale, labels, modelRef, modelId, model, info, isDefault, isEffectiveDefault, roles, fast, onSetDefault, onEdit, onRemove }: Props) {
  const t = providerCopy[locale];
  const upstream = model.modelID || modelId;
  const efforts = model.reasoning?.efforts?.map((level) => effortLabel(level, labels)).join(" / ");
  const format = model.reasoning?.format;
  return (
    <li className="provider-model-row">
      <div className="provider-model-row-head">
        <ModelMark modelRef={modelRef} modelID={model.modelID || info?.modelID} size={16} />
        <span className="provider-model-row-name" title={model.name || modelId}>{model.name || modelId}</span>
        {isDefault && <span className="tag">{t.default}</span>}
        {isEffectiveDefault && !isDefault && <span className="badge tone-accent">{t.effectiveDefault}</span>}
        {roles.map((role) => <span key={role} className="badge mono">@{role}</span>)}
        <span className="provider-model-actions reveal-actions">
          {!isDefault && <Button variant="ghost" size="sm" onClick={onSetDefault}>{t.setDefault}</Button>}
          <IconButton size="sm" icon={<Icon name="edit" size={13} />} label={t.edit} onClick={onEdit} />
          <IconButton size="sm" className="is-danger" icon={<Icon name="delete" size={13} />} label={t.remove} onClick={onRemove} />
        </span>
        <ModelFast locale={locale} state={fast} />
      </div>
      <div className="provider-model-facts">
        <code className="mono" title={`${t.upstreamModelId}: ${upstream}`}>{upstream === modelId ? modelRef : `${modelRef} → ${upstream}`}</code>
        {model.limit?.context ? <span className="fact" title={t.context}>{Math.round(model.limit.context / 1024)}K</span> : null}
        {model.limit?.output ? <span className="fact" title={t.output}>{t.outputShort} {Math.round(model.limit.output / 1024)}K</span> : null}
        {(format || efforts) && <span className="fact" title={t.reasoningFormat}>{[format, efforts].filter(Boolean).join(" · ")}</span>}
        {info?.inputModalities.includes("image") && <span className="fact">{t.images}</span>}
        {info && !info.toolCalling && <span className="fact is-warn">{t.noTools}</span>}
      </div>
      {fast?.blocked && fast.blocked !== t.fastDraft && <small className="field-help">{fast.blocked}</small>}
    </li>
  );
}
