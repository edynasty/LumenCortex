/*
 * Keyboard shortcuts: read-only. The rows come from the keymap table (DEFAULT_KEYBINDINGS) through
 * the settings registry, so this pane never keeps its own copy of a shortcut; each row is the anchor
 * Settings search reveals.
 */
import { Fragment } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { shortcutAnchor, type ShortcutGroup } from "./settings-registry";
import { SettingSection } from "./SettingRow";

export function ShortcutsPane({ labels, groups, separator }: { labels: AppCopy; groups: ShortcutGroup[]; separator: string }) {
  return (
    <div className="pane">
      <p className="setting-note">{labels.settingsShortcutsIntro}</p>
      {groups.filter((group) => group.rows.length > 0).map((group) => (
        <SettingSection key={group.key} title={group.title}>
          <table className="shortcuts-table">
            <thead className="sr-only">
              <tr>
                <th scope="col">{labels.shortcutsCommand}</th>
                <th scope="col">{labels.shortcutsKeys}</th>
              </tr>
            </thead>
            <tbody>
              {group.rows.map((row) => (
                <tr key={row.id} data-setting={shortcutAnchor(row.id)}>
                  <td>{row.title}</td>
                  <td>
                    {row.keys.map((keys, at) => (
                      <Fragment key={keys}>{at > 0 && <span className="shortcuts-or">{separator}</span>}<kbd>{keys}</kbd></Fragment>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </SettingSection>
      ))}
    </div>
  );
}
