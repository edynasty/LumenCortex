import { useEffect, useMemo, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ReviewInstructionOutcome } from "../../app/hooks/useAgentActions";
import type { SessionRuntimeView } from "../../types";
import { MessageSquareText, RotateCcw, Upload } from "lucide-react";
import { languageFromPath } from "../../lib/code-language";
import { RuntimeIdentity } from "../runtime/RuntimeIdentity";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { PathLabel } from "../primitives/PathLabel";
import { diffStats, parseUnifiedDiff, splitDiffRows } from "./diff";
import { ReviewDiffViewer, DiffCount, reviewLineNumber, useSplitDiffAvailable } from "./ReviewDiffViewer";
import type { DiffLine } from "./diff";
import { statusLabel, useReviewState, type DiffScope } from "./useReviewState";
import { DeliveryChecklist } from "./DeliveryChecklist";
import { useWorktreeHandoff } from "./useWorktreeHandoff";
import "./review.css";

type Props = {
  sessionId: string;
  external?: boolean;
  /** Core's durable session status: the checklist says "not run yet" for a session still created. */
  sessionStatus?: string;
  runtime: SessionRuntimeView;
  agentBusy: boolean;
  agentRunning: boolean;
  onSendInstruction: (path: string, instruction: string) => Promise<ReviewInstructionOutcome | void> | void;
  labels: AppCopy;
  /** Opens the selected file in the IDE, in this session's checkout (CP-F09); absent where nothing can. */
  onOpenInIde?: (path: string) => void;
};

