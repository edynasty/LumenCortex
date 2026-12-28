import { copy } from "../../lib/i18n/app-copy";
import type { ConfigState } from "../../types";
import { ScopeTag } from "../settings/ScopeTag";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { useDefaultModelFast, type ModelFastState } from "./useProviderSettingsController";
import "./provider-settings.css";

export function ModelFast({ locale, state }: { locale: ProviderLocale; state?: ModelFastState }) {
  if (!state) return null;
  const t = providerCopy[locale];
  const { tier, blocked, saving, toggle } = state;
  const current = !tier || tier === "none" ? t.fastStandard : tier === "priority" ? t.fastLabel : tier;
  return (
    <span className="model-fast" title={blocked ?? t.fastHint}>
      <span className="model-fast-tier">{current}</span>
      <button
        className="switch"
        type="button"
        role="switch"
        aria-label={`${t.fast} · ${state.ref}`}
        aria-description={blocked ?? t.fastHint}
        aria-checked={tier === "priority"}
        disabled={Boolean(blocked) || saving}
        onClick={() => void toggle()}
      >
        <span />
      </button>
      {t.fast}
    </span>
  );
}

export function DefaultModelFast(props: {
  locale: ProviderLocale;
  workspace: string;
  config: ConfigState;
  onConfigChanged: () => void;
  onError: (message: string) => void;
}) {
  const state = useDefaultModelFast(props);
  if (!state) return null;
  const { locale, workspace, config } = props;
  const t = providerCopy[locale];
  return (
    <div className="setting-row default-model-fast" data-setting="general.fast">
      <div className="default-model-fast-info">
        <div>
          <span>{t.fastLabel}</span>
          <ScopeTag scope={state.scope === "global" ? "global" : "project"} labels={copy[locale]} where={{ workspace, globalPath: config.globalPath }} />
          {config.model !== state.ref && <span className="mono">{state.ref}</span>}
        </div>
        <small>{state.blocked ?? t.fastHint}</small>
      </div>
      <ModelFast locale={locale} state={state} />
    </div>
  );
}
