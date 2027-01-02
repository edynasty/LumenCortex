import { useEffect, useState } from "react";
import { useDeliveryTarget, type Attached } from "../../app/hooks/useDeliveryTarget";
import { bridge } from "../../lib/bridge";
import type { HubView } from "../../lib/hub-types";
import type { Locale } from "../../lib/i18n/app-copy";
import type { HubRespawnDriftedRequest, TaskStateInfo } from "../../types";
import { supports } from "../muse/delivery-copy";
import { DesktopSelect } from "../primitives/Select";
import { Button } from "../primitives/Button";
import { SettingRow, SettingSection } from "../settings/SettingRow";

const copy = {
  "zh-CN": {
    title: "Queen Bee · 契约漂移",
    read: "刷新",
    pick: "选择父会话",
    empty: "本页无可用父会话。",
    pages: "本地会话",
    first: "首页",
    next: "下一页",
    change: "更换父会话",
    loading: "正在读取本地任务…",
    parent: "请先打开父会话。只能从当前工作区的父会话重派。",
    failed: "本地任务状态不可用。请检查工作区连接或刷新。",
    clear: "当前父会话没有漂移任务。",
    blind: "盲审隔离中",
    withheld: "任务信息受限",
    private: "不展示参与者、任务内容或活动明细。",
    blocked: "契约漂移",
    unit: "工作单元",
    retry: "由父级重派",
    hint: "仅重派首次漂移。再次漂移时，请改由单人处理或人工核对。",
    confirm: "以当前父会话的任务版本重派此工作单元？",
    accepted: "已提交重派。",
    rejected: "未接受重派，请核对任务版本和漂移次数。",
    unknown: "重派结果未确认，请先核对父会话，勿重发。",
    checked: "已核对父会话",
  },
  en: {
    title: "Queen Bee · Contract drift",
    read: "Refresh",
    pick: "Choose parent",
    empty: "No eligible parents on this page.",
    pages: "Local sessions",
    first: "First",
    next: "Next",
    change: "Change parent",
    loading: "Reading local tasks…",
    parent: "Open the parent session in this workspace to reassign a task.",
    failed: "Local task state unavailable. Check the workspace connection or refresh.",
    clear: "No drift in the current parent session.",
    blind: "Blind review isolated",
    withheld: "Restricted tasks",
    private: "Participants, task content and activity are hidden.",
    blocked: "Contract drift",
    unit: "Work unit",
    retry: "Reassign from parent",
    hint: "Only the first drift can be reassigned. Use one writer or review manually if drift recurs.",
    confirm: "Reassign this work unit at the current parent revision?",
    accepted: "Reassignment submitted.",
    rejected: "Not accepted. Check the task revision and previous drift.",
    unknown: "Outcome unknown. Inspect the parent before sending another command.",
    checked: "Parent verified",
  },
};

type Projection =
  | { state: "blind" | "withheld" | "failed" | "parent" }
  | { state: "ready"; rows: HubRespawnDriftedRequest[] };
const reviewer = (name?: string) => name === "reviewer" || name === "security-reviewer";

// Neither the Hub nor TaskContext publishes the first verdict watermark.
// Suppress the entire sibling projection, including positions and counts;
// never use a tool result, timestamp, or a completed task to infer release.
function project(parent: string, hub: HubView, state: TaskStateInfo): Projection {
  if (hub.root !== parent || state.sessionId !== parent) return { state: "parent" };
  const tasks = state.state.tasks ?? [];
  if (
    hub.agents.some((a) => reviewer(a.agent) || reviewer(a.role)) ||
    hub.tasks.some((t) => reviewer(t.agent)) ||
    tasks.some((t) => reviewer(t.agent))
  )
    return { state: "blind" };
  if (
    hub.incomplete ||
    hub.tasks.some((t) => t.withheld) ||
    state.withdrawn ||
    state.stateUnavailable ||
    state.tasksTruncated
  )
    return { state: "withheld" };
  const rows: HubRespawnDriftedRequest[] = [];
  const byId = new Map(tasks.map((t) => [t.id, t]));
  for (const unit of hub.tasks) {
    if (unit.state !== "blocked_contract_drift") continue;
    const task = unit.taskId && byId.get(unit.taskId);
    if (
      !unit.id ||
      !unit.workerId ||
      !task ||
      task.state !== "started" ||
      task.sessionId !== unit.workerId ||
      task.workUnitId !== unit.id ||
      state.pendingEdits ||
      !Number.isSafeInteger(state.version) ||
      state.version < 1
    )
      return { state: "failed" };
    rows.push({
      parentSessionId: parent,
      taskId: task.id,
      childSessionId: unit.workerId,
      workUnitId: unit.id,
      expectedContractRev: 1,
      expectedRevision: state.version,
    });
  }
  return { state: "ready", rows };
}

