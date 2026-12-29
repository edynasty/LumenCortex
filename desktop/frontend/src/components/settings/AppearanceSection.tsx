import type { KeyboardEvent } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import type { ThemePreference } from "../../lib/theme";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { SettingRow, SettingSection } from "./SettingRow";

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

/** The theme as three small windows to choose from (one Tab stop, arrow keys choose), and the language. */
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
