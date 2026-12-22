/*
 * Run and Debug as the window provides it (WorkspaceView → useWorkspaceDebug → useIdeDebug), for
 * component tests: the IDE in front, the given checkout and the Agent panel's conversation, with the
 * window's one Stop dialog (the editor area holds it in the app).
 */
import { vi } from "vitest";
import { DebugStopDialog } from "../components/ide/debug/DebugToolbar";
import { DebugView, type DebugLinks } from "../components/ide/debug/DebugView";
import { useIdeDebug } from "../components/ide/debug/useIdeDebug";
import { copy } from "../lib/i18n/app-copy";
import type { Session } from "../types";
import { PROJECT_CHECKOUT, type Checkout } from "../workbench/store/types";

export function debugLinks(overrides: Partial<DebugLinks> = {}): DebugLinks {
  return { onOpenConversation: vi.fn(), onOpenSettings: vi.fn(), onReopenProject: vi.fn(), onCreateConversation: vi.fn(async () => "new"), onOpenTimeline: vi.fn(), ...overrides };
}

const NO_RUNS: ReadonlySet<string> = new Set();

export type DebugHarnessProps = {
  workspace: string;
  sessions: Session[];
  chatActive?: string;
  checkout?: Checkout;
  links?: DebugLinks;
  /** Runs in progress, for the Agents part; none by default. */
  activeRunIds?: ReadonlySet<string>;
  onOpenFile?: (path: string, line: number) => void;
};

export function DebugHarness(props: DebugHarnessProps) {
  const labels = copy.en;
  const debug = useIdeDebug({
    workspace: props.workspace,
    checkout: props.checkout ?? PROJECT_CHECKOUT,
    chatActive: props.chatActive ?? "s1",
    sessions: props.sessions,
    inFront: true,
    labels,
    onShowFrame: () => {},
    onShowView: () => {},
    onError: () => {},
  });
  return (
    <>
      <DebugView debug={debug} links={props.links ?? debugLinks()} labels={labels} focusRequest={0} agentRuns={{ activeRunIds: props.activeRunIds ?? NO_RUNS, sessions: props.sessions }} onOpenFile={props.onOpenFile ?? (() => {})} />
      <DebugStopDialog debug={debug} labels={labels} />
    </>
  );
}
