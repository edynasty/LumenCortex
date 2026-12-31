import { useState, type ComponentProps } from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { AgentCatalogController } from "../../app/hooks/useAgentCatalog";
import { AGENT_LIMITS } from "../../app/agent-catalog";
import type { AgentCatalog } from "../../types";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
import { draftStore } from "./draft-store";
import { settingsEntries } from "./settings-registry";
import { SettingsSheet, type SettingsPane } from "./SettingsSheet";

vi.mock("../provider/ProviderSettingsPanel", () => ({
  ProviderSettingsPanel: () => <input aria-label="Provider draft" defaultValue="" />,
}));
// Settings → Debugging reads the debugger configuration from Go; outside Wails there is none.
vi.mock("../../lib/bridge", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/bridge")>();
  return { ...actual, bridge: { ...actual.bridge,
    programDebugHost: async () => ({ environment: false, discover: false, source: "", adapters: [] }),
    toolPermissions: async () => ({ scope: "global", disabled: [], globalDigest: "g1", revision: 0 }),
    mcpConfigScopeView: async () => null,
    mcpConfigsScope: async () => [],
  } };
});

const noop = () => undefined;
const plugins: PluginCatalogController = {
  catalog: { apiVersion: 1, plugins: [], stateReadable: true },
  state: "ready",
  error: "",
  busyId: "",
  toggleError: "",
  reload: async () => undefined,
  toggle: async () => undefined,
};
const agentCatalog: AgentCatalog = {
  agents: [],
  limits: AGENT_LIMITS,
  globalPath: "/home/lumencortex.json",
  globalDigest: "sha256:g",
};
const agents: AgentCatalogController = {
  agents: [],
  globalDigest: agentCatalog.globalDigest,
  limits: agentCatalog.limits,
  loading: false,
  save: async () => agentCatalog,
  remove: async () => agentCatalog,
  presets: async () => [],
  reload: async () => agentCatalog,
};
const baseProps: ComponentProps<typeof SettingsSheet> = {
  open: true,
  pane: "models",
  locale: "en",
  labels: copy.en,
  themePreference: "system",
  workspace: "/repo/demo",
  config: {
    workspace: "/repo/demo",
    trusted: true,
    model: "",
    failover: [],
    models: [],
    warnings: [],
    globalPath: "/home/lumencortex.json",
    globalDigest: "sha256:g",
    concurrency: {
      current: { maxAgents: 16, maxChildrenPerParent: 8 },
      default: { maxAgents: 16, maxChildrenPerParent: 8 },
      max: { maxAgents: 64, maxChildrenPerParent: 32 },
    },
  },
  trusting: false,
  plugins,
  agents,
  sessionId: "",
  runtime: { kind: "local", path: "/repo/demo" },
  onPaneChange: noop,
  onClose: noop,
  onLocaleChange: noop,
  onThemePreferenceChange: noop,
  onTrust: noop,
  onConfigChanged: noop,
  onError: noop,
  onOpenImport: noop,
};

// The sheet with its pane in state, as the app holds it, so opening a result can switch panes.
function StatefulSheet(props: Partial<ComponentProps<typeof SettingsSheet>>) {
  const [pane, setPane] = useState<SettingsPane>(props.pane ?? "models");
  return <SettingsSheet {...baseProps} {...props} pane={pane} onPaneChange={setPane} />;
}

const searchField = () => screen.getByRole("combobox", { name: copy.en.settingsSearch });
const paneHeading = () => screen.getByRole("heading", { level: 3 });

describe("Settings keyboard", () => {
  beforeEach(() => {
    draftStore.reset();
  });

  it("moves the pane and the focus with the arrow keys, and stops at the ends", async () => {
    const user = userEvent.setup();
    render(<StatefulSheet pane="shortcuts" />);
    const nav = within(screen.getByRole("navigation", { name: copy.en.settings }));
    await user.click(nav.getByRole("button", { name: copy.en.settingsShortcuts }));
    await user.keyboard("{ArrowDown}");
    expect(paneHeading()).toHaveTextContent(copy.en.settingsModels);
    expect(nav.getByRole("button", { name: copy.en.settingsModels })).toHaveFocus();
    await user.keyboard("{Home}{ArrowUp}");
    expect(paneHeading()).toHaveTextContent(copy.en.settingsGeneral);
    await user.keyboard("{End}{ArrowDown}");
    expect(paneHeading()).toHaveTextContent(copy.en.settingsAbout);
    expect(nav.getByRole("button", { name: copy.en.settingsAbout })).toHaveFocus();
  });

  it("goes to the search on /, but leaves the character to a field that takes text", async () => {
    // jsdom lays nothing out, and a view without a box does not take the key.
    const boxes = vi.spyOn(Element.prototype, "getClientRects").mockReturnValue([{}] as unknown as DOMRectList);
    const user = userEvent.setup();
    render(<StatefulSheet pane="models" />);
    const field = screen.getByRole("textbox", { name: "Provider draft" });
    await user.type(field, "a/b");
    expect(field).toHaveValue("a/b");
    await user.click(screen.getByRole("button", { name: copy.en.settingsModels }));
    await user.keyboard("/");
    expect(searchField()).toHaveFocus();
    expect(searchField()).toHaveValue("");
    boxes.mockRestore();
  });
});

