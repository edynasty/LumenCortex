import { ReviewWorkspace } from "../components/review/ReviewWorkspace";
import { isExternal, needsHarnessStart } from "./hooks/useHarness";
import type { ReviewInstructionOutcome } from "./hooks/useAgentActions";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { Session, SessionRuntimeView } from "../types";

type Props = {
  session: Session;
  runtime: SessionRuntimeView;
  busy: boolean;
  running: boolean;
  labels: AppCopy;
  sendBlocked?: string;
  onSendInstruction: (path: string, instruction: string) => Promise<ReviewInstructionOutcome>;
  onOpenInIde?: (path: string, line?: number) => void;
};

export function WorkspaceReviewRoute({
  session,
  runtime,
  busy,
  running,
  labels,
  sendBlocked,
  onSendInstruction,
  onOpenInIde,
}: Props) {
  return (
    <ReviewWorkspace
      sessionId={session.id}
      external={isExternal(session)}
      sessionStatus={session.status}
      runtime={runtime}
      agentBusy={busy || needsHarnessStart(session)}
      agentRunning={running}
      sendBlocked={sendBlocked}
      onSendInstruction={onSendInstruction}
      onOpenInIde={onOpenInIde}
      labels={labels}
    />
  );
}
