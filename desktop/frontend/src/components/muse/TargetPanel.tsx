import { useContext, useEffect, useState } from "react";
import { TargetContext, type Target } from "../../app/hooks/useDeliveryTarget";
import { bridge } from "../../lib/bridge";
import type { DispatchHoldPage, DispatchHoldView, WorktreesVerifyApplyView } from "../../types";
import { Button } from "../primitives/Button";
import { Facts, Field, Pages } from "./controls";
import { d, deliveryState } from "./delivery-copy";
import { oid } from "./CandidateFields";
import { museCopy as t } from "./copy";

const label = {
  target: "本地工作区核对",
  matching: "原分支 HEAD 已与交付 OID 一致。",
  check: "重新核对并应用",
  pending: "应用待人工核对",
  clear: "没有待核对的应用",
  working: "正在核对主检出…",
  mismatch: "当前分支或 HEAD 与预期不符，未写入。请核实原分支。",
  current: "主检出 HEAD",
  read: "读取失败，请刷新工作区状态。",
  detached: "请打开对应工作区并检查应用权限。",
  confirm: "即将修改主检出。请确认分支和两个 OID，保留未提交的更改。继续？",
  resolve: "记录人工核对",
  resolution: "已在主检出核对分支、文件和索引。只结清该回执，不执行修复或重试。",
  resolved: "已核销",
  unchanged: "主检出未改变",
  holds: "派活隔离",
  checkout: "检出 ID",
  home: "来源 Home",
  stopped: "进程树已停止",
  clean: "检出已清理",
  closed: "外部会话已关闭",
  release: "核销隔离",
  releaseConfirm: "只在三项均已独立核实后解锁。此操作不结算来源预算。",
  fence: "隔离代次",
  executor: "执行器待核实",
  effect: "副作用待核实",
  uncertain: "未确认命令结果。请核实现场与最新记录，不要重发。",
  checked: "已核实现场并刷新",
  proof: "现场证明摘要",
  origin: "原命令",
  waiting: "请在本地工作区核对区处理未决回执。",
};

function Receipt({ target, view: v }: { target: Target; view: WorktreesVerifyApplyView }) {
  const { namespace, commandId, proofDigest, state: expectedState } = v;
  if (expectedState !== "partial" && expectedState !== "outcome_unknown") return null;
  return (
    <section className="delivery-group" aria-label={label.pending}>
      <strong>
        {label.pending} · {deliveryState(expectedState)}
      </strong>
      <Facts
        rows={[
          [d.targetOid, v.deliveryOid],
          [label.origin, namespace && commandId && `${namespace} / ${commandId}`],
          [label.proof, proofDigest],
          [t.reason, v.reason],
        ]}
      />
      <p>{label.resolution}</p>
      {target.access?.resolveApply && namespace && commandId && proofDigest && (
        <Button
          size="sm"
          disabled={target.loading || target.busy || !!target.unknown}
          onClick={() => {
            if (!window.confirm(label.resolution)) return;
            void target.run(async (g, ref) => ({
              kind: "apply",
              value: await bridge.resolveWorktreeApply(g, ref, { namespace, commandId, expectedState, proofDigest }),
            }));
          }}
        >
          {label.resolve}
        </Button>
      )}
    </section>
  );
}

function Hold({ target, row }: { target: Target; row: DispatchHoldView }) {
  const [flags, set] = useState([false, false, false]);
  const { home, dispatchId, incarnation, checkoutId, digest, fence } = row;
  return (
    <section className="delivery-group">
      <div className="muse-row">
        <strong>{dispatchId}</strong>
        <span className="muse-state">
          {row.harness} · {deliveryState(row.state)}
        </span>
      </div>
      <Facts
        rows={[
          [label.home, home],
          [d.incarnation, incarnation],
          [label.checkout, checkoutId],
          [label.fence, fence],
          [label.proof, digest],
          [label.executor, row.executorUnconfirmed],
          [label.effect, row.effectUnconfirmed],
          [t.until, row.untilMs ? new Date(row.untilMs).toLocaleString() : null],
        ]}
      />
      {target.access?.resolveHold && (
        <>
          {[label.stopped, label.clean, label.closed].map((v, i) => (
            <label key={v}>
              <input type="checkbox" checked={flags[i]} onChange={() => set(flags.map((f, j) => (i === j ? !f : f)))} /> {v}
            </label>
          ))}
          <Button
            size="sm"
            disabled={!flags.every(Boolean) || target.loading || target.busy || !!target.unknown}
            onClick={() => {
              if (!window.confirm(label.releaseConfirm)) return;
              void target.run(async (g, ref) => {
                const result = await bridge.resolveDispatchHold(g, ref, {
                  home,
                  dispatchId,
                  incarnation,
                  checkoutId,
                  expectedFence: fence,
                  digest,
                  processTreeStopped: true,
                  checkoutClean: true,
                  externalSessionClosed: true,
                });
                if (
                  result.state !== "resolved" ||
                  result.dispatchId !== dispatchId ||
                  result.home !== home ||
                  result.proofDigest !== digest ||
                  result.fence !== fence + 1
                )
                  throw Error();
                return { kind: "hold", id: dispatchId };
              });
            }}
          >
            {label.release}
          </Button>
        </>
      )}
    </section>
  );
}

