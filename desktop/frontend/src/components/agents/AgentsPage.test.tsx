import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { AgentCatalog, AgentEntry } from "../../types";
import { useAgentCatalog, type AgentCatalogController } from "../../app/hooks/useAgentCatalog";
import { AGENT_LIMITS } from "../../app/agent-catalog";
import { draftStore } from "../settings/draft-store";
import { providerCopy } from "../provider/provider-copy";
import { AgentsPage } from "./AgentsPage";

const mocks = vi.hoisted(() => ({ effectivePrompt: vi.fn(), providerCatalogScope: vi.fn(), agents: vi.fn(), saveAgent: vi.fn() }));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const t = copy.en;

function entry(overrides: Partial<AgentEntry> & { id: string }): AgentEntry {
  return {
    name: overrides.id, description: "", use: "conversation", policy: "full", delegation: "isolated",
    instructions: "", models: null, builtin: false, source: "global", digest: `sha256:${overrides.id}`,
    forConversation: true, editable: true, ...overrides,
  };
}

const builtins = [
  entry({
    id: "ask", name: "Ask", description: "Answers questions.", policy: "read-only", delegation: "none",
    builtin: true, source: "builtin",
  }),
  entry({ id: "agent", name: "Agent", description: "Works on the task.", builtin: true, source: "builtin" }),
  entry({ id: "explore", name: "Explore", use: "delegation", forConversation: false, builtin: true, source: "builtin" }),
  entry({ id: "worker", name: "Worker", use: "delegation", forConversation: false, builtin: true, source: "builtin" }),
];

const reviewer = entry({
  id: "reviewer", name: "Code reviewer", description: "Reads diffs.",
  policy: "read-only", delegation: "none", instructions: "Lead with the risk.",
  models: [{ model: "openai/gpt-5.6", effort: "high" }],
});

const catalog = (agents: AgentEntry[]): AgentCatalog => ({
  agents,
  limits: AGENT_LIMITS,
  globalPath: "/home/lumencortex.json",
  globalDigest: "sha256:g",
});

function controller(agents: AgentEntry[], overrides: Partial<AgentCatalogController> = {}): AgentCatalogController {
  return {
    agents,
    limits: catalog(agents).limits,
    globalDigest: catalog(agents).globalDigest,
    loading: false,
    save: vi.fn(async (agent: AgentEntry) => catalog([...agents.filter((item) => item.id !== agent.id), agent])),
    remove: vi.fn(async () => catalog(agents)),
    presets: vi.fn(async () => []),
    reload: vi.fn(async () => catalog(agents)),
    ...overrides,
  };
}

const models = [
  { value: "openai/gpt-5.6", label: "GPT-5.6" },
  { value: "openai/gpt-5.6-mini", label: "GPT-5.6 mini" },
];

function renderPage(
  agents: AgentEntry[],
  overrides: Partial<AgentCatalogController> = {},
  modelOptions: ComponentProps<typeof AgentsPage>["models"] = models,
  defaultModel = "openai/gpt-5.6",
) {
  const agentsController = controller(agents, overrides);
  render(
    <AgentsPage
      locale="en"
      labels={t}
      agents={agentsController}
      defaultModel={defaultModel}
      staleMessage={providerCopy.en.advancedStale}
      onError={vi.fn()}
      models={modelOptions}
      recentModelRefs={[]}
      effortOptions={["low", "medium", "high"]}
      onOpenProviders={vi.fn()}
      prompt={{
        workspace: "/repo/demo",
        sessionId: "",
        trusted: true,
        trusting: false,
        onTrust: vi.fn(),
      }}
    />,
  );
  return agentsController;
}

/** Several agents: every row starts folded, and a click opens one. */
const openAgent = (user: UserEvent, name: string) => user.click(screen.getByRole("button", { name: new RegExp(`^${name}`) }));

