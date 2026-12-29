import { memo, useEffect, useMemo, useReducer, useRef, useState, type ReactNode } from "react";
import { languageFromPath } from "../../lib/code-language";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { DiffScope } from "./git-endpoint";
import { Button } from "../primitives/Button";
import { Fold } from "../primitives/Fold";
import type { ChangesCopy } from "./changes-copy";
import type { ChangedFile, ChangesSource } from "./changes-loader";
import { CommentBox, CommentCard } from "./CommentCard";
import { anchorOf, placeOf, rowOf, type Anchor, type Comment } from "./comments";
import { DiffLines } from "./DiffLines";
import type { Pick } from "./DiffPiece";
import { FileHead, type FileActions } from "./FileHead";
import { canUnfold, hunksOf, isDeleted, rowsOf, unfold, unfoldedOf } from "./file-view";
import { useNear } from "./near";
import type { Draft } from "./review-store";
import { ROW_HEIGHT, type DiffMode, type GapRow, type UnfoldPart } from "./rows";
import { useLinePick } from "./useLinePick";

export type SectionActions = FileActions & {
  onToggle: (path: string) => void;
  onViewed: (path: string, viewed: boolean) => void;
  onNear: (path: string) => void;
  onRetry: (path: string) => void;
  readFile: ChangesSource["readFile"];
  onPick: (path: string, pick: Pick) => void;
  /** Absent where lines take no comments. */
  onComment?: (anchor: Anchor) => void;
  onDraftText: (text: string) => void;
  onDraftSave: () => void;
  onDraftCancel: () => void;
  onCommentEdit: (id: string) => void;
  onCommentRemove: (id: string) => void;
};

type Props = {
  file: ChangedFile;
  scope: DiffScope;
  open: boolean;
  /** The fold lands at once: its header is stuck to the top, or many files fold together. */
  still: boolean;
  viewed: boolean;
  fresh: boolean;
  busy: boolean;
  mode: DiffMode;
  ignoreBlanks: boolean;
  /** Columns of code that fit a row; undefined while lines are not wrapped. */
  wrapAt?: number;
  pick?: Pick;
  comments: readonly Comment[];
  draft?: Draft;
  labels: AppCopy;
  copy: ChangesCopy;
  actions: SectionActions;
};

function Note({ children, body, action }: { children: ReactNode; body?: string; action?: ReactNode }) {
  return (
    <div className="diff-note">
      <p>{children}</p>
      {body && <p className="diff-note-body">{body}</p>}
      {action}
    </div>
  );
}

/** Rows a file will take, from its text alone. */
function roughHeight(file: ChangedFile): number {
  if (file.state !== "text") return file.state === "pending" ? 7 * ROW_HEIGHT : 72;
  let lines = 0;
  for (let at = file.text.indexOf("\n"); at >= 0; at = file.text.indexOf("\n", at + 1)) lines++;
  return Math.max(1, file.untracked ? lines : lines - 4) * ROW_HEIGHT;
}

export const FileSection = memo(function FileSection(props: Props) {
  const { file, scope, open, still, viewed, fresh, busy, labels, copy, actions } = props;
  const box = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const [drawn, setDrawn] = useState<{ file: ChangedFile; height: number }>();
  const near = useNear(box, () => { if (body.current) setDrawn({ file, height: body.current.offsetHeight }); });
  const rough = useMemo(() => roughHeight(file), [file]);
  const wanted = near && open && file.state === "pending";
  useEffect(() => { if (wanted) actions.onNear(file.path); }, [wanted, actions, file.path]);

  return (
    <section ref={box} className="diff-file" data-path={file.path} aria-label={file.path}>
      <FileHead
        file={file} scope={scope} open={open} viewed={viewed} fresh={fresh} busy={busy} labels={labels} copy={copy} actions={actions}
        onToggle={() => actions.onToggle(file.path)}
        onViewed={(next) => actions.onViewed(file.path, next)}
      />
      <Fold open={open} className={still ? "is-still" : ""}>
        {near
          ? <div ref={body}><FileBody {...props} /></div>
          : <div style={{ height: drawn?.file === file ? drawn.height : rough }} />}
      </Fold>
    </section>
  );
});

