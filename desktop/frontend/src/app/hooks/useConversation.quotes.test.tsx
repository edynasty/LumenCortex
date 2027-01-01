/*
 * CP-F03: ⌘L quotes belong to one composer target (a thread, or a new conversation's draft) in one
 * project, never to whichever conversation the composer happens to show next.
 */
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { bridge } from "../../lib/bridge";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { useComposerDrafts } from "./useComposerDraft";
import { useConversation } from "./useConversation";
import { useComposerQuotes, type EditorSelectionQuote } from "./useEditorSelectionQuotes";

const sent = vi.hoisted(() => ({ options: [] as Array<Record<string, unknown>> }));

vi.mock("./useAgentActions", () => ({
  useAgentActions: (options: Record<string, unknown>) => {
    sent.options.push(options);
    return { submitTask: vi.fn(), startAgent: vi.fn(), cancelAgent: vi.fn(), approveGate: vi.fn(), retryCurrent: vi.fn(), sendReviewInstruction: vi.fn() };
  },
}));
vi.mock("./useSessionRuntimeState", () => ({
  useSessionRuntimeState: () => ({ reset: vi.fn(), refreshCurrent: vi.fn(), replaceWorkflowSummary: vi.fn(), messages: [], sliceStatus: { messages: "ready" }, checkpoints: [], subagents: [] }),
}));
vi.mock("./useComposerAgents", () => ({
  useComposerAgents: () => ({ agent: { composerAgent: { locked: false } }, modelRef: "", selectModel: vi.fn(), resetModelChoice: vi.fn(), agentModelRef: () => "" }),
}));
vi.mock("./useComposerModelControls", () => ({
  useComposerModelControls: () => ({ effectiveEffort: undefined }),
}));
vi.mock("./useContextAttachments", () => ({
  useContextAttachments: () => ({ paths: [], clear: vi.fn() }),
}));

const labels = copy.en;
const PROJECT = "/work/demo";
const WORKTREE = "sha256:" + "a".repeat(64);

// The Host row names a worktree by branch; inspect supplies its opaque identity.
function session(id: string, worktree?: string): Session {
  const runtime = worktree ? { kind: "worktree", branch: "feat/x" } : { kind: "local" };
  return { id, createdAt: "", updatedAt: "", status: "completed", goal: id, runtime };
}
const sessions = [session("a"), session("b"), session("w", WORKTREE)];

function quote(line: number, overrides: Partial<EditorSelectionQuote> = {}): EditorSelectionQuote {
  const base = { workspace: PROJECT, checkoutKey: "", checkoutLabel: "Project checkout", path: "src/a.go", revision: "r1", startLine: line, endLine: line, snippet: `line ${line}`, truncated: false };
  const merged = { ...base, ...overrides };
  return { ...merged, id: [merged.workspace, merged.checkoutKey, merged.path, merged.revision, line, line].join("\n") };
}

function render(initial: { sessionId: string; workspace?: string; sessionList?: Session[]; noProject?: boolean; modelID?: string; revision?: string }) {
  return renderHook((props: typeof initial) => {
    const drafts = useComposerDrafts();
    const quotes = useComposerQuotes();
    return useConversation({
      sessionId: props.sessionId,
      newDraftKey: "panel:new",
      workspace: props.workspace ?? PROJECT,
      noProject: props.noProject,
      sessions: props.sessionList ?? sessions,
      activeRunIds: new Set(),
      config: { models: props.modelID ? [{ ref: "", modelID: props.modelID, supportsFast: true }] : [], globalDigest: props.revision } as never,
      catalog: {} as never,
      drafts,
      quoteStore: quotes,
      policy: "workspace" as never,
      rememberModel: vi.fn(),
      maxSteps: 24,
      labels,
      busy: false,
      setBusy: vi.fn(),
      setWorkspaceState: vi.fn(),
      setError: vi.fn(),
      onNotice: vi.fn(),
      onCreated: vi.fn(),
      onReviewSent: vi.fn(),
    } as Parameters<typeof useConversation>[0]);
  }, { initialProps: initial });
}

beforeEach(() => {
  sent.options = [];
  vi.spyOn(bridge, "sessionRuntime").mockImplementation(async (id) => (
    id === "w" ? { kind: "worktree", path: "", branch: "feat/x" } : Promise.reject(new Error(`no checkout for ${id}`))
  ));
  vi.spyOn(bridge, "inspectSessionWorktree").mockResolvedValue({
    sessionId: "w", runtimeKind: "worktree", role: "owner", checkoutIdentity: WORKTREE, branch: "feat/x", exists: true, registered: true, branchExists: true,
  });
});

it.each(["", "a"])("only offers actions a draft from the current workspace for session '%s'", (sessionId) => {
  const { result, rerender } = render({ sessionId });
  act(() => result.current.setGoal("draft in original project"));
  rerender({ sessionId, workspace: "/work/other" });
  expect(result.current.goal).toBe("");
  expect(sent.options.at(-1)?.goal).toBe("");
  act(() => result.current.setGoal("another project"));
  rerender({ sessionId, workspace: PROJECT });
  expect(result.current.goal).toBe("draft in original project");
  expect(sent.options.at(-1)?.goal).toBe("draft in original project");
});

