import type { ComponentProps } from "react";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
import { draftStore } from "./draft-store";
import { SettingsSheet } from "./SettingsSheet";

vi.mock("../provider/ProviderSettingsPanel", () => ({
  ProviderSettingsPanel: () => <input aria-label="Provider draft" defaultValue="" />,
}));

const noop = () => undefined;
const plugins: PluginCatalogController = {
  catalog: { apiVersion: 1, plugins: [] },
  state: "ready",
  error: "",
  busyId: "",
  toggleError: "",
  reload: async () => undefined,
  toggle: async () => undefined,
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
      current: { maxAgents: 4, maxChildrenPerParent: 3 },
      default: { maxAgents: 4, maxChildrenPerParent: 3 },
      max: { maxAgents: 16, maxChildrenPerParent: 8 },
    },
  },
  trusting: false,
  plugins,
  sessionId: "",
  runtime: { kind: "local", path: "/repo/demo" },
  onPaneChange: noop,
  onClose: noop,
  onLocaleChange: noop,
  onThemePreferenceChange: noop,
  onTrust: noop,
  onConfigChanged: noop,
  onError: noop,
};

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

  it("keeps the project-scoped panes behind the open-a-project notice", () => {
    const { rerender } = render(<SettingsSheet {...baseProps} workspace="" pane="permissions" />);
    expect(screen.getByText(copy.en.settingsNoProject)).toBeVisible();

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
