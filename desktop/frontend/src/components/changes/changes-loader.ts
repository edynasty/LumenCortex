/*
 * The files a checkout changed and each one's diff, read from Core and kept up to date. Core answers one
 * patch for a whole scope unless it holds a file it will not put into text (binary, a symlink) or is too
 * large; then the files are asked for one by one, those in view first. A read again replaces only what
 * differs: an unchanged file stays the same object, so its section is not drawn again.
 */
import type { FileRead, GitFileStatus } from "../../types";
import type { DiffScope, GitEndpoint } from "../review/useReviewState";
import { splitPatch, type PatchFile } from "./patch";

export type ChangesSource = {
  /** Tells one checkout from another. */
  key: string;
  git: Pick<GitEndpoint, "status" | "diff">;
  readFile: (path: string) => Promise<FileRead>;
};

export type ChangedFile = {
  path: string;
  /** Git's two status columns. */
  index: string;
  worktree: string;
  oldPath?: string;
  mode?: { from: string; to: string };
  /** `empty`: Git reports the file and shows no difference in its text. */
  state: "pending" | "text" | "empty" | "binary" | "large" | "failed";
  /** The patch, or for a file Git does not track yet (`untracked`) its text. */
  text: string;
  untracked: boolean;
  added: number;
  removed: number;
  error?: string;
};

export type Changes = {
  phase: "loading" | "ready" | "failed";
  files: readonly ChangedFile[];
  /** How many files each scope holds. */
  counts: Record<DiffScope, number>;
  /** Core could not list every change. */
  incomplete: boolean;
  refreshing: boolean;
  /** The last read of the file list failed; the files are those of the one before. */
  error: string;
  /** Files that changed while the view was open and have not been looked at since. */
  fresh: ReadonlySet<string>;
};

export const LOADING: Changes = {
  phase: "loading", files: [], counts: { worktree: 0, staged: 0 }, incomplete: false, refreshing: true, error: "", fresh: new Set(),
};

const PARALLEL = 4;
const MIN_PAUSE = 700;

const isUntracked = (file: Pick<GitFileStatus, "index" | "worktree">) => file.index === "?" && file.worktree === "?";

export function inScope(file: GitFileStatus, scope: DiffScope): boolean {
  if (scope === "worktree") return file.worktree !== " ";
  return file.index !== " " && file.index !== "?";
}

/** Directory by directory, its files before its folders: the order of the file list. */
export function byTree(a: { path: string }, b: { path: string }): number {
  const left = a.path.split("/");
  const right = b.path.split("/");
  for (let i = 0; ; i++) {
    const leftIsFile = i === left.length - 1;
    const rightIsFile = i === right.length - 1;
    if (leftIsFile !== rightIsFile) return leftIsFile ? -1 : 1;
    if (left[i] !== right[i]) return left[i] < right[i] ? -1 : 1;
    if (leftIsFile) return 0;
  }
}

type Settled = Partial<ChangedFile> & Pick<ChangedFile, "state">;

function fromPatch(patch: PatchFile): Settled {
  const { text, added, removed, oldPath, mode } = patch;
  return { state: patch.binary ? "binary" : "text", text, added, removed, oldPath, mode };
}

function countLines(text: string): number {
  if (text === "") return 0;
  let lines = text.endsWith("\n") ? 0 : 1;
  for (let at = text.indexOf("\n"); at >= 0; at = text.indexOf("\n", at + 1)) lines++;
  return lines;
}

export class ChangesLoader {
  private state: Changes;
  /** Counts the reads: an answer that belongs to an earlier one is dropped. */
  private read = 0;
  private waiting: string[] = [];
  private active = 0;
  private wanted = new Set<string>();
  private emitTimer?: ReturnType<typeof setTimeout>;
  private nudgeTimer?: ReturnType<typeof setTimeout>;
  private nudged = false;
  private began = 0;
  private lastTook = 0;

  constructor(private source: ChangesSource, private scope: DiffScope, private emit: (state: Changes) => void, held?: Changes) {
    this.state = held ? { ...held, fresh: new Set() } : LOADING;
  }

  dispose() {
    this.read = -1;
    this.waiting = [];
    clearTimeout(this.emitTimer);
    clearTimeout(this.nudgeTimer);
  }