it("does not transfer Fast billing consent to a different upstream or configuration under the same alias", () => {
  const { result, rerender } = render({ sessionId: "a", modelID: "first", revision: "v1" });
  const config = () => (sent.options.at(-1)!.getAgentConfig as () => { serviceTier?: string })();
  act(() => result.current.fast!.toggle(true));
  expect(config().serviceTier).toBe("priority");
  rerender({ sessionId: "a", modelID: "second", revision: "v1" });
  expect(config().serviceTier).toBeUndefined();
  act(() => result.current.fast!.toggle(true));
  rerender({ sessionId: "a", modelID: "second", revision: "v2" });
  expect(config().serviceTier).toBeUndefined();
});

describe("useConversation quotes (CP-F03)", () => {
  it("targets the local conversation folder even when its identity arrives after a worktree selection", () => {
    const { result, rerender } = render({ sessionId: "" });
    act(() => result.current.setRuntimeKind("worktree"));
    rerender({ sessionId: "", noProject: true });
    expect(result.current.runtimeKind).toBe("local");
    expect(sent.options.at(-1)).toMatchObject({ runtimeKind: "local", quoteTarget: { workspace: PROJECT, checkoutKey: "" } });
  });

  it("keeps a thread's quotes with that thread: A -> B shows none, back to A shows them again", () => {
    const { result, rerender } = render({ sessionId: "a" });
    act(() => { result.current.addQuote(quote(3)); });
    expect(result.current.quotes.map((item) => item.startLine)).toEqual([3]);

    rerender({ sessionId: "b" });
    expect(result.current.quotes).toEqual([]);
    act(() => { result.current.addQuote(quote(9)); });

    rerender({ sessionId: "a" });
    expect(result.current.quotes.map((item) => item.startLine)).toEqual([3]);
    rerender({ sessionId: "b" });
    expect(result.current.quotes.map((item) => item.startLine)).toEqual([9]);
  });

  it("keeps a new conversation's quotes apart from an existing thread's", () => {
    const { result, rerender } = render({ sessionId: "" });
    act(() => { result.current.addQuote(quote(1)); });
    rerender({ sessionId: "a" });
    expect(result.current.quotes).toEqual([]);
    rerender({ sessionId: "" });
    expect(result.current.quotes.map((item) => item.startLine)).toEqual([1]);
  });

  it("hands the actions only the shown target's quotes, with that target", () => {
    const { result, rerender } = render({ sessionId: "a" });
    act(() => { result.current.addQuote(quote(3)); });
    rerender({ sessionId: "b" });
    const last = sent.options[sent.options.length - 1];
    expect(last.quotes).toEqual([]);
    expect(last.quoteTarget).toMatchObject({ workspace: PROJECT, checkoutKey: "" });
  });

  it("asks for a confirmation before a quote from another checkout goes to a worktree thread, per target", async () => {
    const { result, rerender } = render({ sessionId: "w" });
    await waitFor(() => expect(result.current.quoteTarget).toMatchObject({ checkoutKey: WORKTREE, label: "feat/x" }));
    act(() => { result.current.addQuote(quote(5)); });
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("mismatch");
    act(() => result.current.confirmQuote(result.current.quotes[0].id));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("confirmed");
    // The same quote from the worktree itself needs nothing.
    act(() => { result.current.addQuote(quote(6, { checkoutKey: WORKTREE, checkoutLabel: "feat/x" })); });
    expect(result.current.quoteStatus(result.current.quotes[1])).toBe("match");
    rerender({ sessionId: "a" });
    expect(result.current.quotes).toEqual([]);
  });

  it("drops a new conversation's confirmation when its environment changes", () => {
    const { result } = render({ sessionId: "" });
    act(() => { result.current.addQuote(quote(5)); });
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("match");
    act(() => result.current.setRuntimeKind("worktree"));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("mismatch");
    act(() => result.current.confirmQuote(result.current.quotes[0].id));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("confirmed");
    act(() => result.current.setRuntimeKind("local"));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("match");
    act(() => result.current.setRuntimeKind("worktree"));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("confirmed");
  });

  it("refuses a quote read in another project, and one whose checkout only shares the display name", async () => {
    const { result } = render({ sessionId: "w" });
    await waitFor(() => expect(result.current.quoteTarget.checkoutKey).toBe(WORKTREE));
    act(() => { result.current.addQuote(quote(1, { workspace: "/work/other" })); });
    act(() => { result.current.addQuote(quote(2, { checkoutKey: "/elsewhere/feat-x", checkoutLabel: "feat/x" })); });
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("foreign");
    expect(result.current.quoteStatus(result.current.quotes[1])).toBe("mismatch");
    act(() => result.current.confirmQuote(result.current.quotes[0].id));
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("foreign");
  });

  it("treats a worktree thread whose checkout Core did not name as an unknown checkout", async () => {
    const odd: Session = { ...session("odd"), runtime: { kind: "worktree" } };
    const { result } = render({ sessionId: "odd", sessionList: [...sessions, odd] });
    await waitFor(() => expect(bridge.sessionRuntime).toHaveBeenCalledWith("odd"));
    act(() => { result.current.addQuote(quote(1)); });
    expect(result.current.quoteTarget.checkoutKey).toBeNull();
    expect(result.current.quoteStatus(result.current.quotes[0])).toBe("mismatch");
  });
});
