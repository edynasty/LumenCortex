import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HarnessPermission, HarnessView } from "../../types";
import { HarnessContext, harnessName } from "../../app/hooks/useHarness";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";

export const LiveHarnessContext = createContext<HarnessView | undefined>(undefined);

function onceOptions(permission: HarnessPermission) {
  return (permission.options ?? []).filter((option) => option.optionId && (option.kind === "allow_once" || option.kind === "reject_once"));
}

// Compare in place: polling must not serialize another copy of a long diff or model list.
function sameRows<T>(a: T[] | null | undefined, b: T[] | null | undefined, equal: (a: T, b: T) => boolean) {
  return a === b || Boolean(a && b && a.length === b.length && a.every((item, i) => equal(item, b[i])));
}

type Props = {
  sessionId: string;
  runId: string;
  labels: AppCopy;
  reconcile: () => Promise<void>;
  children: ReactNode;
};

/** Keyed by the active run. The snapshot replaces its predecessor; only MessagePage owns history.
 * A decision invalidates an older read and cannot be sent twice, even if its receipt is lost. */
export function LiveHarness({ sessionId, runId, labels, reconcile, children }: Props) {
  const controls = useContext(HarnessContext)!;
  const latest = useRef({ controls, reconcile });
  latest.current = { controls, reconcile };
  const [view, setView] = useState<HarnessView>();
  const [disconnected, setDisconnected] = useState(false);
  const [unknown, setUnknown] = useState(false);
  const [sending, setSending] = useState(false);
  const answer = useRef<(permission: HarnessPermission, choice: string) => void>();

  useEffect(() => {
    let stopped = false;
    let timer: number | undefined;
    let reading = false;
    let deciding = false;
    let consumed = "";
    let revision = 0;
    let current: HarnessView | undefined;
    const schedule = () => {
      if (!stopped && !reading && !deciding) timer = window.setTimeout(read, 250);
    };
    const apply = async (result: HarnessView) => {
      const { controls, reconcile } = latest.current;
      // Idle can also mean daemon replacement or a missing projection. Always ask for the
      // durable row and run list rather than synthesizing a successful end.
      if (result.status !== "running" || result.runId !== runId || result.harness !== controls.id) {
        current = undefined;
        setView(undefined);
        await reconcile();
        if (result.runId === runId && (result.status === "completed" || result.status === "failed" || result.status === "interrupted")) stopped = true;
        return;
      }
      setDisconnected(false);
      if (consumed && result.permission?.id === consumed) result = { ...result, permission: undefined };
      const configChanged = !current || result.version !== current.version
        || !sameRows(result.configOptions, current.configOptions, (a, b) => a.id === b.id && a.name === b.name && a.category === b.category
          && a.currentValue === b.currentValue && sameRows(a.options, b.options, (x, y) => x.name === y.name && x.value === y.value));
      if (configChanged && result.configOptions) controls.acceptLiveOptions(result.configOptions, result.version);
      if (configChanged || current?.text !== result.text || current?.thought !== result.thought
        || current?.permission?.id !== result.permission?.id
        || !sameRows(current?.activities, result.activities, (a, b) => a.id === b.id && a.kind === b.kind
          && a.title === b.title && a.status === b.status && a.text === b.text)) {
        current = result;
        setView(result);
      }
    };
    async function read() {
      if (stopped || deciding || reading) return;
      const before = revision;
      reading = true;
      try {
        const result = await bridge.harnessState(sessionId);
        if (!stopped && before === revision) await apply(result);
      } catch {
        if (!stopped && before === revision) {
          current = undefined;
          setView(undefined);
          setDisconnected(true);
        }
      } finally {
        reading = false;
        schedule();
      }
    }
    answer.current = (permission, choice) => {
      if (stopped || deciding || !permission.id || current?.permission?.id !== permission.id || consumed === permission.id) return;
      if (choice && !onceOptions(permission).some((option) => option.optionId === choice)) return;
      window.clearTimeout(timer);
      revision++;
      consumed = permission.id;
      deciding = true;
      setSending(true);
      setUnknown(false);
      void bridge.answerHarnessPermission(sessionId, runId, permission.id, choice).then(async (result) => {
        if (!stopped) await apply(result);
      }).catch(() => {
        if (!stopped) setUnknown(true);
      }).finally(() => {
        deciding = false;
        if (!stopped) {
          setSending(false);
          // Never retry an ambiguous decision. A fresh read may show the next request.
          if (current?.permission?.id === consumed) {
            current = { ...current, permission: undefined };
            setView(current);
          }
          schedule();
        }
      });
    };
    // A StrictMode mount that is immediately torn down never opens its own outstanding read.
    void Promise.resolve().then(read);
    return () => {
      stopped = true;
      answer.current = undefined;
      window.clearTimeout(timer);
    };
  }, [sessionId, runId]);

  const request = view?.permission;
  return (
    <LiveHarnessContext.Provider value={view}>
      {disconnected && <p className="notice-line tone-warn" role="status">{labels.harnessDisconnected}</p>}
      {unknown && <p className="notice-line tone-warn" role="alert">{labels.harnessDecisionUnknown}</p>}
      {children}
      {request && <Dialog key={request.id} open title={`${harnessName(controls.id)} · ${labels.harnessPermission}`}
        description={labels.harnessExternal} closeLabel={labels.cancel}
        onOpenChange={(open) => { if (!open) answer.current?.(request, ""); }}>
        <p className="harness-request" dir="auto">{request.title}</p>
        <div className="harness-decisions">
          <button type="button" className="btn btn-ghost" disabled={sending} onClick={() => answer.current?.(request, "")}>{labels.cancel}</button>
          {onceOptions(request).map((option) => (
            <button key={option.optionId} type="button" disabled={sending}
              className={option.kind === "allow_once" ? "btn btn-primary" : "btn btn-secondary"}
              onClick={() => answer.current?.(request, option.optionId)}>
              {option.kind === "allow_once" ? labels.harnessAllow : labels.harnessReject}
              {option.name && <bdi>{option.name}</bdi>}
            </button>
          ))}
        </div>
      </Dialog>}
    </LiveHarnessContext.Provider>
  );
}

/** No synthetic Message, native tool status, verification or clipboard action for provisional output. */
export function HarnessTurn({ view, labels }: { view: HarnessView; labels: AppCopy }) {
  return (
    <div className="msg-assistant is-settled harness-turn" aria-label={harnessName(view.harness)}>
      {view.thought && <details className="msg-thought"><summary>{labels.messageThought}</summary><div>{view.thought}</div></details>}
      {Boolean(view.activities?.length) && <section aria-label={labels.harnessActivity} className="harness-activity">
        {view.activities?.map((item, index) => {
          const plan = item.kind === "plan";
          const diff = item.kind === "diff";
          const status = item.status === "in_progress" ? labels.running : item.status === "pending" ? labels.harnessPending
            : item.status === "completed" ? labels.harnessDone : item.status === "failed" ? labels.failed : item.status;
          return (
            <details key={`${item.id}:${index}`} open={plan}>
              <summary>
                <Icon name={plan ? "plan" : diff ? "changes" : "shell"} size={14} />
                {plan ? labels.plan : diff ? labels.harnessDiff : labels.harnessTool}{item.title && <> · <bdi>{item.title}</bdi></>}
                {status && <small>{status}</small>}
              </summary>
              {item.text && <pre>{item.text}</pre>}
            </details>
          );
        })}
      </section>}
      {view.text && <div className="harness-text" dir="auto">{view.text}</div>}
    </div>
  );
}
