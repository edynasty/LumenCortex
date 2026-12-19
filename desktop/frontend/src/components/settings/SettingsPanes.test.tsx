import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { BuildInfo, Health, WorkspaceState } from "../../types";
import { useStorageHealth } from "../../app/hooks/useStorageHealth";
import { AboutPane } from "./SettingsPanes";

const mocks = vi.hoisted(() => ({ buildInfo: vi.fn(), health: vi.fn() }));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const build: BuildInfo = {
  app: "LumenCortex Desktop",
  appVersion: "0.1.0",
  commit: "0f6d9214c2ab7c1d5e8f3a9b6d4c2e1f0a9b8c7d",
  commitSource: "ldflags",
  builtAt: "2026-10-22T18:04:00Z",
  coreModule: "github.com/edynasty/LumenCortex",
  coreVersion: "v0.1.2",
  coreLocal: false,
  coreRuntimeVersion: "0.1.2-preview",
  goVersion: "go1.24.3",
  goos: "darwin",
  goarch: "arm64",
};

const health: Health = {
  database: { kind: "workspace_store" },
  budget: { softBytes: 1024, hardBytes: 2048, maxAgents: 4 },
  usedBytes: 0,
  activeAgents: 0,
  pressure: false,
};

function renderAbout(overrides: Partial<BuildInfo> = {}, onError = vi.fn()) {
  mocks.buildInfo.mockResolvedValue({ ...build, ...overrides });
  render(<AboutPane labels={labels} locale="en" health={health} workspace="/repo/demo" onError={onError} />);
  return { onError };
}

describe("About pane", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
  });

  it("shows the Desktop version and the Core identity as separate rows", async () => {
    renderAbout();

    expect(await screen.findByText("v0.1.0")).toBeInTheDocument();
    expect(screen.getByText(labels.aboutVersion)).toBeInTheDocument();
    expect(screen.getByText("v0.1.2")).toBeInTheDocument();
    expect(screen.getByText("0.1.2-preview")).toBeInTheDocument();
    expect(screen.getByText("0f6d921")).toBeInTheDocument();
    expect(screen.getByText("go1.24.3")).toBeInTheDocument();
    expect(screen.getByText("darwin/arm64")).toBeInTheDocument();
    expect(screen.getByText("Workspace database")).toBeInTheDocument();
  });

  it("marks a local Core replace and a dirty commit", async () => {
    renderAbout({ coreLocal: true, coreLocalPath: "/Users/demo/LumenCortex-Core", commit: `${build.commit}-dirty` });

    expect(await screen.findByText(/local replace/)).toBeInTheDocument();
    expect(screen.getByText(/\/Users\/demo\/LumenCortex-Core/)).toBeInTheDocument();
    expect(screen.getByText("0f6d921-dirty")).toBeInTheDocument();
  });

  it("copies the version summary", async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    renderAbout();

    await user.click(await screen.findByRole("button", { name: labels.aboutCopyVersion }));

    expect(writeText).toHaveBeenCalledTimes(1);
    const text = writeText.mock.calls[0][0] as string;
    expect(text).toContain("Desktop version: v0.1.0");
    expect(text).toContain("Core module: v0.1.2");
    expect(text).toContain("Commit: 0f6d921");
    expect(text).toContain("Current project: /repo/demo");
    expect(screen.getByRole("button", { name: labels.aboutCopiedVersion })).toBeInTheDocument();
  });

  describe.each([
    { locale: "en" as const, label: "Database", available: "Workspace database" },
    { locale: "zh-CN" as const, label: "数据库", available: "工作区数据库" },
  ])("Q7 database status ($locale)", ({ locale, label, available }) => {
    it.each(["workspace_store", "unavailable", "failed", "no workspace"] as const)("shows and copies only the symbolic status for %s", async (scenario) => {
      const user = userEvent.setup();
      const writeText = vi.fn().mockResolvedValue(undefined);
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
      mocks.buildInfo.mockResolvedValue(build);
      const state: WorkspaceState = { workspace: "/repo/demo", sessions: [], activeRuns: [], workspaceGeneration: 1 };
      const privatePath = "/private/data/lumencortex.db";
      mocks.health.mockResolvedValueOnce({ ...health, database: { kind: "workspace_store", path: privatePath } });
      mocks.health.mockImplementationOnce(async () => {
        if (scenario === "failed") throw new Error(`database unavailable: ${privatePath}`);
        return { ...health, database: { kind: scenario, path: privatePath } };
      });
      function About({ state }: { state: WorkspaceState }) {
        return <AboutPane labels={copy[locale]} locale={locale} health={useStorageHealth(state)} workspace={state.workspace} onError={vi.fn()} />;
      }
      const { rerender } = render(<About state={state} />);
      await screen.findByText(available);
      if (scenario !== "workspace_store") {
        rerender(<About state={{ ...state, workspace: scenario === "no workspace" ? "" : state.workspace }} />);
      }
      const expected = scenario === "workspace_store" ? available : "—";
      const row = screen.getByText(label).closest(".setting-row") as HTMLElement;
      await waitFor(() => expect(within(row).getByText(expected)).toBeInTheDocument());
      expect(mocks.health).toHaveBeenCalledTimes(scenario === "failed" || scenario === "unavailable" ? 2 : 1);
      expect(screen.queryByText(privatePath)).not.toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: copy[locale].aboutCopyVersion }));
      const text = writeText.mock.calls[0][0] as string;
      expect(text.split("\n")).toContain(`${label}: ${expected}`);
      expect(text).not.toContain(privatePath);
    });
  });

  it("still shows the Desktop version row while GetBuildInfo is pending", () => {
    mocks.buildInfo.mockReturnValue(new Promise(() => undefined));
    render(<AboutPane labels={labels} locale="en" workspace="" onError={vi.fn()} />);
    expect(screen.getByText(labels.aboutVersion)).toBeInTheDocument();
  });
});
