import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import { Button } from "../primitives/Button";
import { Field, Result } from "./controls";
import { museCopy as t } from "./copy";
import "./identity.css";

const copy = {
  title: "身份与技能", tabs: { soul: "人格 · Soul", memory: "长期记忆 · Memory", skills: "私有技能 · Skills" },
  soul: "人格", skill: "技能内容", list: "私有技能", choose: "选择技能", empty: "还没有私有技能。",
  hints: {
    memory: `${t.stable} 每行以 Preference: 或 Fact: 加空格开头，例如 Preference: 使用简体中文。留空保存可清空记忆。`,
    soul: "在 SOUL.md 中描述助手的语气、风格和长期偏好。人格不能覆盖系统规则，请勿填写凭据。",
    skills: "SKILL.md 是普通 Markdown 文件。修改从下次运行生效，不会授予额外权限。请注明来源，不要填写凭据。",
  },
  name: "技能名称", nameHint: "名称限 1–64 个英文字母、数字、短横线、下划线或点，首尾不能是点。请勿使用保留名称或敏感标识。",
  newSkill: "新建技能", create: "创建技能", delete: "删除技能", discard: "放弃草稿", restore: "保留草稿并改为新建",
  confirmDelete: (name: string) => `确定永久删除技能“${name}”及其未保存的草稿？此操作无法撤销。`,
  saveSoul: "保存人格", saveSkill: "保存技能", local: "本地草稿", latest: "最新内容", emptyFile: "（空文件）",
  conflict: "文件已有新版本。草稿已保留，请对比后再保存。", duplicate: "已存在同名技能。请改名新建，或对比后合并到已有技能。",
  removed: "此技能已不在列表中。", merge: "请在草稿中手动合并需要保留的内容，再确认采用最新版本作为保存依据。不会自动保存。",
  different: (line: number) => `第 ${line} 行起有差异。`, same: "内容一致，版本已变化。", stale: "技能列表与文件版本不一致，请刷新后再操作。",
  tooLong: (limit: number) => `内容超过 ${limit} KiB，请缩短后再保存。`,
};

type Section = keyof typeof copy.tabs;
type Snapshot = { digest: string; content: string };
const absent = { digest: "", content: "" };
const skillName = /^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$/;
const deviceName = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i;
const sensitiveName = /lcx_tok_|sk-[a-z0-9_-]{8,}|(?:^|[._-])(?:bearer|password|passwd|passphrase|credentials?|secret|authorization|api[_-]?key|private[_-]?key|token|cookie)(?:[._-]|$)/i;

// Find the first differing line without splitting long files into arrays.
function compare(local: string, remote: string) {
  if (local === remote) return copy.same;
  let line = 1;
  for (let i = 0; local[i] === remote[i]; i++) if (local[i] === "\n") line++;
  return copy.different(line);
}

export function IdentityPanel({ botId }: { botId: string }) {
  const { access } = useMuse();
  return <Documents key={JSON.stringify([access.generation, botId])} botId={botId} />;
}

