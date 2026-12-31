import { StrictMode, useContext } from "react";
import { act, fireEvent, render, renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HarnessCatalogEntry, HarnessDescriptor, HarnessView, Session } from "../../types";
import { AGENT_LIMITS, builtinAgents } from "../../app/agent-catalog";
import { composerModelOptions } from "../../app/model-selection";
import { useAgentCatalog } from "../../app/hooks/useAgentCatalog";
import { useComposerDrafts } from "../../app/hooks/useComposerDraft";
import { useComposerQuotes } from "../../app/hooks/useEditorSelectionQuotes";
import { useConversation } from "../../app/hooks/useConversation";
import { HarnessTerminalContext } from "../terminal/harness-login";
import { HarnessContext, useHarness, useLiveAnswerCommitted } from "../../app/hooks/useHarness";
import { HarnessTurn, LiveHarness, LiveHarnessContext } from "../thread/LiveHarness";
import { Composer } from "./Composer";
import { ComposerStatus } from "./ContextMeter";
import { EnvironmentStrip } from "./EnvironmentStrip";

const rpc = vi.hoisted(() => ({
  listHarnesses: vi.fn(), harnessCatalog: vi.fn(), probeHarness: vi.fn(), harnessState: vi.fn(), answerHarnessPermission: vi.fn(),
  sessionContextWindow: vi.fn(),
  agents: vi.fn(), createHarnessSession: vi.fn(), createSessionWithRuntime: vi.fn(), startAgent: vi.fn(), state: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: rpc }));
const labels = copy.en;
const descriptors = [
  { id: "omp", label: "OMP", loginCommand: "omp login" },
  { id: "agy", label: "Antigravity", loginCommand: "agy acp --login" },
  { id: "opencode", label: "OpenCode", loginCommand: "opencode auth login" },
  { id: "test-agent", label: "Review Agent", loginCommand: "review-cli auth --interactive" },
];
const session: Session = { id: "s", harness: "omp", status: "running", createdAt: "", updatedAt: "", goal: "Read file" };
const config: HarnessView = {
  harness: "omp", status: "ready", configOptions: [
    { id: "model", name: "Model", currentValue: "m", options: [{ value: "m", name: "Model One" }, { value: "m2", name: "Model Two" }] },
    { id: "thinking", name: "Thinking", currentValue: "a", options: [{ value: "a", name: "Low" }, { value: "b", name: "High" }] },
  ],
};

const cached: HarnessCatalogEntry = {
  harness: "omp", label: "OMP", status: "ready", configOptions: [
    { id: "deployment", category: "model", name: "Engine", currentValue: "demo/fast",
      options: [{ value: "demo/fast", name: "Fast" }, { value: "demo/other", name: "Peer only" }] },
    { id: "approval", category: "mode", name: "Permission", currentValue: "full",
      options: [{ value: "full", name: "Full" }, { value: "read", name: "Read" }] },
  ],
};
const agy: HarnessCatalogEntry = {
  ...cached, harness: "agy", label: "Antigravity",
  configOptions: [{ ...cached.configOptions![0], id: "model" }, cached.configOptions![1]],
};

// Real composer -> conversation -> create/start bridge contract, with no daemon or model calls.
function ConversationDraft({ rememberModel, missingKey = false }: { rememberModel: (ref: string) => void; missingKey?: boolean }) {
  const workspace = "/repo";
  const limit = { maxAgents: 2, maxChildrenPerParent: 1 };
  const c = useConversation({
    workspace, workspaceGeneration: 7, sessionId: "", newDraftKey: "draft", sessions: [], activeRunIds: new Set(),
    catalog: useAgentCatalog({ workspace }), drafts: useComposerDrafts(), quoteStore: useComposerQuotes(),
    config: { workspace, trusted: true, model: "demo/fast", failover: [], warnings: [], globalPath: "", globalDigest: "",
      models: [{ ref: "demo/fast", providerName: "Demo", modelName: "Fast", modelID: "fast", context: 1000, output: 100,
        toolCalling: true, inputModalities: ["text"], reasoningFormat: "", apiKeyEnv: "DEMO_KEY", apiKeySet: !missingKey }],
      concurrency: { current: limit, default: limit, max: limit } },
    policy: "read-only", rememberModel, maxSteps: 24, labels, busy: false, setBusy: vi.fn(), setWorkspaceState: vi.fn(),
    setError: vi.fn(), onNotice: vi.fn(), onCreated: vi.fn(), onReviewSent: vi.fn(),
  });
  return <HarnessContext.Provider value={{ ...c.harness, onTrust: vi.fn(), busy: c.busy }}>
    <Composer variant="new" copy={labels} value={c.goal} onValueChange={c.setGoal} onSubmit={c.submit} canSubmit={!!c.goal} busy={c.busy}
      models={composerModelOptions(c.pickerModels, labels)} modelRef={c.modelRef} recentModelRefs={c.recentModelRefs}
      effortOptions={c.effortOptions} agent={c.agent} policy="read-only" contextPaths={[]} attachable
      onModelChange={c.selectModel} onEffortChange={c.setEffort} onPickContextFiles={c.pickContextFiles} onPickContextFolder={c.pickContextFolder}
      onRemoveContextPath={c.removeContextPath} onOpenSettings={vi.fn()} onPolicyChange={vi.fn()} />
  </HarnessContext.Provider>;
}

function Draft({ send, row, opening = false, trusted = true }: { send: () => void; row?: Session; opening?: boolean; trusted?: boolean }) {
  const harness = useHarness("/repo", 1, row?.id ?? "", row, false, trusted, opening);
  return <HarnessContext.Provider value={{ ...harness, onTrust: vi.fn(), busy: opening }}>
    <Composer variant={row ? "thread" : "new"} copy={labels} value="check" canSubmit busy={opening} onValueChange={vi.fn()}
      onSubmit={(e) => { e.preventDefault(); send(); }} models={[]} modelRef="" recentModelRefs={[]} effortOptions={[]}
      agent={{ agents: [], selectedId: "", onSelect: vi.fn() }} policy="workspace" contextPaths={[]} attachable
      onModelChange={vi.fn()} onEffortChange={vi.fn()} onPickContextFiles={vi.fn()} onPickContextFolder={vi.fn()}
      onRemoveContextPath={vi.fn()} onOpenSettings={vi.fn()} onPolicyChange={vi.fn()}
      environment={<EnvironmentStrip variant="new" place={{ path: "/repo", name: "repo", loose: false }} copy={labels}
        runtime="local" disabled={opening} onRuntimeChange={vi.fn()} />} />
  </HarnessContext.Provider>;
}

