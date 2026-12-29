/*
 * What changed in a checkout, read as one page: every file under its own header, the diff of each drawn as
 * it comes into view, comments on lines collected and sent to the agent together. Beside a conversation it
 * is a panel, in the main area a page; the page adds the commit row.
 */
import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { flushSync } from "react-dom";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { presentError } from "../../lib/error-presentation";
import type { GitActionResult } from "../../types";
import type { DiffScope } from "./git-endpoint";
import { ChangesBlank, ChangesNotices, RevertDialog } from "./ChangesNotices";
import { changesCopy } from "./changes-copy";
import { ChangesToolbar } from "./ChangesToolbar";
import type { ChangedFile } from "./changes-loader";
import { anchorOf, type Comment } from "./comments";
import { CommitRow } from "./CommitRow";
import type { Pick } from "./DiffPiece";
import { FileList } from "./FileList";
import { FileSection, type SectionActions } from "./FileSection";
import { isDeleted, rowAtLine, rowsOf } from "./file-view";
import { ReviewBar } from "./ReviewBar";
import { closeDraft, editComment, fingerprint, openDraft, removeComment, saveDraft, updateReview, useThreadReview, type ThreadReview } from "./review-store";
import { useChanges, type CheckoutSource } from "./useChanges";
import { useDiffView } from "./useDiffView";
import { useReviewSend, type SendInstruction } from "./useReviewSend";
import { useViewPreference } from "./view-preference";
import "./changes.css";

export type ChangesPanelProps = {
  /** The checkout that is read; kept by its owner, since another object is another checkout. */
  source: CheckoutSource;
  /** An agent is working in it: the changes are read again as it writes, and nothing can be sent. */
  running: boolean;
  /** Something else keeps the thread from taking an instruction. */
  busy?: boolean;
  /** Nothing is staged, reverted or committed here: the checkout is another thread's. */
  readOnly?: boolean;
  labels: AppCopy;
  variant: "panel" | "page";
  /** Opens a file at a line; a new `nonce` asks again for the same place. */
  reveal?: { path: string; line?: number; nonce: number };
  /** Another value reads the changes again: something outside the view changed the checkout. */
  refreshKey?: number;
  sendBlocked?: string;
  /** Sends the comments to the thread's agent; without it lines take no comments. */
  onSendInstruction?: SendInstruction;
  onOpenInIde?: (path: string, line?: number) => void;
  /** After an action here changed the checkout, or a refresh was asked for. */
  onChanged?: () => void;
  onClose?: () => void;
  onMaximize?: () => void;
};

const NO_COMMENTS: readonly Comment[] = [];

/** Another checkout is another panel: nothing of the one before is shown for a moment. */
export function ChangesPanel(props: ChangesPanelProps) {
  return <Panel key={props.source.key} {...props} />;
}

