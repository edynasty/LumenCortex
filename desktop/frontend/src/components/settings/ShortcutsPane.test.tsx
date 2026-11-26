import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { DEFAULT_KEYBINDINGS, keysFor } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { commandTitle } from "../../app/command-titles";
import { SettingsView } from "./SettingsView";

// The settings view mounts its general pane, which reads through the bridge; this test only needs the table.
vi.mock("../../lib/bridge", () => ({ bridge: new Proxy({}, { get: () => () => Promise.resolve(null) }) }));

const labels = copy.en;

describe("ShortcutsPane", () => {
  it("lists every bound command once, with the labels of its chords", () => {
    render(
      <SettingsView
        host="sheet"
        pane="shortcuts"
        locale="en"
        labels={labels}
        themePreference="system"
        workspace="/repo"
        config={{ trusted: true, warnings: [] } as never}
        trusting={false}
        plugins={{ plugins: [], loading: false } as never}
        agents={{ agents: [], loading: false } as never}
        sessionId=""
        runtime={{} as never}
        onPaneChange={() => undefined}
        onLocaleChange={() => undefined}
        onThemePreferenceChange={() => undefined}
        onTrust={() => undefined}
        onConfigChanged={() => undefined}
        onError={() => undefined}
        onOpenImport={() => undefined}
      />,
    );
    const table = screen.getAllByRole("table");
    const bound = [...new Set(DEFAULT_KEYBINDINGS.map((row) => row.command))];
    const rows = table.flatMap((t) => within(t).getAllByRole("row").slice(1));
    expect(rows).toHaveLength(bound.length);
    const closeRow = rows.find((row) => row.textContent?.includes(commandTitle("workbench.tab.close", labels)))!;
    expect(closeRow.textContent).toContain(chordLabel(keysFor("workbench.tab.close")[0]));
  });
});
