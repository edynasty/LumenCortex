import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { setIslandPreference, useIslandPreference, type IslandDisplay } from "../../lib/island-preference";
import { Icon } from "../primitives/Icon";
import { DesktopSelect } from "../primitives/Select";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { settingsCopy } from "./settings-copy";
import { SettingRow, SettingSection, SettingSwitch } from "./SettingRow";

/** The island at the top of the screen: whether it shows, on which display, and a still picture of it. */
export function IslandSection({ locale, labels, where }: { locale: Locale; labels: AppCopy; where: ScopeWhere }) {
  const own = settingsCopy[locale];
  const { enabled, display } = useIslandPreference();
  const displays: { value: IslandDisplay; label: string }[] = [
    { value: "front", label: own.islandFront },
    { value: "main", label: own.islandMain },
    { value: "pointer", label: own.islandPointer },
  ];
  return (
    <SettingSection title={own.island} anchor="general.island" scope={<ScopeTag scope="local" labels={labels} where={where} />}>
      <div className="island-preview" role="img" aria-label={own.islandPreview} data-off={enabled ? undefined : ""}>
        <span className="island-bar" />
        <span className="island-pill">
          <span className="is-running"><i className="island-ring" />{own.islandRunning}</span>
          <span className="is-waiting"><Icon name="gate" size={12} />{own.islandWaiting}</span>
          <span className="is-done"><Icon name="done" size={12} />{own.islandDone}</span>
        </span>
      </div>
      <SettingRow title={own.islandShow} hint={own.islandShowHint}>
        <SettingSwitch checked={enabled} label={own.islandShow} onChange={(next) => setIslandPreference({ enabled: next })} />
      </SettingRow>
      <SettingRow title={own.islandDisplay}>
        <DesktopSelect
          ariaLabel={own.islandDisplay}
          value={display}
          placeholder={own.islandFront}
          options={displays}
          disabled={!enabled}
          onChange={(next) => setIslandPreference({ display: next as IslandDisplay })}
        />
      </SettingRow>
    </SettingSection>
  );
}
