import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { MuseContext, useMuseController } from "../../app/hooks/useMuse";
import { bridge } from "../../lib/bridge";
import type { MuseAccess, MuseRequest, MuseResponse } from "../../lib/muse-types";
import { IdentityPanel } from "./IdentityPanel";
import { museCopy as t } from "./copy";

const access: MuseAccess = { generation: "owner-1", namespace: "desktop", version: "1.20", missing: {} };
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const change = (input: HTMLElement, value: string) => fireEvent.change(input, { target: { value } });

function mount(override?: (q: MuseRequest) => MuseResponse | Promise<MuseResponse> | undefined, grants = access) {
  const calls: MuseRequest[] = [];
  const connect = vi.fn(async () => {});
  vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    calls.push(q);
    const response = override?.(q);
    if (response) return response;
    switch (q.operation) {
      case "BotMemoryGet": return { data: { digest: "m1", content: "Fact: user lives in Paris", revision: 1 } };
      case "BotSoulGet": return { data: { digest: "s1", content: "Be kind", revision: 1 } };
      case "BotSkillList": return { data: { skills: [] } };
      default: return { code: "NOT_SUPPORTED" };
    }
  });
  function Harness({ grant }: { grant: MuseAccess }) {
    const controller = useMuseController(grant, connect);
    return <MuseContext.Provider value={controller}><IdentityPanel botId="muse" /></MuseContext.Provider>;
  }
  const view = render(<Harness grant={grants} />);
  return { calls, commands: () => calls.filter(q => q.commandId), reconnect: (grant: MuseAccess) => view.rerender(<Harness grant={grant} />) };
}

async function createSkill() {
  fireEvent.click(button(/Skills/));
  fireEvent.click(await screen.findByRole("button", { name: "新建技能" }));
  change(screen.getByLabelText("技能名称"), "release-notes");
  change(screen.getByLabelText("技能内容"), "# Draft");
}

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

it("retains independent profile drafts, blocks a stale Soul save and requires a deliberate merge before using the latest digest", async () => {
  const refreshed = Promise.withResolvers<MuseResponse>();
  let moved = false;
  const { commands } = mount(q => {
    if (q.operation === "BotSoulGet" && moved) return refreshed.promise;
    if (q.operation === "BotSoulUpdate") {
      moved = true;
      return { code: "PRECONDITION_FAILED" };
    }
  });
  change(await screen.findByDisplayValue("Fact: user lives in Paris"), "Preference: use Chinese");
  fireEvent.click(button(/Soul/));
  const soul = await screen.findByDisplayValue("Be kind");
  change(soul, "Be kind\nBe concise");
  fireEvent.click(button("保存人格"));
  await waitFor(() => expect(commands()).toHaveLength(1));
  expect(button("保存人格")).toBeDisabled();
  await act(async () => { refreshed.resolve({ data: { content: "Be kind\nBe precise", digest: "s2", revision: 2 } }); await refreshed.promise; });
  expect(screen.getByText(/第 2 行起有差异/)).toBeVisible();
  expect(soul).toHaveValue("Be kind\nBe concise");
  expect(button("保存人格")).toBeDisabled();
  change(soul, "Be concise and precise");
  fireEvent.click(button(t.compare));
  expect(commands()).toHaveLength(1);
  fireEvent.click(button("保存人格"));
  await waitFor(() => expect(commands()).toHaveLength(2));
  expect(commands().map(q => q.body)).toEqual([
    { botId: "muse", expectedDigest: "s1", content: "Be kind\nBe concise" },
    { botId: "muse", expectedDigest: "s2", content: "Be concise and precise" },
  ]);
  await waitFor(() => expect(button(/Memory/)).toBeEnabled());
  fireEvent.click(button(/Memory/));
  expect(await screen.findByDisplayValue("Preference: use Chinese")).toBeVisible();
});

it("creates plain Markdown with an explicit empty CAS token, then reads, updates and confirms deletion against the saved revisions", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  let file: { name: string; digest: string; content: string } | undefined;
  const { calls, commands } = mount(q => {
    if (q.operation === "BotSkillList") return { data: { skills: file ? [{ name: file.name, digest: file.digest }] : [] } };
    if (q.operation === "BotSkillGet") return { data: file };
    if (q.operation === "BotSkillPut") {
      file = { name: q.body.name, content: q.body.content, digest: file ? "second" : "first" };
      return { data: { digest: file.digest } };
    }
    if (q.operation === "BotSkillDelete") { file = undefined; return { data: { digest: "second" } }; }
  });
  await createSkill();
  for (const invalid of ["../other", "CON", "api-key", "bad."]) {
    change(screen.getByLabelText("技能名称"), invalid);
    expect(button("创建技能")).toBeDisabled();
  }
  change(screen.getByLabelText("技能名称"), "release-notes");
  fireEvent.click(button("创建技能"));
  await screen.findByText("first");
  expect(calls.find(q => q.operation === "BotSkillGet")?.body).toEqual({ botId: "muse", name: "release-notes" });
  change(screen.getByLabelText("技能内容"), "# Reviewed");
  fireEvent.click(button("保存技能"));
  await screen.findByText("second");
  fireEvent.click(button("删除技能"));
  expect(commands()).toHaveLength(2);
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining("release-notes"));
  fireEvent.click(button("删除技能"));
  await screen.findByText("还没有私有技能。");
  expect(screen.queryByLabelText("技能内容")).toBeNull();
  expect(commands().map(q => [q.operation, q.body])).toEqual([
    ["BotSkillPut", { botId: "muse", name: "release-notes", content: "# Draft", expectedDigest: "" }],
    ["BotSkillPut", { botId: "muse", name: "release-notes", content: "# Reviewed", expectedDigest: "first" }],
    ["BotSkillDelete", { botId: "muse", name: "release-notes", expectedDigest: "second" }],
  ]);
});