// module-1-shell DESIGN §7.7.
describe("Settings search", () => {
  beforeEach(() => {
    draftStore.reset();
  });

  it("filters as the user types; ↓ and Enter open the item on its pane, marked, with the focus in it", async () => {
    const user = userEvent.setup();
    render(<StatefulSheet pane="models" />);
    await user.click(searchField());
    await user.type(searchField(), "model");

    expect(paneHeading()).toHaveTextContent(copy.en.settingsSearchResults);
    const options = within(screen.getByRole("listbox", { name: copy.en.settingsSearchResults })).getAllByRole("option");
    expect(options.map((option) => option.textContent)).toEqual([
      expect.stringContaining(copy.en.settingsModels),
      expect.stringContaining(copy.en.cmdPickModel),
      expect.stringContaining(copy.en.settingsDefaultModel),
      expect.stringContaining(copy.en.settingsMcp),
    ]);
    expect(searchField()).toHaveAttribute("aria-activedescendant", options[0].id);
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(options[2]).toHaveAttribute("aria-selected", "true");
    expect(searchField()).toHaveAttribute("aria-activedescendant", options[2].id);

    await user.keyboard("{Enter}");
    const item = await waitFor(() => {
      const found = document.querySelector<HTMLElement>('[data-setting="general.defaultModel"]');
      expect(found).toHaveAttribute("data-located");
      return found!;
    });
    expect(paneHeading()).toHaveTextContent(copy.en.settingsGeneral);
    expect(item).toContainElement(document.activeElement as HTMLElement);
    expect(searchField()).toHaveValue("");
  });

  it("finds a palette by its translated name and keeps the selection when the pane is remounted", async () => {
    const user = userEvent.setup();
    const { unmount } = render(<StatefulSheet pane="shortcuts" />);
    await user.type(searchField(), "松柏绿{Enter}");
    const picker = within(await screen.findByRole("radiogroup", { name: "Color palette" }));
    await user.click(picker.getByRole("radio", { name: "Jade" }));
    expect(document.documentElement).toHaveAttribute("data-palette", "jade");
    unmount();
    render(<StatefulSheet pane="general" locale="zh-CN" labels={copy["zh-CN"]} />);
    const translated = within(screen.getByRole("radiogroup", { name: "主题色" }));
    expect(translated.getByRole("radio", { name: "松柏绿" })).toBeChecked();
    await user.click(translated.getByRole("radio", { name: "默认蓝" }));
    expect(document.documentElement).not.toHaveAttribute("data-palette");
    localStorage.removeItem("lcx-palette");
  });

  it("keeps a locked custom seed when switching families, rejects malformed HEX and resets to the selected family", () => {
    localStorage.removeItem("lcx-palette");
    render(<StatefulSheet pane="general" />);
    const seed = screen.getByLabelText("Seed HEX");
    const html = document.documentElement;
    fireEvent.change(seed, { target: { value: "#ffb61e" } });
    expect(html.dataset.palette).toBe("custom");
    fireEvent.click(screen.getByRole("checkbox", { name: "Lock seed" }));
    fireEvent.click(screen.getByRole("radio", { name: "Jade" }));
    expect(seed).toHaveValue("#ffb61e");
    const stored = localStorage.getItem("lcx-palette");
    fireEvent.change(seed, { target: { value: "#xyz" } });
    fireEvent.blur(seed);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(localStorage.getItem("lcx-palette")).toBe(stored);
    fireEvent.click(screen.getByRole("button", { name: "Fine-tune" }));
    fireEvent.click(screen.getByRole("button", { name: "Reset family" }));
    expect(html.dataset.palette).toBe("jade");
    expect(html.style.getPropertyValue("--p-day")).toBe("");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "Default" }));
    localStorage.removeItem("lcx-palette");
  });

  it("neither filters nor opens while an input method is composing", () => {
    render(<StatefulSheet pane="general" />);
    fireEvent.compositionStart(searchField());
    // Pinyin on its way to 模型: "mo" would match Models & providers if it were a query.
    fireEvent.change(searchField(), { target: { value: "mo" } });
    expect(searchField()).toHaveValue("mo");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(paneHeading()).toHaveTextContent(copy.en.settingsGeneral);
    // The input method's Enter picks its candidate; it opens nothing.
    fireEvent.keyDown(searchField(), { key: "Enter", keyCode: 229, isComposing: true });
    expect(paneHeading()).toHaveTextContent(copy.en.settingsGeneral);

    fireEvent.change(searchField(), { target: { value: "主题" } });
    fireEvent.compositionEnd(searchField());
    const options = within(screen.getByRole("listbox", { name: copy.en.settingsSearchResults })).getAllByRole("option");
    expect(options[0]).toHaveTextContent(copy.en.theme);
  });

  it("clears the query on Escape before Escape closes the sheet", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<StatefulSheet pane="general" onClose={onClose} />);
    await user.click(searchField());
    await user.type(searchField(), "theme");
    expect(screen.getByRole("listbox")).toBeInTheDocument();

    await user.keyboard("{Escape}");
    expect(searchField()).toHaveValue("");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onClose).not.toHaveBeenCalled();

    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("says so when nothing matches", async () => {
    const user = userEvent.setup();
    render(<StatefulSheet pane="general" />);
    await user.type(searchField(), "zzqx");
    expect(screen.getByRole("status")).toHaveTextContent(copy.en.settingsSearchEmpty.replace("{query}", "zzqx"));
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  // Every result names the pane it lives in, whether it is an item or the whole pane (DESIGN §7.7).
  it("names each result's pane, whole-pane results included", async () => {
    const user = userEvent.setup();
    render(<StatefulSheet pane="general" />);
    await user.type(searchField(), "provider");
    const options = within(screen.getByRole("listbox", { name: copy.en.settingsSearchResults })).getAllByRole("option");
    const models = options.find((option) => option.textContent?.includes(copy.en.settingsModels));
    expect(models?.querySelector(".settings-result-path")?.textContent).toContain(copy.en.settingsModels);
  });

  // A combobox points aria-controls at the list its options come from; with no matches there is no list.
  it("does not claim a list with aria-controls when nothing is listed", async () => {
    const user = userEvent.setup();
    render(<StatefulSheet pane="general" />);
    const field = searchField();
    expect(field).toHaveAttribute("aria-expanded", "false");
    await user.type(field, "zzqx");
    expect(field).toHaveAttribute("aria-expanded", "false");
    expect(field).not.toHaveAttribute("aria-controls");
  });

  it("has every registered item's anchor on its pane", () => {
    const anchored = settingsEntries("en").filter((entry) => entry.anchor);
    for (const pane of new Set(anchored.map((entry) => entry.pane))) {
      const { unmount } = render(<SettingsSheet {...baseProps} pane={pane} />);
      for (const entry of anchored.filter((item) => item.pane === pane)) {
        expect(document.querySelector(`[data-setting="${entry.anchor}"]`), entry.id).not.toBeNull();
      }
      unmount();
    }
  });
});

