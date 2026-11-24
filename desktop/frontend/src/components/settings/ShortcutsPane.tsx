/*
 * Keyboard shortcuts: read-only. The rows come from the keymap table (DEFAULT_KEYBINDINGS) through
 * the settings view, so this pane never keeps its own copy of a shortcut.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";

export type ShortcutRow = { id: string; title: string; keys: string[] };
export type ShortcutGroup = { key: "tabs" | "navigation" | "view" | "app"; title: string; rows: ShortcutRow[] };

export function ShortcutsPane({ labels, groups, separator }: { labels: AppCopy; groups: ShortcutGroup[]; separator: string }) {
  return (
    <div className="shortcuts-pane">
      <p className="pane-intro">{labels.settingsShortcutsIntro}</p>
      {groups.filter((group) => group.rows.length > 0).map((group) => (
        <section key={group.key} className="shortcuts-group">
          <h4>{group.title}</h4>
          <table className="shortcuts-table">
            <thead>
              <tr>
                <th scope="col">{labels.shortcutsCommand}</th>
                <th scope="col">{labels.shortcutsKeys}</th>
              </tr>
            </thead>
            <tbody>
              {group.rows.map((row) => (
                <tr key={row.id}>
                  <td>{row.title}</td>
                  <td><kbd>{row.keys.join(separator)}</kbd></td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      ))}
    </div>
  );
}
