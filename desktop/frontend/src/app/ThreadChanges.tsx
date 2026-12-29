import { useMemo } from "react";
import { ChangesPanel } from "../components/changes/ChangesPanel";
import { sessionChangesSource } from "../components/changes/useChanges";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { Session } from "../types";
import type { Conversation } from "./hooks/useConversation";
import { needsHarnessStart } from "./hooks/useHarness";
import type { Auxiliary } from "./inspector-specs";

type Props = {
  session: Session;
  /** The conversation it stands beside: what is written on lines goes to its agent. */
  conversation: Conversation;
  reveal: Auxiliary["reveal"];
  labels: AppCopy;
  onOpenInIde: (path: string, line?: number) => void;
  /** The thread's Changes view, with the whole pane for it. */
  onMaximize: () => void;
  onClose: () => void;
};

/** What the thread in front changed, in the column beside its conversation. */
export function ThreadChanges({ session, conversation, reveal, labels, onOpenInIde, onMaximize, onClose }: Props) {
  const source = useMemo(() => sessionChangesSource(session.id), [session.id]);
  return (
    <ChangesPanel
      variant="panel"
      source={source}
      running={conversation.running}
      busy={conversation.busy || needsHarnessStart(session)}
      reveal={reveal?.sessionId === session.id ? reveal : undefined}
      labels={labels}
      sendBlocked={conversation.harnessBlocked}
      onSendInstruction={conversation.sendReviewInstruction}
      onOpenInIde={onOpenInIde}
      onMaximize={onMaximize}
      onClose={onClose}
    />
  );
}