function Panel({ source, running, busy = false, readOnly = false, labels, variant, reveal, refreshKey = 0, sendBlocked, onSendInstruction, onOpenInIde, onChanged, onClose, onMaximize }: ChangesPanelProps) {
  const copy = changesCopy(labels);
  const [chosen, setChosen] = useState<DiffScope>();
  const scope = chosen ?? "worktree";
  const { changes, refresh, want, retry, seen } = useChanges(source, scope, running);
  const { files, counts, fresh, phase } = changes;
  const [view, setView] = useViewPreference();
  const review = useThreadReview(source.key);
  const update = useCallback((change: (held: ThreadReview) => ThreadReview) => updateReview(source.key, change), [source.key]);

  const root = useRef<HTMLElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const { width, current, goTo, holdHead, isStuck, splitFits, mode, bothNumbers, wrapAt } = useDiffView({ root, scroller, content, wrap: view.wrap, mode: view.mode });
  const [folded, setFolded] = useState<ReadonlyMap<string, boolean>>(() => new Map());
  const [still, setStill] = useState(false);
  const [picked, setPicked] = useState<{ path: string; pick: Pick; file?: ChangedFile; layout: string }>();
  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState("");
  const [reverting, setReverting] = useState<string>();
  const { placed, sending, notice, clearNotice, send } = useReviewSend({ reviewKey: source.key, review, files, listed: phase === "ready", copy, onSendInstruction });

  // A pick names rows; another version of the file, or another layout of it, has others.
  const layout = `${scope} ${mode} ${view.ignoreBlanks}`;
  const fileAt = (path: string) => files.find((file) => file.path === path);
  const pick = picked && picked.layout === layout && picked.file === fileAt(picked.path) ? picked : undefined;
  const setPick = (next: { path: string; pick: Pick } | undefined) => setPicked(next && { ...next, file: fileAt(next.path), layout });

  // Everything staged: the empty working tree is not what someone came to see.
  if (chosen === undefined && phase === "ready" && counts.worktree === 0 && counts.staged > 0) setChosen("staged");

  const viewed = useMemo(() => new Set(files.filter((file) => {
    const print = review.viewed.get(`${scope} ${file.path}`);
    return print !== undefined && file.state !== "pending" && print === fingerprint(file.text);
  }).map((file) => file.path)), [files, review.viewed, scope]);
  // Until someone says otherwise a file is open, unless it is gone or was read already.
  const isOpen = (file: ChangedFile) => folded.get(file.path) ?? !(isDeleted(file) || viewed.has(file.path));
  const allFolded = files.length > 0 && files.every((file) => !isOpen(file));

  const comments = useMemo(() => {
    const byPath = new Map<string, Comment[]>();
    for (const comment of review.comments) byPath.set(comment.anchor.path, [...(byPath.get(comment.anchor.path) ?? []), comment]);
    return byPath;
  }, [review.comments]);

  async function act(run: () => Promise<GitActionResult>) {
    setActionBusy(true);
    setActionError("");
    let applied = false;
    try {
      await run();
      applied = true;
    } catch (error) {
      setActionError(presentError(labels, String(error)));
    }
    setActionBusy(false);
    onChanged?.();
    await refresh();
    return applied;
  }

  /** Without `open` the file goes back to what it is by itself: folded once it was read. */
  function setOpen(path: string, open: boolean | undefined, stay: boolean) {
    flushSync(() => {
      setStill(stay);
      setFolded((held) => {
        const next = new Map(held);
        if (open === undefined) next.delete(path);
        else next.set(path, open);
        return next;
      });
    });
    if (stay) holdHead(path);
  }

  // One object for as long as the panel lives, so a section is drawn again only when its own file or
  // choices change.
  const latest = useRef<SectionActions>();
  latest.current = {
    readFile: source.readFile,
    onOpenInIde,
    onStage: (path) => void act(() => source.git.stage(path)),
    onUnstage: (path) => void act(() => source.git.unstage(path)),
    onRevert: setReverting,
    onToggle: (path) => {
      const file = fileAt(path);
      if (file) setOpen(path, !isOpen(file), isStuck(path));
    },
    onViewed: (path, on) => {
      const file = fileAt(path);
      if (!file) return;
      update((held) => {
        const next = new Map(held.viewed);
        if (on) next.set(`${scope} ${path}`, fingerprint(file.text));
        else next.delete(`${scope} ${path}`);
        return { ...held, viewed: next };
      });
      setOpen(path, undefined, isStuck(path));
    },
    onNear: want,
    onRetry: retry,
    onPick: (path, next) => setPick({ path, pick: next }),
    onComment: (anchor) => update(openDraft(anchor)),
    onDraftText: (text) => update((held) => (held.draft ? { ...held, draft: { ...held.draft, text } } : held)),
    onDraftSave: () => { update(saveDraft); endDraft(); },
    onDraftCancel: () => { update(closeDraft); endDraft(); },
    onCommentEdit: (id) => update(editComment(id)),
    onCommentRemove: (id) => update(removeComment(id)),
  };
  function endDraft() {
    setPick(undefined);
    scroller.current?.focus({ preventScroll: true });
  }
  const canOpenInIde = Boolean(onOpenInIde);
  const canComment = Boolean(onSendInstruction);
  const actions = useMemo<SectionActions>(() => ({
    readFile: (path) => latest.current!.readFile(path),
    onOpenInIde: canOpenInIde ? (path, line) => latest.current!.onOpenInIde?.(path, line) : undefined,
    ...(!readOnly && {
      onStage: (path: string) => latest.current!.onStage?.(path),
      onUnstage: (path: string) => latest.current!.onUnstage?.(path),
      onRevert: (path: string) => latest.current!.onRevert?.(path),
    }),
    onToggle: (path) => latest.current!.onToggle(path),
    onViewed: (path, on) => latest.current!.onViewed(path, on),
    onNear: (path) => latest.current!.onNear(path),
    onRetry: (path) => latest.current!.onRetry(path),
    onPick: (path, next) => latest.current!.onPick(path, next),
    onComment: canComment ? (anchor) => latest.current!.onComment?.(anchor) : undefined,
    onDraftText: (text) => latest.current!.onDraftText(text),
    onDraftSave: () => latest.current!.onDraftSave(),
    onDraftCancel: () => latest.current!.onDraftCancel(),
    onCommentEdit: (id) => latest.current!.onCommentEdit(id),
    onCommentRemove: (id) => latest.current!.onCommentRemove(id),
  }), [canOpenInIde, canComment, readOnly]);

  /** Opens a file if it is folded, then goes to it or to one of its rows. */
  const visit = (path: string, row?: number) => {
    const file = fileAt(path);
    if (!file) return;
    if (row !== undefined && !isOpen(file)) setOpen(path, true, true);
    goTo(path, row);
  };

  /** The next or previous run of changed lines, from the one picked last or from the file being read. */
  function stepChange(by: 1 | -1) {
    let at = files.findIndex((file) => file.path === (pick?.path ?? current));
    if (at < 0) at = 0;
    for (let first = true; at >= 0 && at < files.length; at += by, first = false) {
      const file = files[at];
      if (file.state !== "text") continue;
      const runs = rowsOf(file, scope, mode, view.ignoreBlanks).changes;
      const from = first && pick ? Math.min(pick.pick.from, pick.pick.to) : by > 0 ? -1 : Infinity;
      const run = by > 0 ? runs.find(([start]) => start > from) : runs.findLast(([start]) => start < from);
      if (!run) continue;
      setPick({ path: file.path, pick: { from: run[0], to: run[1] } });
      visit(file.path, run[0]);
      return;
    }
  }

  function stepFile(by: 1 | -1) {
    const at = files.findIndex((file) => file.path === current);
    const next = files[Math.max(0, Math.min(files.length - 1, at + by))];
    if (!next) return;
    setPick(undefined);
    goTo(next.path);
  }

  function onKeyDown(event: KeyboardEvent) {
    const target = event.target as Element;
    if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || target.closest("textarea, input:not([type=checkbox]), [role=menu], [role=dialog]")) return;
    const command = event.metaKey || event.ctrlKey;
    if (command && event.key === "Enter") {
      if (blocked || !canComment) return;
      void send();
    } else if (command) return;
    else if (event.key === "]") stepChange(1);
    else if (event.key === "[") stepChange(-1);
    else if (event.key === "j") stepFile(1);
    else if (event.key === "k") stepFile(-1);
    else if (event.key === "c" && pick && canComment) {
      const file = fileAt(pick.path);
      const { from, to, side } = pick.pick;
      const anchor = file && anchorOf(file.path, rowsOf(file, scope, mode, view.ignoreBlanks).rows, from, to, side);
      if (anchor) update(openDraft(anchor));
    } else if (event.key === "Escape" && (pick || review.draft)) {
      update(closeDraft);
      setPick(undefined);
    } else return;
    event.preventDefault();
    event.stopPropagation();
  }

  // A change of the file someone is looking at has been seen after a moment.
  useEffect(() => {
    if (!fresh.has(current)) return;
    const timer = window.setTimeout(() => seen(current), 2_000);
    return () => window.clearTimeout(timer);
  }, [current, fresh, seen]);

  const asked = useRef(refreshKey);
  useEffect(() => {
    if (asked.current === refreshKey) return;
    asked.current = refreshKey;
    void refresh();
  }, [refreshKey, refresh]);

  // A place asked for from outside waits until its file has been read.
  const shownNonce = useRef<number>();
  const revealed = reveal && fileAt(reveal.path);
  useEffect(() => {
    if (!reveal || shownNonce.current === reveal.nonce || !revealed || revealed.state === "pending") return;
    shownNonce.current = reveal.nonce;
    if (reveal.line === undefined || revealed.state !== "text") return visit(reveal.path);
    const row = rowAtLine(rowsOf(revealed, scope, mode, view.ignoreBlanks), reveal.line);
    visit(reveal.path, row);
    setPick({ path: reveal.path, pick: { from: row, to: row } });
  });

  const blocked = running || busy ? copy.sendWait : sendBlocked ?? "";
  const listOpen = variant === "page" ? view.listOnPage : view.listInPanel;
  const listOver = width < 640;
  const toggleList = () => setView(variant === "page" ? { listOnPage: !listOpen } : { listInPanel: !listOpen });
  const again = () => {
    onChanged?.();
    void refresh();
  };

  return (
    <section ref={root} className={`changes is-${variant}`} aria-label={copy.title} onKeyDown={onKeyDown}>
      <ChangesToolbar
        changes={changes} scope={scope} running={running && variant === "panel"} viewed={viewed.size} view={view} splitFits={splitFits}
        room={width < 560 ? "narrow" : width < 820 ? "medium" : "wide"} listOpen={listOpen} allFolded={allFolded}
        labels={labels} copy={copy}
        onScope={setChosen} onView={setView} onList={toggleList} onRefresh={again} onStep={stepChange} onMaximize={onMaximize} onClose={onClose}
        onFoldAll={() => {
          setStill(true);
          setFolded(new Map(files.map((file) => [file.path, allFolded])));
        }}
      />
      <ChangesNotices changes={changes} actionError={actionError} labels={labels} copy={copy} onDismiss={() => setActionError("")} onRetry={again} />
      <div className={`changes-main${listOver ? " is-over" : ""}`}>
        {listOpen && files.length > 0 && (
          <FileList
            files={files} scope={scope} current={current} viewed={viewed} fresh={fresh} copy={copy}
            onSelect={(path) => { setPick(undefined); goTo(path); }}
          />
        )}
        <div
          ref={scroller} className={`changes-scroll${bothNumbers ? " has-both-numbers" : ""}`} data-diff-scroller="" tabIndex={0} role="region" aria-label={copy.title}
          onClick={listOpen && listOver ? toggleList : undefined}
        >
          <div ref={content}>
            {files.map((file) => (
              <FileSection
                key={file.path} file={file} scope={scope} open={isOpen(file)} still={still} viewed={viewed.has(file.path)} fresh={fresh.has(file.path)} busy={actionBusy}
                mode={mode} ignoreBlanks={view.ignoreBlanks} wrapAt={wrapAt} pick={pick?.path === file.path ? pick.pick : undefined}
                comments={comments.get(file.path) ?? NO_COMMENTS} draft={review.draft?.anchor.path === file.path ? review.draft : undefined}
                labels={labels} copy={copy} actions={actions}
              />
            ))}
          </div>
          {files.length === 0 && <ChangesBlank changes={changes} staged={scope === "staged"} labels={labels} copy={copy} onRetry={again} />}
        </div>
      </div>
      {canComment && (review.comments.length > 0 || review.note || (variant === "page" && files.length > 0)) && (
        <ReviewBar
          comments={placed} note={review.note} blocked={blocked} sending={sending} notice={notice} labels={labels} copy={copy}
          onNote={(note) => { clearNotice(); update((held) => ({ ...held, note })); }}
          onSend={() => { if (!blocked) void send(); }}
          onRemove={actions.onCommentRemove}
          onShow={(comment) => {
            const file = fileAt(comment.anchor.path);
            const place = placed.find((item) => item.comment.id === comment.id)?.place;
            if (!file) return;
            const line = place?.state === "here" ? place.end : undefined;
            visit(file.path, line !== undefined && comment.anchor.side === "new" ? rowAtLine(rowsOf(file, scope, mode, view.ignoreBlanks), line) : undefined);
          }}
        />
      )}
      {variant === "page" && (
        <CommitRow visible={!readOnly && counts.worktree + counts.staged > 0} busy={actionBusy} labels={labels} onCommit={(message) => act(() => source.git.commit(message))} onPush={() => void act(() => source.git.push())} />
      )}
      <RevertDialog path={reverting} file={files.find((file) => file.path === reverting)} labels={labels} onClose={() => setReverting(undefined)} onRevert={(path) => void act(() => source.git.revert(path))} />
    </section>
  );
}
