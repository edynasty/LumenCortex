import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { useAgentCatalog } from "../../app/hooks/useAgentCatalog";
import { useComposerDrafts } from "../../app/hooks/useComposerDraft";
import { useConversation } from "../../app/hooks/useConversation";
import { useComposerQuotes } from "../../app/hooks/useEditorSelectionQuotes";
import { WorkspaceReviewRoute } from "../../app/WorkspaceReviewRoute";
import { AGENT_LIMITS, builtinAgents } from "../../app/agent-catalog";
import { ChangesPanel, type ChangesPanelProps } from "./ChangesPanel";
import { sessionChangesSource } from "./useChanges";
import type { SendInstruction } from "./useReviewSend";

const mocks = vi.hoisted(() => ({
  sessionGitStatus: vi.fn(), sessionGitDiff: vi.fn(), sessionReadWorkspaceFile: vi.fn(), sessionGitRevert: vi.fn(),
  sessionGitUnstage: vi.fn(), sessionGitCommit: vi.fn(),
  sessionRuntime: vi.fn(), agents: vi.fn(), messagePage: vi.fn(), getSession: vi.fn(), state: vi.fn(),
  listHarnesses: vi.fn(), harnessState: vi.fn(), probeHarness: vi.fn(), continueAgent: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks, onRuntimeEvent: () => () => undefined }));

const patch = (path: string, ...rows: string[]) => [`diff --git a/${path} b/${path}`, `--- a/${path}`, `+++ b/${path}`, ...rows, ""].join("\n");
const A = patch("a.go", "@@ -10,3 +10,3 @@", " one", "-two", "+TWO", " three");
const B = patch("b.go", "@@ -1 +1 @@", "-x", "+y");

let threads = 0;
function open(props: Partial<ChangesPanelProps> = {}) {
  const all: ChangesPanelProps = { source: sessionChangesSource(`t${++threads}`), running: false, busy: false, labels: copy.en, variant: "panel", onSendInstruction: vi.fn(async () => ({ status: "sent" as const })), ...props };
  const view = render(<ChangesPanel {...all} />);
  return { ...view, props: all, again: (next: Partial<ChangesPanelProps>) => view.rerender(<ChangesPanel {...all} {...next} />) };
}
const row = (container: HTMLElement, text: string) => [...container.querySelectorAll<HTMLElement>("[data-row]")].find((item) => item.textContent?.includes(text))!;
// jsdom has no PointerEvent; a mouse event of that name carries the button.
const press = (element: HTMLElement) => { fireEvent(element, new MouseEvent("pointerdown", { bubbles: true, button: 0 })); fireEvent(window, new MouseEvent("pointerup")); };
const comment = async (container: HTMLElement, line: string, text: string) => {
  press(row(container, line).querySelector<HTMLElement>(".diff-num.is-new")!);
  const box = await screen.findByPlaceholderText("What should change here?");
  fireEvent.change(box, { target: { value: text } });
  fireEvent.keyDown(box, { key: "Enter", metaKey: true });
};

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  mocks.sessionGitStatus.mockResolvedValue({ files: [{ path: "a.go", index: " ", worktree: "M" }, { path: "b.go", index: " ", worktree: "M" }] });
  mocks.sessionGitDiff.mockResolvedValue({ path: "", content: A + B, bytes: 1, truncated: false, staged: false });
});

