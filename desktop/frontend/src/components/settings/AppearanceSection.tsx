import { useId, useRef, useState, type KeyboardEvent } from "react";
import { families, harmonies, paletteStops, rotateSeed, seedHex, seedHSL, styles, type Recipe } from "../../lib/palette";
import { Button } from "../primitives/Button";
import { DesktopSelect } from "../primitives/Select";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { PALETTES, usePalettePreference, type ThemePreference } from "../../lib/theme";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { SettingRow, SettingSection } from "./SettingRow";
import { paletteNames, settingsCopy } from "./settings-copy";

const THEMES: { value: ThemePreference; label: "appearanceSystem" | "appearanceLight" | "appearanceDark"; looks: ("light" | "dark")[] }[] = [
  { value: "system", label: "appearanceSystem", looks: ["light", "dark"] },
  { value: "light", label: "appearanceLight", looks: ["light"] },
  { value: "dark", label: "appearanceDark", looks: ["dark"] },
];

/** The window in small: the sidebar on the ground, the sheet with a user's words, an answer and the send button. */
function WindowPreview({ look }: { look: "light" | "dark" }) {
  return (
    <span className="theme-window" data-look={look}>
      <span className="theme-side"><i /><i /><i /></span>
      <span className="theme-sheet"><b /><i /><i /><i /><em /></span>
    </span>
  );
}

const quickSeeds = ["#1f6be6", "#008874", "#ffb61e", "#e64b31", "#b34685", "#8875d6"];
const samples = PALETTES.map(id => paletteStops(families[id]));

function PalettePicker({ locale }: { locale: Locale }) {
  const group = useId();
  const [family, choose, recipe, tune, reset, custom] = usePalettePreference();
  const t = settingsCopy[locale];
  const [draft, edit] = useState<string>();
  const [tuning, expand] = useState(false);
  const [invalid, warn] = useState(false);
  const basis = useRef(seedHSL(recipe.seed));
  function finish() { edit(undefined); warn(false); }
  function changeSeed(seed: string) {
    finish();
    basis.current = seedHSL(seed);
    tune({ seed });
  }
  const select = (key: "harmony" | "vibrancy", values: object) => (
    <DesktopSelect ariaLabel={t[key]} placeholder={t[key]} value={recipe[key]}
      options={Object.keys(values).map(v => ({ value: v, label: t[v as Recipe[typeof key]] }))}
      onChange={value => tune({ [key]: value })} />
  );
  return (
    <div className="palette-picker" data-setting="general.palette">
      <div className="palette-heading">
        <span id={group} className="setting-row-title">{t.palette}</span>
        <label><input type="checkbox" checked={recipe.locked} onChange={e => tune({ locked: e.target.checked })} />{t.pinSeed}</label>
      </div>
      <div className="palette-options" role="radiogroup" aria-labelledby={group}>
        {PALETTES.map((id, i) => {
          const base = families[id];
          const selected = id === family;
          const colours = selected && custom ? paletteStops(recipe) : recipe.locked ? paletteStops({ ...base, seed: recipe.seed }) : samples[i];
          return (
            <label key={id} className="palette-choice" data-palette={selected && custom ? "custom" : id}>
              <input type="radio" name={group} value={id} checked={selected} onChange={() => {
                finish();
                basis.current = seedHSL(recipe.locked ? recipe.seed : base.seed);
                choose(id);
              }} />
              <span className="palette-swatch" aria-hidden="true">{selected && <Icon name="done" size={14} />}</span>
              <span className="palette-strip" aria-hidden="true">{colours.map((color, j) => <i key={j} style={{ backgroundColor: color }} />)}</span>
              {paletteNames[locale][id]}
            </label>
          );
        })}
      </div>
      <div className="palette-toolbar">
        <div className="palette-seed">
          <input type="color" aria-label={t.seed} value={recipe.seed} onChange={e => changeSeed(e.target.value)} />
          <input className="mono" aria-label={t.seedHex} aria-invalid={invalid} aria-describedby={invalid ? `${group}-error` : undefined}
            autoComplete="off" spellCheck={false} value={draft ?? recipe.seed} onChange={e => {
              const next = seedHex(e.target.value);
              if (next) changeSeed(next);
              else { edit(e.target.value); warn(false); }
            }} onBlur={() => warn(draft !== undefined)} onKeyDown={e => {
              if (e.key === "Escape" && draft !== undefined) { e.stopPropagation(); finish(); }
              if (e.key === "Enter") { e.preventDefault(); e.currentTarget.blur(); }
            }} />
        </div>
        <div className="palette-quick" role="group" aria-label={t.quickSeeds}>
          {quickSeeds.map(seed => <button type="button" key={seed} aria-label={seed} title={seed} aria-pressed={recipe.seed === seed}
            onClick={() => changeSeed(seed)}><i style={{ backgroundColor: seed }} /></button>)}
        </div>
        {select("vibrancy", styles)}{select("harmony", harmonies)}
        <Button size="sm" variant="ghost" aria-expanded={tuning} aria-controls={`${group}-tune`} icon={<Icon name="tune" size={13} />} onClick={() => expand(!tuning)}>{t.adjust}</Button>
      </div>
      {invalid && <span id={`${group}-error`} className="field-help is-error" role="alert">{t.seedError}</span>}
      <div className="palette-tuning" id={`${group}-tune`} hidden={!tuning}>
        <label>{t.hue}<input type="range" min={0} max={360} value={Math.round(seedHSL(recipe.seed).hue)} onChange={e => {
          finish();
          tune({ seed: rotateSeed(basis.current, e.target.valueAsNumber) });
        }} /></label>
        <label>{t.tint}<input type="range" min={0} max={35} value={recipe.tint} onChange={e => tune({ tint: e.target.valueAsNumber })} /></label>
        <Button size="sm" variant="ghost" disabled={!custom && !recipe.locked && draft === undefined} onClick={() => {
          finish();
          basis.current = seedHSL(families[family].seed);
          reset();
        }}>{t.resetPalette}</Button>
      </div>
    </div>
  );
}