function Documents({ botId }: { botId: string }) {
  const m = useMuse();
  const [section, open] = useState<Section>("memory");
  // Keep at most one in-memory draft per section. Never move a draft to a
  // different skill, bot or grant generation, or persist its contents.
  const [drafts, setDrafts] = useState<Partial<Record<Section, Snapshot>>>({});
  const draft = drafts[section];
  const edit = (value?: Snapshot) => setDrafts(previous => ({ ...previous, [section]: value }));
  const [selected, select] = useState<string | null>(""); // null: a new, as yet unpublished file
  const [newName, rename] = useState("");
  const skills = section === "skills", memory = section === "memory";
  const creating = skills && selected === null;
  const name = selected ?? newName;
  const profile = useMuseQuery(memory ? "BotMemoryGet" : "BotSoulGet", skills ? null : { botId });
  const list = useMuseQuery("BotSkillList", skills ? { botId } : null);
  const items = list.data?.skills ?? [];
  const entry = items.find(item => item.name === name);
  // A concurrent create can turn the empty digest into a conflict. Read the
  // winning file for comparison, but never replace the draft's CAS token.
  const file = useMuseQuery("BotSkillGet", entry ? { botId, name } : null);
  const remote = !skills ? profile.data : !list.data ? undefined : entry ? file.data : absent;
  const conflict = !!draft && !!remote && draft.digest !== remote.digest;
  const removed = skills && !creating && !!name && remote === absent;
  const mismatch = !!entry && !!file.data && entry.digest !== file.data.digest;
  const refreshing = profile.refreshing || list.refreshing || file.refreshing;
  const update = memory ? "BotMemoryUpdate" : "BotSoulUpdate";
  const missing = skills ? m.missing("BotSkillPut") || m.missing("BotSkillGet") : m.missing(update);
  const deleteMissing = m.missing("BotSkillDelete");
  const locked = m.busy || !!m.pending;
  const invalidName = creating && (!skillName.test(name) || name.endsWith(".") || deviceName.test(name) || sensitiveName.test(name)
    || items.some(item => item.name !== name && item.name.toLowerCase() === name.toLowerCase()));
  const value = draft ?? (remote === absent ? undefined : remote);
  const text = value?.content ?? "";
  const limit = skills ? 128 : 8;
  const tooLong = text.length * 3 > limit * 1024 && (text.length > limit * 1024 || new TextEncoder().encode(text).length > limit * 1024);
  const blocked = locked || refreshing || mismatch || conflict || !remote;
  const canSave = !blocked && !missing && !invalidName && !tooLong && !!draft && (creating || text !== remote?.content);
  const canDelete = !blocked && !deleteMissing && !!entry && !creating;
  const label = skills ? copy.skill : memory ? t.memory : copy.soul;

  function discard() {
    edit();
    if (skills) select(entry?.name ?? "");
  }
  function rebase() {
    if (!draft || !remote || !conflict || locked || refreshing || mismatch) return;
    edit({ digest: remote.digest, content: draft.content });
    if (skills) {
      if (removed) rename(name);
      select(removed ? null : name);
    }
  }
  async function save() {
    if (!canSave || !draft) return;
    const body = { botId, expectedDigest: draft.digest, content: draft.content };
    const result = skills ? await m.act("BotSkillPut", { ...body, name }) : await m.act(update, body);
    if (result) {
      edit();
      if (skills) select(name);
    }
  }
  async function remove() {
    if (!canDelete || !remote || !window.confirm(copy.confirmDelete(name))) return;
    // A rejected delete also needs the old text for comparison.
    if (!draft) edit(remote);
    if (await m.act("BotSkillDelete", { botId, name, expectedDigest: remote.digest })) {
      edit(); select("");
    }
  }

  return <section className="muse-section">
    <h2>{copy.title}</h2>
    <div className="muse-actions" role="group" aria-label={copy.title}>
      {(["soul", "memory", "skills"] as const).map(key => <Button key={key} size="sm" aria-pressed={section === key}
        disabled={m.busy} onClick={() => open(key)}>{copy.tabs[key]}</Button>)}
    </div>
    <p className="muse-note">{copy.hints[section]}</p>
    {skills ? <>
      <Result query={list} />
      {list.data && <div className="muse-actions">
        <select aria-label={copy.list} value={selected ?? ""} disabled={m.busy || !!draft || !items.length} onChange={e => select(e.target.value)}>
          <option value="">{items.length ? copy.choose : copy.empty}</option>
          {removed && <option value={name}>{name}</option>}
          {items.map(item => <option key={item.name} value={item.name}>{item.name}</option>)}
        </select>
        <Button size="sm" disabled={locked || !!missing || !!draft || refreshing} onClick={() => { select(null); rename(""); edit(absent); }}>{copy.newSkill}</Button>
      </div>}
      {creating && <>
        <Field title={copy.name}><input value={name} disabled={locked} autoComplete="off" spellCheck={false}
          aria-invalid={!!name && invalidName} onChange={e => rename(e.target.value)} /></Field>
        <p className={name && invalidName ? "muse-error" : "muse-note"}>{copy.nameHint}</p>
      </>}
      <Result query={file} />
      {mismatch && !refreshing && <p className="muse-error" role="alert">{copy.stale}</p>}
      {removed && !refreshing && <p role="alert">{copy.removed}</p>}
    </> : <Result query={profile} />}
    {missing && <p className="muse-note">{t.missing + missing}</p>}
    {value && <>
      <div className="muse-identity-compare">
        <div className="muse-stack">
          {conflict && <strong>{copy.local}</strong>}
          <textarea aria-label={label} rows={7} value={text} readOnly={locked || !!missing} aria-invalid={tooLong}
            onChange={e => edit({ digest: value.digest, content: e.target.value })} />
          {value.digest && <code>{value.digest}</code>}
        </div>
        {conflict && remote?.digest && <div className="muse-stack">
          <strong>{copy.latest}</strong><pre>{remote.content || copy.emptyFile}</pre><code>{remote.digest}</code>
        </div>}
      </div>
      {tooLong && <p className="muse-error" role="alert">{copy.tooLong(limit)}</p>}
      {conflict && remote && <>
        {!removed && <><p role="alert">{memory ? t.conflict : creating ? copy.duplicate : copy.conflict}</p>
          <p className="muse-note">{compare(text, remote.content)} {copy.merge}</p></>}
        <div className="muse-actions">
          <Button size="sm" disabled={locked || refreshing || mismatch} onClick={discard}>{removed ? copy.discard : t.useRemote}</Button>
          <Button size="sm" disabled={locked || refreshing || mismatch || !!missing} onClick={rebase}>{removed ? copy.restore : t.compare}</Button>
        </div>
      </>}
      <div className="muse-actions">
        <Button size="sm" variant="primary" disabled={!canSave} onClick={save}>
          {memory ? t.save : !skills ? copy.saveSoul : creating ? copy.create : copy.saveSkill}
        </Button>
        {draft && !conflict && <Button size="sm" disabled={locked} onClick={discard}>{copy.discard}</Button>}
        {skills && !creating && !removed && <Button size="sm" variant="danger" disabled={!canDelete}
          title={deleteMissing ? t.missing + deleteMissing : undefined} onClick={remove}>{copy.delete}</Button>}
      </div>
    </>}
  </section>;
}
