import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";
import { onRuntimeEvent } from "../../lib/bridge";
import { copy } from "../../lib/i18n/app-copy";
import { ContributionBoundary, RegionErrorBanner } from "./ContributionBoundary";

// A fake engine for CodeView: it records which models are held and which widgets live.
const engine = vi.hoisted(() => {
  const held = new Map<string, number>();
  const disposed: string[] = [];
  return {
    held,
    disposed,
    startEngine: async () => undefined,
    createEditor: () => ({
      setModel: vi.fn(),
      updateOptions: vi.fn(),
      restoreViewState: vi.fn(),
      saveViewState: () => null,
      getModel: () => null,
      dispose: () => disposed.push("editor"),
    }),
    debugGutter: () => ({ set: vi.fn(), dispose: () => disposed.push("gutter") }),
    acquireModel: (scope: string, path: string) => {
      const key = `${scope}\n${path}`;
      held.set(key, (held.get(key) ?? 0) + 1);
      return { key };
    },
    updateModel: () => false,
    releaseModel: (scope: string, path: string) => {
      const key = `${scope}\n${path}`;
      held.set(key, (held.get(key) ?? 0) - 1);
    },
    revealLine: vi.fn(),
    revealIfHidden: vi.fn(),
  };
});
vi.mock("../ide/code/engine", () => engine);

import { CodeView } from "../ide/code/CodeView";

const labels = copy.en;

function Bomb({ armed, text = "secret /Users/someone/token.txt" }: { armed: boolean; text?: string }) {
  if (armed) throw new Error(text);
  return <p>content</p>;
}

let quiet: MockInstance<typeof console.error>;
// jsdom reports every error React rethrows while rendering; the ones these tests cause are expected.
const swallow = (event: ErrorEvent) => event.preventDefault();
beforeEach(() => {
  window.addEventListener("error", swallow);
  // React logs caught render errors; the boundary logs too. Neither is a test failure.
  quiet = vi.spyOn(console, "error").mockImplementation(() => undefined);
});
afterEach(() => {
  quiet.mockRestore();
  window.removeEventListener("error", swallow);
  window.runtime = undefined;
});

describe("ContributionBoundary", () => {
  it("keeps a failure inside its area and never shows the error text", () => {
    render(
      <div>
        <p>sibling</p>
        <ContributionBoundary region="Inspector" labels={labels}><Bomb armed /></ContributionBoundary>
      </div>,
    );
    expect(screen.getByText("sibling")).toBeInTheDocument();
    const alert = screen.getByRole("alert", { name: "Inspector" });
    expect(alert).toHaveTextContent(labels.regionFailedTitle);
    expect(alert).not.toHaveTextContent("secret");
    expect(screen.getByRole("button", { name: labels.regionRetry })).toBeEnabled();
  });

  it("clears the failure when what the area shows changes", () => {
    const { rerender } = render(
      <ContributionBoundary region="Main" resetKeys={["t1", "s1"]} labels={labels}><Bomb armed /></ContributionBoundary>,
    );
    expect(screen.getByRole("alert")).toBeInTheDocument();
    // The same identity: the failure stays, even when the child would now render.
    rerender(<ContributionBoundary region="Main" resetKeys={["t1", "s1"]} labels={labels}><Bomb armed={false} /></ContributionBoundary>);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    rerender(<ContributionBoundary region="Main" resetKeys={["t1", "s2"]} labels={labels}><Bomb armed={false} /></ContributionBoundary>);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("content")).toBeInTheDocument();
  });

  it("retries in place with fresh state", () => {
    let armed = true;
    function Flaky() {
      return <Bomb armed={armed} />;
    }
    render(<ContributionBoundary region="Panel" labels={labels}><Flaky /></ContributionBoundary>);
    armed = false;
    fireEvent.click(screen.getByRole("button", { name: labels.regionRetry }));
    expect(screen.getByText("content")).toBeInTheDocument();
  });

  it("cancels a failed area's runtime event subscription", () => {
    const cancel = vi.fn();
    window.runtime = { EventsOn: () => cancel };
    function Listener({ armed }: { armed: boolean }) {
      useEffect(() => onRuntimeEvent(() => undefined), []);
      return <Bomb armed={armed} />;
    }
    const { rerender } = render(<ContributionBoundary region="Timeline" labels={labels}><Listener armed={false} /></ContributionBoundary>);
    expect(cancel).not.toHaveBeenCalled();
    rerender(<ContributionBoundary region="Timeline" labels={labels}><Listener armed /></ContributionBoundary>);
    expect(cancel).toHaveBeenCalledTimes(1);
  });

  it("gives back an editor's model and disposes its widget when the editor area fails", async () => {
    const file = { path: "src/a.ts", content: "x", revision: "r1" } as never;
    function Editor() {
      const [armed, setArmed] = useState(false);
      return (
        <>
          <button onClick={() => setArmed(true)}>break</button>
          <CodeView scope="proj@main" file={file} viewKey="e1" labels={{ ariaLabel: "a", readOnlyMessage: "r", loading: "l", failed: "f", retry: "t" }} />
          <Bomb armed={armed} />
        </>
      );
    }
    render(<ContributionBoundary region="Editor" labels={labels}><Editor /></ContributionBoundary>);
    await waitFor(() => expect(engine.held.get("proj@main\nsrc/a.ts")).toBe(1));
    act(() => fireEvent.click(screen.getByRole("button", { name: "break" })));
    expect(screen.getByRole("alert", { name: "Editor" })).toBeInTheDocument();
    expect(engine.held.get("proj@main\nsrc/a.ts")).toBe(0);
    expect(engine.disposed).toEqual(expect.arrayContaining(["editor", "gutter"]));
  });
});

describe("RegionErrorBanner", () => {
  it("tells an absent capability from a refusal and a failure, without the raw text", () => {
    const retry = vi.fn();
    const { rerender } = render(<RegionErrorBanner error={new Error("api().GetContextGraph is not a function")} labels={labels} onRetry={retry} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.regionUnsupported);
    expect(screen.queryByRole("button")).toBeNull();

    rerender(<RegionErrorBanner error="open /private/x: permission denied" labels={labels} onRetry={retry} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.regionDenied);
    expect(screen.getByRole("status")).not.toHaveTextContent("/private/x");

    rerender(<RegionErrorBanner error={new Error("session store: database is locked")} labels={labels} onRetry={retry} />);
    expect(screen.getByRole("alert")).toHaveTextContent(labels.regionLoadFailed);
    fireEvent.click(screen.getByRole("button", { name: labels.regionRetry }));
    expect(retry).toHaveBeenCalledTimes(1);
  });
});
