import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import type { IdeController } from "../../app/hooks/useIdeController";
import { copy } from "../../lib/i18n/app-copy";
import { fakeEndpoint } from "../../test/fake-endpoint";
import { initialIde } from "../../workbench/store/ide-reducer";
import { PROJECT_CHECKOUT } from "../../workbench/store/types";
import { IdeSideBar } from "./IdeSideBar";
import type { DebugLinks } from "./debug/DebugView";
import { useIdeDebug } from "./debug/useIdeDebug";

// Run and Debug reads the project's debugger configuration when shown: this project has none.
vi.mock("../../lib/bridge", () => ({
  bridge: { programDebugHost: async () => ({ environment: false, discover: false, source: "", adapters: [] }) },
  // The Debug Console hears Core's debug events for the window (module-4-debug DESIGN §3.12).
  onRuntimeEvent: () => () => undefined,
}));

const labels = copy.en;
const NAMED_BY_LABEL = new Set(["SECTION", "NAV", "BUTTON", "INPUT", "TEXTAREA", "SELECT"]);
const links: DebugLinks = {
  onOpenConversation: () => {},
  onOpenSettings: () => {},
  onReopenProject: () => {},
  onCreateConversation: async () => "",
  onOpenTimeline: () => {},
};

/** The side bar with the window's program debugging, as WorkspaceView provides it; no run in progress. */
function Bar(props: Omit<ComponentProps<typeof IdeSideBar>, "debug" | "debugLinks" | "debugAgents" | "shown" | "labels">) {
  const debug = useIdeDebug({
    workspace: props.workspace, checkout: props.ide.checkout, chatActive: "", sessions: [], inFront: true, labels,
    onShowFrame: () => {}, onShowView: () => {}, onError: () => {},
  });
  return <IdeSideBar {...props} debug={debug} debugLinks={links} debugAgents={{ activeRunIds: new Set(), sessions: [] }} shown labels={labels} />;
}

describe("IdeSideBar", () => {
  // M1S3-IR-O4: an aria-label on an element without a role is ignored by assistive technology. Each
  // view names itself (a labelled section); nothing else in the side bar may carry an ignored name.
  it("names each view as a region and carries no aria-label that nothing reads", async () => {
    const ide = {
      focusAsk: null,
      checkout: PROJECT_CHECKOUT,
      endpoint: fakeEndpoint(""),
      git: { decorations: { files: new Map(), dirs: new Set() } },
      tether: { error: "", retry: () => {} },
    } as unknown as IdeController;
    const { container } = render(<Bar workspace="/repo" name="repo" state={{ ...initialIde(), view: "debug" }} ide={ide} />);
    expect(screen.getByRole("region", { name: labels.ideDebug })).toBeInTheDocument();
    expect(await screen.findByText(labels.rdNoDebugger)).toBeInTheDocument();
    const ignored = Array.from(container.querySelectorAll("[aria-label]"))
      .filter((element) => !element.hasAttribute("role") && !NAMED_BY_LABEL.has(element.tagName))
      .map((element) => element.className);
    expect(ignored).toEqual([]);
  });

  // I3T-IR-O04: Source Control starts afresh for another checkout. A commit message typed for one
  // worktree, or the reason its commit failed, is not shown over another checkout's list.
  it("drops the commit message and the last failure when the checkout changes", async () => {
    const staged = { path: "a.go", scope: "staged" as const, letter: "M", tone: "modified" as const };
    const git = {
      status: { branch: "", files: [] }, error: "", stale: false, loading: false, revision: 1,
      changes: { staged: [staged], unstaged: [] },
      decorations: { files: new Map(), dirs: new Set() },
      refresh: async () => {},
    };
    const ide = (key: string) => ({
      focusAsk: null,
      checkout: PROJECT_CHECKOUT,
      endpoint: fakeEndpoint(key, { git: { commit: () => Promise.reject(new Error("hook declined")) } }),
      git,
      tether: { error: "", retry: () => {} },
    }) as unknown as IdeController;
    const state = { ...initialIde(), view: "scm" as const };
    const { rerender } = render(<Bar workspace="/repo" name="repo" state={state} ide={ide("/wt/a")} />);
    const box = () => screen.getByRole("textbox", { name: labels.commitPlaceholder });
    await userEvent.type(box(), "fix a");
    await userEvent.click(screen.getByRole("button", { name: labels.commit }));
    expect(await screen.findByText("hook declined")).toBeInTheDocument();

    rerender(<Bar workspace="/repo" name="repo" state={state} ide={ide("/wt/b")} />);
    expect(box()).toHaveValue("");
    expect(screen.queryByText("hook declined")).toBeNull();
  });
});
