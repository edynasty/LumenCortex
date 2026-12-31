import { copy } from "../../lib/i18n/app-copy";
import type { ConfigState } from "../../types";
import { Icon } from "../primitives/Icon";
import { ScopeTag } from "../settings/ScopeTag";
import { SettingRow, SettingSwitch } from "../settings/SettingRow";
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
      <Icon name="fast" size={14} />
      {current !== t.fastStandard && current !== t.fastLabel && <span className="setting-quiet">{current}</span>}
      <button
        className="switch"
        type="button"
        role="switch"
        aria-label={`${t.fastLabel} · ${state.ref}`}
        aria-description={blocked ?? t.fastHint}
        aria-checked={tier === "priority"}
        disabled={Boolean(blocked) || saving}
        onClick={() => void toggle()}
      >
        <span />
      </button>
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
    <SettingRow
      anchor="general.fast"
      title={t.fastLabel}
      hint={<>{state.blocked ?? t.fastHint}{config.model !== state.ref && <> <span className="mono">{state.ref}</span></>}</>}
    >
      <ScopeTag scope={state.scope === "global" ? "global" : "project"} labels={copy[locale]} where={{ workspace, globalPath: config.globalPath }} />
      <SettingSwitch
        checked={state.tier === "priority"}
        label={`${t.fastLabel} · ${state.ref}`}
        title={state.blocked ?? t.fastHint}
        disabled={Boolean(state.blocked) || state.saving}
        onChange={() => void state.toggle()}
      />
    </SettingRow>
  );
}
