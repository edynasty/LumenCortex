/*
 * The project's own checkout in Source Control: its changes, and the graph of the worktrees that forked
 * from it with the commits still waiting to be applied.
 */
import { useMemo, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { ChangesPanel } from "../changes/ChangesPanel";
import { projectChangesSource } from "../changes/useChanges";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { ScmBranchGraph, type ScmGraphWorktree } from "./ScmBranchGraph";
import { folderName } from "./ScmCheckouts";
import { ScmHead } from "./ScmHead";

type Props = {
  workspace: string;
  worktrees: ScmGraphWorktree[];
  baseBranch: string;
  baseHead?: string;
  /** An agent is working in this checkout. */
  running: boolean;
  labels: AppCopy;
  onSelectCheckout: (sessionId: string) => void;
  /** After an action here changed the checkout. */
  onChanged: () => void;
  onOpenInIde?: (path: string, line?: number) => void;
};

export function ScmCheckoutView({ workspace, worktrees, baseBranch, baseHead, running, labels, onSelectCheckout, onChanged, onOpenInIde }: Props) {
  const [tab, setTab] = useState<"changes" | "graph">("changes");
  const source = useMemo(() => projectChangesSource(workspace), [workspace]);
  return (
    <>
      <ScmHead icon="local" name={baseBranch || folderName(workspace)} detail={<span className="mono" title={workspace}>{workspace}</span>}>
        <SegmentedControl<"changes" | "graph">
          size="sm"
          ariaLabel={labels.scmCheckout}
          value={tab}
          onChange={setTab}
          options={[
            { value: "changes", label: labels.scmTabChanges },
            { value: "graph", label: labels.scmGraph },
          ]}
        />
      </ScmHead>
      {tab === "changes" ? (
        <ChangesPanel variant="page" source={source} running={running} labels={labels} onChanged={onChanged} onOpenInIde={onOpenInIde} />
      ) : (
        <div className="scm-scroll">
          <p className="scm-hint">{worktrees.length === 0 ? labels.scmNoWorktrees : labels.scmGraphHint}</p>
          {worktrees.length > 0 && (
            <ScmBranchGraph baseBranch={baseBranch} baseHead={baseHead} worktrees={worktrees} labels={labels} onSelectCheckout={onSelectCheckout} />
          )}
        </div>
      )}
    </>
  );
}
