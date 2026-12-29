import { StrictMode, useContext } from "react";
import { act, fireEvent, render, renderHook, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HarnessView, Session } from "../../types";
import { HarnessContext, useHarness, useLiveAnswerCommitted } from "../../app/hooks/useHarness";
import { HarnessTurn, LiveHarness, LiveHarnessContext } from "../thread/LiveHarness";
import { Composer } from "./Composer";
import { EnvironmentStrip } from "./EnvironmentStrip";

const rpc = vi.hoisted(() => ({ probeHarness: vi.fn(), harnessState: vi.fn(), answerHarnessPermission: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: rpc }));
const labels = copy.en;
const session: Session = { id: "s", harness: "omp", status: "running", createdAt: "", updatedAt: "", goal: "Read file" };
const config: HarnessView = {
  harness: "omp", status: "ready", configOptions: [
    { id: "model", name: "Model", currentValue: "m", options: [{ value: "m", name: "Model One" }, { value: "m2", name: "Model Two" }] },
    { id: "thinking", name: "Thinking", currentValue: "a", options: [{ value: "a", name: "Low" }, { value: "b", name: "High" }] },
  ],
};

function Draft({ send, row, opening = false }: { send: () => void; row?: Session; opening?: boolean }) {
  const harness = useHarness("/repo", 1, row?.id ?? "", row, false, true, opening);
  return <HarnessContext.Provider value={{ ...harness, onTrust: vi.fn(), busy: opening }}>
    <Composer variant={row ? "thread" : "new"} copy={labels} value="check" canSubmit busy={opening} onValueChange={vi.fn()}
      onSubmit={(e) => { e.preventDefault(); send(); }} models={[]} modelRef="" recentModelRefs={[]} effortOptions={[]}
      agent={{ agents: [], selectedId: "", onSelect: vi.fn() }} policy="workspace" contextPaths={[]}
      onModelChange={vi.fn()} onEffortChange={vi.fn()} onPickContextFiles={vi.fn()} onPickContextFolder={vi.fn()}
      onRemoveContextPath={vi.fn()} onOpenSettings={vi.fn()} onPolicyChange={vi.fn()}
      environment={<EnvironmentStrip variant="new" projectName="repo" projectPath="/repo" copy={labels}
        runtime="local" disabled={opening} onRuntimeChange={vi.fn()} onPickWorkspace={vi.fn()} />} />
  </HarnessContext.Provider>;
}

function LiveContent() {
  const view = useContext(LiveHarnessContext);
  return view ? <HarnessTurn view={view} labels={labels} /> : null;
}
function Run({ runId, reconcile }: { runId: string; reconcile: () => Promise<void> }) {
  const controls = useHarness("/repo", 1, session.id, session, true, true);
  return <HarnessContext.Provider value={{ ...controls, busy: false, onTrust: vi.fn() }}>
    <LiveHarness key={runId} runId={runId} sessionId={session.id} labels={labels} reconcile={reconcile}><LiveContent /></LiveHarness>
  </HarnessContext.Provider>;
}