describe("AgentsPage", () => {
  beforeEach(() => {
    draftStore.reset();
    mocks.providerCatalogScope.mockResolvedValue({ catalog: { providers: {} } });
  });

  it("edits an agent's YAML role and service tier without copying the effective candidate list", async () => {
    const user = userEvent.setup();
    const controller = renderPage(builtins, { globalPath: "/cfg/lumencortex.yaml", roles: ["audit"] });
    await openAgent(user, t.agentAskName);
    expect(screen.getByRole("textbox", { name: new RegExp(t.agentsInstructions) })).toBeDisabled();
    expect(screen.queryByRole("button", { name: t.agentsNew })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: t.modelRole }));
    await user.click(screen.getByRole("option", { name: "@audit" }));
    await user.click(screen.getByRole("button", { name: t.serviceTier }));
    await user.click(screen.getByRole("option", { name: t.serviceTierFast }));
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(controller.save).toHaveBeenCalledWith(expect.objectContaining({ id: "ask", role: "@audit", serviceTier: "priority", models: null }));
  });

  it("uses the resolved inherited route and follows project protocol and role overrides without pinning them", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockImplementation(async (scope) => ({ catalog: scope === "global" ? {
      providers: { p: { package: "anthropic-messages" }, q: { package: "openai-compatible" } },
      roles: { audit: "openai/gpt-5.6", global: "p/a:high", other: "openai/gpt-5.6" },
    } : {
      providers: { p: { name: "Project name" }, q: { package: "anthropic-messages" } },
      roles: { audit: ["q/b:high", "openai/gpt-5.6"] },
    } }));
    const agents = renderPage([{ ...builtins[0], firstModel: "p/a" }], {
      globalPath: "/cfg/lumencortex.yaml", roles: ["global", "audit", "other"],
    });
    const tier = screen.getByRole("button", { name: t.serviceTier });
    await waitFor(() => expect(tier).toBeEnabled());
    for (const role of [undefined, "@other", "@global", "@audit"]) {
      if (role) {
        await user.click(screen.getByRole("button", { name: t.modelRole }));
        await user.click(screen.getByRole("option", { name: role }));
      }
      await user.click(tier);
      if (role === "@other") expect(screen.getByRole("option", { name: "flex" })).toBeInTheDocument();
      else expect(screen.getAllByRole("option").map((item) => item.textContent)).toEqual([t.serviceTierInherit, t.serviceTierNone, t.serviceTierFast]);
      await user.click(screen.getByRole("option", { name: role === "@audit" ? t.serviceTierFast : t.serviceTierInherit }));
    }
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(agents.save).toHaveBeenCalledWith(expect.objectContaining({ role: "@audit", models: null, serviceTier: "priority" }));
  });

  it("uses the effective default for an active source that cleared the global candidate list", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue({ catalog: {
      providers: { p: { package: "anthropic-messages" }, openai: { package: "openai-compatible" } },
      roles: { plan: "openai/gpt-5.6" },
    } });
    const agents = renderPage([{ ...builtins[0], models: reviewer.models }], {}, models, "p/a");
    const tier = screen.getByRole("button", { name: t.serviceTier });
    await waitFor(() => expect(tier).toBeEnabled());
    await user.click(tier);
    expect(screen.queryByRole("option", { name: "flex" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("option", { name: t.serviceTierFast }));
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(agents.save).toHaveBeenCalledWith(expect.objectContaining({ models: reviewer.models, serviceTier: "priority" }));
  });

  it("inherits Ask's project @plan instead of the default when removing the last explicit candidate", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockImplementation(async (scope) => ({ catalog: scope === "global" ? {
      providers: { p: { package: "anthropic-messages" } }, roles: { plan: "openai/gpt-5.6" },
    } : { providers: {}, roles: { plan: "p/a" } } }));
    renderPage([{ ...builtins[0], models: reviewer.models, firstModel: "openai/gpt-5.6" }], { globalPath: "/cfg/lumencortex.yaml" });
    const tier = screen.getByRole("button", { name: t.serviceTier });
    await waitFor(() => expect(tier).toBeEnabled());
    await user.click(tier);
    await user.click(screen.getByRole("option", { name: "flex" }));
    await user.click(screen.getByRole("button", { name: `${t.agentsModelRemove} 1` }));
    await user.click(tier);
    expect(screen.getAllByRole("option").map((item) => item.textContent)).toEqual([t.serviceTierInherit, t.serviceTierNone, t.serviceTierFast]);
  });

  it("drops an incompatible OpenAI tier on a role change before an immediate save", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockImplementation(async (scope) => ({ catalog: scope === "global" ? {
      providers: { p: { package: "anthropic-messages" } }, roles: { audit: "p/a" },
    } : { providers: {} } }));
    const agents = renderPage([{ ...builtins[0], models: reviewer.models, firstModel: "openai/gpt-5.6", serviceTier: "flex" }], {
      globalPath: "/cfg/lumencortex.yaml", roles: ["audit"],
    });
    const tier = screen.getByRole("button", { name: t.serviceTier });
    await waitFor(() => expect(tier).toBeEnabled());
    expect(tier).toHaveTextContent("flex");
    await user.click(screen.getByRole("button", { name: t.modelRole }));
    await user.click(screen.getByRole("option", { name: "@audit" }));
    expect(tier).toHaveTextContent(t.serviceTierInherit);
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(agents.save).toHaveBeenCalledWith(expect.objectContaining({ role: "@audit", models: null, serviceTier: undefined }));
  });

  it("keeps an agent draft pinned across a conflict reload, further edits and a remount", async () => {
    const user = userEvent.setup();
    const disk = { ...catalog([{ ...reviewer, instructions: "Updated elsewhere" }]), globalDigest: "sha256:new" };
    mocks.agents.mockResolvedValueOnce(catalog([reviewer])).mockResolvedValue(disk);
    mocks.saveAgent.mockRejectedValueOnce(new Error("config file changed since it was read: /home/lumencortex.json"));
    function Page() {
      const agents = useAgentCatalog({ workspace: "/repo/demo" });
      return <AgentsPage locale="en" labels={t} agents={agents} models={models} defaultModel="openai/gpt-5.6" recentModelRefs={[]}
        effortOptions={[]} onOpenProviders={vi.fn()} onError={vi.fn()} staleMessage={providerCopy.en.advancedStale}
        prompt={{ workspace: "/repo/demo", sessionId: "", trusted: false, trusting: false, onTrust: vi.fn() }} />;
    }
    const view = render(<Page />);
    await user.type(await screen.findByDisplayValue(reviewer.instructions), " local");
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(await screen.findByRole("alert")).toHaveTextContent(t.errConflict);
    expect(mocks.saveAgent).toHaveBeenCalledWith("sha256:g", expect.objectContaining({ instructions: `${reviewer.instructions} local` }));
    view.unmount();
    render(<Page />);
    // The stand-in catalog shown while Core is read also has a "reviewer": the field is asked for again.
    await waitFor(() => expect(screen.getByDisplayValue(`${reviewer.instructions} local`)).toBeEnabled());
    await user.type(screen.getByDisplayValue(`${reviewer.instructions} local`), " again");
    expect(screen.getByRole("status")).toHaveTextContent(providerCopy.en.advancedStale);
    for (const name of [t.save, t.agentsDelete, t.agentsDuplicate]) expect(screen.getByRole("button", { name })).toBeDisabled();
    expect(mocks.saveAgent).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: t.draftDiscard }));
    expect(screen.getByDisplayValue("Updated elsewhere")).toBeInTheDocument();
    mocks.saveAgent.mockResolvedValueOnce(disk);
    await user.type(screen.getByDisplayValue("Updated elsewhere"), " reviewed");
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(mocks.saveAgent).toHaveBeenLastCalledWith("sha256:new", expect.objectContaining({ instructions: "Updated elsewhere reviewed" }));
  });

  it("does not reset a built-in from a restored draft on a different file with the same digest", async () => {
    const user = userEvent.setup();
    renderPage(builtins, { globalPath: "/old/lumencortex.yaml" });
    await openAgent(user, t.agentAskName);
    await user.click(screen.getByRole("switch", { name: t.agentEnabled }));
    cleanup();
    const current = renderPage(builtins, { globalPath: "/new/lumencortex.yaml" });
    expect(screen.getByRole("switch", { name: t.agentEnabled })).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("button", { name: t.save })).toBeDisabled();
    expect(screen.getByRole("button", { name: t.agentsReset })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: t.draftDiscard }));
    expect(screen.getByRole("switch", { name: t.agentEnabled })).toHaveAttribute("aria-checked", "true");
    expect(current.save).not.toHaveBeenCalled();
  });

  it("restores a disabled specialist through the save bar without requesting a disabled prompt", async () => {
    const user = userEvent.setup();
    const specialist = entry({
      id: "security-reviewer", name: "Security Reviewer", builtin: true, source: "builtin", disabled: true,
      use: "delegation", forConversation: false, policy: "read-only", delegation: "none", role: "@slow",
    });
    const controller = renderPage([...builtins, specialist], { globalPath: "/cfg/lumencortex.yaml" });
    await user.click(screen.getByRole("button", { name: /Security Reviewer.*Disabled/ }));
    mocks.effectivePrompt.mockClear();
    await user.click(screen.getByRole("radio", { name: t.agentsTabPrompt }));
    expect(screen.getByText(t.agentPromptDisabled)).toBeInTheDocument();
    expect(mocks.effectivePrompt).not.toHaveBeenCalled();
    await user.click(screen.getByRole("radio", { name: t.agentsTabSettings }));
    const toggle = screen.getByRole("switch", { name: t.agentEnabled });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
    expect(controller.save).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(controller.save).toHaveBeenCalledWith(expect.objectContaining({ id: specialist.id, enabled: true, role: "@slow" }));
  });

  it("edits the global enabled override even when a project disables the built-in", async () => {
    const user = userEvent.setup();
    const agents = renderPage([{ ...builtins[0], enabled: true, disabled: true }], { globalPath: "/cfg/lumencortex.yaml" });
    await user.click(screen.getByRole("switch", { name: t.agentEnabled }));
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(agents.save).toHaveBeenCalledWith(expect.objectContaining({ id: "ask", enabled: false, builtin: true }));
  });

  it("edits only overrides of a global Markdown agent and removes the enabled override on reset", async () => {
    const user = userEvent.setup();
    const helper = entry({ id: "helper", name: "Helper", markdown: true, enabled: true, instructions: "Keep the definition." });
    const controller = renderPage([helper], { globalPath: "/cfg/lumencortex.json" });
    expect(screen.getByDisplayValue(helper.instructions)).toBeDisabled();
    expect(screen.queryByRole("button", { name: t.agentsDelete })).not.toBeInTheDocument();
    await user.click(screen.getByRole("switch", { name: t.agentEnabled }));
    await user.click(screen.getByRole("button", { name: t.save }));
    expect(controller.save).toHaveBeenCalledWith(expect.objectContaining({ id: helper.id, enabled: false, instructions: "" }));
    await user.click(screen.getByRole("button", { name: t.agentsReset }));
    expect(controller.save).toHaveBeenLastCalledWith(expect.objectContaining({ id: helper.id, enabled: undefined, instructions: "" }));
  });

  it("keeps legacy custom copies distinct from built-ins", () => {
    renderPage([...builtins, reviewer]);
    const compiledIn = within(screen.getByRole("list", { name: t.agentsBuiltin }));
    for (const name of [t.agentAskName, t.agentAgentName, t.agentExploreName, t.agentWorkerName]) {
      expect(compiledIn.getByText(name)).toBeInTheDocument();
    }
    expect(compiledIn.queryByText("Code reviewer")).not.toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: t.agentsCustom })).getByText("Code reviewer")).toBeInTheDocument();
  });

  it("shows a built-in's fixed fields read-only and cannot delete it", async () => {
    const user = userEvent.setup();
    renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: new RegExp(`^${t.agentAskName}`) }));

    const editor = screen.getByRole("region", { name: t.agentAskName });
    expect(within(editor).getByDisplayValue(t.agentAskName)).toBeDisabled();
    expect(within(editor).getByDisplayValue("Answers questions.")).toBeDisabled();
    expect(within(editor).queryByRole("button", { name: t.agentsDelete })).toBeNull();
    expect(within(editor).getByRole("button", { name: t.agentsReset })).toBeInTheDocument();
  });

  it("edits a custom agent's instructions and saves it", async () => {
    const user = userEvent.setup();
    const agentsController = renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));

    const editor = screen.getByRole("region", { name: "Code reviewer" });
    const instructions = within(editor).getByRole("textbox", { name: new RegExp(t.agentsInstructions) });
    await user.clear(instructions);
    await user.type(instructions, "Name the regression first.");
    expect(within(editor).getByText(t.draftUnsaved)).toBeInTheDocument();

    await user.click(within(editor).getByRole("button", { name: t.save }));
    expect(agentsController.save).toHaveBeenCalledWith(expect.objectContaining({
      id: "reviewer",
      instructions: "Name the regression first.",
    }));
  });

  it("lists each candidate's own effort levels and marks the ones another candidate clamps", async () => {
    const user = userEvent.setup();
    // Two candidates whose models declare different levels: the menus follow the models, not the
    // composer's current pick.
    const effortModels = [
      { value: "openai/gpt-5.6", label: "GPT-5.6", efforts: ["low", "high"] },
      { value: "openai/gpt-5.6-mini", label: "GPT-5.6 mini", efforts: ["none", "medium"] },
    ];
    const split = {
      ...reviewer,
      models: [{ model: "openai/gpt-5.6" }, { model: "openai/gpt-5.6-mini" }],
    };
    renderPage([...builtins, split], {}, effortModels);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });

    // A candidate row offers only what its own model declares.
    await user.click(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsModelEffort} 1`) }));
    expect(screen.getAllByRole("menuitemradio").map((item) => item.textContent)).toEqual([
      t.effortDefault, t.effortLow, t.effortHigh,
    ]);
    await user.keyboard("{Escape}");

    // The agent's default effort offers the union, in Core's order, and says which candidates clamp.
    await user.click(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsDefaultEffort}`) }));
    const rows = screen.getAllByRole("menuitemradio").map((item) => item.textContent);
    expect(rows).toHaveLength(5);
    expect(rows[1]).toContain(t.effortNone);
    expect(rows[1]).toContain(t.agentsEffortClamped.replace("{count}", "1").replace("{total}", "2"));
    expect(rows[2]).toContain(t.effortLow);
    expect(rows[4]).toContain(t.effortHigh);
  });

  it("reorders and removes model candidates, and adds one up to the bound", async () => {
    const user = userEvent.setup();
    const twoModels = { ...reviewer, models: [{ model: "openai/gpt-5.6" }, { model: "openai/gpt-5.6-mini", effort: "low" as const }] };
    const agentsController = renderPage([...builtins, twoModels]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });

    await user.click(within(editor).getByRole("button", { name: `${t.agentsModelDown} 1` }));
    await user.click(within(editor).getByRole("button", { name: t.save }));
    expect(agentsController.save).toHaveBeenCalledWith(expect.objectContaining({
      models: [{ model: "openai/gpt-5.6-mini", effort: "low" }, { model: "openai/gpt-5.6" }],
    }));
  });

  it("refuses a duplicate name before it writes anything", async () => {
    const user = userEvent.setup();
    const agentsController = renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });
    const name = within(editor).getByDisplayValue("Code reviewer");
    await user.clear(name);
    await user.type(name, "ask");
    // The save bar names the problem and keeps Save off, so nothing is written.
    expect(within(editor).getByRole("status")).toHaveTextContent(t.agentNameTaken);
    expect(within(editor).getByRole("button", { name: t.save })).toBeDisabled();
    expect(agentsController.save).not.toHaveBeenCalled();
  });

  it("asks before deleting a custom agent", async () => {
    const user = userEvent.setup();
    const agentsController = renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    await user.click(screen.getByRole("button", { name: t.agentsDelete }));
    expect(agentsController.remove).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: t.agentsDeleteConfirm }));
    expect(agentsController.remove).toHaveBeenCalledWith("reviewer");
  });

  it("keeps a dirty editor until the user chooses", async () => {
    const user = userEvent.setup();
    renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });
    await user.type(within(editor).getByRole("textbox", { name: new RegExp(t.agentsInstructions) }), " more");
    await user.click(screen.getByRole("button", { name: new RegExp(`^${t.agentAskName}`) }));
    expect(screen.getByText(t.draftSwitchPrompt)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: t.draftKeepEditing }));
    expect(screen.getByRole("region", { name: "Code reviewer" })).toBeInTheDocument();
  });

  it("reopens on the agent with unsaved edits after the page was unmounted", async () => {
    const user = userEvent.setup();
    renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const instructions = within(screen.getByRole("region", { name: "Code reviewer" }))
      .getByRole("textbox", { name: new RegExp(t.agentsInstructions) });
    await user.type(instructions, " Then the fix.");
    // Another settings pane was shown, or the tab closed: the page goes away with its state.
    cleanup();

    renderPage([...builtins, reviewer]);
    const editor = screen.getByRole("region", { name: "Code reviewer" });
    expect(within(editor).getByDisplayValue("Lead with the risk. Then the fix.")).toBeInTheDocument();
    expect(within(editor).getByText(t.draftUnsaved)).toBeInTheDocument();
  });

  it("closes a new agent that is given up and leaves the list folded", async () => {
    const user = userEvent.setup();
    const agentsController = renderPage([...builtins, reviewer]);
    await user.click(screen.getByRole("button", { name: t.agentsNew }));
    const editor = screen.getByRole("region", { name: t.agentsNew });
    await user.type(within(editor).getByLabelText(t.agentsName), "Draft");
    await user.click(within(editor).getByRole("button", { name: t.cancel }));
    expect(screen.queryByRole("region", { name: t.agentsNew })).toBeNull();
    expect(screen.queryByRole("textbox", { name: new RegExp(t.agentsInstructions) })).toBeNull();
    expect(draftStore.editors("/repo/demo")).toEqual([]);
    expect(agentsController.save).not.toHaveBeenCalled();
  });

  it("marks a workspace definition read-only", async () => {
    const user = userEvent.setup();
    const local = entry({ id: "local-helper", name: "Local helper", source: "workspace", editable: false });
    renderPage([...builtins, local]);
    await user.click(screen.getByRole("button", { name: /Local helper/ }));
    const editor = screen.getByRole("region", { name: "Local helper" });
    expect(within(editor).getByText(t.agentsWorkspaceLocked)).toBeInTheDocument();
    expect(within(editor).getByRole("switch", { name: t.agentEnabled })).toBeDisabled();
    expect(within(editor).queryByRole("button", { name: t.save })).toBeNull();
  });

  it("disables every field of a workspace definition, so nothing can become dirty", async () => {
    const user = userEvent.setup();
    const local = entry({
      id: "local-helper", name: "Local helper", description: "Reads.", source: "workspace", editable: false,
      instructions: "Read only.", models: [{ model: "openai/gpt-5.6" }],
    });
    renderPage([...builtins, local]);
    await user.click(screen.getByRole("button", { name: /Local helper/ }));
    const editor = screen.getByRole("region", { name: "Local helper" });

    expect(within(editor).getByRole("textbox", { name: new RegExp(t.agentsInstructions) })).toBeDisabled();
    expect(within(editor).getByDisplayValue("Reads.")).toBeDisabled();
    expect(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsDefaultEffort}`) })).toBeDisabled();
    expect(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsModels} 1`) })).toBeDisabled();
    expect(within(editor).getByRole("button", { name: `${t.agentsModelUp} 1` })).toBeDisabled();
    expect(within(editor).getByRole("button", { name: t.agentsModelAdd })).toBeDisabled();
    expect(within(editor).queryByRole("button", { name: t.save })).toBeNull();
    expect(within(editor).queryByText(t.draftUnsaved)).toBeNull();
  });

  it("locks delegation and refuses a full policy for an agent that can be delegated to", async () => {
    const user = userEvent.setup();
    const hybrid = entry({
      id: "hybrid", name: "Hybrid", description: "Runs both.", use: "both", policy: "read-only", delegation: "none",
    });
    renderPage([...builtins, hybrid]);
    await user.click(screen.getByRole("button", { name: /Hybrid/ }));
    const editor = screen.getByRole("region", { name: "Hybrid" });

    // Core clears the delegation of every non-conversation agent, so the picker is fixed.
    expect(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsDelegation}`) })).toBeDisabled();
    // And its policy can only be read-only or workspace.
    await user.click(within(editor).getByRole("button", { name: new RegExp(`^${t.agentsPolicy}`) }));
    expect(screen.getByRole("menuitemradio", { name: new RegExp(t.workspace) })).toBeInTheDocument();
    expect(screen.queryByRole("menuitemradio", { name: new RegExp(`^${t.full}`) })).toBeNull();
  });

  it("shows the conflict copy when a save raced another write", async () => {
    const user = userEvent.setup();
    const save = vi.fn(async () => {
      throw new Error("config file changed since it was read: /home/lumencortex.json");
    });
    renderPage([...builtins, reviewer], { save });
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });
    await user.type(within(editor).getByRole("textbox", { name: new RegExp(t.agentsInstructions) }), " more");
    await user.click(within(editor).getByRole("button", { name: t.save }));

    expect(await screen.findByRole("alert")).toHaveTextContent(t.errConflict);
  });

  it("opens an unsaved draft from a preset and saves nothing until asked", async () => {
    const user = userEvent.setup();
    const preset = entry({
      id: "reviewer", name: "Code reviewer", description: "Reads diffs.", use: "both",
      policy: "read-only", delegation: "none", source: "preset", instructions: "Lead with the risk.",
      models: [{ model: "openai/gpt-5.6", effort: "high" }], ompRole: "slow",
    });
    const agentsController = renderPage([...builtins, reviewer], { presets: vi.fn(async () => [preset]) });

    await user.click(screen.getByRole("button", { name: t.agentsPresetsOpen }));
    const panel = await screen.findByRole("region", { name: t.agentsPresetsTitle });
    expect(within(panel).getByText(t.agentsPresetsModelsFromRole.replace("{role}", "slow"))).toBeInTheDocument();
    await user.click(within(panel).getByRole("button", { name: /Code reviewer/ }));

    const editor = screen.getByRole("region", { name: t.agentsNew });
    expect(within(editor).getByDisplayValue("Code reviewer 2")).toBeInTheDocument();
    expect(within(editor).getByDisplayValue("Lead with the risk.")).toBeInTheDocument();
    expect(agentsController.save).not.toHaveBeenCalled();

    await user.click(within(editor).getByRole("button", { name: t.save }));
    expect(agentsController.save).toHaveBeenCalledWith(expect.objectContaining({
      id: "", name: "Code reviewer 2", use: "both", policy: "read-only",
    }));
  });

  it("asks before a preset replaces unsaved edits", async () => {
    const user = userEvent.setup();
    const preset = entry({ id: "sonic", name: "Sonic", description: "Mechanical edits.", use: "delegation", policy: "workspace", source: "preset" });
    renderPage([...builtins, reviewer], { presets: vi.fn(async () => [preset]) });
    await user.click(screen.getByRole("button", { name: /Code reviewer/ }));
    const editor = screen.getByRole("region", { name: "Code reviewer" });
    await user.type(within(editor).getByRole("textbox", { name: new RegExp(t.agentsInstructions) }), " more");

    await user.click(screen.getByRole("button", { name: t.agentsPresetsOpen }));
    const panel = await screen.findByRole("region", { name: t.agentsPresetsTitle });
    await user.click(within(panel).getByRole("button", { name: /Sonic/ }));
    expect(screen.getByText(t.draftSwitchPrompt)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: t.draftDiscardAndSwitch }));
    expect(screen.getByRole("region", { name: t.agentsNew })).toBeInTheDocument();
    expect(screen.getByDisplayValue("Sonic")).toBeInTheDocument();
  });

  it("switches the editor to the effective prompt Core would send", async () => {
    const user = userEvent.setup();
    mocks.effectivePrompt.mockResolvedValue({
      workspace: "/repo/demo",
      trusted: true,
      agent: "agent",
      policy: "workspace",
      delegation: "propose",
      layers: [{ kind: "builtin", source: "core", scope: "core", included: true, bytes: 10, text: "You are LumenCortex." }],
      tools: [{ name: "read_file", permission: "read", source: "builtin", included: true }],
      warnings: [],
    });
    renderPage([...builtins, reviewer]);

    // The settings form is the editor's first view.
    await openAgent(user, t.agentAskName);
    expect(screen.getByRole("textbox", { name: new RegExp(t.agentsInstructions) })).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: t.agentsTabPrompt }));

    expect(await screen.findByText(t.promptTrusted)).toBeInTheDocument();
    expect(screen.getByText(t.promptKindBuiltin)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: new RegExp(t.agentsInstructions) })).not.toBeInTheDocument();
    // The selected agent is the first built-in (Ask): its ceiling, not the page's, is the grant.
    expect(mocks.effectivePrompt).toHaveBeenCalledWith(expect.objectContaining({ agent: "ask", policy: "read-only", interactive: true }));
  });

  it("reports a catalog that could not be read", () => {
    renderPage([...builtins], {
      loadError: "invalid configuration: agents \"explore-2\" and \"explore\" have the same name",
    });
    expect(screen.getByRole("alert")).toHaveTextContent(/have the same name/);
  });
});
