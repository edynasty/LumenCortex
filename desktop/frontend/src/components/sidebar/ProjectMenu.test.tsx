/*
 * Multi-project sidebar and project menu: no telemetry slot, fold/unfold with click and arrows,
 * new thread / open project actions, context menu via button and Shift+F10, Escape close,
 * copy path, reorder, missing-folder guard, and remove rules.
 */
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Projects } from "../../app/hooks/useProjects";
import type { WorkspaceRoute } from "../../app/workspace-route";
import { copy } from "../../lib/i18n/app-copy";
import type { ListedProject } from "../../lib/projects";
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

function renderSidebar(options: {
  list?: ListedProject[];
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
  const result = render(
    <Sidebar
      page="threads"
      composing={false}
      settingsOpen={false}
      plugins={[]}
      selectedSessionId=""
      workspace={OPEN}
      locale="en"
      labels={copy.en}
      projects={makeProjects(list, setOrder)}
      onNewTask={vi.fn()}
      onNavigate={vi.fn()}
      onOpenImport={vi.fn()}
      onOpenSettings={vi.fn()}
      onGo={onGo}
      onPickProject={onPickProject}
      onRemoveProject={onRemoveProject}
      onDelete={vi.fn()}
    />,
  );
  return { ...result, setOrder, onGo, onPickProject, onRemoveProject };
}

describe("multi-project sidebar and project menu", () => {
  afterEach(() => {
    window.localStorage.clear();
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
    });

    const goneHeader = screen.getByRole("button", { name: new RegExp(`${GONE_NAME} · Folder is gone`) });
    expect(goneHeader).toHaveAttribute("aria-expanded", "false");
    await user.click(goneHeader);
    expect(goneHeader).toHaveAttribute("aria-expanded", "false");

    await user.click(screen.getByRole("button", { name: `More actions for ${GONE_NAME}` }));
    expect(screen.queryByRole("menuitem", { name: `New thread in ${GONE_NAME}` })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "Show all sessions" })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "Remove from list" }));
    expect(onRemoveProject).toHaveBeenCalledWith(GONE);

    await user.click(screen.getByRole("button", { name: `More actions for ${OTHER_NAME}` }));
    await user.click(screen.getByRole("menuitem", { name: "Remove from list" }));
    expect(onRemoveProject).toHaveBeenCalledWith(OTHER);

    await user.click(screen.getByRole("button", { name: `More actions for ${OPEN_NAME}` }));
    expect(screen.queryByRole("menuitem", { name: "Remove from list" })).toBeNull();
  });
});
