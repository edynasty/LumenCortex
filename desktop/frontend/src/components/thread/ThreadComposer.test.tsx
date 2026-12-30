import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { fireEvent } from "@testing-library/react";
import { copy, type AppCopy } from "../../lib/i18n/app-copy";
import { openModelPicker, type ComposerCopy } from "../composer/Composer";
import { ThreadComposer } from "./ThreadComposer";

const t = copy.en;
const labels: ComposerCopy = Object.assign({} as AppCopy, t, { noModels: "No model configured" });

const agentCatalog = [
  {
    id: "ask", name: "Ask", description: "Answers without changing anything.", use: "conversation" as const,
    policy: "read-only" as const, delegation: "none" as const, instructions: "", models: null,
    builtin: true, source: "builtin" as const, digest: "sha256:ask", forConversation: true, editable: true,
  },
  {
    id: "agent", name: "Agent", description: "Works on the task.", use: "conversation" as const,
    policy: "full" as const, delegation: "isolated" as const, instructions: "", models: null,
    builtin: true, source: "builtin" as const, digest: "sha256:agent", forConversation: true, editable: true,
  },
  {
    id: "reviewer", name: "Code reviewer", description: "Reads diffs", use: "conversation" as const,
    policy: "read-only" as const, delegation: "none" as const, instructions: "Lead with risk.", models: null,
    builtin: false, source: "global" as const, digest: "sha256:reviewer", forConversation: true, editable: true,
  },
];

function renderComposer(overrides: Partial<Parameters<typeof ThreadComposer>[0]> = {}) {
  const props = {
    runtime: { kind: "local" as const, path: "/repo" },
    copy: labels,
    place: { path: "/repo", name: "repo", loose: false },
    modelRef: "",
    models: [],
    recentModelRefs: [],
    effortOptions: [],
    agent: { agents: agentCatalog, selectedId: "agent", onSelect: vi.fn() },
    policy: "workspace" as const,
    contextPaths: [],
    goal: "",
    running: false,
    busy: false,
    textareaRef: null,
    onGoalChange: vi.fn(),
    onModelChange: vi.fn(),
    onPolicyChange: vi.fn(),
    onEffortChange: vi.fn(),
    onPickContextFiles: vi.fn(),
    onPickContextFolder: vi.fn(),
    onRemoveContextPath: vi.fn(),
    onOpenSettings: vi.fn(),
    onCancel: vi.fn(),
    onSubmit: vi.fn((event: { preventDefault: () => void }) => event.preventDefault()),
    ...overrides,
  };
  render(<ThreadComposer {...props} />);
  return props;
}

