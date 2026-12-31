import { ProviderMark } from "../brand/ServiceMark";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { providerPresets, type ProviderPreset } from "./provider-presets";

/** The known services to start from, or a blank form. `selected` is the id the open form began with. */
export function ProviderPresets({ locale, selected, disabled, onPick }: {
  locale: ProviderLocale;
  selected?: string;
  disabled: boolean;
  onPick: (preset: ProviderPreset | null) => void;
}) {
  const t = providerCopy[locale];
  return (
    <div className="provider-presets" role="group" aria-label={t.presets}>
      {providerPresets.map((preset) => (
        <button key={preset.id} type="button" className="provider-preset" data-on={selected === preset.id || undefined} disabled={disabled} onClick={() => onPick(preset)}>
          <span className="setting-tile" aria-hidden="true"><ProviderMark provider={preset.id} size={16} fallback={preset.name[0]} /></span>
          {preset.name}
        </button>
      ))}
      <button type="button" className="provider-preset" data-on={selected === "" || undefined} disabled={disabled} onClick={() => onPick(null)}>
        <span className="setting-tile" aria-hidden="true">+</span>
        {t.custom}
      </button>
    </div>
  );
}
