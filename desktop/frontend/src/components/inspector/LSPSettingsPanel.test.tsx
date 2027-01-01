import { render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { LSPServerStatus } from "../../types";
import { LSPSettingsPanel } from "./LSPSettingsPanel";

const labels = copy.en;

const server = (language: string, extra: Partial<LSPServerStatus> = {}): LSPServerStatus => ({
  language, name: `${language}-ls`, command: `${language}-ls`, root: "/repo", state: "stopped", ...extra,
});

const panel = (status: ComponentProps<typeof LSPSettingsPanel>["status"], overrides: Partial<ComponentProps<typeof LSPSettingsPanel>> = {}) => render(
  <LSPSettingsPanel
    command="gopls"
    args=""
    language="go"
    status={status}
    diagnosticPath=""
    diagnostics={[]}
    busy={false}
    workspaceOpen
    labels={labels}
    onCommandChange={() => undefined}
    onArgsChange={() => undefined}
    onLanguageChange={() => undefined}
    onDiagnosticPathChange={() => undefined}
    onRefreshDiagnostics={() => undefined}
    onStart={() => undefined}
    onStop={() => undefined}
    {...overrides}
  />,
);

const stopButton = () => screen.getByRole("button", { name: labels.lspStop });
const diagnosticPath = () => screen.getByRole("textbox", { name: labels.lspDiagnosticPath });

describe("LSPSettingsPanel", () => {
  it("shows every server Core lists with its own state, and only a live one's process", () => {
    panel({
      error: "",
      servers: [
        server("go"),
        server("typescript", { state: "idle", pid: 42117, startedAt: "2026-11-25T10:04:05.123Z" }),
        server("python", { state: "unavailable", lastError: "server command not found: python-ls" }),
        server("rust", { state: "running", pid: 7 }),
      ],
    });

    for (const name of ["go-ls", "typescript-ls", "python-ls", "rust-ls"]) expect(screen.getByText(name)).toBeTruthy();
    expect(screen.getByText("Not started")).toBeTruthy();
    expect(screen.getByText("Idle")).toBeTruthy();
    expect(screen.getByText("Unavailable")).toBeTruthy();
    expect(screen.getByText("Busy")).toBeTruthy();
    expect(screen.getByText("42117")).toBeTruthy();
    expect(screen.getByText("7")).toBeTruthy();
    expect(screen.getAllByText(labels.lspPid)).toHaveLength(2);
    expect(screen.getByText("server command not found: python-ls")).toBeTruthy();
    expect(stopButton()).toHaveProperty("disabled", false);
    expect(diagnosticPath()).toHaveProperty("disabled", false);
  });

  it("shows a single server as the one row it is", () => {
    panel({ error: "", servers: [server("go", { name: "gopls", state: "running", pid: 9 })] });

    expect(screen.getByText("gopls")).toBeTruthy();
    expect(screen.getByText("Busy")).toBeTruthy();
    expect(screen.getByText("9")).toBeTruthy();
    expect(stopButton()).toHaveProperty("disabled", false);
    expect(diagnosticPath()).toHaveProperty("disabled", false);
  });

  it("keeps stopping off while no listed server has a process, and still offers a file's diagnostics", () => {
    panel({ error: "", servers: [server("go"), server("python", { state: "unavailable" })] });

    expect(screen.queryByText(labels.lspPid)).toBeNull();
    expect(screen.getByRole("button", { name: labels.lspStart })).toHaveProperty("disabled", false);
    expect(stopButton()).toHaveProperty("disabled", true);
    // Core starts the file's server for the request.
    expect(diagnosticPath()).toHaveProperty("disabled", false);
  });

  it("tells an empty catalogue from a status that could not be read", () => {
    const { unmount } = panel({ error: "", servers: [] });
    expect(screen.getByText(labels.lspNoServers)).toBeTruthy();
    expect(stopButton()).toHaveProperty("disabled", true);
    expect(diagnosticPath()).toHaveProperty("disabled", true);
    unmount();

    panel({ error: "Error: session not found", servers: [] });
    expect(screen.getByText("Error: session not found")).toBeTruthy();
    expect(screen.queryByText(labels.lspNoServers)).toBeNull();
  });

  it.each(["", "published"] as const)("D-03: empty %s diagnostics are not evidence of a clean file", (state) => {
    const { container } = panel({ error: "", servers: [server("go", { state: "idle" })] }, {
      diagnosticPath: "main.go", diagnostics: [], diagnosticsState: state,
    });
    expect(container.querySelector('[data-lsp-state="clean"]')).toBeNull();
    expect(screen.queryByText(labels.lspNoDiagnostics)).toBeNull();
  });

  it("distinguishes not-running, not-published, stale, and clean diagnostic states", () => {
    const renderState = (state: "not-running" | "not-published" | "stale" | "clean") => render(
      <LSPSettingsPanel
        command="gopls"
        args=""
        language="go"
        status={{ error: "", servers: [server("go", { state: state === "not-running" ? "stopped" : "idle" })] }}
        diagnosticPath="main.go"
        diagnostics={[]}
        diagnosticsState={state}
        busy={false}
        workspaceOpen
        labels={labels}
        onCommandChange={() => undefined}
        onArgsChange={() => undefined}
        onLanguageChange={() => undefined}
        onDiagnosticPathChange={() => undefined}
        onRefreshDiagnostics={() => undefined}
        onStart={() => undefined}
        onStop={() => undefined}
      />,
    );

    const a = renderState("not-running");
    expect(a.container.querySelector('[data-lsp-state="not-running"]')).toBeTruthy();
    a.unmount();

    const b = renderState("not-published");
    expect(b.container.querySelector('[data-lsp-state="not-published"]')).toBeTruthy();
    b.unmount();

    const c = renderState("stale");
    expect(c.container.querySelector('[data-lsp-state="stale"]')).toBeTruthy();
    c.unmount();

    const d = renderState("clean");
    expect(d.container.querySelector('[data-lsp-state="clean"]')).toBeTruthy();
    d.unmount();
  });
});