async function useUnlistedSource(name: string) {
  fireEvent.click(await screen.findByRole("button", { name }));
  expect(rpc.probeHarness).not.toHaveBeenCalled();
  await act(async () => { fireEvent.click(screen.getByRole("button", { name: `Use ${name}` })); });
}

function LiveContent() {
  const view = useContext(LiveHarnessContext);
  return view ? <HarnessTurn view={view} labels={labels} /> : null;
}
function Run({ runId, reconcile, locale = "en" }: { runId: string; reconcile: () => Promise<void>; locale?: keyof typeof copy }) {
  const controls = useHarness("/repo", 1, session.id, session, true, true);
  return <HarnessContext.Provider value={{ ...controls, busy: false, onTrust: vi.fn() }}>
    <LiveHarness key={runId} runId={runId} sessionId={session.id} labels={copy[locale]} reconcile={reconcile}><LiveContent /></LiveHarness>
  </HarnessContext.Provider>;
}

describe("external executor", () => {
  beforeEach(() => {
    for (const method of Object.values(rpc)) method.mockReset();
    rpc.listHarnesses.mockResolvedValue(descriptors);
    rpc.harnessCatalog.mockRejectedValue(new Error("NOT_SUPPORTED"));
    rpc.harnessState.mockResolvedValue({ harness: "omp", status: "idle" });
  });
  afterEach(() => { vi.useRealTimers(); });

  it.each(["omp", "agy", "lcx"])("routes one model click to %s with only that executor's explicit settings", async (target) => {
    localStorage.clear();
    const rememberModel = vi.fn();
    const pending = Promise.withResolvers<HarnessCatalogEntry[]>();
    const rows = [cached, agy, { ...cached, harness: "absent", label: "Absent", status: "missing" }];
    rpc.harnessCatalog.mockResolvedValueOnce(rows).mockReturnValue(pending.promise);
    rpc.agents.mockResolvedValue({ agents: builtinAgents(), limits: AGENT_LIMITS, globalPath: "", globalDigest: "" });
    const created = { ...session, harness: target, status: "created" };
    rpc.createHarnessSession.mockResolvedValue(created);
    rpc.createSessionWithRuntime.mockResolvedValue(created);
    rpc.startAgent.mockResolvedValue({ session: created });
    rpc.state.mockResolvedValue({ workspace: "/repo", sessions: [created], activeRuns: [{ sessionId: created.id, runId: "r" }] });
    render(<ConversationDraft rememberModel={rememberModel} />);
    await act(async () => undefined);
    expect(rpc.harnessCatalog.mock.calls).toEqual([["", 7]]);
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "check" } });
    const chip = screen.getByRole("button", { name: "Model: Fast" });
    fireEvent.click(chip);
    expect(rpc.harnessCatalog).toHaveBeenLastCalledWith("stale", 7);
    expect(screen.getByText(labels.harnessLoadingModels)).toBeVisible();
    expect(screen.queryByText(/Absent/)).toBeNull();
    const list = within(screen.getByRole("listbox"));
    expect(list.getByRole("group", { name: "Demo" })).toBeVisible();
    expect(list.queryByRole("group", { name: "OMP" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "OMP" }));
    expect(list.queryByRole("group", { name: "Demo" })).toBeNull();
    expect(list.queryByRole("option", { selected: true })).toBeNull();
    expect(chip).not.toHaveTextContent("OMP");
    fireEvent.click(within(list.getByRole("group", { name: "OMP" })).getByRole("option", { name: /Fast/ }));
    expect(chip).toHaveTextContent("OMP");
    expect(rememberModel).not.toHaveBeenCalled();
    if (target !== "omp") {
      fireEvent.click(screen.getByRole("button", { name: /^Mode:/ }));
      fireEvent.click(screen.getByRole("menuitemradio", { name: /Read/ }));
      fireEvent.click(chip);
      expect(screen.getByRole("option", { selected: true })).toHaveTextContent("Fast");
      const search = screen.getByRole("textbox", { name: labels.modelSearch });
      fireEvent.change(search, { target: { value: target === "agy" ? "agy" : "LumenCortex" } });
      fireEvent.keyDown(search, { key: "Enter" });
    }
    await act(async () => pending.resolve([cached, agy]));
    expect(screen.getByRole("textbox")).toHaveValue("check");
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: labels.start })); });
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    if (target === "lcx") {
      expect(rememberModel).toHaveBeenCalledExactlyOnceWith("demo/fast");
      expect(rpc.createHarnessSession).not.toHaveBeenCalled();
      expect(rpc.createSessionWithRuntime).toHaveBeenCalledExactlyOnceWith("check", [], "local", "HEAD");
      expect(rpc.startAgent).toHaveBeenCalledExactlyOnceWith(created.id, expect.objectContaining({ modelRef: "demo/fast", policy: "read-only" }));
      expect(rpc.startAgent.mock.calls[0][1]).not.toHaveProperty("harnessSettings");
    } else {
      expect(rememberModel).not.toHaveBeenCalled();
      expect(rpc.createSessionWithRuntime).not.toHaveBeenCalled();
      expect(rpc.createHarnessSession).toHaveBeenCalledExactlyOnceWith("check", [], "local", "HEAD", target, 7);
      expect(rpc.startAgent).toHaveBeenCalledExactlyOnceWith(created.id, {
        harness: target, harnessSettings: [{ id: target === "agy" ? "model" : "deployment", value: "demo/fast" }],
      });
    }
  });

  it("can return from a peer without selecting an ineligible native model", async () => {
    localStorage.clear();
    rpc.harnessCatalog.mockResolvedValue([cached]);
    rpc.agents.mockResolvedValue({ agents: builtinAgents(), limits: AGENT_LIMITS, globalPath: "", globalDigest: "" });
    const rememberModel = vi.fn();
    const user = userEvent.setup();
    render(<ConversationDraft rememberModel={rememberModel} missingKey />);
    const chip = await screen.findByRole("button", { name: /^Model:/ });
    await user.click(chip);
    await user.click(await screen.findByRole("button", { name: "OMP" }));
    await user.click(await screen.findByRole("option", { name: /Peer only/ }));
    expect(chip).toHaveTextContent("OMP");
    await user.click(chip);
    await user.click(screen.getByRole("button", { name: "LumenCortex" }));
    expect(screen.getByRole("option", { name: /Fast/ })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Use LumenCortex" }));
    expect(chip).not.toHaveTextContent("OMP");
    expect(rememberModel).not.toHaveBeenCalled();
    expect(rpc.startAgent).not.toHaveBeenCalled();
  });

  it("browses sources, searches across them and dismisses without committing an executor or losing the draft", async () => {
    const user = userEvent.setup();
    rpc.harnessCatalog.mockResolvedValue([cached, agy]);
    const send = vi.fn();
    render(<Draft send={send} />);
    const chip = screen.getByRole("button", { name: /^Model:/ });
    await user.click(chip);
    const search = screen.getByRole("textbox", { name: labels.modelSearch });
    const omp = await screen.findByRole("button", { name: "OMP" });
    await user.click(omp);
    expect(omp).toHaveAttribute("aria-pressed", "true");
    expect(search).toHaveFocus();
    expect(screen.getByRole("option", { name: /Peer only/ })).toBeEnabled();
    await user.keyboard("other{ArrowDown}");
    expect(screen.getByText(labels.harnessAllSources)).toBeVisible();
    expect(screen.getAllByRole("option", { name: /Peer only/ })).toHaveLength(2);
    await user.clear(search);
    expect(screen.getByRole("group", { name: "OMP" })).toBeVisible();
    await user.keyboard("other{ArrowDown}");
    await user.click(screen.getByRole("button", { name: "Antigravity" }));
    expect(search).toHaveValue("");
    expect(search).not.toHaveAttribute("aria-activedescendant");
    expect(screen.getByRole("group", { name: /Antigravity/ })).toBeVisible();
    await user.keyboard("{Escape}");
    expect(chip).toHaveFocus();
    await user.click(chip);
    expect(screen.getByRole("button", { name: "LumenCortex" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByRole("option")).toBeNull();
    expect(screen.getByRole("textbox", { name: labels.composerPlaceholder })).toHaveValue("check");
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    expect(send).not.toHaveBeenCalled();
  });

  it("starts the model displayed after selecting a cached executor without adopting its permission mode", async () => {
    const [model, mode] = cached.configOptions!;
    rpc.harnessCatalog.mockResolvedValue([{ ...cached, configOptions: [{ ...model, currentValue: "demo/other" }, mode] }]);
    rpc.agents.mockResolvedValue({ agents: builtinAgents(), limits: AGENT_LIMITS, globalPath: "", globalDigest: "" });
    const created = { ...session, status: "created" };
    rpc.createHarnessSession.mockResolvedValue(created);
    rpc.startAgent.mockResolvedValue({ session: created });
    rpc.state.mockResolvedValue({ workspace: "/repo", sessions: [created], activeRuns: [{ sessionId: created.id, runId: "r" }] });
    render(<ConversationDraft rememberModel={vi.fn()} />);
    await act(async () => undefined);
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "check" } });
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: /^Model:/ })); });
    fireEvent.click(screen.getByRole("button", { name: "OMP" }));
    fireEvent.click(screen.getByRole("option", { name: /Peer only/ }));
    expect(screen.getByRole("button", { name: "Model: Peer only" })).toBeVisible();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: labels.start })); });
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    expect(rpc.startAgent).toHaveBeenCalledExactlyOnceWith(created.id, {
      harness: "omp", harnessSettings: [{ id: "deployment", value: "demo/other" }],
    });
  });

  it("keeps the original draft model explicit after switching away and back", async () => {
    rpc.harnessCatalog.mockResolvedValue([cached]);
    const { result } = renderHook(() => useHarness("/repo", 7, "", undefined, false, true));
    await act(async () => undefined);
    act(() => result.current.select("omp"));
    act(() => result.current.change("deployment", "demo/other"));
    expect(result.current.options[0].currentValue).toBe("demo/other");
    act(() => result.current.change("deployment", "demo/fast"));
    expect(result.current.settings).toEqual([{ id: "deployment", value: "demo/fast" }]);
  });

  it("keeps a chosen draft ahead of an earlier peer negotiation and later batch defaults", async () => {
    const probe = Promise.withResolvers<HarnessView>();
    const read = Promise.withResolvers<HarnessCatalogEntry[]>();
    const warm = Promise.withResolvers<HarnessCatalogEntry[]>();
    rpc.probeHarness.mockReturnValue(probe.promise);
    rpc.harnessCatalog.mockReturnValueOnce(read.promise).mockReturnValue(warm.promise);
    const { result } = renderHook(() => useHarness("/repo", 2, "", undefined, false, true));
    await act(async () => undefined);
    act(() => { result.current.refreshCatalog("stale"); result.current.select("omp"); });
    await act(async () => read.resolve([cached]));
    expect(result.current.ready).toBe(false);
    act(() => result.current.selectModel("omp", "deployment", "demo/other"));
    act(() => result.current.change("approval", "read"));
    await act(async () => { probe.resolve(config); warm.resolve([cached]); });
    expect(result.current.ready).toBe(true);
    expect(result.current.options[0].currentValue).toBe("demo/other");
    expect(result.current.settings).toEqual([{ id: "deployment", value: "demo/other" }, { id: "approval", value: "read" }]);
    act(() => result.current.select("lcx"));
    expect(result.current.settings).toEqual([]);
  });

  it("does not adopt cached permissions, keeps explicit overrides and blocks a peer removed during refresh", async () => {
    rpc.harnessCatalog.mockResolvedValueOnce([cached]).mockResolvedValueOnce([{ ...cached, status: "missing" }]);
    const { result } = renderHook(() => useHarness("/repo", 7, "", undefined, false, true));
    await act(async () => undefined);
    act(() => result.current.selectModel("omp", "deployment", "demo/fast"));
    expect(result.current.options[1].currentValue).toBe("");
    expect(result.current.settings).toEqual([{ id: "deployment", value: "demo/fast" }]);
    act(() => result.current.change("approval", "full"));
    act(() => result.current.selectModel("omp", "deployment", "demo/other"));
    expect(result.current.settings).toEqual([{ id: "approval", value: "full" }, { id: "deployment", value: "demo/other" }]);
    await act(async () => result.current.refreshCatalog("all"));
    act(() => result.current.selectModel("omp", "deployment", "demo/fast"));
    expect(result.current.id).toBe("omp");
    expect(result.current.ready).toBe(false);
    expect(result.current.status).toBe("missing");
    expect(result.current.options[0].currentValue).toBe("demo/other");
  });

  it("revokes cached choices and blocks discovery on an authoritative trust refusal", async () => {
    rpc.harnessCatalog.mockResolvedValueOnce([cached]).mockRejectedValueOnce("WORKSPACE_UNTRUSTED: trust revoked");
    const { result } = renderHook(() => useHarness("/repo", 7, "", undefined, false, true));
    await act(async () => undefined);
    act(() => result.current.selectModel("omp", "deployment", "demo/fast"));
    await act(async () => result.current.refreshCatalog("stale"));
    expect(result.current.id).toBe("omp");
    expect(result.current.ready).toBe(false);
    expect(result.current.status).toBe("untrusted");
    expect(result.current.directory.entries).toEqual([]);
    act(() => { result.current.refresh(); result.current.refreshCatalog("all"); });
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    expect(rpc.harnessCatalog).toHaveBeenCalledTimes(2);
  });

  it("coalesces opens, lets an explicit refresh win, and fences old generations and trust", async () => {
    const read = Promise.withResolvers<HarnessCatalogEntry[]>();
    const warm = Promise.withResolvers<HarnessCatalogEntry[]>();
    const late = Promise.withResolvers<HarnessCatalogEntry[]>();
    rpc.harnessCatalog.mockReturnValueOnce(read.promise).mockReturnValueOnce(warm.promise).mockResolvedValueOnce([agy])
      .mockReturnValueOnce(late.promise).mockResolvedValueOnce([cached]);
    const { result, rerender } = renderHook(({ generation, trusted }) => useHarness("/repo", generation, "", undefined, false, trusted),
      { initialProps: { generation: 1, trusted: true } });
    act(() => { result.current.refreshCatalog("stale"); result.current.refreshCatalog("stale"); });
    await act(async () => result.current.refreshCatalog("all"));
    const staleOwner = result.current;
    act(() => result.current.refreshCatalog("stale"));
    await act(async () => { warm.resolve([cached]); read.resolve([]); });
    expect(result.current.directory.entries).toEqual([agy]);
    expect(result.current.directory.refreshing).toBe("stale");
    await act(async () => rerender({ generation: 2, trusted: true }));
    await act(async () => late.resolve([agy]));
    act(() => { staleOwner.selectModel("agy", "model", "demo/fast"); staleOwner.refreshCatalog("all"); });
    expect(result.current.directory.entries).toEqual([cached]);
    expect(result.current.id).toBe("lcx");
    await act(async () => rerender({ generation: 2, trusted: false }));
    act(() => { result.current.refreshCatalog("stale"); result.current.refreshCatalog("all"); });
    expect(result.current.directory.entries).toEqual([]);
    expect(rpc.harnessCatalog.mock.calls).toEqual([["", 1], ["stale", 1], ["all", 1], ["stale", 1], ["", 2]]);
  });

  it("keeps the list and search interactive on refresh failure, and retries without exposing raw errors", async () => {
    rpc.harnessCatalog.mockResolvedValueOnce([cached]).mockRejectedValueOnce(new Error("private stderr"))
      .mockResolvedValueOnce([cached, agy]);
    render(<Draft send={vi.fn()} />);
    await act(async () => undefined);
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: /^Model:/ })); });
    expect(screen.getByText(labels.harnessCatalogFailed)).toBeVisible();
    expect(screen.queryByText(/private stderr/)).toBeNull();
    const search = screen.getByRole("textbox", { name: labels.modelSearch });
    fireEvent.change(search, { target: { value: "other" } });
    expect(screen.getByRole("option", { name: /Peer only/ })).toBeEnabled();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: labels.harnessRefreshModels })); });
    expect(rpc.harnessCatalog).toHaveBeenLastCalledWith("all", 1);
    expect(screen.getAllByRole("option", { name: /Peer only/ })).toHaveLength(2);
    expect(search).toHaveValue("other");
    expect(screen.queryByText(labels.harnessCatalogFailed)).toBeNull();
  });

  it("does not offer native context or query the window for a pinned external thread", async () => {
    rpc.harnessState.mockResolvedValue(config);
    render(<ComposerStatus.Provider value={{ session, events: [], configKey: "v1", fast: undefined, onOpenContext: vi.fn() }}>
      <Draft send={vi.fn()} row={session} />
    </ComposerStatus.Provider>);
    await screen.findByRole("button", { name: /^Model:/ });
    expect(screen.queryByRole("button", { name: labels.ctxWindowOccupancyUnknown })).toBeNull();
    expect(rpc.sessionContextWindow).not.toHaveBeenCalled();
  });

  it.each(["lcx", "omp"])("never opens another executor's catalog on a thread pinned to %s", async (harness) => {
    rpc.harnessCatalog.mockResolvedValue([cached, agy]);
    rpc.harnessState.mockResolvedValue(config);
    render(<Draft send={vi.fn()} row={{ ...session, harness, status: "completed" }} />);
    await act(async () => undefined);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    expect(screen.getByText(labels.harnessPinned)).toBeVisible();
    expect(screen.queryByRole("button", { name: labels.harnessRefreshModels })).toBeNull();
    expect(screen.queryByRole("option", { name: /Peer only/ })).toBeNull();
    expect(screen.queryAllByRole("option")).toHaveLength(harness === "omp" ? 2 : 0);
    expect(rpc.harnessCatalog).not.toHaveBeenCalled();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
  });

  it("lets an executor with no model selector be chosen explicitly, then return to the native draft", async () => {
    rpc.harnessCatalog.mockResolvedValue([{ ...cached, configOptions: [] }]);
    const user = userEvent.setup();
    const send = vi.fn();
    render(<Draft send={send} />);
    const chip = screen.getByRole("button", { name: /^Model:/ });
    await user.click(chip);
    await user.click(screen.getByRole("button", { name: "OMP" }));
    expect(screen.getByText(labels.harnessNoModels)).toBeVisible();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Use OMP" }));
    expect(screen.getByRole("button", { name: labels.start })).toBeEnabled();
    await user.click(chip);
    await user.click(screen.getByRole("button", { name: "LumenCortex" }));
    expect(screen.getByRole("button", { name: labels.start })).toBeEnabled();
    await user.click(screen.getByRole("button", { name: "Use LumenCortex" }));
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    expect(send).not.toHaveBeenCalled();
  });

  it("does not probe on mount, blocks both sends until negotiation, then works without a native agent or model", async () => {
    const first = Promise.withResolvers<HarnessView>();
    rpc.probeHarness.mockReturnValueOnce(first.promise);
    const send = vi.fn();
    render(<Draft send={send} />);
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("OMP");
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    const input = screen.getByRole("textbox");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
    await act(async () => first.resolve(config));
    expect(screen.getByRole("button", { name: "Model: Model One" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: new RegExp(`^${labels.policy}:`) })).toBeNull();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("blocks Enter and the follow-up button after discovery until the original prompt is admitted", async () => {
    const send = vi.fn();
    rpc.probeHarness.mockResolvedValue(config);
    const created = { ...session, status: "created" };
    const { rerender } = render(<Draft send={send} row={created} />);
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: labels.harnessRefresh })); });
    expect(rpc.probeHarness).toHaveBeenCalledExactlyOnceWith(session.id, "omp", [], 1);
    expect(screen.getByRole("button", { name: labels.resume })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
    await act(async () => rerender(<Draft send={send} row={{ ...created, status: "completed" }} />));
    expect(screen.getByRole("button", { name: labels.resume })).toBeEnabled();
    expect(rpc.probeHarness).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("disables the picker, discovery and submission while another workspace opens", async () => {
    const send = vi.fn();
    rpc.probeHarness.mockResolvedValue(config);
    const { rerender } = render(<Draft send={send} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("OMP");
    rerender(<Draft send={send} opening />);
    expect(screen.getByRole("button", { name: /^Model:/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: labels.harnessRefresh })).toBeDisabled();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
  });
  it("keeps setup failures distinct, never renders an exception payload and recovers only on refresh", async () => {
    rpc.probeHarness.mockRejectedValueOnce(new Error("stderr secret marker"))
      .mockResolvedValueOnce({ harness: "agy", status: "auth_required" }).mockResolvedValueOnce({ ...config, harness: "agy" });
    render(<Draft send={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("Antigravity");
    expect(screen.getByText(labels.harnessProtocol)).toBeVisible();
    expect(screen.queryByText(/stderr secret marker/)).toBeNull();
    const refresh = screen.getByRole("button", { name: labels.harnessRefresh });
    await act(async () => { fireEvent.click(refresh); });
    expect(screen.getByText(labels.harnessAuth)).toBeVisible();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    await act(async () => { fireEvent.click(refresh); });
    expect(screen.getByRole("button", { name: labels.start })).toBeEnabled();
  });

  it("discards stale probes, edits locally, and reuses discovery without leaking overrides into another pin", async () => {
    const slow = Promise.withResolvers<HarnessView>();
    rpc.probeHarness.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(config);
    const { result, rerender } = renderHook(({ row }: { row?: Session }) => useHarness("/repo", 1, row?.id ?? "", row, false, true), { initialProps: {} });
    await act(async () => undefined);
    act(() => result.current.select("agy"));
    await act(async () => result.current.select("omp"));
    await act(async () => slow.resolve({ harness: "agy", status: "auth_required" }));
    expect(result.current.id).toBe("omp");
    act(() => result.current.change("thinking", "b"));
    expect(result.current.settings).toEqual([{ id: "thinking", value: "b" }]);
    act(() => result.current.change("model", "m2"));
    expect(result.current.settings).toEqual([{ id: "model", value: "m2" }]);
    act(() => result.current.select("lcx"));
    await act(async () => result.current.select("omp"));
    expect(result.current.ready).toBe(true);
    expect(rpc.probeHarness).toHaveBeenCalledTimes(2);
    rpc.harnessState.mockResolvedValue({ harness: "agy", status: "idle" });
    await act(async () => rerender({ row: { ...session, status: "completed", harness: "agy" } }));
    act(() => result.current.select("lcx"));
    expect(result.current.id).toBe("agy");
    expect(result.current.ready).toBe(true);
    expect(result.current.settings).toEqual([]);
    expect(result.current.options).toEqual([]);
    rerender({ row: { ...session, harness: undefined } });
    expect(result.current.id).toBe("lcx");
  });

  it("pins registry and discovery to the displayed generation, ignoring old descriptors and commands", async () => {
    const old = Promise.withResolvers<HarnessDescriptor[]>();
    rpc.listHarnesses.mockReturnValueOnce(old.promise);
    rpc.probeHarness.mockResolvedValue(config);
    const { result, rerender } = renderHook(({ opening, generation }) =>
      useHarness("/repo", generation, "", undefined, false, true, opening),
    { initialProps: { opening: false, generation: 7 } });
    rerender({ opening: true, generation: 7 });
    act(() => result.current.select("omp"));
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    await act(async () => rerender({ opening: false, generation: 8 }));
    expect(rpc.listHarnesses).toHaveBeenLastCalledWith(8);
    await act(async () => old.resolve([{ id: "old", label: "Stale", loginCommand: "stale auth" }]));
    expect(result.current.registry).toEqual(descriptors);
    act(() => result.current.select("old"));
    await act(async () => result.current.select("omp"));
    expect(rpc.probeHarness).toHaveBeenCalledExactlyOnceWith("", "omp", [], 8);
    rerender({ opening: true, generation: 8 });
    expect(result.current.ready).toBe(false);
    act(() => result.current.refresh());
    expect(rpc.probeHarness).toHaveBeenCalledTimes(1);
  });

  it("keeps a pinned conversation sendable after a run and on history switches, even without a catalog", async () => {
    const row = { ...session, status: "completed" };
    const old = Promise.withResolvers<HarnessView>();
    rpc.harnessState.mockReturnValueOnce(old.promise).mockResolvedValueOnce({ harness: "omp", status: "idle",
      settings: [{ id: "mode", value: "plan" }] }).mockResolvedValueOnce({ ...config, status: "idle", settings: [{ id: "model", value: "m2" }] });
    const { result, rerender } = renderHook(({ running, id }) => useHarness("/repo", 2, id, { ...row, id }, running, true), {
      initialProps: { running: false, id: row.id },
    });
    expect(result.current.ready).toBe(true);
    rerender({ running: true, id: row.id });
    act(() => result.current.acceptLiveOptions([config.configOptions![0]]));
    expect(result.current.ready).toBe(false);
    await act(async () => rerender({ running: false, id: row.id }));
    expect(result.current.ready).toBe(true);
    expect(result.current.options).toEqual([{ id: "mode", name: "mode", currentValue: "plan" }]);
    expect(result.current.settings).toEqual([]);
    await act(async () => rerender({ running: false, id: "other" }));
    await act(async () => old.resolve(config));
    expect(result.current.ready).toBe(true);
    expect(result.current.options[0].currentValue).toBe("m2");
    expect(result.current.settings).toEqual([]);
    act(() => result.current.change("model", "m"));
    const receipt = result.current.submitted;
    act(() => result.current.change("thinking", "b"));
    act(receipt);
    expect(result.current.settings).toEqual([{ id: "thinking", value: "b" }]);
    act(result.current.submitted);
    expect(result.current.settings).toEqual([]);
    expect(rpc.probeHarness).not.toHaveBeenCalled();
  });

  it("blocks pinned follow-ups on a Host trust refusal but not an unavailable passive projection", async () => {
    const send = vi.fn();
    const row = { ...session, status: "completed" };
    rpc.harnessState.mockRejectedValueOnce(new Error("NOT_FOUND: no projection"))
      .mockRejectedValueOnce(new Error("WORKSPACE_UNTRUSTED: the workspace is not trusted for this operation"));
    const view = render(<Draft send={send} row={row} />);
    await act(async () => undefined);
    expect(screen.getByRole("button", { name: labels.resume })).toBeEnabled();
    view.rerender(<Draft send={send} row={{ ...row, updatedAt: "later" }} />);
    expect(await screen.findByText(labels.harnessTrust)).toBeVisible();
    expect(screen.getByRole("button", { name: labels.resume })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
  });

  it.each([
    { id: "effort" }, { id: "thought_level" }, { id: "depth", category: "thought_level" },
  ])("clears $id only when the effective model changes, keeping unrelated overrides", async (level) => {
    const [model, thinking] = config.configOptions!;
    rpc.probeHarness.mockResolvedValue({ ...config, configOptions: [
      { ...model, id: "engine", category: "model" }, { ...thinking, ...level }, { ...thinking, id: "other" },
    ] });
    const { result } = renderHook(() => useHarness("/repo", 1, "", undefined, false, true));
    await act(async () => undefined);
    await act(async () => result.current.select("omp"));
    const other = { id: "other", value: "b" };
    const effort = { id: level.id, value: "b" };
    const initial = { id: "engine", value: "m" };
    const changed = { id: "engine", value: "m2" };
    act(() => result.current.change(other.id, other.value));
    act(() => result.current.change(level.id, "b"));
    expect(result.current.settings).toEqual([other, effort]);
    act(() => result.current.change("engine", "m"));
    expect(result.current.settings).toEqual([other, effort, initial]);
    act(() => result.current.change("engine", "m2"));
    expect(result.current.settings).toEqual([other, changed]);
    act(() => result.current.change(level.id, "b"));
    act(() => result.current.change("engine", "m2"));
    expect(result.current.settings).toEqual([other, changed, effort]);
    act(() => result.current.change("engine", "m"));
    expect(result.current.settings).toEqual([other, initial]);
    expect(rpc.probeHarness).toHaveBeenCalledTimes(1);
  });

  it("drops an invalidated option on explicit refresh without probing on edit or losing valid drafts", async () => {
    rpc.probeHarness.mockResolvedValueOnce(config).mockResolvedValueOnce({ ...config, configOptions: [config.configOptions![0]] });
    const { result } = renderHook(() => useHarness("/repo", 4, "", undefined, false, true));
    await act(async () => undefined);
    await act(async () => result.current.select("omp"));
    act(() => result.current.change("model", "m2"));
    act(() => result.current.change("thinking", "b"));
    expect(result.current.settings).toEqual([{ id: "model", value: "m2" }, { id: "thinking", value: "b" }]);
    await act(async () => result.current.refresh());
    expect(rpc.probeHarness).toHaveBeenCalledTimes(2);
    expect(rpc.probeHarness).toHaveBeenLastCalledWith("", "omp", [], 4);
    expect(result.current.settings).toEqual([{ id: "model", value: "m2" }]);
    expect(result.current.options[0].currentValue).toBe("m2");
  });

  it("does not discover or sign in before trust, and does not infer an executor on a legacy host", async () => {
    const send = vi.fn();
    const { unmount } = render(<Draft trusted={false} send={send} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("OpenCode");
    expect(screen.getByText(labels.harnessTrust)).toBeVisible();
    expect(screen.queryByRole("button", { name: labels.harnessRefresh })).toBeNull();
    expect(rpc.harnessCatalog).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    unmount();
    rpc.listHarnesses.mockRejectedValueOnce(new Error("NOT_SUPPORTED"));
    render(<Draft send={send} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    expect(await screen.findByText(labels.harnessRegistryUnavailable)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^OpenCode/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: labels.harnessRegistryUnavailable }));
    expect(await screen.findByRole("button", { name: /^OpenCode/ })).toBeVisible();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
  });

  it("keeps the selected id across trust changes, without reusing a discovery result or sending as native", async () => {
    rpc.probeHarness.mockResolvedValue({ harness: "opencode", status: "ready" });
    const { result, rerender } = renderHook(({ trusted }) => useHarness("/repo", 1, "", undefined, false, trusted), {
      initialProps: { trusted: false },
    });
    await act(async () => undefined);
    act(() => result.current.select("opencode"));
    expect(result.current.status).toBe("untrusted");
    await act(async () => rerender({ trusted: true }));
    expect(result.current.id).toBe("opencode");
    expect(result.current.ready).toBe(false);
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    await act(async () => result.current.refresh());
    expect(result.current.ready).toBe(true);
    await act(async () => rerender({ trusted: false }));
    expect(result.current.ready).toBe(false);
    expect(result.current.canInteract).toBe(false);
    expect(result.current.id).toBe("opencode");
  });

  it("uses only the selected host descriptor's login command, and only on click", async () => {
    const terminal = { open: vi.fn(), consume: vi.fn() };
    rpc.harnessCatalog.mockResolvedValue([{ ...cached, harness: "test-agent", label: "Review Agent", status: "auth_required" }]);
    rpc.probeHarness.mockResolvedValue({ harness: "test-agent", status: "auth_required", loginCommand: "agent-proposed auth" });
    render(<HarnessTerminalContext.Provider value={terminal}><Draft send={vi.fn()} /></HarnessTerminalContext.Provider>);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Review Agent" }));
    expect(await screen.findByText(labels.harnessAuth)).toBeVisible();
    expect(screen.queryByRole("option")).toBeNull();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    expect(terminal.open).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Use Review Agent" }));
    const login = await screen.findByRole("button", { name: `${labels.harnessLogin}: review-cli auth --interactive` });
    expect(terminal.open).not.toHaveBeenCalled();
    expect(screen.queryByText("agent-proposed auth")).toBeNull();
    fireEvent.click(login);
    expect(terminal.open).toHaveBeenCalledExactlyOnceWith("review-cli auth --interactive");
  });

  it.each([undefined, "review-cli auth; exit", "review-cli auth\\nother", "review-cli auth\nother"])("never executes an absent or unsafe command: %s", async (loginCommand) => {
    const terminal = { open: vi.fn(), consume: vi.fn() };
    rpc.listHarnesses.mockResolvedValue([{ id: "test-agent", label: "Review Agent", loginCommand }]);
    rpc.probeHarness.mockResolvedValue({ harness: "test-agent", status: "auth_required", loginCommand: "agent-proposed auth" });
    render(<HarnessTerminalContext.Provider value={terminal}><Draft send={vi.fn()} /></HarnessTerminalContext.Provider>);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("Review Agent");
    expect(await screen.findByText(labels.harnessAuth)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Sign in using/ })).toBeNull();
    expect(terminal.open).not.toHaveBeenCalled();
  });

  it("restores the model trigger after switching providers and distinguishes identical model names", async () => {
    rpc.probeHarness.mockResolvedValue({ ...config, configOptions: [
      { id: "model", currentValue: "vendorA/foo", options: [{ name: "Foo", value: "vendorA/foo" }, { name: "Foo", value: "vendorB/foo" }] },
    ] });
    render(<Draft send={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("OMP");
    const trigger = screen.getByRole("button", { name: "Model: Foo" });
    expect(trigger).toHaveFocus();
    fireEvent.click(trigger);
    expect(screen.getByRole("option", { name: /vendorA\/foo/ })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("option", { name: /vendorB\/foo/ }));
    fireEvent.click(trigger);
    expect(screen.getByRole("option", { name: /vendorB\/foo/ })).toHaveAttribute("aria-selected", "true");
  });

  it("searches beyond a bounded first page and edits normalized model, mode and boolean choices locally", async () => {
    const options = Array.from({ length: 8192 }, (_, i) => ({ name: `Choice ${i}`, value: `ref/${i}` }));
    rpc.probeHarness.mockResolvedValue({ harness: "opencode", status: "ready", configOptions: [
      { id: "model", name: "Model", currentValue: "ref/0", options },
      { ...config.configOptions![1], id: "effort", name: "Peer effort" },
      { id: "mode", name: "Mode", currentValue: "edit", options: [{ value: "edit", name: "Edit" }, { value: "plan", name: "Plan" }] },
      { id: "review", name: "Review", currentValue: "false", options: [{ value: "false", name: "false" }, { value: "true", name: "true" }] },
    ] });
    render(<Draft send={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: /^Model:/ }));
    await useUnlistedSource("OpenCode");
    fireEvent.click(await screen.findByRole("button", { name: `${labels.harnessThought}: Low` }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /^High/ }));
    expect(screen.getByRole("button", { name: `${labels.harnessThought}: High` })).toBeEnabled();
    fireEvent.click(await screen.findByRole("button", { name: "Model: Choice 0" }));
    expect(screen.queryByText("Choice 8191")).toBeNull();
    fireEvent.change(screen.getByLabelText(labels.modelSearch), { target: { value: "ref/8191" } });
    fireEvent.click(screen.getByRole("option", { name: /Choice 8191/ }));
    expect(screen.getByRole("button", { name: `${labels.harnessThought}: Low` })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Mode: Edit" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /^Plan/ }));
    fireEvent.click(screen.getByRole("button", { name: "Review: false" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /^true/ }));
    expect(screen.getByRole("button", { name: "Model: Choice 8191" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Mode: Plan" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Review: true" })).toBeEnabled();
    expect(rpc.probeHarness).toHaveBeenCalledExactlyOnceWith("", "opencode", [], 1);
  });

  it("does not suppress a new live answer behind the previous assistant, only its own committed answer", () => {
    const row = (role: string, seq: number) => ({ sessionId: session.id, role, seq, json: {} });
    const { result, rerender } = renderHook(({ run, last }) => useLiveAnswerCommitted(run, last), {
      initialProps: { run: "r1", last: row("assistant", 4) },
    });
    expect(result.current).toBe(false);
    rerender({ run: "r1", last: row("user", 5) });
    expect(result.current).toBe(false);
    rerender({ run: "r1", last: row("assistant", 6) });
    expect(result.current).toBe(true);
    rerender({ run: "r2", last: row("assistant", 6) });
    expect(result.current).toBe(false);
  });

  it("cancels with an empty option on Escape and does not replay an ambiguous answer", async () => {
    vi.useFakeTimers();
    rpc.harnessState.mockResolvedValue({ ...config, runId: "r", status: "running", permission: { id: "p", title: "Run command?", options: null } });
    rpc.answerHarnessPermission.mockRejectedValue(new Error("unconfirmed"));
    render(<Run runId="r" reconcile={vi.fn()} />);
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(screen.getByRole("dialog")).toHaveTextContent("Run command?");
    await act(async () => { fireEvent.keyDown(document, { key: "Escape" }); });
    await act(async () => { await vi.advanceTimersByTimeAsync(750); });
    expect(rpc.answerHarnessPermission).toHaveBeenCalledExactlyOnceWith("s", "r", "p", "");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("alert")).toHaveTextContent(labels.harnessDecisionUnknown);
  });

  it.each([
    ["reject_once", labels.harnessReject, "en"], ["allow_always", "Always allow", "en"], ["reject_always", "Always deny", "en"],
    ["allow_always", "始终允许", "zh-CN"], ["reject_always", "始终拒绝", "zh-CN"],
  ] as const)("offers a masked, truncated diff for %s (%s) and passes the selected id without cancelling the run", async (kind, label, locale) => {
    vi.useFakeTimers();
    rpc.harnessState.mockResolvedValue({ harness: "omp", runId: "r", status: "running", permission: {
      id: "p", title: `Edit?\n${"+ abc\n".repeat(2700)}[redacted] [truncated]`, options: [
        { kind, optionId: "opaque", name: "Use this rule: src/app.ts" }, { kind: "other", optionId: "bad", name: "Unknown action" },
      ],
    } });
    rpc.answerHarnessPermission.mockResolvedValue({ harness: "omp", runId: "r", status: "running" });
    render(<Run runId="r" reconcile={vi.fn()} locale={locale} />);
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("[redacted] [truncated]");
    expect(dialog).toHaveTextContent(copy[locale].harnessTruncated);
    expect(dialog).toHaveTextContent(locale === "en" ? /LCX does not remember.*external agent.*may keep.*restart/ : /LCX 不会记住.*外部智能体.*重启后仍可能生效/);
    expect(screen.queryByText("Unknown action")).toBeNull();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: `${label} Use this rule: src/app.ts` })); });
    expect(rpc.answerHarnessPermission).toHaveBeenCalledExactlyOnceWith("s", "r", "p", "opaque");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("keeps only this run's projection, answers once, and never accepts provisional output as history", async () => {
    vi.useFakeTimers();
    const pending = Promise.withResolvers<HarnessView>();
    const live: HarnessView = {
      harness: "omp", status: "running", runId: "r1", text: "Partial answer", thought: "Visible thought",
      activities: [{ id: "diff", kind: "diff", title: "file.go", text: "-a\n+b" }],
      permission: { id: "p", title: "Edit file?", options: [
        { kind: "allow_once", optionId: "yes", name: "Edit" }, { kind: "allow_always", optionId: "all", name: "Forever" },
      ] },
    };
    rpc.harnessState.mockResolvedValueOnce(live).mockReturnValueOnce(pending.promise);
    const decision = Promise.withResolvers<HarnessView>();
    rpc.answerHarnessPermission.mockReturnValueOnce(decision.promise);
    const reconcile = vi.fn().mockResolvedValue(undefined);
    const rendered = render(<Run runId="r1" reconcile={reconcile} />);
    await act(async () => { await vi.advanceTimersByTimeAsync(750); });
    expect(rpc.harnessState).toHaveBeenCalledTimes(2);
    const turn = screen.getByRole("group", { name: "OMP", hidden: true });
    expect(turn).toHaveTextContent("Partial answer");
    fireEvent.click(within(turn).getByRole("button", { name: labels.messageThought, hidden: true }));
    expect(screen.getByText("Visible thought")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Always allow Forever" })).toBeVisible();
    const allow = screen.getByRole("button", { name: /Allow once/ });
    fireEvent.click(allow);
    fireEvent.click(allow);
    expect(rpc.answerHarnessPermission).toHaveBeenCalledExactlyOnceWith("s", "r1", "p", "yes");
    await act(async () => decision.resolve({ harness: "omp", runId: "r1", status: "completed" }));
    await act(async () => pending.resolve(live));
    expect(reconcile).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("group", { name: "OMP", hidden: true })).toBeNull();
    expect(screen.queryByText("Visible thought")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    rpc.harnessState.mockResolvedValueOnce(live);
    await act(async () => rendered.rerender(<Run runId="r2" reconcile={reconcile} />));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(rpc.probeHarness).not.toHaveBeenCalled();
  });

  it("bypasses prefix-only pacing when Core's 128 KiB tail slides or redacts an earlier prefix", async () => {
    vi.useFakeTimers();
    const { rerender } = render(
      <StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r1", text: "Start" }} labels={labels} /></StrictMode>,
    );
    const turn = () => screen.getByRole("group", { name: "omp", hidden: true });
    expect(turn()).toHaveTextContent("Start");

    const grown = `Start ${"word ".repeat(40)}END_GROWTH`;
    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r1", text: grown }} labels={labels} /></StrictMode>);
    expect(turn()).not.toHaveTextContent("END_GROWTH");

    const firstTail = `…${"a".repeat(131040)} TAIL_ONE`;
    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r1", text: firstTail }} labels={labels} /></StrictMode>);
    expect(turn().textContent).toContain("TAIL_ONE");
    await act(async () => { await vi.advanceTimersByTimeAsync(40); });
    expect(turn().textContent).toContain("TAIL_ONE");

    const secondTail = `…${"b".repeat(131040)} TAIL_TWO`;
    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r1", text: secondTail }} labels={labels} /></StrictMode>);
    expect(turn().textContent).toContain("TAIL_TWO");
    expect(turn().textContent).not.toContain("TAIL_ONE");
    await act(async () => { await vi.advanceTimersByTimeAsync(40); });
    expect(turn().textContent).toContain("TAIL_TWO");

    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r2", text: "token sk-raw" }} labels={labels} /></StrictMode>);
    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r2", text: "token redacted_value" }} labels={labels} /></StrictMode>);
    expect(turn().textContent).toContain("token redacted_value");
    rerender(<StrictMode><HarnessTurn view={{ harness: "omp", status: "running", runId: "r2", text: "token redacted_value AFTER" }} labels={labels} /></StrictMode>);
    expect(turn().textContent).toContain("token redacted_value AFTER");
    await act(async () => { await vi.advanceTimersByTimeAsync(40); });
    expect(turn().textContent).toContain("token redacted_value AFTER");
  });
});
