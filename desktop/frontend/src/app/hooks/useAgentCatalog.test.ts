import { renderHook, waitFor, act } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentCatalog } from "./useAgentCatalog";
import { useProjectTrust } from "./useProjectTrust";
import { AGENT_LIMITS } from "../agent-catalog";
import { useAgentSelection } from "./useAgentSelection";
import { useComposerAgents } from "./useComposerAgents";
import type { AgentCatalog, AgentEntry } from "../../types";

const mocks = vi.hoisted(() => ({ agents: vi.fn(), saveAgent: vi.fn(), deleteAgent: vi.fn() }));
vi.mock("../../lib/bridge", () => ({
  bridge: { agents: mocks.agents, saveAgent: mocks.saveAgent, deleteAgent: mocks.deleteAgent },
}));

function entry(overrides: Partial<AgentEntry> & { id: string }): AgentEntry {
  return {
    name: overrides.id, use: "conversation", policy: "full", delegation: "isolated", instructions: "",
    models: null, builtin: false, source: "global", digest: `sha256:${overrides.id}`,
    forConversation: true, editable: true, ...overrides,
  };
}

const catalog = (agents: AgentEntry[]): AgentCatalog => ({
  agents,
  limits: AGENT_LIMITS,
  globalPath: "/home/lumencortex.json",
  globalDigest: "sha256:g",
});

const agents = [
  entry({ id: "ask", name: "Ask", policy: "read-only", delegation: "none", builtin: true, source: "builtin" }),
  entry({ id: "agent", name: "Agent", builtin: true, source: "builtin" }),
  entry({ id: "explore", name: "Explore", use: "delegation", forConversation: false, builtin: true, source: "builtin" }),
  entry({ id: "reviewer", name: "Code reviewer" }),
];

type Options = { workspace: string; sessionId: string; pinnedAgent?: string; isChild?: boolean; onAgentSelected?: () => void };

// The window's catalog with one composer's choice over it, wired as App wires them.
function useCatalogWithSelection({ workspace, ...selection }: Options) {
  const shared = useAgentCatalog({ workspace });
  return { ...shared, ...useAgentSelection({ catalog: shared, ...selection }) };
}

