import { useEffect, useRef } from "react";
import { nativeMenuInstalled } from "../../lib/native-menu";
import { DEFAULT_KEYBINDINGS, type CommandId } from "../../workbench/commands/default-keybindings";
import { eventChord, resolveKeybinding, type KeyContext } from "../../workbench/commands/keymap";
import { ideCycleOrder } from "../../workbench/ide/ide-commands";
import { workbench } from "../../workbench/store/store";
import type { WorkbenchMode } from "../../workbench/store/types";

/**
 * Whether a modal layer is open. Closed layers stay in the DOM (a hidden Settings sheet, a Dialog or
 * Drawer playing its exit), so a dialog counts only when nothing around it is hidden, inert or closed.
 * Dialogs matching `ignore` do not count (the Settings sheet, for its own ⌘F).
 */
export function modalOpen(doc: Document = document, ignore?: string): boolean {
  return Array.from(doc.querySelectorAll('[role="dialog"][aria-modal="true"]')).some((dialog) => {
    if (ignore && dialog.matches(ignore)) return false;
    if (dialog.closest("[hidden]") || dialog.closest("[inert]")) return false;
    if (dialog.getAttribute("data-state") === "closed") return false;
    return dialog.closest(".modal-layer")?.getAttribute("data-state") !== "closed";
  });
}

/**
 * The facts the `when` clauses read, at key time. The IDE's code editor is not a text field here: it
 * keeps VS Code's own keys (⌘F, ⌘G, ⌘D…) because LC binds none of them, and ⌥⌘←/→ move between
 * editors from inside it as in VS Code (module-3-ide/DESIGN.md §2.5, C4).
 */
export function keyContext(hasProject: boolean, inspectorAvailable: boolean, doc: Document = document): KeyContext {
  const active = doc.activeElement;
  const inTerminal = active instanceof Element && active.closest(".xterm") !== null;
  const inCode = active instanceof Element && active.closest(".monaco-editor") !== null;
  const inInput = active instanceof Element
    && (active.matches("input, textarea, [contenteditable]") || active.closest("[contenteditable]") !== null);
  return {
    hasProject,
    inspectorAvailable,
    terminalFocus: inTerminal,
    inputFocus: inInput && !inTerminal && !inCode,
    // The IDE's code editor (a file or a diff) has the keyboard: F9's line is its cursor's.
    codeFocus: inCode,
  };
}

/** A Control+Tab cycle in progress: over the Agents tabs or the IDE's active editor group. */
type CycleState = { mode: WorkbenchMode; order: string[]; index: number } | null;

/**
 * The one keydown listener for app shortcuts. It runs in the capture phase so it sees ⌃` before xterm
 * does, and resolves the chord against the keymap table. Control+Tab cycles by recent use (the Agents
 * tabs, or in the IDE the active group's editors, as VS Code does): the cycle commits when Control is
 * released.
 */
export function useKeybindings(input: {
  context: () => KeyContext;
  run: (command: CommandId) => boolean;
}): void {
  const latest = useRef(input);
  latest.current = input;

  useEffect(() => {
    let cycle: CycleState = null;
    const show = (mode: WorkbenchMode, id: string, commit: boolean) => workbench.dispatch(mode === "ide"
      ? { type: "ideActivate", editorId: id, commit }
      : { type: "activate", tabId: id, commit });
    const commitCycle = () => {
      if (!cycle) return;
      const { mode, order, index } = cycle;
      cycle = null;
      show(mode, order[index], true);
    };
    const stepCycle = (command: "workbench.tab.nextRecent" | "workbench.tab.previousRecent") => {
      const state = workbench.getState();
      // A switch of workspace mid-cycle ends the old cycle where it stood.
      if (cycle && cycle.mode !== state.mode) commitCycle();
      const order = state.mode === "ide" ? ideCycleOrder(state.ide) : state.agents.mru;
      if (order.length < 2) return false;
      const step = command === "workbench.tab.nextRecent" ? 1 : -1;
      if (!cycle) cycle = { mode: state.mode, order: [...order], index: step === 1 ? 1 : order.length - 1 };
      else cycle.index = (cycle.index + step + cycle.order.length) % cycle.order.length;
      show(cycle.mode, cycle.order[cycle.index], false);
      return true;
    };

    const onKeyDown = (event: KeyboardEvent) => {
      const chord = eventChord(event);
      if (!chord) return;
      const binding = resolveKeybinding(DEFAULT_KEYBINDINGS, chord, latest.current.context());
      if (!binding) return;
      // DEFAULT_KEYBINDINGS is typed, so every row's command is a CommandId.
      const command = binding.command as CommandId;
      // The overlay rule covers the cycle too: behind an open dialog the key is left alone.
      const cycles = command === "workbench.tab.nextRecent" || command === "workbench.tab.previousRecent";
      if (cycles && modalOpen()) return;
      // The native menu bar delivers its own commands; running them here too would fire them twice.
      if (binding.native && nativeMenuInstalled()) return;
      const handled = cycles
        ? stepCycle(command)
        : latest.current.run(command);
      if (handled) {
        event.preventDefault();
        event.stopPropagation();
      }
    };
    const onKeyUp = (event: KeyboardEvent) => {
      if (event.key === "Control") commitCycle();
    };

    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("blur", commitCycle);
    return () => {
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("blur", commitCycle);
    };
  }, []);
}
