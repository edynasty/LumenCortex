import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy, type AppCopy } from "../../lib/i18n/app-copy";
import type { ListedProject } from "../../lib/projects";
import { sidebarCopy } from "../sidebar/sidebar-copy";
import type { ComposerCopy } from "./Composer";
import { EnvironmentStrip } from "./EnvironmentStrip";
import { ProjectPicker } from "./ProjectPicker";

const t = copy.en;
const words = sidebarCopy.en;
const labels: ComposerCopy = Object.assign({} as AppCopy, t, { noModels: "No model configured" });
const place = { path: "/Users/demo/Projects/lumencortex", name: "lumencortex", loose: false };
const loose = { path: "/Users/demo/Library/conversations", name: words.loose, loose: true };

describe("EnvironmentStrip", () => {
  it("chooses between the project folder and a new worktree for a new conversation", async () => {
    const user = userEvent.setup();
    const onRuntimeChange = vi.fn();
    render(<EnvironmentStrip variant="new" copy={labels} place={place} runtime="local" onRuntimeChange={onRuntimeChange} />);
    expect(screen.getByTitle(place.path)).toHaveTextContent("lumencortex");
    await user.click(screen.getByRole("button", { name: `${t.executionTarget}: ${t.localRuntime}` }));
    await user.click(screen.getByRole("menuitemradio", { name: new RegExp(`^${t.newWorktree}`) }));
    expect(onRuntimeChange).toHaveBeenCalledWith("worktree");
  });

  it("opens the fixed checkout details without offering to switch runtime", async () => {
    render(<EnvironmentStrip variant="thread" copy={labels} place={place} runtime={{ kind: "worktree", path: "/wt/task", branch: "lumencortex/task" }} />);
    expect(screen.getByTitle(t.runtimeFixed)).toHaveTextContent("lumencortex/task");
    await userEvent.click(screen.getByRole("button", { name: `${t.threadLocation}: ${place.name}` }));
    const details = screen.getByRole("dialog", { name: t.threadLocation });
    expect(details).toHaveTextContent(place.path);
    expect(details).toHaveTextContent("/wt/task");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("tells no checkout where there is no project", () => {
    const { rerender } = render(<EnvironmentStrip variant="new" copy={labels} place={loose} runtime="local" onRuntimeChange={vi.fn()} />);
    expect(screen.getByText(words.loose)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    rerender(<EnvironmentStrip variant="thread" copy={labels} place={loose} runtime={{ kind: "local", path: loose.path }} />);
    expect(screen.queryByText(t.localRuntime)).toBeNull();
    rerender(<EnvironmentStrip variant="thread" copy={labels} place={loose} runtime={{ kind: "unknown" }} />);
    expect(screen.getByText(t.runtimeUnknown)).toBeVisible();
  });
});

describe("ProjectPicker", () => {
  const listed = (path: string, more: Partial<ListedProject> = {}): ListedProject => ({
    path, name: path.split("/").pop()!, loose: false, open: false, missing: false, loaded: true, error: "", threads: [], pinned: [], ...more,
  });

  it("offers the projects that are there, none and a folder, and does nothing for the one already chosen", async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const onOpenFolder = vi.fn();
    render(
      <ProjectPicker
        place={place}
        projects={[listed(place.path), listed("/Users/demo/Projects/runtime"), listed("/Users/demo/Archive/gone", { missing: true })]}
        loosePath={loose.path}
        locale="en"
        disabled={false}
        onChoose={onChoose}
        onOpenFolder={onOpenFolder}
      />,
    );
    const chip = screen.getByRole("button", { name: `${words.pickProject}: lumencortex` });
    await user.click(chip);
    const choices = within(screen.getByRole("menu")).getAllByRole("menuitemradio");
    expect(choices.map((choice) => choice.textContent)).toEqual(["lumencortex", "runtime", words.loose + words.looseHint]);
    // Choosing it again would start the conversation over and drop what is attached to it.
    await user.click(choices[0]);
    expect(onChoose).not.toHaveBeenCalled();
    await user.click(chip);
    await user.click(screen.getByRole("menuitemradio", { name: new RegExp(`^${words.loose}`) }));
    expect(onChoose).toHaveBeenCalledExactlyOnceWith(loose.path);
    await user.click(chip);
    await user.click(screen.getByRole("menuitem", { name: words.openFolder }));
    expect(onOpenFolder).toHaveBeenCalledOnce();
  });
});