  /** Reads the list and every diff again. */
  async refresh(): Promise<void> {
    if (this.read < 0) return;
    const read = ++this.read;
    clearTimeout(this.nudgeTimer);
    this.nudgeTimer = undefined;
    this.nudged = false;
    this.began = Date.now();
    this.waiting = [];
    this.set({ refreshing: true });
    const { git } = this.source;
    let listed: GitFileStatus[];
    try {
      const status = await git.status();
      if (read !== this.read) return;
      const counts = { worktree: 0, staged: 0 };
      for (const file of status.files) {
        if (inScope(file, "worktree")) counts.worktree++;
        if (inScope(file, "staged")) counts.staged++;
      }
      listed = status.files.filter((file) => inScope(file, this.scope)).sort(byTree);
      const before = new Map(this.state.files.map((file) => [file.path, file]));
      const files = listed.map((file): ChangedFile => {
        const held = before.get(file.path);
        if (held && held.index === file.index && held.worktree === file.worktree) return held;
        const untracked = isUntracked(file);
        return held && held.untracked === untracked
          ? { ...held, index: file.index, worktree: file.worktree }
          : { path: file.path, index: file.index, worktree: file.worktree, state: "pending", text: "", untracked, added: 0, removed: 0 };
      });
      const fresh = new Set(files.map((file) => file.path).filter((path) => this.state.phase === "ready" && (!before.has(path) || this.state.fresh.has(path))));
      this.set({ phase: "ready", files, counts, incomplete: Boolean(status.incomplete), error: "", fresh });
    } catch (error) {
      if (read === this.read) {
        this.set({ phase: this.state.phase === "loading" ? "failed" : this.state.phase, error: String(error) });
        this.finish(read);
      }
      return;
    }
    const tracked = listed.filter((file) => !isUntracked(file));
    const missing = new Set(listed.map((file) => file.path));
    if (tracked.length > 1) {
      const whole = await git.diff("", this.scope === "staged").catch(() => undefined);
      if (read !== this.read) return;
      if (whole && !whole.truncated) {
        for (const patch of splitPatch(whole.content)) {
          if (missing.delete(patch.path)) this.settle(patch.path, fromPatch(patch));
        }
      }
    }
    this.waiting = listed.map((file) => file.path).filter((path) => missing.has(path));
    this.flush();
    this.pump(read);
  }

  /** Something may have written the checkout: read soon, and never so often that reading is all it does. */
  nudge() {
    if (this.read < 0) return;
    this.nudged = true;
    if (this.nudgeTimer !== undefined || this.state.refreshing) return;
    this.nudgeTimer = setTimeout(() => void this.refresh(), Math.max(MIN_PAUSE, this.lastTook * 3));
  }

  /** A file came into view: it is asked for before the others. */
  want(path: string) {
    this.wanted.add(path);
  }

  /** Reads one file again after it failed. */
  retry(path: string) {
    if (this.read < 0) return;
    this.settle(path, { state: "pending" });
    this.waiting.push(path);
    this.want(path);
    this.flush();
    this.pump(this.read);
  }

  /** The person has seen this file's new change. */
  seen(path: string) {
    if (!this.state.fresh.has(path)) return;
    const fresh = new Set(this.state.fresh);
    fresh.delete(path);
    this.set({ fresh });
  }

  private pump(read: number) {
    while (this.active < PARALLEL && this.waiting.length > 0) {
      const first = this.waiting.findIndex((path) => this.wanted.has(path));
      const [path] = this.waiting.splice(Math.max(0, first), 1);
      const file = this.state.files.find((item) => item.path === path);
      if (!file) continue;
      this.active++;
      void this.load(file).catch((error: unknown): Settled => ({ state: "failed", error: String(error) })).then((settled) => {
        this.active--;
        if (read !== this.read) return this.pump(this.read);
        this.settle(path, settled);
        this.pump(read);
      });
    }
    if (this.active === 0) this.finish(read);
  }

  private async load(file: ChangedFile): Promise<Settled> {
    const { git, readFile } = this.source;
    if (file.untracked) {
      const answer = await readFile(file.path);
      if (answer.problem === "too_large") return { state: "large" };
      if (!answer.file) return { state: "failed" };
      if (answer.file.binary) return { state: "binary" };
      return { state: "text", text: answer.file.content, added: countLines(answer.file.content), removed: 0 };
    }
    try {
      const diff = await git.diff(file.path, this.scope === "staged");
      if (diff.truncated) return { state: "large" };
      const [patch] = splitPatch(diff.content);
      return patch ? fromPatch(patch) : { state: "empty", text: "", added: 0, removed: 0 };
    } catch (error) {
      // Core refuses a patch that holds a binary file; the file itself says whether that is why.
      const answer = file.worktree === "D" || file.index === "D" ? undefined : await readFile(file.path).catch(() => undefined);
      if (answer?.file?.binary) return { state: "binary" };
      throw error;
    }
  }

  private settle(path: string, settled: Settled) {
    const at = this.state.files.findIndex((file) => file.path === path);
    if (at < 0) return;
    const held = this.state.files[at];
    const next: ChangedFile = { ...held, error: undefined, oldPath: undefined, mode: undefined, ...settled };
    if (held.state === next.state && held.text === next.text && held.error === next.error) return;
    const files = this.state.files.slice();
    files[at] = next;
    const fresh = held.state === "pending" || next.state === "pending" ? this.state.fresh : new Set([...this.state.fresh, path]);
    this.state = { ...this.state, files, fresh };
    // A queue settles file by file; the view is told a few times a second.
    this.emitTimer ??= setTimeout(() => this.flush(), 40);
  }

  private finish(read: number) {
    if (read !== this.read) return;
    this.lastTook = Date.now() - this.began;
    this.set({ refreshing: false });
    if (this.nudged) this.nudge();
  }

  private set(patch: Partial<Changes>) {
    this.state = { ...this.state, ...patch };
    this.flush();
  }

  private flush() {
    clearTimeout(this.emitTimer);
    this.emitTimer = undefined;
    if (this.read >= 0) this.emit(this.state);
  }
}