describe("useAgentCatalog", () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.agents.mockReset();
    mocks.saveAgent.mockReset();
    mocks.deleteAgent.mockReset();
  });

  it("starts on the built-ins and replaces them with Core's catalog", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    expect(result.current.agents.filter((agent) => !agent.disabled).map((agent) => agent.id))
      .toEqual(["ask", "agent", "explore", "worker", "reviewer", "sonic"]);
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agents.map((agent) => agent.id)).toEqual(["ask", "agent", "explore", "reviewer"]);
    // The composer only offers agents that may run a conversation.
    expect(result.current.composerAgent.agents.map((agent) => agent.id)).toEqual(["ask", "agent", "reviewer"]);
  });

  it("does not resurrect a global list cleared by the active source in the composer", async () => {
    mocks.agents.mockResolvedValue(catalog([{ ...agents[1], models: [{ model: "p/global" }] }]));
    const { result } = renderHook(() => {
      const shared = useAgentCatalog({ workspace: "" });
      return useComposerAgents({ catalog: shared, config: { model: "p/active" }, session: undefined, sessionId: "" });
    });
    await waitFor(() => expect(result.current.agent.selected?.models).toEqual([{ model: "p/global" }]));
    expect(result.current.modelRef).toBe("p/active");
    expect(result.current.agentModelRef()).toBeUndefined();
  });

  it("does not offer disabled pins, even when Agent itself is disabled, and picks up a restored agent", async () => {
    const disabled = agents.map((agent) => agent.id === "ask" ? agent : { ...agent, disabled: true });
    mocks.agents.mockResolvedValue(catalog(disabled));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "s1", pinnedAgent: "reviewer", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agentId).toBe("ask");
    expect(result.current.composerAgent.agents.map((agent) => agent.id)).toEqual(["ask"]);
    mocks.saveAgent.mockResolvedValue(catalog(agents));
    await act(async () => { await result.current.save({ ...disabled[3], enabled: true }); });
    act(() => result.current.select("reviewer"));
    expect(result.current.agentId).toBe("reviewer");
  });

  it("falls back to Agent when the stored id is gone or delegation-only", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    localStorage.setItem("lcx-composer", JSON.stringify({ agentId: "explore" }));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agentId).toBe("agent");
    expect(JSON.parse(localStorage.getItem("lcx-composer") || "{}").agentId).toBe("agent");
  });

  it("shows a thread's pinned agent and lets a pick replace it without sending a model", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    const onAgentSelected = vi.fn();
    const { result, rerender } = renderHook(
      ({ sessionId, pinnedAgent }) => useCatalogWithSelection({ sessionId, pinnedAgent, workspace: "", onAgentSelected }),
      { initialProps: { sessionId: "s1", pinnedAgent: "ask" } },
    );
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agentId).toBe("ask");

    act(() => result.current.select("reviewer"));
    expect(result.current.agentId).toBe("reviewer");
    expect(onAgentSelected).toHaveBeenCalledTimes(1);
    expect(JSON.parse(localStorage.getItem("lcx-composer") || "{}").agentId).toBe("reviewer");

    // The pin has not moved yet (the turn has not run): the pick survives a re-render.
    rerender({ sessionId: "s1", pinnedAgent: "ask" });
    expect(result.current.agentId).toBe("reviewer");

    // After the turn, Core reports the new pin, which the composer adopts.
    rerender({ sessionId: "s1", pinnedAgent: "reviewer" });
    expect(result.current.agentId).toBe("reviewer");

    // Another thread brings its own pin.
    rerender({ sessionId: "s2", pinnedAgent: "ask" });
    expect(result.current.agentId).toBe("ask");
  });

  it("saves and deletes through the bridge with the digest it read", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    const saved = catalog([...agents, entry({ id: "planner", name: "Planner" })]);
    mocks.saveAgent.mockResolvedValue(saved);
    mocks.deleteAgent.mockResolvedValue(catalog(agents));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));

    await act(async () => { await result.current.save(entry({ id: "", name: "Planner" })); });
    expect(mocks.saveAgent).toHaveBeenCalledWith("sha256:g", expect.objectContaining({ name: "Planner" }));
    expect(result.current.agents.map((agent) => agent.id)).toContain("planner");

    await act(async () => { await result.current.remove("planner"); });
    expect(mocks.deleteAgent).toHaveBeenCalledWith("sha256:g", "planner");
  });

  it("keeps the built-ins when Core cannot be reached", async () => {
    mocks.agents.mockRejectedValue(new Error("Wails bridge is not available"));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agents.filter((agent) => agent.disabled).map((agent) => agent.id))
      .toEqual(["security-reviewer", "thread-historian"]);
    expect(result.current.agentId).toBe("agent");
  });

  it("keeps the remembered agent when the catalog cannot be read", async () => {
    mocks.agents.mockRejectedValue(new Error("invalid configuration: agents has a duplicate name"));
    localStorage.setItem("lcx-composer", JSON.stringify({ agentId: "reviewer" }));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));
    // The built-ins stand in for display, but the failure must not erase the user's choice.
    expect(result.current.agentId).toBe("agent");
    expect(result.current.loadError).toContain("duplicate name");
    expect(JSON.parse(localStorage.getItem("lcx-composer") || "{}").agentId).toBe("reviewer");
  });

  it("adopts a thread's pin again after visiting New task", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    const { result, rerender } = renderHook(
      ({ sessionId, pinnedAgent }: { sessionId: string; pinnedAgent?: string }) =>
        useCatalogWithSelection({ sessionId, pinnedAgent, workspace: "" }),
      { initialProps: { sessionId: "s1", pinnedAgent: "ask" } as { sessionId: string; pinnedAgent?: string } },
    );
    // The pin is a built-in, shown before Core's catalog arrives; the pick below is a custom agent,
    // which a person can only pick once the catalog lists it.
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agentId).toBe("ask");
    act(() => result.current.select("reviewer"));
    expect(result.current.agentId).toBe("reviewer");

    rerender({ sessionId: "" });
    // Reopening the same thread adopts its pin, not the pick left on New task.
    rerender({ sessionId: "s1", pinnedAgent: "ask" });
    expect(result.current.agentId).toBe("ask");
  });

  it("shows a child's pinned agent even when it cannot run a conversation", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    localStorage.setItem("lcx-composer", JSON.stringify({ agentId: "reviewer" }));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "c1", pinnedAgent: "explore", isChild: true, workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.agentId).toBe("explore");
    expect(result.current.selected?.id).toBe("explore");
    expect(result.current.composerAgent.locked).toBe(true);
    expect(result.current.composerAgent.agents[0].id).toBe("explore");
    // The pin is Core's, not the user's: it neither corrects nor replaces the remembered agent.
    expect(JSON.parse(localStorage.getItem("lcx-composer") || "{}").agentId).toBe("reviewer");
  });

  it("reads the catalog again on a workspace switch and drops the previous agents", async () => {
    mocks.agents.mockResolvedValueOnce(catalog(agents));
    const { result, rerender } = renderHook(
      ({ workspace }) => useCatalogWithSelection({ sessionId: "", workspace }),
      { initialProps: { workspace: "/w1" } },
    );
    await waitFor(() => expect(result.current.composerAgent.agents.map((agent) => agent.id)).toContain("reviewer"));

    let resolveSecond: (value: AgentCatalog) => void = () => {};
    mocks.agents.mockReturnValueOnce(new Promise<AgentCatalog>((resolve) => { resolveSecond = resolve; }));
    rerender({ workspace: "/w2" });
    // The previous project's agents are neither shown nor sent while the new read is pending.
    expect(result.current.agents.filter((agent) => !agent.disabled).map((agent) => agent.id))
      .toEqual(["ask", "agent", "explore", "worker", "reviewer", "sonic"]);
    expect(result.current.agentId).toBe("agent");

    await act(async () => {
      resolveSecond(catalog(agents.filter((agent) => agent.id !== "reviewer")));
    });
    expect(mocks.agents).toHaveBeenCalledTimes(2);
    expect(result.current.agents.map((agent) => agent.id)).toEqual(["ask", "agent", "explore"]);
  });

  it.each(["save", "remove"] as const)("a late %s keeps the new workspace visible and reconciles the global edit there", async (operation) => {
    const a = { ...catalog([entry({ id: "project-a" })]), globalDigest: "before" };
    const b = { ...catalog([entry({ id: "project-b" })]), globalDigest: "before" };
    const freshB = { ...b, globalDigest: "after" };
    const responseA = { ...a, globalDigest: "after" };
    let finishWrite!: (value: AgentCatalog) => void;
    let finishRead!: (value: AgentCatalog) => void;
    mocks.agents.mockResolvedValueOnce(a).mockResolvedValueOnce(b)
      .mockReturnValueOnce(new Promise<AgentCatalog>(resolve => { finishRead = resolve; }));
    const write = operation === "save" ? mocks.saveAgent : mocks.deleteAgent;
    write.mockReturnValueOnce(new Promise<AgentCatalog>(resolve => { finishWrite = resolve; }));
    const { result, rerender } = renderHook(useAgentCatalog, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a.agents));
    const pending = operation === "save" ? result.current.save(a.agents[0]) : result.current.remove("project-a");
    rerender({ workspace: "/b" });
    await waitFor(() => expect(result.current.agents).toEqual(b.agents));
    await act(async () => { finishWrite(responseA); await expect(pending).resolves.toEqual(responseA); });
    expect(result.current.agents).toEqual(b.agents);
    expect(mocks.agents).toHaveBeenCalledTimes(3);
    await act(async () => { finishRead(freshB); });
    expect(result.current.agents).toEqual(b.agents);
    expect(result.current.globalDigest).toBe("after");
    expect(write).toHaveBeenCalledTimes(1);
  });

  it("does not adopt a late catalog from an earlier visit to the same path", async () => {
    const a1 = catalog([entry({ id: "first-a" })]);
    const b = catalog([entry({ id: "project-b" })]);
    const a2 = catalog([entry({ id: "reopened-a" })]);
    const freshA2 = { ...a2, globalDigest: "updated" };
    let finish!: (value: AgentCatalog) => void;
    mocks.agents.mockResolvedValueOnce(a1).mockResolvedValueOnce(b).mockResolvedValueOnce(a2).mockResolvedValueOnce(freshA2);
    mocks.deleteAgent.mockReturnValueOnce(new Promise<AgentCatalog>(resolve => { finish = resolve; }));
    const { result, rerender } = renderHook(useAgentCatalog, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a1.agents));
    const pending = result.current.remove("first-a");
    rerender({ workspace: "/b" });
    await waitFor(() => expect(result.current.agents).toEqual(b.agents));
    rerender({ workspace: "/a" });
    await waitFor(() => expect(result.current.agents).toEqual(a2.agents));
    await act(async () => { finish(a1); await pending; });
    expect(result.current.agents).toEqual(a2.agents);
    expect(result.current.globalDigest).toBe("updated");
    expect(mocks.deleteAgent).toHaveBeenCalledTimes(1);
  });

  it("reconciles a late conflict in the current workspace, never under the previous owner", async () => {
    const a = catalog([entry({ id: "project-a" })]);
    const b = catalog([entry({ id: "project-b" })]);
    const freshB = { ...b, globalDigest: "resolved-b" };
    let reject!: (err: Error) => void;
    mocks.agents.mockResolvedValueOnce(a).mockResolvedValueOnce(b).mockResolvedValueOnce(freshB);
    mocks.saveAgent.mockReturnValueOnce(new Promise<AgentCatalog>((_, fail) => { reject = fail; }));
    const { result, rerender } = renderHook(useAgentCatalog, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a.agents));
    const pending = result.current.save(a.agents[0]);
    rerender({ workspace: "/b" });
    await waitFor(() => expect(result.current.agents).toEqual(b.agents));
    await act(async () => {
      const rejected = expect(pending).rejects.toThrow("config file changed");
      reject(new Error("config file changed since it was read: /home/lumencortex.json"));
      await rejected;
    });
    expect(result.current.agents).toEqual(b.agents);
    expect(result.current.globalDigest).toBe("resolved-b");
    expect(mocks.saveAgent).toHaveBeenCalledTimes(1);
  });

  it("D-02: a delayed trust callback reloads the active workspace, including WORKSPACE_CHANGED", async () => {
    const a = catalog([entry({ id: "project-a" })]);
    const b = catalog([entry({ id: "project-b" })]);
    const freshB = { ...b, globalDigest: "fresh-b" };
    let finishTrust!: (message: string) => void;
    const trustWorkspace = vi.fn(() => new Promise<string>(resolve => { finishTrust = resolve; }));
    mocks.agents.mockResolvedValueOnce(a).mockResolvedValueOnce(b).mockResolvedValueOnce(freshB);
    const { result, rerender } = renderHook(({ workspace }) => {
      const current = useAgentCatalog({ workspace });
      return { ...current, trust: useProjectTrust({ trustWorkspace, reloadAgents: current.reload, setError: vi.fn() }) };
    }, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a.agents));
    const pending = result.current.trust.onTrustInline();
    rerender({ workspace: "/b" });
    await waitFor(() => expect(result.current.agents).toEqual(b.agents));
    await act(async () => {
      finishTrust("WORKSPACE_CHANGED");
      expect(await pending).toBe("WORKSPACE_CHANGED");
    });
    await waitFor(() => expect(result.current.globalDigest).toBe("fresh-b"));
    expect(result.current.agents).toEqual(b.agents);
    expect(trustWorkspace).toHaveBeenCalledTimes(1);
    expect(mocks.agents).toHaveBeenCalledTimes(3);
  });

  it("D-02: a retained reload callback returns and installs the current catalog", async () => {
    const a = catalog([entry({ id: "project-a" })]);
    const b = catalog([entry({ id: "project-b" })]);
    const freshB = { ...b, globalDigest: "fresh-b" };
    mocks.agents.mockResolvedValueOnce(a).mockResolvedValueOnce(b).mockResolvedValueOnce(freshB);
    const { result, rerender } = renderHook(useAgentCatalog, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a.agents));
    const reload = result.current.reload;
    rerender({ workspace: "/b" });
    await waitFor(() => expect(result.current.agents).toEqual(b.agents));
    await act(async () => { expect(await reload()).toEqual(freshB); });
    expect(result.current.agents).toEqual(b.agents);
    expect(result.current.globalDigest).toBe("fresh-b");
    expect(mocks.agents).toHaveBeenCalledTimes(3);
  });

  it("D-02: a retained reload callback does not request another catalog after unmount", async () => {
    const a = catalog([entry({ id: "project-a" })]);
    mocks.agents.mockResolvedValue(a);
    const { result, unmount } = renderHook(useAgentCatalog, { initialProps: { workspace: "/a" } });
    await waitFor(() => expect(result.current.agents).toEqual(a.agents));
    const reload = result.current.reload;
    unmount();
    await expect(reload()).rejects.toThrow("WORKSPACE_CHANGED");
    expect(mocks.agents).toHaveBeenCalledTimes(1);
  });

  it("reads the catalog again after a Save conflict so the next save carries the new digest", async () => {
    mocks.agents.mockResolvedValueOnce(catalog(agents));
    const { result } = renderHook(() => useCatalogWithSelection({ sessionId: "", workspace: "" }));
    await waitFor(() => expect(result.current.loading).toBe(false));

    const reloaded = { ...catalog(agents), globalDigest: "sha256:g2" };
    mocks.agents.mockResolvedValueOnce(reloaded);
    mocks.saveAgent.mockRejectedValueOnce(new Error("config file changed since it was read: /home/lumencortex.json"));
    await act(async () => {
      await expect(result.current.save(entry({ id: "", name: "Planner" }))).rejects.toThrow("config file changed");
    });
    expect(mocks.agents).toHaveBeenCalledTimes(2);

    mocks.saveAgent.mockResolvedValueOnce(reloaded);
    await act(async () => { await result.current.save(entry({ id: "", name: "Planner" })); });
    expect(mocks.saveAgent).toHaveBeenLastCalledWith("sha256:g2", expect.objectContaining({ name: "Planner" }));
  });
});