function Holds({ target }: { target: Target }) {
  const [after, move] = useState(0);
  const [page, set] = useState<DispatchHoldPage>();
  const [failed, fail] = useState(false);
  const access = target.access;
  useEffect(() => {
    if (!access) return;
    let live = true;
    fail(false);
    set(undefined);
    bridge.dispatchHolds(access.generation, { after, limit: 10 }).then(
      (r) => {
        if (live) set(r);
      },
      () => {
        if (live) fail(true);
      }
    );
    return () => {
      live = false;
    };
  }, [access, after]);
  return (
    <div className="muse-stack">
      {failed ? (
        <p role="alert">{label.read}</p>
      ) : !page ? (
        <p role="status">{t.loading}</p>
      ) : (
        !page.items.length && <p>{t.empty}</p>
      )}
      {page?.items.map((h) => (
        <Hold key={JSON.stringify([h.home, h.dispatchId, h.fence, h.digest])} target={target} row={h} />
      ))}
      <Pages after={after} next={page?.nextCursor} move={move} />
    </div>
  );
}

export function TargetPanel({ target }: { target: Target }) {
  const { access, pending, result, loading, failure, busy, unknown } = target;
  const [open, toggle] = useState(false);
  if (!failure && !access?.pending && !access?.holds) return null;
  const receipt = result?.kind === "apply" ? result.value : undefined;
  return (
    <section className="muse-feedback" aria-label={label.target}>
      <div className="muse-row">
        <strong>
          {label.target} · {access?.workspaceId}
        </strong>
        {access?.holds && (
          <Button variant="ghost" size="sm" aria-expanded={open} onClick={() => toggle(!open)}>
            {label.holds}
          </Button>
        )}
        <Button size="sm" disabled={loading || busy} onClick={target.refresh}>
          {t.refresh}
        </Button>
      </div>
      {failure || (access?.pending && pending === undefined) ? (
        <p role="alert">{label.read}</p>
      ) : (
        pending === null && <p>{label.clear}</p>
      )}
      {unknown && (
        <div role="alert" className="muse-actions">
          {label.uncertain}
          <Button size="sm" disabled={busy || loading || failure} onClick={target.checked}>
            {label.checked}
          </Button>
        </div>
      )}
      {pending && <Receipt key={pending.commandId} target={target} view={pending} />}
      {receipt && (
        <p role="status">
          {receipt.state === "applied"
            ? d.applied
            : receipt.state === "resolved"
              ? label.resolved
              : receipt.state === "unchanged"
                ? label.unchanged
                : label.pending}{" "}
          · {receipt.deliveryOid} {receipt.reason}
        </p>
      )}
      {result?.kind === "hold" && (
        <p role="status">
          {label.resolved} · {result.id}
        </p>
      )}
      {access?.holds && open && <Holds key={`${access.workspaceId}:${access.generation}`} target={target} />}
    </section>
  );
}

// The delivery reference is not the checkout. Read the latter just before
// confirmation, then send the observed head as a CAS, never as a new base.
export function CheckoutApply({
  workspaceId,
  goalId,
  targetBranch,
  deliveryOid,
}: {
  workspaceId: string;
  goalId: string;
  targetBranch: string;
  deliveryOid: string;
}) {
  const target = useContext(TargetContext);
  const [head, set] = useState("");
  const [problem, fail] = useState("");
  const [reading, wait] = useState(false);
  const access = target?.access;
  const [matched, match] = useState<typeof access>();
  useEffect(() => {
    if (!access?.history || access.workspaceId !== workspaceId || target?.pending !== null) return;
    let current = true;
    void bridge.gitHistory("", "", 1).then(
      (h) => {
        if (
          current &&
          h.branches.some((b) => b.current && !b.remote && `refs/heads/${b.name}` === targetBranch && b.hash === deliveryOid)
        )
          match(access);
      },
      () => {
        if (current) match(undefined);
      }
    );
    return () => {
      current = false;
    };
  }, [access, workspaceId, targetBranch, deliveryOid, target?.pending]);
  if (!target || !access?.apply || !access.pending || workspaceId !== access.workspaceId)
    return <p className="muse-note">{label.detached}</p>;
  if (target.pending !== null || target.unknown) return <p>{label.waiting}</p>;
  if (matched === access) return <p>{label.matching}</p>;
  if (
    target.result?.kind === "apply" &&
    target.result.value.state === "applied" &&
    target.result.value.deliveryOid === deliveryOid
  )
    return null;
  async function check() {
    if (!target || !access || reading) return;
    wait(true);
    fail("");
    try {
      if (await bridge.pendingWorktreeApply(access.generation)) {
        void target.refresh();
        return;
      }
      let expectedHead = head;
      if (access.history) {
        const history = await bridge.gitHistory("", "", 1);
        const branch = history.branches.find((b) => b.current && !b.remote);
        if (!branch || `refs/heads/${branch.name}` !== targetBranch || history.commits[0]?.hash !== branch.hash) {
          fail(label.mismatch);
          return;
        }
        expectedHead = branch.hash;
      }
      const question = [
        label.confirm,
        `${d.branch}: ${targetBranch}`,
        `${label.current}: ${expectedHead}`,
        `${d.targetOid}: ${deliveryOid}`,
      ].join("\n");
      if (!window.confirm(question)) return;
      await target.run(async (g, ref) => ({
        kind: "apply",
        value: await bridge.verifyAndApplySessionWorktree(g, ref, { goalId, deliveryOid, targetBranch, expectedHead }),
      }));
    } catch {
      fail(label.read);
    } finally {
      wait(false);
    }
  }
  return (
    <form
      className="muse-stack"
      onSubmit={(e) => {
        e.preventDefault();
        void check();
      }}
    >
      {!access.history && (
        <Field title={label.current}>
          <input required pattern={oid} value={head} onChange={(e) => set(e.target.value)} />
        </Field>
      )}
      {problem && <p role="alert">{problem}</p>}
      <Button size="sm" type="submit" disabled={reading || target.loading || target.busy}>
        {reading ? label.working : label.check}
      </Button>
    </form>
  );
}
