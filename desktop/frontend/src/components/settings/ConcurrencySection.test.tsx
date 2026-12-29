import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { ConfigState } from "../../types";
import { draftStore } from "./draft-store";
import { ConcurrencySection } from "./SettingsPanes";

const mocks = vi.hoisted(() => ({ saveConcurrency: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { saveConcurrency: mocks.saveConcurrency } }));

const labels = copy.en;
const WORKSPACE = "/projects/demo";
const config = (maxAgents: number, maxChildrenPerParent: number): ConfigState => ({
  workspace: "",
  trusted: false,
  model: "",
  failover: [],
  models: [],
  warnings: [],
  globalPath: "/home/lumencortex.json",
  globalDigest: "sha256:g",
  concurrency: {
    current: { maxAgents, maxChildrenPerParent },
    default: { maxAgents: 16, maxChildrenPerParent: 8 },
    max: { maxAgents: 64, maxChildrenPerParent: 32 },
  },
});

function section(state: ConfigState, onConfigChanged = vi.fn(), onError = vi.fn()) {
  return <ConcurrencySection labels={labels} workspace={WORKSPACE} config={state} onConfigChanged={onConfigChanged} onError={onError} />;
}

describe("ConcurrencySection", () => {
  beforeEach(() => {
    mocks.saveConcurrency.mockReset();
    draftStore.reset();
  });

  it("stops at both bounds and saves keyboard and button edits together", async () => {
    const user = userEvent.setup();
    render(section(config(63, 2)));
    const up = screen.getByRole("button", { name: `Increase ${labels.settingsMaxAgents}` });
    const down = screen.getByRole("button", { name: `Decrease ${labels.settingsMaxChildren}` });
    await user.click(up);
    await user.click(down);
    expect(up).toBeDisabled();
    expect(down).toBeDisabled();
    const children = screen.getByRole("spinbutton", { name: labels.settingsMaxChildren });
    await user.clear(children);
    await user.type(children, "4");
    await user.click(screen.getByRole("button", { name: labels.save }));
    expect(mocks.saveConcurrency).toHaveBeenCalledWith("sha256:g", { maxAgents: 64, maxChildrenPerParent: 4 });
  });

  it("saves edited limits with the digest it read, clamped to Core's bounds, then reloads", async () => {
    const user = userEvent.setup();
    const onConfigChanged = vi.fn();
    mocks.saveConcurrency.mockResolvedValue(config(64, 32));
    render(section(config(16, 8), onConfigChanged));

    // Nothing changed yet: there is no save bar.
    expect(screen.queryByRole("button", { name: labels.save })).toBeNull();
    const agents = screen.getByRole("spinbutton", { name: labels.settingsMaxAgents });
    await user.clear(agents);
    await user.type(agents, "65");
    const save = screen.getByRole("button", { name: labels.save });
    // Out of range: the bar says why and Save stays off until the field is clamped.
    expect(save).toBeDisabled();
    expect(screen.getByRole("status")).toHaveTextContent("64");
    await user.tab();
    expect(agents).toHaveValue(64);
    const children = screen.getByRole("spinbutton", { name: labels.settingsMaxChildren });
    await user.clear(children);
    await user.type(children, "33");
    expect(save).toBeDisabled();
    await user.tab();
    expect(children).toHaveValue(32);

    await user.click(save);
    expect(mocks.saveConcurrency).toHaveBeenCalledWith("sha256:g", { maxAgents: 64, maxChildrenPerParent: 32 });
    expect(onConfigChanged).toHaveBeenCalledTimes(1);
  });

  it("keeps an unsaved edit across an unmount until Core's value catches up", async () => {
    const user = userEvent.setup();
    const first = render(section(config(4, 3)));
    const agents = screen.getByRole("spinbutton", { name: labels.settingsMaxAgents });
    await user.clear(agents);
    await user.type(agents, "6");
    expect(screen.getByRole("status")).toHaveTextContent(labels.draftUnsaved);
    first.unmount();

    // Another pane was shown, then this one again: the edit is still there, still unsaved.
    const again = render(section(config(4, 3)));
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxAgents })).toHaveValue(6);
    expect(screen.getByRole("status")).toHaveTextContent(labels.draftUnsaved);

    // The reloaded configuration carries the saved value: nothing is unsaved any more.
    again.rerender(section(config(6, 3)));
    expect(screen.queryByText(labels.draftUnsaved)).toBeNull();
    expect(draftStore.editors(WORKSPACE)).toEqual([]);
  });

  it("keeps one project's edit out of another project's settings", async () => {
    const user = userEvent.setup();
    const { unmount } = render(section(config(4, 3)));
    const agents = screen.getByRole("spinbutton", { name: labels.settingsMaxAgents });
    await user.clear(agents);
    await user.type(agents, "7");
    unmount();

    render(<ConcurrencySection labels={labels} workspace="/projects/other" config={config(4, 3)} onConfigChanged={vi.fn()} onError={vi.fn()} />);
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxAgents })).toHaveValue(4);
    expect(draftStore.editors(WORKSPACE)).toEqual(["concurrency"]);
  });

  it("offers the defaults only when the limits differ from them, and Discard drops the edit", async () => {
    const user = userEvent.setup();
    const { rerender } = render(section(config(16, 8)));
    expect(screen.queryByRole("button", { name: labels.draftRestoreDefaults })).toBeNull();
    expect(screen.queryByRole("button", { name: labels.draftDiscard })).toBeNull();

    rerender(section(config(8, 6)));
    await user.click(screen.getByRole("button", { name: labels.draftRestoreDefaults }));
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxAgents })).toHaveValue(16);
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxChildren })).toHaveValue(8);
    expect(screen.getByRole("button", { name: labels.save })).toBeEnabled();

    await user.click(screen.getByRole("button", { name: labels.draftDiscard }));
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxAgents })).toHaveValue(8);
    await waitFor(() => expect(screen.queryByRole("button", { name: labels.save })).toBeNull());
  });

  it("reloads after a conflicting save and reports the error", async () => {
    const user = userEvent.setup();
    const onConfigChanged = vi.fn();
    const onError = vi.fn();
    // Wails rejects with the Go error's text.
    mocks.saveConcurrency.mockRejectedValue("config file changed since it was read: /home/lumencortex.json");
    render(section(config(4, 3), onConfigChanged, onError));

    const agents = screen.getByRole("spinbutton", { name: labels.settingsMaxAgents });
    await user.clear(agents);
    await user.type(agents, "6");
    await user.click(screen.getByRole("button", { name: labels.save }));

    expect(onConfigChanged).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(expect.stringContaining("config file changed"));
    // Nothing was written: the edit is still there to save again against the reloaded file.
    expect(screen.getByRole("spinbutton", { name: labels.settingsMaxAgents })).toHaveValue(6);
  });

  it("offers nothing to edit before Core's first configuration answer", () => {
    const placeholder = config(0, 0);
    placeholder.concurrency = {
      current: { maxAgents: 0, maxChildrenPerParent: 0 },
      default: { maxAgents: 0, maxChildrenPerParent: 0 },
      max: { maxAgents: 0, maxChildrenPerParent: 0 },
    };
    const { container } = render(section(placeholder));
    expect(container).toBeEmptyDOMElement();
  });
});