it("does not turn a raced creation into an overwrite until the owner reviews the competing file", async () => {
  const winner = { name: "release-notes", digest: "winner", content: "# Published elsewhere" };
  let exists = false;
  const { commands } = mount(q => {
    if (q.operation === "BotSkillList" && exists) return { data: { skills: [{ name: winner.name, digest: winner.digest }] } };
    if (q.operation === "BotSkillGet") return { data: winner };
    if (q.operation === "BotSkillPut") { exists = true; return { code: "CONFLICT" }; }
  });
  await createSkill();
  fireEvent.click(button("创建技能"));
  await screen.findByText(winner.content);
  expect(screen.getByLabelText("技能内容")).toHaveValue("# Draft");
  expect(button("创建技能")).toBeDisabled();
  expect(commands()).toHaveLength(1);
  change(screen.getByLabelText("技能内容"), "# Combined");
  fireEvent.click(button(t.compare));
  expect(screen.queryByLabelText("技能名称")).toBeNull();
  expect(commands()).toHaveLength(1);
  fireEvent.click(button("保存技能"));
  await waitFor(() => expect(commands()[1]?.body).toEqual({ botId: "muse", name: winner.name, expectedDigest: winner.digest, content: "# Combined" }));
});

it("keeps the original file visible when delete fails after another editor publishes", async () => {
  vi.spyOn(window, "confirm").mockReturnValue(true);
  let file = { name: "review", digest: "initial", content: "A checklist" };
  const { commands } = mount(q => {
    if (q.operation === "BotSkillList") return { data: { skills: [{ name: file.name, digest: file.digest }] } };
    if (q.operation === "BotSkillGet") return { data: file };
    if (q.operation === "BotSkillDelete") {
      file = { ...file, digest: "changed", content: "A revised checklist" };
      return { code: "CONFLICT" };
    }
  });
  fireEvent.click(button(/Skills/));
  change(await screen.findByLabelText("私有技能"), file.name);
  fireEvent.click(await screen.findByRole("button", { name: "删除技能" }));
  await screen.findByText("A revised checklist");
  expect(button("删除技能")).toBeDisabled();
  expect(screen.getByLabelText("技能内容")).toHaveValue("A checklist");
  fireEvent.click(button(t.useRemote));
  expect(screen.getByLabelText("技能内容")).toHaveValue("A revised checklist");
  expect(commands()).toHaveLength(1);
});

it("does not resurrect an externally deleted skill until the owner explicitly switches to creation", async () => {
  const file = { name: "review", digest: "initial", content: "A checklist" };
  let deleted = false;
  const { commands } = mount(q => {
    if (q.operation === "BotSkillList") return { data: { skills: deleted ? [] : [{ name: file.name, digest: file.digest }] } };
    if (q.operation === "BotSkillGet") return deleted ? { code: "NOT_FOUND" } : { data: file };
    if (q.operation === "BotSkillPut") { deleted = true; return { code: "NOT_FOUND" }; }
  });
  fireEvent.click(button(/Skills/));
  change(await screen.findByLabelText("私有技能"), file.name);
  change(await screen.findByLabelText("技能内容"), "My edit");
  fireEvent.click(button("保存技能"));
  await screen.findByText("此技能已不在列表中。");
  expect(screen.getByLabelText("技能内容")).toHaveValue("My edit");
  expect(button("保存技能")).toBeDisabled();
  fireEvent.click(button("保留草稿并改为新建"));
  expect(commands()).toHaveLength(1);
  expect(screen.getByLabelText("技能名称")).toHaveValue(file.name);
  fireEvent.click(button("创建技能"));
  await waitFor(() => expect(commands()[1]?.body).toEqual({ botId: "muse", name: file.name, expectedDigest: "", content: "My edit" }));
});
it("does not send an unavailable read, enable a missing write, or expose a draft from another generation", async () => {
  const { calls, reconnect } = mount();
  change(await screen.findByLabelText(t.memory), "Preference: private");
  reconnect({ ...access, generation: "owner-2", missing: { BotSoulGet: ["Host 1.20"], BotMemoryUpdate: ["bot.memory.write.v1"], BotSkillPut: ["bot.memory.write.v1"] } });
  expect(screen.queryByDisplayValue("Preference: private")).toBeNull();
  expect(await screen.findByLabelText(t.memory)).toHaveAttribute("readonly");
  expect(button(t.save)).toBeDisabled();
  fireEvent.click(button(/Soul/));
  expect(screen.getByText(t.missing + "Host 1.20")).toBeVisible();
  fireEvent.click(button(/Skills/));
  expect(await screen.findByRole("button", { name: "新建技能" })).toBeDisabled();
  expect(calls.some(q => q.operation === "BotSoulGet" || q.commandId)).toBe(false);
});

it("preserves an unconfirmed creation in memory and never retries it on focus", async () => {
  const { commands } = mount(q => q.operation === "BotSkillPut" ? { unconfirmed: true } : undefined);
  await createSkill();
  const create = button("创建技能");
  fireEvent.click(create); fireEvent.click(create);
  fireEvent.focus(window);
  await waitFor(() => expect(button(/Memory/)).toBeEnabled());
  expect(create).toBeDisabled();
  expect(screen.getByLabelText("技能内容")).toHaveValue("# Draft");
  expect(JSON.stringify(sessionStorage)).not.toMatch(/release-notes|# Draft/);
  expect(commands()).toHaveLength(1);
});
