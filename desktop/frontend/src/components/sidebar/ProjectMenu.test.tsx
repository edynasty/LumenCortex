/*
 * Multi-project sidebar and project menu: no telemetry slot, fold/unfold with click and arrows,
 * new thread / open project actions, context menu via button and Shift+F10, Escape close,
 * copy path, reorder, missing-folder guard, and remove rules.
 */
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Projects } from "../../app/hooks/useProjects";
import type { WorkspaceRoute } from "../../app/workspace-route";
import { copy } from "../../lib/i18n/app-copy";
import type { ListedProject } from "../../lib/projects";
import type { PluginInfo } from "../../types";
import { Sidebar } from "./Sidebar";

vi.mock("../../lib/bridge", () => ({
  bridge: { revealInFinder: vi.fn().mockResolvedValue(undefined) },
}));

const OPEN = "/Users/demo/Projects/lumencortex";
const OTHER = "/Users/demo/Projects/very-long-workspace-name-with-many-segments";
const GONE = "/Users/demo/Projects/deleted-repo";

const OPEN_NAME = "lumencortex";
const OTHER_NAME = "very-long-workspace-name-with-many-segments";
const GONE_NAME = "deleted-repo";

function listed(path: string, name: string, overrides: Partial<ListedProject> = {}): ListedProject {
  return {
    path,
    name,
    loose: false,
    open: false,
    missing: false,
    loaded: true,
    error: "",
    threads: [],
    pinned: [],
    ...overrides,
  };
}

function makeProjects(list: ListedProject[], setOrder: (order: string[]) => void = vi.fn()): Projects {
  return {
    projects: list,
    loose: undefined,
    loosePath: "",
    order: list.map((p) => p.path),
    setOrder,
    opening: null,
    open: vi.fn().mockResolvedValue(null),
    pick: vi.fn().mockResolvedValue(null),
    go: vi.fn().mockResolvedValue(true),
    patch: vi.fn(),
    stop: vi.fn(),
    reload: vi.fn(),
  };
}

function importer(id: string, patch: Partial<PluginInfo> = {}): PluginInfo {
  return {
    manifest: { id: `${id}-import`, name: id, capabilities: ["session-import"], version: "1", apiVersion: 1 },
    enabled: true, state: "running", builtin: true, failures: 0, importSource: { id, name: id, converter: 1 }, ...patch,
  };
}

function renderSidebar(options: {
  list?: ListedProject[];
  plugins?: PluginInfo[];
  selectedSessionId?: string;
  setOrder?: (order: string[]) => void;
  onGo?: (path: string, route: WorkspaceRoute) => void;
  onPickProject?: () => void;
  onRemoveProject?: (path: string) => void;
} = {}) {
  const list = options.list ?? [
    listed(OPEN, OPEN_NAME, { open: true }),
    listed(OTHER, OTHER_NAME),
  ];
  const setOrder = options.setOrder ?? vi.fn<(order: string[]) => void>();
  const onGo = options.onGo ?? vi.fn<(path: string, route: WorkspaceRoute) => void>();
  const onPickProject = options.onPickProject ?? vi.fn<() => void>();
  const onRemoveProject = options.onRemoveProject ?? vi.fn<(path: string) => void>();
  const onOpenImport = vi.fn();
  const projects = makeProjects(list, setOrder);
  const view = (plugins: PluginInfo[], pluginsLoading = false) => (
    <Sidebar
      page="threads"
      composing={false}
      settingsOpen={false}
      plugins={plugins}
      pluginsLoading={pluginsLoading}
      selectedSessionId={options.selectedSessionId ?? ""}
      workspace={OPEN}
      locale="en"
      labels={copy.en}
      projects={projects}
      onNewTask={vi.fn()}
      onNavigate={vi.fn()}
      onOpenImport={onOpenImport}
      onOpenSettings={vi.fn()}
      onGo={onGo}
      onPickProject={onPickProject}
      onRemoveProject={onRemoveProject}
      onDelete={vi.fn()}
    />
  );
  const result = render(view(options.plugins ?? []));
  return { ...result, view, projects, onOpenImport, setOrder, onGo, onPickProject, onRemoveProject };
}