function ParentPicker({ access, locale, pick }: { access: Attached; locale: Locale; pick: (id: string) => void }) {
  const t = copy[locale];
  const [cursor, move] = useState("");
  const [page, update] = useState<{ ids: string[]; next?: string; failed?: boolean }>();
  useEffect(() => {
    let live = true;
    update(undefined);
    bridge.listSessions(25, cursor).then(
      (p) => {
        if (!live) return;
        const ids = p.sessions
          .filter(
            (s) =>
              s.kind === "thread" && !s.parentSessionId && !s.childMode && !s.archived && (!s.harness || s.harness === "lcx")
          )
          .map((s) => s.id)
          .sort();
        update({ ids, next: p.nextPageToken });
      },
      () => {
        if (live) update({ ids: [], failed: true });
      }
    );
    return () => {
      live = false;
    };
  }, [cursor, access]);
  return (
    <>
      <SettingRow title={t.pick} hint={!page ? t.loading : page.failed ? t.failed : !page.ids.length ? t.empty : undefined}>
        {!!page?.ids.length && (
          <DesktopSelect
            ariaLabel={t.pick}
            value=""
            placeholder={t.pick}
            options={page.ids.map((id) => ({ value: id, label: id }))}
            onChange={pick}
            popoverPlacement="bottom"
          />
        )}
      </SettingRow>
      {(cursor || page?.next) && (
        <SettingRow title={t.pages}>
          {cursor && (
            <Button size="sm" onClick={() => move("")}>
              {t.first}
            </Button>
          )}
          {page?.next && (
            <Button size="sm" onClick={() => move(page.next!)}>
              {t.next}
            </Button>
          )}
        </SettingRow>
      )}
    </>
  );
}

export function QueenBee({
  workspace,
  sessionId: initial,
  locale,
}: {
  workspace: string;
  sessionId: string;
  locale: Locale;
}) {
  const t = copy[locale];
  const target = useDeliveryTarget(workspace, undefined, false);
  const { access, loading, busy, result, unknown } = target;
  const enabled = access?.hub && supports(access.version, 23);
  const [selection, pick] = useState<{ parent: string; generation: number }>();
  const sessionId = selection && selection.generation === access?.generation ? selection.parent : initial;
  const [view, set] = useState<{ owner: Attached; parent: string; data: Projection }>();
  useEffect(() => {
    if (!enabled || !access || !sessionId) return;
    let live = true;
    const show = (data: Projection) => {
      if (live) set({ owner: access, parent: sessionId, data });
    };
    Promise.all([bridge.hubView(sessionId), bridge.taskState(sessionId)])
      .then(([hub, task]) => show(project(sessionId, hub, task)))
      .catch(() => show({ state: "failed" }));
    return () => {
      live = false;
    };
  }, [enabled, access, sessionId]);
  if (!workspace || !enabled || !access) return null;
  const data = view && view.parent === sessionId && view.owner === access ? view.data : undefined;
  const restricted = data?.state === "blind" || data?.state === "withheld";
  return (
    <SettingSection
      title={t.title}
      actions={
        <Button size="sm" disabled={loading || busy} onClick={target.refresh}>
          {t.read}
        </Button>
      }
    >
      <div className="setting-rows">
        {sessionId && (
          <SettingRow title={t.pages} hint={restricted ? undefined : sessionId}>
            <Button
              size="sm"
              disabled={busy || loading || !!unknown}
              onClick={() => {
                pick({ parent: "", generation: access.generation });
                target.checked();
              }}
            >
              {t.change}
            </Button>
          </SettingRow>
        )}
        {!sessionId ? (
          <ParentPicker access={access} locale={locale} pick={(parent) => pick({ parent, generation: access.generation })} />
        ) : !data ? (
          <SettingRow title={t.loading} />
        ) : data.state !== "ready" ? (
          <SettingRow title={t[data.state]} hint={restricted ? t.private : undefined} />
        ) : (
          <>
            {!data.rows.length && <SettingRow title={t.clear} />}
            {data.rows.map((row) => (
              <SettingRow key={row.workUnitId} title={`${t.blocked} · ${t.unit} ${row.workUnitId}`} hint={t.hint}>
                {access.respawn && (
                  <Button
                    size="sm"
                    disabled={!!unknown || busy || loading}
                    onClick={() => {
                      if (!window.confirm(t.confirm)) return;
                      void target.run(async (generation, ref) => {
                        const receipt = await bridge.respawnDriftedHubTask(generation, ref, row);
                        if (receipt.status !== "accepted" && receipt.status !== "rejected") throw Error();
                        return { kind: "respawn", accepted: receipt.status === "accepted" };
                      });
                    }}
                  >
                    {t.retry}
                  </Button>
                )}
              </SettingRow>
            ))}
            {unknown && (
              <SettingRow title={t.unknown}>
                <Button size="sm" onClick={target.checked}>
                  {t.checked}
                </Button>
              </SettingRow>
            )}
            {result?.kind === "respawn" && <SettingRow title={result.accepted ? t.accepted : t.rejected} />}
          </>
        )}
      </div>
    </SettingSection>
  );
}