function FileBody(props: Props) {
  const { file, scope, mode, ignoreBlanks, labels, copy, actions } = props;
  if (file.state === "pending") {
    return <div className="diff-skeleton" aria-hidden="true">{[58, 74, 41, 66, 52, 30].map((width) => <span key={width} style={{ width: `${width}%` }} />)}</div>;
  }
  if (file.state === "binary") return <Note>{copy.binary}</Note>;
  if (file.state === "large") {
    return (
      <Note
        body={actions.onOpenInIde && !isDeleted(file) ? copy.largeBody : undefined}
        action={actions.onOpenInIde && !isDeleted(file) && <Button size="sm" onClick={() => actions.onOpenInIde?.(file.path)}>{labels.reviewOpenInIde}</Button>}
      >
        {copy.large}
      </Note>
    );
  }
  if (file.state === "failed") {
    return (
      <Note
        body={file.error?.includes("PERMISSION_DENIED") ? copy.refused : file.error}
        action={<Button size="sm" onClick={() => actions.onRetry(file.path)}>{copy.retry}</Button>}
      >
        {copy.failed}
      </Note>
    );
  }
  if (file.state === "empty") return <Note>{copy.noText}</Note>;
  if (hunksOf(file).length === 0) {
    if (file.oldPath) return <Note>{copy.renamed}</Note>;
    if (file.mode) return <Note>{copy.modeOnly(file.mode.from, file.mode.to)}</Note>;
    return <Note>{isDeleted(file) ? copy.wasDeleted : copy.emptyFile}</Note>;
  }
  const rows = rowsOf(file, scope, mode, ignoreBlanks);
  if (rows.changes.length === 0) return <Note>{copy.onlyBlanks}</Note>;
  return <FileLines {...props} />;
}

function FileLines({ file, scope, mode, ignoreBlanks, wrapAt, pick, comments, draft, labels, copy, actions }: Props) {
  const [, rebuild] = useReducer((n: number) => n + 1, 0);
  const [refusal, setRefusal] = useState("");
  const rows = rowsOf(file, scope, mode, ignoreBlanks);
  const shown = unfoldedOf(file);

  // Each comment under the row it is about; one whose lines are not shown stands at the top of the file.
  const { under, loose } = useMemo(() => {
    const byRow = new Map<number, ReactNode[]>();
    const top: ReactNode[] = [];
    const put = (anchor: Anchor, node: (place: ReturnType<typeof placeOf>) => ReactNode) => {
      const place = placeOf(anchor, hunksOf(file), shown);
      const row = place.state === "here" ? rowOf(rows.rows, anchor.side, place.end) : -1;
      if (row < 0) top.push(node(place));
      else byRow.set(row, [...(byRow.get(row) ?? []), node(place)]);
    };
    for (const comment of comments) {
      if (comment.id === draft?.id) continue;
      put(comment.anchor, (place) => <CommentCard key={comment.id} comment={comment} place={place} copy={copy} onEdit={actions.onCommentEdit} onRemove={actions.onCommentRemove} />);
    }
    if (draft) {
      put(draft.anchor, () => (
        <CommentBox
          key="draft" anchor={draft.anchor} text={draft.text} editing={Boolean(draft.id)} labels={labels} copy={copy}
          onText={actions.onDraftText} onSave={actions.onDraftSave} onCancel={actions.onDraftCancel}
        />
      ));
    }
    return { under: byRow, loose: top };
  }, [file, shown, rows, comments, draft, labels, copy, actions]);

  const press = useLinePick({
    last: pick,
    onPick: (next) => actions.onPick(file.path, next),
    onDone: ({ from, to, side }) => {
      const anchor = anchorOf(file.path, rows.rows, from, to, side);
      if (anchor) actions.onComment?.(anchor);
    },
  });

  const onUnfold = useMemo(() => canUnfold(file, scope) ? async (gap: GapRow, part: UnfoldPart) => {
    const refused = await unfold(file, gap, part, actions.readFile);
    setRefusal(refused === "stale" ? copy.unfoldStale : refused === "unreadable" ? copy.unfoldFailed : "");
    rebuild();
  } : undefined, [file, scope, actions, copy]);

  return (
    <>
      {refusal && <p className="diff-refusal" role="status">{refusal}</p>}
      {loose.length > 0 && <div className="diff-under">{loose}</div>}
      <DiffLines rows={rows} mode={mode} wrapAt={wrapAt} language={languageFromPath(file.path)} copy={copy} pick={pick} under={under} onUnfold={onUnfold} onPointerDown={actions.onComment && press} />
    </>
  );
}
