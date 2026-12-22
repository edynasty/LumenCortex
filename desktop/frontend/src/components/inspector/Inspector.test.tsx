import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { Inspector } from "./Inspector";

const labels = copy.en;

const baseProps: ComponentProps<typeof Inspector> = {
  tab: "run",
  events: [],
  modelRef: "",
  models: [],
  policy: "full",
  maxSteps: 24,
  command: "",
  lspCommand: "",
  lspArgs: "",
  lspLanguage: "",
  lspStatus: { servers: [], error: "" },
  lspDiagnosticPath: "",
  lspDiagnostics: [],
  subagents: [],
  workspaceOpen: true,
  selectedSessionId: "a",
  running: false,
  busy: false,
  taskPanel: null,
  filesPanel: null,
  windowPanel: null,
  checksPanel: null,
  labels,
  onTabChange: () => undefined,
  onClose: () => undefined,
  onModelChange: () => undefined,
  onOpenProviders: () => undefined,
  onPolicyChange: () => undefined,
  onMaxStepsChange: () => undefined,
  onCommandChange: () => undefined,
  onLSPCommandChange: () => undefined,
  onLSPArgsChange: () => undefined,
  onLSPLanguageChange: () => undefined,
  onLSPDiagnosticPathChange: () => undefined,
  onRefreshLSPDiagnostics: () => undefined,
  onStartLSP: () => undefined,
  onStopLSP: () => undefined,
  onOpenSubagent: () => undefined,
  onRunShell: () => undefined,
  onPinnedChange: () => undefined,
  onOpenSubject: () => undefined,
};

const pinButton = () => screen.getByRole("button", { name: labels.inspectorPin });

describe("Inspector subject and pin (module-2-agents DESIGN §8)", () => {
  it("has no pin while its subject is the project", () => {
    render(<Inspector {...baseProps} selectedSessionId="" />);
    expect(screen.queryByRole("button", { name: labels.inspectorPin })).toBeNull();
  });

  it("pins the session it follows, and says nothing more until it is pinned", async () => {
    const onPinnedChange = vi.fn();
    render(<Inspector {...baseProps} subject={{ title: "Fix login", pinned: false, elsewhere: false }} onPinnedChange={onPinnedChange} />);
    expect(pinButton()).toHaveAttribute("aria-pressed", "false");
    expect(screen.queryByText(labels.inspectorPinned)).toBeNull();
    await userEvent.click(pinButton());
    expect(onPinnedChange).toHaveBeenCalledWith(true);
  });

  it("names a session pinned elsewhere in words, opens it, and unpins", async () => {
    const onOpenSubject = vi.fn();
    const onPinnedChange = vi.fn();
    render(
      <Inspector
        {...baseProps}
        subject={{ title: "Fix login", pinned: true, elsewhere: true }}
        onOpenSubject={onOpenSubject}
        onPinnedChange={onPinnedChange}
      />,
    );
    expect(pinButton()).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText(labels.inspectorPinned)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: labels.inspectorOpenSubject.replace("{title}", "Fix login") }));
    expect(onOpenSubject).toHaveBeenCalledTimes(1);
    await userEvent.click(pinButton());
    expect(onPinnedChange).toHaveBeenCalledWith(false);
  });

  it("names a pinned session whose title holds $ patterns verbatim", () => {
    render(<Inspector {...baseProps} subject={{ title: "a$&b$$c$'d {title}", pinned: true, elsewhere: true }} />);
    expect(screen.getByRole("button", { name: "Open a$&b$$c$'d {title}" })).toBeInTheDocument();
  });

  it("leaves the composer's run settings to the composer in front while pinned elsewhere", () => {
    const { rerender } = render(<Inspector {...baseProps} subject={{ title: "Fix login", pinned: true, elsewhere: true }} />);
    expect(screen.getByText(labels.inspectorPinnedSettings)).toBeInTheDocument();
    expect(screen.queryByLabelText(labels.modelSelect)).toBeNull();
    expect(screen.queryByLabelText(labels.maxSteps)).toBeNull();
    expect(screen.queryByLabelText(labels.lspCommand)).toBeNull();
    // The shell still runs, in the pinned session's checkout.
    expect(screen.getByLabelText(labels.shellCommand)).toBeInTheDocument();

    rerender(<Inspector {...baseProps} subject={{ title: "Fix login", pinned: true, elsewhere: false }} />);
    expect(screen.queryByText(labels.inspectorPinnedSettings)).toBeNull();
    expect(screen.getByLabelText(labels.maxSteps)).toBeInTheDocument();
    // Pinned to the session in front: the strip names it, but there is nothing to open.
    expect(screen.queryByRole("button", { name: labels.inspectorOpenSubject.replace("{title}", "Fix login") })).toBeNull();
  });
});