describe("one catalog, a choice per composer", () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.agents.mockReset();
    mocks.saveAgent.mockReset();
  });

  // The Agents thread and the IDE's Agent panel each have a composer over the window's one catalog.
  const useTwoComposers = () => {
    const shared = useAgentCatalog({ workspace: "/w" });
    return {
      shared,
      thread: useAgentSelection({ catalog: shared, sessionId: "s1", pinnedAgent: "ask" }),
      panel: useAgentSelection({ catalog: shared, sessionId: "" }),
    };
  };

  it("reads the catalog once and offers an agent saved on the Agents page to every composer at once", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    mocks.saveAgent.mockResolvedValue(catalog([...agents, entry({ id: "planner", name: "Planner" })]));
    const { result } = renderHook(useTwoComposers);
    await waitFor(() => expect(result.current.shared.loading).toBe(false));
    await act(async () => { await result.current.shared.save(entry({ id: "", name: "Planner" })); });
    expect(result.current.thread.composerAgent.agents.map((agent) => agent.id)).toContain("planner");
    expect(result.current.panel.composerAgent.agents.map((agent) => agent.id)).toContain("planner");
    expect(mocks.agents).toHaveBeenCalledTimes(1);
  });

  it("keeps each composer's pick its own", async () => {
    mocks.agents.mockResolvedValue(catalog(agents));
    const { result } = renderHook(useTwoComposers);
    // "ask" is a built-in, shown before the catalog is read: only a finished read offers "reviewer".
    await waitFor(() => expect(result.current.shared.loading).toBe(false));
    act(() => result.current.panel.select("reviewer"));
    expect(result.current.panel.agentId).toBe("reviewer");
    expect(result.current.thread.agentId).toBe("ask");
  });
});