export function ReviewWorkspace({ sessionId, external, sessionStatus, runtime, agentBusy, agentRunning, onSendInstruction, labels, onOpenInIde }: Props) {
  const review = useReviewState(sessionId);
  const [mode, setMode] = useState<"unified" | "split">("unified");
  const splitDiffAvailable = useSplitDiffAvailable();
  const [revertOpen, setRevertOpen] = useState(false);
  const [commitMessage, setCommitMessage] = useState("");
  // The route scopes this component to the Go workspace owner. Store each draft as a unique
  // revision; equal text edited again is still a different revision from the submitted one.
  const [drafts, setDrafts] = useState<ReadonlyMap<string, { text: string }>>(() => new Map());
  const draft = drafts.get(sessionId);
  const instruction = draft?.text ?? "";
  const activeSessionRef = useRef(sessionId);
  activeSessionRef.current = sessionId;
  const [feedback, setFeedback] = useState<{ session: string; message: string }>();
  const instructionNotice = feedback?.session === sessionId ? feedback?.message : "";
  const instructionBox = useRef<HTMLTextAreaElement>(null);
  const setInstruction = (next: string | ((prev: string) => string)) => {
    setDrafts((current) => {
      const value = typeof next === "function" ? next(current.get(sessionId)?.text ?? "") : next;
      const updated = new Map(current);
      updated.delete(sessionId);
      if (value) updated.set(sessionId, { text: value });
      if (updated.size > 64) {
        const oldest = updated.keys().next().value;
        if (oldest !== undefined) updated.delete(oldest);
      }
      return updated;
    });
  };
  const lines = useMemo(() => parseUnifiedDiff(review.diff.content), [review.diff.content]);
  const rows = useMemo(() => splitDiffRows(lines), [lines]);
  const stats = useMemo(() => diffStats(lines), [lines]);
  const language = useMemo(() => languageFromPath(review.selectedPath), [review.selectedPath]);
  const binaryDiff = /(^|\n)(Binary files .* differ|GIT binary patch)(\n|$)/.test(review.diff.content);
  useEffect(() => {
    if (!splitDiffAvailable && mode === "split") setMode("unified");
  }, [mode, splitDiffAvailable]);

  const canStage = Boolean(review.selectedFile && (review.selectedFile.worktree !== " " || review.selectedFile.index === "?"));
  const canUnstage = Boolean(review.selectedFile && review.selectedFile.index !== " " && review.selectedFile.index !== "?");
  const selectedStatus = review.selectedFile ? statusLabel(review.selectedFile.index, review.selectedFile.worktree) : "";

  // INN-04: a line number starts a note on that line in the instruction, which still goes to the agent
  // only when the user sends it. The line is named as the diff shows it (a removed one as removed).
  const canInstruct = !agentBusy && !agentRunning && Boolean(review.selectedPath);
  const noteLine = (line: DiffLine) => {
    const number = reviewLineNumber(line);
    if (number === undefined) return;
    const head = line.kind === "delete" ? labels.reviewLineRemoved(number) : labels.reviewLineAt(number);
    const code = line.text.trim();
    const quoted = code ? ` \`${code.length > 60 ? `${code.slice(0, 59)}…` : code}\`` : "";
    setInstruction((current) => `${current}${current && !current.endsWith("\n") ? "\n" : ""}${head}${quoted}: `);
    requestAnimationFrame(() => {
      const box = instructionBox.current;
      if (!box) return;
      box.focus();
      box.setSelectionRange(box.value.length, box.value.length);
    });
  };

  // Only a recorded worktree offers worktree delivery; an unrecorded runtime keeps the non-worktree path it had.
  const deliveryKind = runtime.kind === "worktree" ? "worktree" : "local";
  const handoff = useWorktreeHandoff({
    sessionId,
    runtimeKind: deliveryKind,
    revision: review.revision,
    agentRunning,
    appliedLabel: labels.handoffApplied,
    onAfterApply: review.refresh,
  });

  return (
    <section className="changes-view">
      {!external && <DeliveryChecklist
        sessionId={sessionId}
        runtimeKind={deliveryKind}
        sessionStatus={sessionStatus}
        revision={review.revision}
        running={agentRunning}
        busy={agentBusy}
        handoff={handoff}
        onRefreshView={() => void review.refresh()}
        labels={labels}
      />}

      {!review.status.files.length && !review.loading ? (
        <div className="changes-empty">
          <Icon name="changes" size={22} />
          {review.error ? <p className="review-error" role="alert">{review.error}</p> : (
            <p role={review.status.incomplete ? "status" : undefined}>{review.status.incomplete ? labels.gitStatusIncomplete : labels.noChanges}</p>
          )}
        </div>
      ) : (
        <>
          {review.status.incomplete && <p className="scm-note" role="status">{labels.gitStatusIncomplete}</p>}
          <header className="changes-toolbar">
            <span className="changes-summary">
              <span className="changes-summary-text">{labels.changedFiles} · {review.status.files.length}</span>
              <DiffCount added={stats.additions} removed={stats.deletions} />
            </span>
            {/* Branch only; the checkout's path is its tooltip, as on the page bar's worktree chip (CP-F04). */}
            <RuntimeIdentity
              compact
              runtime={runtime}
              localLabel={labels.localRuntime}
              worktreeLabel={labels.worktreeRuntime}
              unknownLabel={labels.runtimeUnknown}
            />
            <span className="toolbar-spacer" />
            <div className="review-toolbar-actions">
              <SegmentedControl<DiffScope>
                size="sm"
                value={review.scope}
                ariaLabel={labels.reviewDiffScope}
                options={[
                  { value: "worktree", label: labels.worktree },
                  { value: "staged", label: labels.staged },
                ]}
                onChange={review.setScope}
              />
              {splitDiffAvailable && (
                <SegmentedControl
                  size="sm"
                  value={mode}
                  ariaLabel={labels.reviewDiffLayout}
                  options={[
                    { value: "unified", label: labels.unified },
                    { value: "split", label: labels.split },
                  ]}
                  onChange={setMode}
                />
              )}
              {canStage && <Button size="sm" variant="ghost" onClick={() => void review.stage()} disabled={review.actionBusy}>{labels.stage}</Button>}
              {canUnstage && <Button size="sm" variant="ghost" onClick={() => void review.unstage()} disabled={review.actionBusy}>{labels.unstage}</Button>}
              {/* Quiet until pointed at: reverting asks first, and must not outweigh Stage (CP-F04). */}
              <Button size="sm" variant="ghost" className="is-destructive" icon={<RotateCcw size={12} />} disabled={!review.selectedPath || review.actionBusy} onClick={() => setRevertOpen(true)}>
                {labels.revert}
              </Button>
            </div>
          </header>

          {review.diff.truncated && <div className="review-warning">{labels.diffTruncated}</div>}
          {review.error && <div className="review-error">{review.error}</div>}
          {review.notice && <div className="review-notice">{review.notice}</div>}

          <div className="changes-body">
            <ul className="file-list" role="listbox" aria-label={labels.changedFiles}>
              {review.status.files.map((file) => (
                <li
                  key={file.path}
                  role="option"
                  aria-selected={file.path === review.selectedPath}
                  className={`file-row ${file.path === review.selectedPath ? "is-selected" : ""}`}
                  onClick={() => review.setSelectedPath(file.path)}
                >
                  <span className={`file-status st-${statusLabel(file.index, file.worktree)}`}>
                    {statusLabel(file.index, file.worktree)}
                  </span>
                  <PathLabel path={file.path} />
                </li>
              ))}
            </ul>
            <div className="diff-view">
              <header className="diff-file-head">
                <span className={`file-status st-${selectedStatus}`}>{selectedStatus}</span>
                <PathLabel path={review.selectedPath} />
                <DiffCount added={stats.additions} removed={stats.deletions} />
                {/* A deleted file has nothing on disk to open. */}
                {onOpenInIde && review.selectedPath && selectedStatus !== "D" && (
                  <Button size="sm" variant="ghost" className="diff-file-open" icon={<Icon name="open" size={12} />} onClick={() => onOpenInIde(review.selectedPath)}>
                    {labels.reviewOpenInIde}
                  </Button>
                )}
              </header>
              <ReviewDiffViewer
                loading={review.loading}
                binary={binaryDiff}
                selectedPath={review.selectedPath}
                contentKey={`${review.selectedPath}:${review.scope}:${review.diff.bytes}:${review.revision}`}
                mode={mode}
                lines={lines}
                rows={rows}
                language={language}
                loadingLabel={labels.loading}
                binaryLabel={labels.binaryDiff}
                loadMoreLabel={labels.loadMoreDiff}
                lineReview={canInstruct ? { label: labels.reviewLineNote, onLine: noteLine } : undefined}
              />
            </div>
          </div>

          <section className="review-feedback">
            <div className="review-feedback-label">
              <MessageSquareText size={13} strokeWidth={1.7} aria-hidden />
              <span>{labels.reviewInstruction}</span>
            </div>
            <textarea
              ref={instructionBox}
              aria-label={labels.reviewInstruction}
              rows={instruction ? 3 : 1}
              value={instruction}
              onChange={(event) => {
                setInstruction(event.target.value);
                if (instructionNotice) setFeedback(undefined);
              }}
              placeholder={labels.reviewInstructionPlaceholder}
              disabled={!review.selectedPath}
            />
            <Button
              variant="primary"
              disabled={agentBusy || agentRunning || !review.selectedPath || !instruction.trim()}
              onClick={async () => {
                const value = instruction.trim();
                if (!value) return;
                const submitted = draft;
                const outcome = await onSendInstruction(review.selectedPath, value);
                if (outcome?.status === "sent") {
                  setDrafts((current) => {
                    if (current.get(sessionId) !== submitted) return current;
                    const updated = new Map(current);
                    updated.delete(sessionId);
                    return updated;
                  });
                } else if (outcome?.reason && activeSessionRef.current === sessionId) {
                  setFeedback({ session: sessionId, message: outcome.reason });
                }
              }}
            >
              {agentRunning ? labels.agentRunning : labels.sendToAgent}
            </Button>
            {instructionNotice && (
              <p className="review-feedback-label" role="alert">{instructionNotice}</p>
            )}
          </section>

          <footer className="review-footer">
            <input
              value={commitMessage}
              onChange={(event) => setCommitMessage(event.target.value)}
              placeholder={labels.commitPlaceholder}
              aria-label={labels.commitPlaceholder}
            />
            <Button
              variant="primary"
              disabled={!commitMessage.trim() || review.actionBusy}
              onClick={() => {
                void review.commit(commitMessage.trim());
                setCommitMessage("");
              }}
            >
              {labels.commit}
            </Button>
            <Button icon={<Upload size={12} />} disabled={review.actionBusy} onClick={() => void review.push()}>
              {labels.push}
            </Button>
          </footer>
        </>
      )}

      <Dialog
        open={revertOpen}
        title={labels.revertTitle}
        description={review.selectedFile?.index === "?" && review.selectedFile.worktree === "?" ? labels.revertUntrackedBody : labels.revertBody}
        closeLabel={labels.cancel}
        onOpenChange={setRevertOpen}
        footer={
          <>
            <Button onClick={() => setRevertOpen(false)}>{labels.cancel}</Button>
            <Button
              variant="danger"
              onClick={() => {
                setRevertOpen(false);
                void review.revert();
              }}
            >
              {labels.revert}
            </Button>
          </>
        }
      />
    </section>
  );
}
