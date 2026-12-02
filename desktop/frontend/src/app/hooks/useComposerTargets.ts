import { useRef } from "react";
import { openModelPicker } from "../../components/composer/Composer";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { workbench } from "../../workbench/store/store";
import type { AppNotice } from "../NoticeToast";
import { QUOTE_MAX, quoteFocusedEditor, type AddQuoteResult, type EditorSelectionQuote } from "./useEditorSelectionQuotes";

type Input = {
  workspace: string;
  labels: AppCopy;
  addPanelQuote: (quote: EditorSelectionQuote) => AddQuoteResult;
  onNotice: (notice: AppNotice) => void;
};

/**
 * The window's two composers and the commands that reach the one in front: the conversation's in
 * Agents, the Agent panel's in the IDE (whose command showed the panel first). ⌘L, ⌘/ and ⌘⇧M come
 * through the keymap here, so a composer kept mounted behind the other workspace never answers (CP-F06).
 */
export function useComposerTargets({ workspace, labels, addPanelQuote, onNotice }: Input) {
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const panelComposerRef = useRef<HTMLTextAreaElement | null>(null);
  const ideInFront = () => workbench.getState().mode === "ide";

  // The panel's composer takes the keyboard once the panel is on screen (docked, or a drawer in a narrow
  // window); it mounts with the panel, hence the next tick.
  const focusPanelComposer = () => window.setTimeout(() => panelComposerRef.current?.focus(), 0);
  const focusComposerSoon = () => window.setTimeout(() => composerRef.current?.focus(), 0);
  const focusAgentsComposer = (): boolean => {
    if (!composerRef.current) return false;
    composerRef.current.focus();
    return true;
  };

  function focusComposer(): boolean {
    if (!ideInFront()) return focusAgentsComposer();
    focusPanelComposer();
    return true;
  }

  function pickModel(): boolean {
    if (!ideInFront()) return openModelPicker(composerRef.current);
    window.setTimeout(() => openModelPicker(panelComposerRef.current), 0);
    return true;
  }

  function askAgent(): boolean {
    const shell = workbench.getState();
    if (shell.mode !== "ide") return focusAgentsComposer();
    // ⌘L with code selected quotes it into the Agent panel's composer (DT-D12); else it only focuses.
    const quote = quoteFocusedEditor(shell.ide, workspace, labels);
    if (quote && addPanelQuote(quote) === "full") onNotice({ text: labels.quoteLimit(QUOTE_MAX) });
    focusPanelComposer();
    return true;
  }

  return { composerRef, panelComposerRef, focusComposerSoon, focusPanelComposer, focusComposer, pickModel, askAgent };
}
