import { StrictMode, useContext } from "react";
import { act, fireEvent, render, renderHook, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HarnessDescriptor, HarnessView, Session } from "../../types";
import { HarnessTerminalContext } from "../terminal/harness-login";
import { HarnessContext, useHarness, useLiveAnswerCommitted } from "../../app/hooks/useHarness";
import { HarnessTurn, LiveHarness, LiveHarnessContext } from "../thread/LiveHarness";
import { Composer } from "./Composer";
import { EnvironmentStrip } from "./EnvironmentStrip";

const rpc = vi.hoisted(() => ({ listHarnesses: vi.fn(), probeHarness: vi.fn(), harnessState: vi.fn(), answerHarnessPermission: vi.fn() }));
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
    rpc.harnessState.mockResolvedValue({ harness: "omp", status: "idle" });
  });
  afterEach(() => { vi.useRealTimers(); });

  it("does not probe on mount, blocks both sends until negotiation, then works without a native agent or model", async () => {
    const first = Promise.withResolvers<HarnessView>();
    rpc.probeHarness.mockReturnValueOnce(first.promise);
    const send = vi.fn();
    render(<Draft send={send} />);
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /^OMP/ }));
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
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    const omp = await screen.findByRole("menuitemradio", { name: /^OMP/ });
    await act(async () => { fireEvent.click(omp); });
    rerender(<Draft send={send} opening />);
    expect(screen.getByRole("button", { name: /^Executor:/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: labels.harnessRefresh })).toBeDisabled();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
  });
  it("keeps setup failures distinct, never renders an exception payload and recovers only on refresh", async () => {
    rpc.probeHarness.mockRejectedValueOnce(new Error("stderr secret marker"))
      .mockResolvedValueOnce({ harness: "agy", status: "auth_required" }).mockResolvedValueOnce({ ...config, harness: "agy" });
    render(<Draft send={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    const agy = await screen.findByRole("menuitemradio", { name: /^Antigravity/ });
    await act(async () => { fireEvent.click(agy); });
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
    const changed = { id: "engine", value: "m2" };
    act(() => result.current.change(other.id, other.value));
    act(() => result.current.change(level.id, "b"));
    act(() => result.current.change("engine", "m"));
    expect(result.current.settings).toEqual([other, effort]);
    act(() => result.current.change("engine", "m2"));
    expect(result.current.settings).toEqual([other, changed]);
    act(() => result.current.change(level.id, "b"));
    act(() => result.current.change("engine", "m2"));
    expect(result.current.settings).toEqual([other, changed, effort]);
    act(() => result.current.change("engine", "m"));
    expect(result.current.settings).toEqual([other]);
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
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /^OpenCode/ }));
    expect(screen.getByText(labels.harnessTrust)).toBeVisible();
    expect(screen.queryByRole("button", { name: labels.harnessRefresh })).toBeNull();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    unmount();
    rpc.listHarnesses.mockRejectedValueOnce(new Error("NOT_SUPPORTED"));
    render(<Draft send={send} />);
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    expect(await screen.findByText(labels.harnessRegistryUnavailable)).toBeVisible();
    expect(screen.queryByRole("menuitemradio", { name: /^OpenCode/ })).toBeNull();
    fireEvent.click(screen.getByRole("menuitem", { name: labels.harnessRegistryUnavailable }));
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    expect(await screen.findByRole("menuitemradio", { name: /^OpenCode/ })).toBeVisible();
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
    rpc.probeHarness.mockResolvedValue({ harness: "test-agent", status: "auth_required", loginCommand: "agent-proposed auth" });
    render(<HarnessTerminalContext.Provider value={terminal}><Draft send={vi.fn()} /></HarnessTerminalContext.Provider>);
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /^Review Agent/ }));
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
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /^Review Agent/ }));
    expect(await screen.findByText(labels.harnessAuth)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Sign in using/ })).toBeNull();
    expect(terminal.open).not.toHaveBeenCalled();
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
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /^OpenCode/ }));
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