describe("SettingsSheet drafts", () => {
  beforeEach(() => {
    draftStore.reset();
  });

  // M1-L10: a pane mounts only while shown, so its unsaved edit lives in the draft store.
  it("keeps an unsaved edit across pane switches and closing the sheet, and marks its pane", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<SettingsSheet {...baseProps} pane="general" />);
    const agents = screen.getByRole("spinbutton", { name: copy.en.settingsMaxAgents });
    await user.clear(agents);
    await user.type(agents, "6");

    rerender(<SettingsSheet {...baseProps} pane="models" />);
    expect(screen.queryByRole("spinbutton", { name: copy.en.settingsMaxAgents })).toBeNull();
    // The unsaved mark is a shape with a spoken name, not a colour alone.
    const general = screen.getByRole("button", { name: new RegExp(`^${copy.en.settingsGeneral}`) });
    expect(within(general).getByRole("img", { name: copy.en.draftUnsaved })).toBeInTheDocument();
    const models = screen.getByRole("button", { name: new RegExp(`^${copy.en.settingsModels}`) });
    expect(within(models).queryByRole("img", { name: copy.en.draftUnsaved })).toBeNull();

    rerender(<SettingsSheet {...baseProps} open={false} />);
    expect(screen.queryByRole("dialog", { name: "Settings" })).not.toBeInTheDocument();

    rerender(<SettingsSheet {...baseProps} pane="general" />);
    expect(screen.getByRole("spinbutton", { name: copy.en.settingsMaxAgents })).toHaveValue(6);
    expect(screen.getByRole("status")).toHaveTextContent(copy.en.draftUnsaved);
  });

  it("closes on Escape", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<SettingsSheet {...baseProps} pane="general" onClose={onClose} />);
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("edits the global provider catalog before any project is open", () => {
    render(<SettingsSheet {...baseProps} workspace="" config={{ ...baseProps.config, workspace: "", trusted: false }} />);
    // The provider panel is mounted for the global file; only its project scope needs a project.
    expect(screen.getByRole("textbox", { name: "Provider draft" })).toBeVisible();
    expect(screen.queryByText(copy.en.settingsNoProject)).toBeNull();
  });

  it("opens global permissions without a project and still guards project-only panes", async () => {
    const { rerender } = render(<SettingsSheet {...baseProps} workspace="" pane="permissions" />);
    await waitFor(() => expect(screen.getByRole("switch", { name: "bash" })).toBeEnabled());
    expect(screen.getByText(copy.en.globalPermissionsDescription)).toBeVisible();

    rerender(<SettingsSheet {...baseProps} workspace="" pane="skills" />);
    expect(screen.getByText(copy.en.settingsNoProject)).toBeVisible();

    rerender(<SettingsSheet {...baseProps} workspace="" pane="plugins" />);
    expect(screen.getByText(copy.en.settingsNoProject)).toBeVisible();
  });

  it("shows About without a project", () => {
    render(<SettingsSheet {...baseProps} workspace="" pane="about" />);
    expect(screen.getByText(copy.en.aboutVersion)).toBeVisible();
  });
});