describe("multi-project sidebar and project menu", () => {
  afterEach(() => {
    window.localStorage.clear();
  });

  it("combines visible built-ins, preserves third-party actions and targets the selected project", async () => {
    const user = userEvent.setup();
    const { onOpenImport, onGo } = renderSidebar({
      plugins: ["omp", "agy", "codex", "claude", "vscode", "opencode"].map((id) => importer(id)).concat(importer("extra", { builtin: false })),
    });
    await user.click(screen.getByRole("button", { name: "Import sessions" }));
    expect(onOpenImport).toHaveBeenLastCalledWith("");
    await user.click(screen.getByRole("button", { name: /Import sessions · extra/ }));
    expect(onOpenImport).toHaveBeenLastCalledWith("extra");
    await user.click(screen.getByRole("button", { name: `More actions for ${OTHER_NAME}` }));
    await user.click(screen.getByRole("menuitem", { name: "Import sessions into this project…" }));
    expect(onOpenImport).toHaveBeenLastCalledWith("", OTHER);
    expect(onGo).not.toHaveBeenCalled();
    const settings = screen.getByRole("button", { name: "Settings" });
    expect(settings).toHaveAttribute("title", expect.stringContaining("Settings"));
    expect(settings.textContent).toBe("");
  });

  it("keeps the entry in place but inoperable during catalog turnover, then respects visibility and disablement", async () => {
    localStorage.setItem("lcx-rail-plugins", JSON.stringify(["omp-import"]));
    const { onOpenImport, view, rerender } = renderSidebar({ plugins: [importer("omp"), importer("agy")] });
    const entry = screen.getByRole("button", { name: "Import sessions" });
    rerender(view([], true));
    expect(entry).toBeVisible();
    expect(entry).toBeDisabled();
    await userEvent.click(entry);
    expect(onOpenImport).not.toHaveBeenCalled();
    rerender(view([importer("omp"), importer("agy", { enabled: false }), importer("codex", { state: "failed" })]));
    expect(screen.queryByRole("button", { name: "Import sessions" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: `More actions for ${OPEN_NAME}` }));
    expect(screen.queryByRole("menuitem", { name: /Import sessions/ })).toBeNull();
  });

  it("moves and pins import from the keyboard and restores the saved navigation gap", async () => {
    const user = userEvent.setup();
    const options = { plugins: [importer("omp")] };
    const first = renderSidebar(options);
    const nav = screen.getByRole("navigation", { name: copy.en.mainNav });
    const entry = within(nav).getByRole("button", { name: "Import sessions" });
    const originalIndex = within(nav).getAllByRole("button").indexOf(entry);
    expect(originalIndex).toBeGreaterThan(0);
    entry.focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    expect(entry).toHaveFocus();
    expect(within(nav).getAllByRole("button").indexOf(entry)).toBe(originalIndex - 1);
    await user.keyboard("{Shift>}{F10}{/Shift}");
    await user.click(screen.getByRole("menuitem", { name: "Pin to bottom" }));
    expect(within(nav).queryByRole("button", { name: "Import sessions" })).toBeNull();
    expect(screen.getByRole("button", { name: "Import sessions" })).toHaveFocus();
    first.unmount();
    renderSidebar(options);
    const restored = screen.getByRole("navigation", { name: copy.en.mainNav });
    expect(within(restored).queryByRole("button", { name: "Import sessions" })).toBeNull();
    screen.getByRole("button", { name: "Import sessions" }).focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    await user.click(screen.getByRole("menuitem", { name: "Move back to navigation" }));
    const item = within(restored).getByRole("button", { name: "Import sessions" });
    expect(within(restored).getAllByRole("button").indexOf(item)).toBe(originalIndex - 1);
  });

  it("selects and acts on the right copy of a thread imported into two projects", async () => {
    const session = { id: "imported", goal: "Shared", createdAt: "", updatedAt: "", status: "completed" };
    const list = [OPEN, OTHER].map((path) => listed(path, path, {
      open: path === OPEN,
      threads: [{ session, title: path === OPEN ? "Local thread" : "Other thread", phase: "completed", path, pinned: false, unseen: false }],
    }));
    const { projects } = renderSidebar({ list, selectedSessionId: session.id });
    const remote = screen.getByRole("button", { name: /Other thread/ });
    expect(remote).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("button", { name: /Local thread/ })).toHaveAttribute("aria-current", "page");
    remote.focus();
    await userEvent.keyboard("{Shift>}{F10}{/Shift}");
    await userEvent.click(screen.getByRole("menuitem", { name: "Pin" }));
    expect(projects.patch).toHaveBeenCalledWith(list[1].threads[0], { pinned: true });
  });

  it("does not reserve sidebar space for runtime telemetry", () => {
    renderSidebar();
    expect(screen.queryByRole("contentinfo")).not.toBeInTheDocument();
    expect(screen.queryByText("Runtime online")).not.toBeInTheDocument();
    expect(screen.queryByText("Idle")).not.toBeInTheDocument();
  });

  it("folds and unfolds a project section with click and arrows, and triggers open/new actions", async () => {
    const user = userEvent.setup();
    const onGo = vi.fn();
    const onPickProject = vi.fn();
    renderSidebar({ onGo, onPickProject });

    const header = screen.getByRole("button", { name: OPEN_NAME });
    expect(header).toHaveAttribute("aria-expanded", "true");
    await user.click(header);
    expect(header).toHaveAttribute("aria-expanded", "false");
    await user.click(header);
    expect(header).toHaveAttribute("aria-expanded", "true");

    header.focus();
    await user.keyboard("{ArrowLeft}");
    expect(header).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{ArrowRight}");
    expect(header).toHaveAttribute("aria-expanded", "true");

    await user.click(screen.getByRole("button", { name: "Open project…" }));
    expect(onPickProject).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole("button", { name: `New thread in ${OTHER_NAME}` }));
    expect(onGo).toHaveBeenCalledWith(OTHER, { kind: "new-task" });
  });

  it("opens the project menu from the more button and Shift+F10, closes on Escape, copies paths, and reorders", async () => {
    const user = userEvent.setup();
    const setOrder = vi.fn();
    renderSidebar({ setOrder });

    await user.click(screen.getByRole("button", { name: `More actions for ${OPEN_NAME}` }));
    expect(screen.getByRole("menu", { name: `More actions for ${OPEN_NAME}` })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Remove from list" })).toBeNull();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();

    const firstHeader = screen.getByRole("button", { name: OPEN_NAME });
    firstHeader.focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(screen.getByRole("menu", { name: `More actions for ${OPEN_NAME}` })).toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "Copy path" }));
    expect(await navigator.clipboard.readText()).toBe(OPEN);

    await user.click(screen.getByRole("button", { name: `More actions for ${OPEN_NAME}` }));
    await user.click(screen.getByRole("menuitem", { name: "Move down" }));
    expect(setOrder).toHaveBeenCalledWith([OTHER, OPEN]);

    await user.click(screen.getByRole("button", { name: `More actions for ${OTHER_NAME}` }));
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    expect(setOrder).toHaveBeenCalledWith([OTHER, OPEN]);
  });

  it("keeps a missing project collapsed, omits open/session actions, and allows removing non-open projects", async () => {
    const user = userEvent.setup();
    const onRemoveProject = vi.fn();
    renderSidebar({
      list: [
        listed(OPEN, OPEN_NAME, { open: true }),
        listed(OTHER, OTHER_NAME),
        listed(GONE, GONE_NAME, { missing: true }),
      ],
      onRemoveProject,
      plugins: [importer("omp")],
    });

    const goneHeader = screen.getByRole("button", { name: new RegExp(`${GONE_NAME} · Folder is gone`) });
    expect(goneHeader).toHaveAttribute("aria-expanded", "false");
    await user.click(goneHeader);
    expect(goneHeader).toHaveAttribute("aria-expanded", "false");

    await user.click(screen.getByRole("button", { name: `More actions for ${GONE_NAME}` }));
    expect(screen.queryByRole("menuitem", { name: `New thread in ${GONE_NAME}` })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "Show all sessions" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: /Import sessions/ })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "Remove from list" }));
    expect(onRemoveProject).toHaveBeenCalledWith(GONE);

    await user.click(screen.getByRole("button", { name: `More actions for ${OTHER_NAME}` }));
    await user.click(screen.getByRole("menuitem", { name: "Remove from list" }));
    expect(onRemoveProject).toHaveBeenCalledWith(OTHER);

    await user.click(screen.getByRole("button", { name: `More actions for ${OPEN_NAME}` }));
    expect(screen.queryByRole("menuitem", { name: "Remove from list" })).toBeNull();
  });
});