describe("ChangesPanel", () => {
  it("sends from Changes after an external turn without discovery, preserving feedback typed while sending", async () => {
    const session = { id: "bound-review", createdAt: "", updatedAt: "", harness: "review-agent", status: "completed", goal: "review" };
    const workspace = "/repo";
    const sent = vi.fn();
    const pending = Promise.withResolvers<void>();
    mocks.sessionRuntime.mockResolvedValue({ kind: "local", path: workspace });
    mocks.agents.mockResolvedValue({ agents: builtinAgents(), limits: AGENT_LIMITS, globalPath: "", globalDigest: "" });
    mocks.messagePage.mockResolvedValue({ messages: [], hasMore: false, nextBefore: 0 });
    mocks.getSession.mockResolvedValue(session);
    mocks.state.mockResolvedValue({ workspace, sessions: [session], activeRuns: [] });
    mocks.listHarnesses.mockResolvedValue([{ id: session.harness, label: "Review Agent" }]);
    mocks.harnessState.mockResolvedValue({ harness: session.harness, status: "idle", settings: [{ id: "mode", value: "plan" }] });
    mocks.continueAgent.mockReturnValue(pending.promise);
    function Changes({ running, trusted }: { running: boolean; trusted: boolean }) {
      const limit = { maxAgents: 2, maxChildrenPerParent: 1 };
      const c = useConversation({
        workspace, workspaceGeneration: 17, sessionId: session.id, newDraftKey: "new", sessions: [session],
        activeRunIds: new Set(running ? [session.id] : []), catalog: useAgentCatalog({ workspace }),
        config: { workspace, trusted, models: [], model: "", failover: [], warnings: [], globalPath: "", globalDigest: "",
          concurrency: { current: limit, default: limit, max: limit } },
        drafts: useComposerDrafts(), quoteStore: useComposerQuotes(), policy: "workspace", rememberModel: vi.fn(), maxSteps: 24,
        labels: copy.en, busy: false, setBusy: vi.fn(), setWorkspaceState: vi.fn(), setError: vi.fn(), onNotice: vi.fn(),
        onCreated: vi.fn(), onReviewSent: sent,
      });
      return <WorkspaceReviewRoute session={session} runtime={c.runtime} busy={c.busy} running={c.running}
        labels={copy.en} sendBlocked={c.harnessBlocked} onSendInstruction={c.sendReviewInstruction} />;
    }
    const view = render(<Changes running trusted />);
    const note = await screen.findByLabelText(copy.en.reviewInstruction);
    fireEvent.change(note, { target: { value: "Keep the old API" } });
    const send = screen.getByRole("button", { name: copy.en.sendToAgent });
    expect(send).toBeDisabled();
    view.rerender(<Changes running={false} trusted={false} />);
    await act(async () => { fireEvent.click(send); });
    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect(note).toHaveValue("Keep the old API");
    mocks.harnessState.mockRejectedValueOnce("WORKSPACE_UNTRUSTED: the workspace is not trusted for this operation");
    await act(async () => view.rerender(<Changes running={false} trusted />));
    expect(mocks.harnessState).toHaveBeenCalledWith(session.id);
    expect(send).toBeDisabled();
    expect(send).toHaveAttribute("title", copy.en.harnessTrust);
    fireEvent.keyDown(note, { key: "Enter", metaKey: true });
    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect(note).toHaveValue("Keep the old API");
    view.rerender(<Changes running={false} trusted={false} />);
    await act(async () => view.rerender(<Changes running={false} trusted />));
    expect(send).toBeEnabled();
    fireEvent.click(send);
    expect(mocks.continueAgent).toHaveBeenCalledExactlyOnceWith(session.id, expect.stringContaining("Keep the old API"),
      { harness: session.harness, harnessSettings: [] });
    fireEvent.change(note, { target: { value: "Next change" } });
    await act(async () => pending.resolve());
    expect(note).toHaveValue("Next change");
    expect(sent).toHaveBeenCalledExactlyOnceWith(session.id);
    expect(mocks.probeHarness).not.toHaveBeenCalled();
  });

  it("sends the collected comments as one instruction, and only then lets go of them", async () => {
    const onSendInstruction = vi.fn<SendInstruction>().mockResolvedValueOnce({ status: "not_sent", reason: "lock held" }).mockResolvedValueOnce({ status: "sent" });
    const { container } = open({ onSendInstruction });
    await screen.findByText("TWO");
    await comment(container, "TWO", "Lower case");
    await comment(container, "y", "Why y?");
    const send = screen.getByRole("button", { name: copy.en.sendToAgent });
    await act(async () => { fireEvent.click(send); });
    expect(screen.getByRole("alert")).toHaveTextContent("lock held");
    expect(screen.getByText("2 comments")).toBeVisible();
    await act(async () => { fireEvent.click(send); });
    const [subject, text] = onSendInstruction.mock.calls[1];
    expect(subject).toBe("a.go, b.go");
    expect(text).toBe("1. a.go:11\n```diff\n+TWO\n```\nLower case\n\n2. b.go:1\n```diff\n+y\n```\nWhy y?");
    expect(screen.queryByText("2 comments")).toBeNull();
  });

  it("keeps comments while the panel is closed, and says when their code is gone", async () => {
    const first = open();
    await screen.findByText("TWO");
    await comment(first.container, "TWO", "Lower case");
    first.unmount();
    mocks.sessionGitDiff.mockResolvedValue({ path: "", content: A.replace("+TWO", "+2") + B, bytes: 1, truncated: false, staged: false });
    open({ source: first.props.source });
    expect(await screen.findByText("Code changed")).toBeVisible();
    expect(screen.getByText("Lower case")).toBeVisible();
  });

  it("cannot send while the agent works, by the button or by the key", async () => {
    const { container, again, props } = open();
    await screen.findByText("TWO");
    await comment(container, "TWO", "Lower case");
    again({ running: true });
    expect(screen.getByRole("button", { name: copy.en.sendToAgent })).toBeDisabled();
    fireEvent.keyDown(screen.getByLabelText(copy.en.reviewInstruction), { key: "Enter", metaKey: true });
    fireEvent.keyDown(container.querySelector(".changes-scroll")!, { key: "Enter", metaKey: true });
    expect(props.onSendInstruction).not.toHaveBeenCalled();
  });

  it("steps through changes across files, comments with c, and leaves typing alone", async () => {
    const { container } = open();
    await screen.findByText("TWO");
    const scroll = container.querySelector<HTMLElement>(".changes-scroll")!;
    const picked = () => [...container.querySelectorAll(".is-picked .diff-text")].map((item) => item.textContent);
    fireEvent.keyDown(scroll, { key: "]" });
    expect(picked()).toEqual(["two", "TWO"]);
    fireEvent.keyDown(scroll, { key: "]" });
    expect(picked()).toEqual(["x", "y"]);
    fireEvent.keyDown(scroll, { key: "[" });
    expect(picked()).toEqual(["two", "TWO"]);
    fireEvent.keyDown(scroll, { key: "c" });
    const box = await screen.findByPlaceholderText("What should change here?");
    fireEvent.keyDown(box, { key: "]" });
    expect(picked()).toEqual(["two", "TWO"]);
    fireEvent.change(box, { target: { value: "half a thought" } });
    fireEvent.keyDown(box, { key: "Escape" });
    expect(screen.queryByPlaceholderText("What should change here?")).toBeNull();
    // The same lines again: the words are back.
    fireEvent.keyDown(scroll, { key: "[" });
    fireEvent.keyDown(scroll, { key: "]" });
    fireEvent.keyDown(scroll, { key: "[" });
    fireEvent.keyDown(scroll, { key: "c" });
    expect(await screen.findByPlaceholderText("What should change here?")).toHaveValue("half a thought");
  });

  it("folds a file that is ticked off, and opens it unticked when its change is another one", async () => {
    const { container, again } = open();
    await screen.findByText("TWO");
    fireEvent.click(within(container.querySelector<HTMLElement>("[data-path='a.go']")!).getByRole("checkbox"));
    const section = () => within(container.querySelector<HTMLElement>("[data-path='a.go']")!);
    expect(section().getByRole("button", { name: "Expand a.go" })).toBeVisible();
    mocks.sessionGitDiff.mockResolvedValue({ path: "", content: A.replace("+TWO", "+2") + B, bytes: 1, truncated: false, staged: false });
    again({ refreshKey: 1 });
    await waitFor(() => expect(section().getByRole("checkbox")).not.toBeChecked());
    expect(section().getByRole("button", { name: "Collapse a.go" })).toBeVisible();
  });

  it("shows more of a file only when its text is the one compared", async () => {
    const lines = Array.from({ length: 12 }, (_, i) => ["one", "TWO", "three"][i - 9] ?? `line ${i + 1}`);
    const read = (content: string) => ({ file: { path: "a.go", revision: "r", size: 1, binary: false, content, bom: false, eol: "lf" } });
    mocks.sessionReadWorkspaceFile.mockResolvedValueOnce(read(["added since", ...lines].join("\n"))).mockResolvedValueOnce(read(`${lines.join("\n")}\n`));
    open();
    fireEvent.click(await screen.findByRole("button", { name: "Show 9 lines" }));
    expect(await screen.findByText(/Refresh to see its lines/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Show 9 lines" }));
    expect(await screen.findByText("line 9")).toBeVisible();
    expect(screen.queryByText(/Refresh to see its lines/)).toBeNull();
  });

  it("unstages the displayed side of a partially staged file and preserves its commit draft across scope loads", async () => {
    mocks.sessionGitStatus.mockResolvedValue({ files: [{ path: "a.go", index: "M", worktree: "M" }] });
    mocks.sessionGitUnstage.mockResolvedValue({ output: "" });
    const { container } = open({ variant: "page" });
    const message = () => screen.getByRole("textbox", { name: copy.en.commitPlaceholder });
    await screen.findByText("TWO");
    fireEvent.change(message(), { target: { value: "Commit only the index" } });
    fireEvent.click(screen.getByRole("radio", { name: /^Staged/ }));
    await screen.findByText("TWO");
    expect(message()).toHaveValue("Commit only the index");
    fireEvent.click(within(container.querySelector<HTMLElement>("[data-path='a.go']")!).getByRole("button", { name: "Actions for a.go" }));
    expect(screen.queryByRole("menuitem", { name: copy.en.stage })).toBeNull();
    await act(async () => { fireEvent.click(screen.getByRole("menuitem", { name: copy.en.unstage })); });
    expect(mocks.sessionGitUnstage).toHaveBeenCalledWith(expect.any(String), "a.go");
  });

  it("keeps the commit message after a refusal and does not carry it to another checkout", async () => {
    mocks.sessionGitCommit.mockRejectedValueOnce(new Error("nothing staged"));
    const { again } = open({ variant: "page" });
    const input = await screen.findByRole("textbox", { name: copy.en.commitPlaceholder });
    fireEvent.change(input, { target: { value: "Keep me" } });
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: copy.en.commit })); });
    expect(mocks.sessionGitCommit).toHaveBeenCalledWith(expect.any(String), "Keep me");
    expect(input).toHaveValue("Keep me");
    again({ source: sessionChangesSource("different-checkout") });
    expect(await screen.findByRole("textbox", { name: copy.en.commitPlaceholder })).toHaveValue("");
  });

  it("asks before it reverts, and offers a retry when the list cannot be read", async () => {
    const { container, unmount } = open();
    await screen.findByText("TWO");
    fireEvent.click(within(container.querySelector<HTMLElement>("[data-path='b.go']")!).getByRole("button", { name: "Actions for b.go" }));
    fireEvent.click(screen.getByRole("menuitem", { name: copy.en.revert }));
    expect(mocks.sessionGitRevert).not.toHaveBeenCalled();
    mocks.sessionGitRevert.mockResolvedValue({ output: "" });
    await act(async () => { fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: copy.en.revert })); });
    expect(mocks.sessionGitRevert).toHaveBeenCalledWith(expect.any(String), "b.go");
    unmount();
    mocks.sessionGitStatus.mockRejectedValueOnce(new Error("no repository"));
    open();
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    expect(await screen.findByText("TWO")).toBeVisible();
  });
});
