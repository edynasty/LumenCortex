import { useEffect, useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { GoalResult } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { Field, LimitFields, limitsFrom, Result } from "./controls";
import { museCopy as t } from "./copy";

const presets = [
  { title: "快速跟进 15m", mode: "continuous", minutes: 15, maxAttempts: 3, maxRequests: 12, maxTools: 8, maxActiveMs: 300000 },
  { title: "标准持续推进 2h", mode: "continuous", minutes: 120, maxAttempts: 12, maxRequests: 64, maxTools: 32, maxActiveMs: 1200000 },
  { title: "全天事件巡检 24h", mode: "watch", minutes: 1440, maxAttempts: 24, maxRequests: 96, maxTools: 48, maxActiveMs: 2400000 },
];
const copy = {
  step: "第 1 步 · 描述目标", hint: "先保存草稿，核对后再授权。请移除敏感内容，不要填写凭据。",
  watch: "填写真实的来源会话 ID 和事件类型（如 run.stopped）。未绑定时只监听助手自己的会话；监听项目需选择对应的工作区。没有新事件就不会运行。",
  preset: "预算预设", adjust: "调整预算与截止时间", advanced: "高级验收契约",
  basic: "默认要求结果包含非空的 result 文本。这只验证交付格式，不保证内容正确。",
  objective: "请输入任务内容（最多 8192 字节）。", trigger: "请填写有效的来源会话 ID 和事件类型。",
  criteria: "请至少选择一项验收条件。结果键不得重复，最多 32 个，每个键可用 1–128 位英文字母、数字或 . _ : -。",
  expired: "请将截止时间设为将来时间。", invalid: "未取得有效的草稿回执，请先核对目标列表，不要重复创建。",
};
const identifier = /^[A-Za-z0-9._:-]{1,128}$/;

function applyPreset({ title, mode, minutes, ...budget }: typeof presets[number]) {
  const deadlineMs = Date.now() + minutes * 60000;
  return { title, mode, limits: { ...budget, deadlineMs } };
}

export function GoalForm({ botId, initialObjective, done }: {
  botId: string; initialObjective: string; done: (draft?: GoalResult) => void;
}) {
  const m = useMuse();
  const [plan, setPlan] = useState(() => applyPreset(presets[0]));
  const [error, setError] = useState("");
  const bindings = useMuseQuery("BotBindingList", { botId });
  const missing = m.missing("GoalCreate");
  const [status, setStatus] = useState<"editing" | "submitted" | "pending" | "unconfirmed">("editing");
  // A receipt has no draft ID or revision. Inspect the list after reconciliation; only a
  // direct, validated GoalCreate reply can lead to the two-step authorization flow.
  useEffect(() => {
    if (m.busy) return;
    if (status === "submitted") setStatus(m.pending ? "pending" : "editing");
    if (status === "pending" && !m.pending) done();
  }, [status, m.pending, m.busy, done]);
  const locked = m.busy || !!m.pending || !!missing || status !== "editing";
  const watch = plan.mode === "watch";
  return <form className="muse-section" aria-busy={m.busy} onInvalidCapture={e => {
    const details = (e.target as HTMLElement).closest("details");
    if (details) details.open = true;
  }} onSubmit={async e => {
    e.preventDefault();
    if (locked) return;
    const data = new FormData(e.currentTarget);
    const objective = String(data.get("objective")).trim();
    const source = watch ? String(data.get("source")).trim() : undefined;
    const eventType = watch ? String(data.get("event")).trim() : undefined;
    const requiredKeys = String(data.get("keys")).split(/[,，]/).map(s => s.trim()).filter(Boolean);
    const finalSha256 = String(data.get("hash")).trim() || undefined;
    const verification = data.has("verify"), delivery = data.has("delivery");
    const limits = limitsFrom(data);
    if (!objective || objective.includes("\0") || new TextEncoder().encode(objective).length > 8192) return setError(copy.objective);
    if (watch && (!identifier.test(source ?? "") || !identifier.test(eventType ?? ""))) return setError(copy.trigger);
    if (requiredKeys.length > 32 || new Set(requiredKeys).size !== requiredKeys.length || requiredKeys.some(k => !identifier.test(k)) ||
      (!requiredKeys.length && !finalSha256 && !verification && !delivery)) return setError(copy.criteria);
    if (!(limits.deadlineMs > Date.now())) return setError(copy.expired);
    setError("");
    setStatus("submitted");
    const result = await m.act("GoalCreate", { botId, mode: plan.mode, objective, bindingId: String(data.get("binding")) || undefined,
      source, eventType, acceptance: { requiredKeys, finalSha256, verification, delivery }, limits });
    if (!result) return;
    if (result.botId !== botId || !result.goalId || result.state !== "draft" || !Number.isSafeInteger(result.revision) || result.revision <= 0) {
      setStatus("unconfirmed");
      return;
    }
    done(result);
  }}>
    <h2>{copy.step}</h2>
    <p className="muse-note">{copy.hint}</p>
    <div className="muse-stack" {...(m.busy || m.pending ? { inert: "" } : {})}>
      <Field title={t.objective}><textarea name="objective" rows={3} required defaultValue={initialObjective} /></Field>
      <div role="group" aria-label={copy.preset} className="muse-actions">
        {presets.map(p => <Button key={p.title} size="sm" aria-pressed={plan.title === p.title}
          onClick={() => setPlan(applyPreset(p))}>{p.title}</Button>)}
      </div>
      <div className="muse-grid">
        <Field title={t.mode}><select value={plan.mode} onChange={e => setPlan({ ...plan, mode: e.target.value })}>
          <option value="continuous">{t.state("continuous")}</option><option value="watch">{t.state("watch")}</option>
        </select></Field>
        <Field title={t.workspace}><select name="binding"><option value="">{t.noBinding}</option>
          {bindings.data?.bindings.filter(b => b.state === "active").map(b => <option key={b.bindingId} value={b.bindingId}>{b.workspaceId}</option>)}
        </select></Field>
      </div>
      <Result query={bindings} />
      {watch && <>
        <p className="muse-note">{copy.watch}</p>
        <div className="muse-grid">
          <Field title={t.source}><input name="source" required maxLength={128} /></Field>
          <Field title={t.event}><input name="event" required maxLength={128} /></Field>
        </div>
      </>}
      <details><summary>{copy.adjust}</summary><LimitFields key={plan.limits.deadlineMs} limits={plan.limits} /></details>
      <details><summary>{copy.advanced}</summary><div className="muse-stack">
        <p className="muse-note">{copy.basic}</p>
        <Field title={t.required}><input name="keys" defaultValue="result" /></Field>
        <Field title={t.final}><input name="hash" pattern="sha256:[a-f0-9]{64}" /></Field>
        <div className="muse-actions"><label><input name="verify" type="checkbox" /> {t.verify}</label><label><input name="delivery" type="checkbox" /> {t.delivery}</label></div>
      </div></details>
    </div>
    {(status === "pending" || status === "unconfirmed") && <p role="alert" className="muse-error">{copy.invalid}</p>}
    {(missing || error) && <p role="alert" className="muse-error">{missing ? t.missing + missing : error}</p>}
    <Button type="submit" variant="primary" disabled={locked}>{t.createGoal}</Button>
  </form>;
}
