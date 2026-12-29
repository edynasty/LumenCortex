import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HarnessPermission, HarnessView } from "../../types";
import { HarnessContext, harnessName } from "../../app/hooks/useHarness";
import { Dialog } from "../primitives/Dialog";
import { useLiveReplyText } from "../../app/hooks/useLiveReplyText";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { Markdown } from "./Markdown";
import { Thought } from "./Thought";
import { LogMark } from "./WorkLog";
import type { CallState } from "./work-log";

export const LiveHarnessContext = createContext<HarnessView | undefined>(undefined);

function permissionLabel(kind: string, labels: AppCopy) {
  switch (kind) {
    case "allow_once": return labels.harnessAllow;
    case "reject_once": return labels.harnessReject;
    case "allow_always": return labels.harnessAllowAlways;
    case "reject_always": return labels.harnessRejectAlways;
  }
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
  const latest = useRef({ controls, reconcile, labels });
  latest.current = { controls, reconcile, labels };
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
      if (choice && !current.permission.options?.some((option) => option.optionId === choice && permissionLabel(option.kind, latest.current.labels))) return;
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
      {request && <Dialog key={request.id} open title={`${harnessName(controls.id, controls.registry)} · ${labels.harnessPermission}`}
        description={labels.harnessPermissionScope} closeLabel={labels.harnessCloseRequest}
        onOpenChange={(open) => { if (!open) answer.current?.(request, ""); }}>
        {request.title.includes("[truncated]") && <p className="notice-line tone-warn">{labels.harnessTruncated}</p>}
        <pre className="harness-request" tabIndex={0} dir="auto">{request.title}</pre>
        <div className="harness-decisions">
          <button type="button" className="btn btn-ghost" disabled={sending} onClick={() => answer.current?.(request, "")}>{labels.harnessCancelRun}</button>
          {request.options?.map((option) => option.optionId && permissionLabel(option.kind, labels) && (
            <button key={option.optionId} type="button" disabled={sending}
              className={option.kind === "allow_once" ? "btn btn-primary" : "btn btn-secondary"}
              onClick={() => answer.current?.(request, option.optionId)}>
              <span>{permissionLabel(option.kind, labels)}</span>
              {option.name && <bdi>{option.name}</bdi>}
            </button>
          ))}
        </div>
      </Dialog>}
    </LiveHarnessContext.Provider>
  );
}

type Activity = NonNullable<HarnessView["activities"]>[number];

const ACTIVITY_STATE: Record<string, CallState> = { in_progress: "running", completed: "ok", failed: "failed" };

/**
 * What an external app does and writes now, drawn like the runtime's own turn. It is provisional: no
 * Message, verification or clipboard action is made from it.
 */
export function HarnessTurn({ view, labels }: { view: HarnessView; labels: AppCopy }) {
  const controls = useContext(HarnessContext);
  const text = view.text ?? "";
  // What was written when the thread was opened is there at once; once Core's 128 KiB tail slides
  // (or redaction rewrites an earlier prefix), skip prefix-only pacing and draw the latest tail directly.
  const [caughtUp] = useState(text.length);
  const [stream, setStream] = useState(() => ({ runId: view.runId, text, sliding: text.startsWith("…") }));
  const sameRun = stream.runId === view.runId;
  const sliding = (sameRun && stream.sliding) || text.startsWith("…") || (sameRun && !text.startsWith(stream.text));
  if (!sameRun || text !== stream.text || sliding !== stream.sliding) {
    setStream({ runId: view.runId, text, sliding });
  }
  const shown = useLiveReplyText(text, sliding, caughtUp);
  const activities = view.activities ?? [];
  return (
    <div className="harness-turn" aria-label={harnessName(view.harness, controls?.registry)} role="group">
      {view.thought && (
        <Thought id={`${view.harness}/${view.runId}`} text={view.thought} live={!view.text && !activities.length} label={labels.messageThought} />
      )}
      {activities.length > 0 && (
        <section aria-label={labels.harnessActivity} className="work-log is-live">
          {activities.map((item, index) => <ActivityLine key={`${item.id}:${index}`} item={item} labels={labels} />)}
        </section>
      )}
      {view.text && <div className="msg-text" dir="auto"><Markdown text={shown} writing /></div>}
    </div>
  );
}

function ActivityLine({ item, labels }: { item: Activity; labels: AppCopy }) {
  const plan = item.kind === "plan";
  const [open, setOpen] = useState(plan);
  const detailId = useId();
  const state = ACTIVITY_STATE[item.status ?? ""] ?? "none";
  const status = item.status === "pending" ? labels.harnessPending : item.status === "failed" ? labels.failed
    : state === "none" ? item.status : "";
  const line = (
    <>
      <LogMark key={state} state={state} icon={state !== "none" ? undefined : plan ? "plan" : item.kind === "diff" ? "changes" : "shell"} />
      <span className={`log-verb${state === "running" ? " is-live-text" : ""}`}>{plan ? labels.plan : item.kind === "diff" ? labels.harnessDiff : labels.harnessTool}</span>
      {item.title && <bdi className="log-target" title={item.title}>{item.title}</bdi>}
      {status && <span className={`log-facts${state === "failed" ? " is-bad" : ""}`}>{status}</span>}
    </>
  );
  if (!item.text) return <div className="log-line">{line}</div>;
  return (
    <>
      <button type="button" className="log-line" aria-expanded={open} aria-controls={detailId} onClick={() => setOpen(!open)}>
        {line}<Icon name="expand" size={12} className="log-caret" />
      </button>
      <Fold open={open} id={detailId}><div className="log-details"><pre tabIndex={0}>{item.text}</pre></div></Fold>
    </>
  );
}