describe("external executor", () => {
  beforeEach(() => { for (const method of Object.values(rpc)) method.mockReset(); });
  afterEach(() => { vi.useRealTimers(); });

  it("does not probe on mount, blocks both sends until negotiation, then works without a native agent or model", async () => {
    const first = Promise.withResolvers<HarnessView>();
    rpc.probeHarness.mockReturnValueOnce(first.promise);
    const send = vi.fn();
    render(<Draft send={send} />);
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /^OMP/ }));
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
    rerender(<Draft send={send} row={{ ...created, status: "completed" }} />);
    expect(screen.getByRole("button", { name: labels.resume })).toBeDisabled();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: labels.harnessRefresh })); });
    fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("disables the picker, discovery and submission while another workspace opens", async () => {
    const send = vi.fn();
    rpc.probeHarness.mockResolvedValue(config);
    const { rerender } = render(<Draft send={send} />);
    fireEvent.click(screen.getByRole("button", { name: /^Executor:/ }));
    await act(async () => { fireEvent.click(screen.getByRole("menuitemradio", { name: /^OMP/ })); });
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
    await act(async () => { fireEvent.click(screen.getByRole("menuitemradio", { name: /^Antigravity/ })); });
    expect(screen.getByText(labels.harnessProtocol)).toBeVisible();
    expect(screen.queryByText(/stderr secret marker/)).toBeNull();
    const refresh = screen.getByRole("button", { name: labels.harnessRefresh });
    await act(async () => { fireEvent.click(refresh); });
    expect(screen.getByText(labels.harnessAuth)).toBeVisible();
    expect(screen.getByRole("button", { name: labels.start })).toBeDisabled();
    await act(async () => { fireEvent.click(refresh); });
    expect(screen.getByRole("button", { name: labels.start })).toBeEnabled();
  });

  it("discards stale probes, consumes replacement choices and never silently continues under a different pin", async () => {
    const slow = Promise.withResolvers<HarnessView>();
    rpc.probeHarness.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(config)
      .mockResolvedValueOnce({ ...config, configOptions: [{ ...config.configOptions![1], currentValue: "b" }, config.configOptions![0]] })
      .mockResolvedValueOnce({ ...config, configOptions: [{ ...config.configOptions![0], currentValue: "m2" }] });
    const { result, rerender } = renderHook(({ row }: { row?: Session }) => useHarness("/repo", 1, row?.id ?? "", row, false, true), { initialProps: {} });
    act(() => result.current.select("agy"));
    await act(async () => result.current.select("omp"));
    await act(async () => slow.resolve({ harness: "agy", status: "auth_required" }));
    expect(result.current.id).toBe("omp");
    await act(async () => result.current.change("thinking", "b"));
    await act(async () => result.current.change("model", "m2"));
    expect(rpc.probeHarness).toHaveBeenLastCalledWith("", "omp", [{ id: "model", value: "m2" }], 1);
    expect(result.current.settings).toEqual([{ id: "model", value: "m2" }]);
    rerender({ row: { ...session, status: "completed", harness: "agy" } });
    act(() => result.current.select("lcx"));
    expect(result.current.id).toBe("agy");
    expect(result.current.ready).toBe(false);
    expect(result.current.options).toEqual([]);
    expect(rpc.probeHarness).toHaveBeenCalledTimes(4);
    rerender({ row: { ...session, harness: undefined } });
    expect(result.current.id).toBe("lcx");
  });

  it("binds discovery to the displayed workspace generation and refuses selection during a switch", async () => {
    rpc.probeHarness.mockResolvedValue(config);
    const { result, rerender } = renderHook(({ opening, generation }) =>
      useHarness("/repo", generation, "", undefined, false, true, opening),
    { initialProps: { opening: true, generation: 7 } });
    act(() => result.current.select("omp"));
    expect(rpc.probeHarness).not.toHaveBeenCalled();
    rerender({ opening: false, generation: 8 });
    await act(async () => result.current.select("omp"));
    expect(rpc.probeHarness).toHaveBeenCalledExactlyOnceWith("", "omp", [], 8);
    rerender({ opening: true, generation: 8 });
    expect(result.current.ready).toBe(false);
    act(() => result.current.refresh());
    expect(rpc.probeHarness).toHaveBeenCalledTimes(1);
  });

  it("invalidates a live catalog before the next process and requires rediscovery", async () => {
    rpc.probeHarness.mockResolvedValue(config);
    const row = { ...session, status: "completed" };
    const { result, rerender } = renderHook(({ running }) => useHarness("/repo", 2, row.id, row, running, true), {
      initialProps: { running: false },
    });
    await act(async () => result.current.refresh());
    expect(result.current.ready).toBe(true);
    rerender({ running: true });
    act(() => result.current.acceptLiveOptions([{ ...config.configOptions![0], currentValue: "m2" }]));
    expect(result.current.options[0].currentValue).toBe("m2");
    expect(result.current.ready).toBe(false);
    rerender({ running: false });
    expect(result.current.ready).toBe(false);
    expect(result.current.options).toEqual([]);
    expect(rpc.probeHarness).toHaveBeenCalledTimes(1);
    await act(async () => result.current.refresh());
    expect(result.current.ready).toBe(true);
    expect(result.current.options[0].currentValue).toBe("m");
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
    expect(screen.queryByText("Forever")).toBeNull();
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
    const turn = () => screen.getByRole("group", { name: "OMP", hidden: true });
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