/** Display mode and colour family each take one Tab stop; arrow keys choose within the group. */
export function AppearanceSection({ locale, labels, where, themePreference, onLocaleChange, onThemePreferenceChange }: {
  locale: Locale;
  labels: AppCopy;
  where: ScopeWhere;
  themePreference: ThemePreference;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
}) {
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step = event.key === "ArrowRight" || event.key === "ArrowDown" ? 1 : event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 0;
    if (!step) return;
    event.preventDefault();
    const at = THEMES.findIndex((theme) => theme.value === themePreference);
    const next = (at + step + THEMES.length) % THEMES.length;
    event.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')[next]?.focus();
    onThemePreferenceChange(THEMES[next].value);
  }
  return (
    <SettingSection title={labels.appearance} scope={<ScopeTag scope="local" labels={labels} where={where} />}>
      <div className="theme-picker" role="radiogroup" aria-label={labels.theme} data-setting="general.theme" onKeyDown={onKeyDown}>
        {THEMES.map((theme) => {
          const on = theme.value === themePreference;
          return (
            <button key={theme.value} type="button" role="radio" aria-checked={on} aria-label={labels[theme.label]} tabIndex={on ? 0 : -1}
              className="theme-option" onClick={() => onThemePreferenceChange(theme.value)}>
              <span className="theme-frame" aria-hidden="true">{theme.looks.map((look) => <WindowPreview key={look} look={look} />)}</span>
              <span className="theme-name">{labels[theme.label]}</span>
            </button>
          );
        })}
      </div>
      <PalettePicker locale={locale} />
      <SettingRow title={labels.languageLabel} anchor="general.language">
        <SegmentedControl
          ariaLabel={labels.languageLabel}
          value={locale}
          onChange={onLocaleChange}
          options={[{ value: "zh-CN", label: "简体中文" }, { value: "en", label: "English" }]}
        />
      </SettingRow>
    </SettingSection>
  );
}
