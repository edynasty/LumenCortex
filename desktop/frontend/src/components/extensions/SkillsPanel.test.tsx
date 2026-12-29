import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Skill } from "../../types";
import { draftBarLabels } from "../settings/DraftBar";
import { draftStore } from "../settings/draft-store";
import type { SkillLabels } from "./extensions-types";
import { SkillsPanel } from "./SkillsPanel";

const mocks = vi.hoisted(() => ({
  skills: vi.fn(),
  skillContent: vi.fn(),
  saveSkill: vi.fn(),
  deleteSkill: vi.fn(),
  setSkillEnabled: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

const labels: SkillLabels = {
  title: "Skills",
  add: "Add skill",
  empty: "No skills yet",
  globalScope: "Global",
  projectScope: "Project",
  effectiveScope: "Effective",
  globalHint: "All projects",
  projectHint: "Current project",
  effectiveHint: "What a run sees",
  notLoaded: "Not loaded (workspace not trusted)",
  enabled: "Enabled",
  disabled: "Disabled",
  id: "Skill ID",
  content: "SKILL.md content",
  draftBar: draftBarLabels(copy.en),
  effect: copy.en.effectNextRun,
  idRequired: copy.en.skillIdRequired,
  contentRequired: copy.en.skillContentRequired,
  saveAsCopy: "Save as LumenCortex copy",
  saveAsCopyTitle: "Save as a LumenCortex copy?",
  saveAsCopyBody: "It shadows the original.",
  delete: "Delete",
  deleteTitle: "Delete skill?",
  deleteBody: "Delete it",
  cancel: "Cancel",
  error: "Skill error",
  linkError: copy.en.skillLinkError,
  linked: "Link",
  readOnly: "Read-only",
  shadowedBy: "Shadowed by",
  overridesGlobal: "Overrides global",
  readOnlyNote: "LumenCortex never modifies this skill.",
  brokenNote: "The link target does not exist.",
  shadowedNote: "A higher-priority source wins.",
  reachable: "enabled skills reach runs",
  catalogHint: "Runs get a catalog and load the full skill on demand.",
  select: "Select a skill to see its details",
};

// The Host always sends linked, readOnly and overridden; each row names only the true ones.
const skill = (row: Omit<Skill, "linked" | "readOnly" | "overridden"> & Partial<Skill>): Skill => ({
  linked: false,
  readOnly: false,
  overridden: false,
  ...row,
});

const lcGlobal = skill({
  id: "go-runtime",
  name: "Go Runtime",
  description: "Backend runtime rules",
  scope: "global",
  source: "lumencortex",
  basis: "global-basis",
  enabled: true,
});

const agentsLinked = skill({
  id: "company-deploy",
  name: "Company deploy",
  scope: "global",
  source: "agents",
  basis: "global-basis",
  linked: true,
  readOnly: true,
  enabled: true,
});

const claudeDuplicate = skill({
  id: "go-runtime",
  name: "Go Runtime (Claude)",
  scope: "global",
  source: "claude",
  basis: "global-basis",
  readOnly: true,
  enabled: true,
  shadowedBy: "global:lumencortex",
});

const brokenLink = skill({
  id: "design-review",
  name: "Design review",
  scope: "global",
  source: "agents",
  basis: "global-basis",
  linked: true,
  readOnly: true,
  enabled: true,
  error: "SKILL_SOURCE_UNAVAILABLE",
});

const projectOwned = skill({
  id: "frontend-desktop",
  name: "Desktop UI (project)",
  description: "This repository's desktop rules",
  scope: "project",
  source: "lumencortex",
  basis: "project-basis",
  enabled: true,
  overridden: true,
});

const projectClaude = skill({
  id: "docs-style",
  name: "Docs style",
  scope: "project",
  source: "claude",
  basis: "project-basis",
  readOnly: true,
  enabled: true,
});

function setupScopes(options: { global?: Skill[]; project?: Skill[]; effective?: Skill[] }) {
  const global = options.global ?? [];
  const project = options.project ?? [];
  const effective = options.effective ?? [...global, ...project];
  mocks.skills.mockImplementation(async (scope: string) => {
    if (scope === "global") return global;
    if (scope === "project") return project;
    return effective;
  });
}

function renderPanel(options?: { trusted?: boolean; onError?: (message: string) => void }) {
  return render(
    <SkillsPanel
      workspace="/repo"
      trusted={options?.trusted ?? true}
      labels={labels}
      onError={options?.onError ?? (() => undefined)}
    />
  );
}

async function showScope(name: string) {
  await userEvent.setup().click(screen.getByRole("radio", { name }));
}

describe("SkillsPanel", () => {
  beforeEach(() => {
    draftStore.reset();
    for (const mock of Object.values(mocks)) mock.mockReset();
    setupScopes({ global: [lcGlobal, agentsLinked] });
    mocks.skillContent.mockResolvedValue("---\nname: Go Runtime\n---\n\n# Instructions\n");
    mocks.saveSkill.mockResolvedValue(undefined);
    mocks.deleteSkill.mockResolvedValue(undefined);
    mocks.setSkillEnabled.mockResolvedValue(undefined);
  });

  it("shows each skill's source, scope and link badges without a physical target", async () => {
    renderPanel();
    await showScope("Global");

    const linked = await screen.findByRole("button", { name: /Company deploy/ });
    expect(within(linked).getByText(".agents")).toBeInTheDocument();
    expect(within(linked).getByText("Link")).toBeInTheDocument();
    expect(within(linked).getByText("Read-only")).toBeInTheDocument();
    // The list is one scope's, so no row repeats it.
    expect(within(linked).queryByText("Global")).not.toBeInTheDocument();
    expect(within(linked).queryByTitle(/shared-skills/)).not.toBeInTheDocument();

    const owned = screen.getByRole("button", { name: /Go Runtime/ });
    expect(within(owned).getByText("LumenCortex")).toBeInTheDocument();
    expect(within(owned).queryByText("Read-only")).not.toBeInTheDocument();
  });

  it("shows a read-only OMP badge and requests the listed OMP source", async () => {
    const omp = skill({ ...lcGlobal, source: "omp", readOnly: true });
    setupScopes({ global: [omp] });
    renderPanel();
    await showScope("Global");

    const row = await screen.findByRole("button", { name: /Go Runtime/ });
    expect(within(row).getByText(".omp")).toBeInTheDocument();
    expect(within(row).getByText("Read-only")).toBeInTheDocument();
    expect(await screen.findByLabelText("SKILL.md content")).toHaveAttribute("readonly");
    expect(mocks.skillContent).toHaveBeenCalledWith({ catalogScope: "global", skillScope: "global", source: "omp", id: omp.id, basis: omp.basis });
  });

  it("opens a shadowed duplicate's own details without loading the winner's body", async () => {
    setupScopes({ global: [lcGlobal, claudeDuplicate] });
    renderPanel();
    await showScope("Global");

    const shadowed = await screen.findByRole("button", { name: /Go Runtime \(Claude\)/ });
    expect(shadowed).toHaveTextContent("Shadowed by global:lumencortex");
    // The winner (same id) is opened first and its body loaded.
    const winner = screen.getByRole("button", { name: /^Go Runtime\b(?! \(Claude\))/ });
    await userEvent.setup().click(winner);
    await screen.findByLabelText("SKILL.md content");

    const before = mocks.skillContent.mock.calls.length;
    await userEvent.setup().click(shadowed);

    expect(shadowed).toHaveAttribute("aria-current", "true");
    expect(screen.getByRole("button", { name: /^Go Runtime\b(?! \(Claude\))/ })).not.toHaveAttribute("aria-current");
    expect(await screen.findByRole("alert")).toHaveTextContent("A higher-priority source wins.");
    // The winner's row folds shut with its body.
    await waitFor(() => expect(screen.queryByLabelText("SKILL.md content")).not.toBeInTheDocument());
    expect(screen.queryByRole("switch", { name: "Go Runtime (Claude)" })).not.toBeInTheDocument();
    expect(mocks.skillContent.mock.calls.length).toBe(before);
  });

  it("distinguishes an unavailable link from other source errors without exposing a path or fetching its body", async () => {
    const unavailable = { ...brokenLink, id: "offline", name: "Offline source", linked: false };
    setupScopes({ global: [lcGlobal, brokenLink, unavailable] });
    renderPanel();
    await showScope("Global");

    const row = await screen.findByRole("button", { name: /Design review/ });
    expect(row).toHaveTextContent("Unavailable or broken link");
    expect(screen.getByRole("button", { name: /Offline source/ })).toHaveTextContent(labels.error);

    await userEvent.setup().click(row);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(labels.brokenNote);
    expect(screen.queryByText(/\.agents\/skills\/design-review/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save as LumenCortex copy" })).not.toBeInTheDocument();
    expect(mocks.skillContent).not.toHaveBeenCalledWith(expect.objectContaining({ id: "design-review" }));
  });

  it("toggles a read-only skill and offers no delete or edit", async () => {
    setupScopes({ global: [agentsLinked] });
    renderPanel();
    await showScope("Global");

    const editor = await screen.findByLabelText("SKILL.md content");
    expect(mocks.skillContent).toHaveBeenCalledWith({ catalogScope: "global", skillScope: "global", source: "agents", id: "company-deploy", basis: "global-basis" });
    expect(editor).toHaveAttribute("readonly");
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();

    await userEvent.setup().click(screen.getByRole("switch", { name: "Company deploy" }));

    await waitFor(() => {
      expect(mocks.setSkillEnabled).toHaveBeenCalledWith("global", "company-deploy", false);
    });
  });

  it("saves a read-only skill as a LumenCortex copy after confirming the shadowing", async () => {
    setupScopes({ global: [agentsLinked] });
    renderPanel();
    await showScope("Global");

    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Save as LumenCortex copy" }));
    const dialog = await screen.findByRole("dialog", { name: "Save as a LumenCortex copy?" });
    expect(dialog).toHaveTextContent("It shadows the original.");
    await user.click(within(dialog).getByRole("button", { name: "Save as LumenCortex copy" }));

    await waitFor(() => {
      expect(mocks.saveSkill).toHaveBeenCalledWith(
        "global",
        "company-deploy",
        expect.stringContaining("name: Go Runtime")
      );
    });
  });

  it("keeps edit, save and delete for a LumenCortex-owned skill", async () => {
    setupScopes({ project: [projectOwned] });
    renderPanel();

    const editor = await screen.findByLabelText("SKILL.md content");
    // The field is on screen before the body arrives and stays read-only until then (SkillEditor's
    // `loading`, aria-busy); under a loaded full run the read can still be pending here (M3-L04).
    await waitFor(() => expect(editor).not.toHaveAttribute("aria-busy"));
    expect(editor).not.toHaveAttribute("readonly");
    expect(screen.getByText("Overrides global")).toBeInTheDocument();

    const user = userEvent.setup();
    await user.clear(editor);
    await user.type(editor, "---\nname: Project UI\n---\n");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(mocks.saveSkill).toHaveBeenCalledWith("project", "frontend-desktop", expect.stringContaining("Project UI"));
    });

    await user.click(screen.getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete skill?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => {
      expect(mocks.deleteSkill).toHaveBeenCalledWith("project", "frontend-desktop");
    });
  });

  it("shows only winners in the effective view and counts what reaches a run", async () => {
    setupScopes({
      global: [lcGlobal, agentsLinked, claudeDuplicate],
      project: [projectOwned],
      effective: [lcGlobal, agentsLinked, projectOwned],
    });
    renderPanel();
    await showScope("Effective");

    expect(await screen.findByText("Overrides global")).toBeInTheDocument();
    // Both scopes are in this list, so each row names its own.
    expect(within(screen.getByRole("button", { name: /Desktop UI/ })).getByText("Project")).toBeInTheDocument();
    expect(screen.queryByText("Go Runtime (Claude)")).not.toBeInTheDocument();
    const summary = document.querySelector(".skill-summary");
    expect(summary).toHaveTextContent("3 enabled skills reach runs");
    expect(summary).toHaveTextContent("Runs get a catalog");
  });

  it("applies project denials but not grants to untrusted global skills", async () => {
    setupScopes({
      global: [{ ...lcGlobal, enabled: false }, claudeDuplicate, agentsLinked],
      effective: [lcGlobal, { ...agentsLinked, enabled: false }, projectClaude],
    });
    renderPanel({ trusted: false });
    await showScope("Effective");
    expect(await screen.findByText("Docs style")).toBeInTheDocument();
    expect(document.querySelector(".skill-summary")).toHaveTextContent("0 enabled skills reach runs");
  });

  it("counts the global fallback when an untrusted project shadows it", async () => {
    const fallback = { ...projectOwned, scope: "global" as const, source: "omp" as const, readOnly: true };
    setupScopes({
      global: [fallback],
      effective: [projectOwned, projectClaude],
    });
    renderPanel({ trusted: false });
    await showScope("Effective");
    expect(await screen.findByText("Docs style")).toBeInTheDocument();
    expect(document.querySelector(".skill-summary")).toHaveTextContent("1 enabled skills reach runs");
  });

  it("marks a project skill as not loaded while the workspace is untrusted", async () => {
    setupScopes({ project: [projectClaude] });
    renderPanel({ trusted: false });

    expect(await screen.findByText("Docs style")).toBeInTheDocument();
    // The catalogue row and the editor both say the skill is not loaded.
    expect(screen.getAllByText("Not loaded (workspace not trusted)").length).toBeGreaterThan(1);
  });
});