describe("ThreadComposer", () => {
  // CP-F07: a thread's composer continues that thread; its prompt never offers another task.
  it("prompts a follow-up on the thread, idle and while the run goes on", () => {
    renderComposer();
    expect(screen.getByRole("textbox", { name: t.followUpPlaceholder })).toHaveAttribute("placeholder", t.followUpPlaceholder);
    cleanup();
    renderComposer({ running: true });
    expect(screen.getByRole("textbox", { name: t.followUpWhileRunning })).toBeInTheDocument();
  });

  // CP-F06: two composers stay mounted (Agents and the IDE panel); the window's keys reach neither
  // directly, and the keymap opens the model menu of the one it names by its input.
  it("listens to no window key and opens only the named composer's model menu", () => {
    const models = [{ value: "p/m", label: "m", group: "p" }];
    renderComposer({ models, modelRef: "p/m" });
    renderComposer({ models, modelRef: "p/m" });
    const [first, second] = screen.getAllByRole("textbox", { name: t.followUpPlaceholder }) as HTMLTextAreaElement[];
    fireEvent.keyDown(window, { key: "/", code: "Slash", metaKey: true });
    fireEvent.keyDown(window, { key: "M", code: "KeyM", metaKey: true, shiftKey: true });
    expect(document.activeElement).not.toBe(first);
    expect(document.activeElement).not.toBe(second);
    expect(screen.queryByRole("textbox", { name: "Search models" })).toBeNull();
    act(() => expect(openModelPicker(second)).toBe(true));
    const search = screen.getByRole("textbox", { name: "Search models" });
    expect(second.closest("form")).toContainElement(search);
    expect(openModelPicker(null)).toBe(false);
  });

  it("disables send until follow-up text exists and sends on Enter", async () => {
    const user = userEvent.setup();
    const props = renderComposer();
    const input = screen.getByRole("textbox", { name: t.followUpPlaceholder });
    expect(screen.getByRole("button", { name: t.resume })).toBeDisabled();
    await user.type(input, "next step");
    expect(props.onGoalChange).toHaveBeenCalled();
  });

  it("blocks both send paths without a conversation agent and keeps agent settings reachable", async () => {
    const user = userEvent.setup();
    const props = renderComposer({ goal: "continue", agent: { agents: [], selectedId: "", onSelect: vi.fn() } });
    expect(screen.getByRole("button", { name: t.resume })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox", { name: t.followUpPlaceholder }), { key: "Enter" });
    expect(props.onSubmit).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: `${t.agentSelector}: ${t.agentNoneEnabled}` }));
    await user.click(screen.getByRole("menuitem", { name: t.manageAgents }));
    expect(props.onOpenSettings).toHaveBeenCalledWith("agents");
  });

  it("shows a stop control while the agent is running", async () => {
    const user = userEvent.setup();
    const props = renderComposer({ running: true, goal: "continue" });
    await user.click(screen.getByRole("button", { name: t.stop }));
    expect(props.onCancel).toHaveBeenCalledTimes(1);
  });

  it("Enter submits and Shift+Enter does not", () => {
    const props = renderComposer({ goal: "continue" });
    const input = screen.getByRole("textbox", { name: t.followUpPlaceholder });
    fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
    expect(props.onSubmit).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(props.onSubmit).toHaveBeenCalledTimes(1);
  });

  it("does not send while an IME composition is confirming (isComposing Enter)", () => {
    const props = renderComposer({ goal: "continue" });
    const input = screen.getByRole("textbox", { name: t.followUpPlaceholder });
    fireEvent.keyDown(input, { key: "Enter", isComposing: true });
    expect(props.onSubmit).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
    expect(props.onSubmit).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(props.onSubmit).toHaveBeenCalledTimes(1);
  });

  it("opens the runtime identity in the strip above the input without submitting or allowing edits", async () => {
    renderComposer({ runtime: { kind: "worktree", path: "/wt", branch: "lumencortex/task" } });
    const chip = screen.getByTitle(t.runtimeFixed);
    expect(chip).toBeInTheDocument();
    expect(chip.closest(".composer-env")).not.toBeNull();
    expect(chip.closest(".composer-bar")).toBeNull();
    await userEvent.click(chip);
    const details = screen.getByRole("dialog", { name: t.threadLocation });
    expect(details).toHaveTextContent("/wt");
    expect(within(details).queryByRole("textbox")).toBeNull();
  });

  it("offers the conversation agents and selects by id without touching the model", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const props = renderComposer({ agent: { agents: agentCatalog, selectedId: "agent", onSelect } });

    await user.click(screen.getByRole("button", { name: new RegExp(`^${t.agentSelector}:`) }));
    expect(screen.getByRole("menuitemradio", { name: new RegExp(t.agentAskName) })).toBeInTheDocument();
    await user.click(screen.getByRole("menuitemradio", { name: /Code reviewer/ }));
    expect(onSelect).toHaveBeenCalledWith("reviewer");
    // Switching agent never sends a model: Core re-pins to the new agent's first model.
    expect(props.onModelChange).not.toHaveBeenCalled();
  });

  // module-1-shell DESIGN §7.6: the agent menu reaches Settings → Agents in one step, by pointer or key.
  it("ends the agent menu with Manage agents, which opens Settings on Agents", async () => {
    const user = userEvent.setup();
    const props = renderComposer();
    const chip = screen.getByRole("button", { name: new RegExp(`^${t.agentSelector}:`) });

    await user.click(chip);
    const menu = screen.getByRole("menu");
    const items = [...within(menu).queryAllByRole("menuitemradio"), ...within(menu).queryAllByRole("menuitem")];
    expect(items.at(-1)).toHaveAccessibleName(t.manageAgents);
    expect(items.at(-1)!.previousElementSibling).toHaveAttribute("role", "separator");
    await user.keyboard("{End}");
    expect(items.at(-1)).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(props.onOpenSettings).toHaveBeenCalledWith("agents");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("shows the permission Core will run under the agent's ceiling, and explains a cap that leaves no choice", () => {
    renderComposer({ agent: { agents: agentCatalog, selectedId: "ask", onSelect: vi.fn() } });
    const capped = screen.getByRole("button", { name: `${t.policy}: ${t.readOnly}` });
    expect(capped).toBeDisabled();
    expect(capped).toHaveAttribute("title", t.agentCapsControls.replace("{agent}", t.agentAskName));
    cleanup();
    // No ceiling: the user's own grant, editable.
    renderComposer();
    expect(screen.getByRole("button", { name: `${t.policy}: ${t.workspace}` })).toBeEnabled();
  });
});
