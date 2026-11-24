import { useEffect, useRef } from "react";
import { nativeMenuInstalled } from "../../lib/native-menu";
import { DEFAULT_KEYBINDINGS, type CommandId } from "../../workbench/commands/default-keybindings";
import { eventChord, resolveKeybinding, type KeyContext } from "../../workbench/commands/keymap";
import { workbench } from "../../workbench/store/store";

/**
 * Whether a modal layer is open. Closed layers stay in the DOM (a hidden Settings sheet, a Dialog or
 * Drawer playing its exit), so a dialog counts only when nothing around it is hidden, inert or closed.
 */
export function modalOpen(doc: Document = document): boolean {
  return Array.from(doc.querySelectorAll('[role="dialog"][aria-modal="true"]')).some((dialog) => {
    if (dialog.closest("[hidden]") || dialog.closest("[inert]")) return false;
    if (dialog.getAttribute("data-state") === "closed") return false;
    return dialog.closest(".modal-layer")?.getAttribute("data-state") !== "closed";
  });
}

/** The facts the `when` clauses read, at key time. */
export function keyContext(hasProject: boolean, inspectorAvailable: boolean, doc: Document = document): KeyContext {
  const active = doc.activeElement;
  const inTerminal = active instanceof Element && active.closest(".xterm") !== null;
  const inInput = active instanceof Element
    && (active.matches("input, textarea, [contenteditable]") || active.closest("[contenteditable]") !== null);
  return {
    hasProject,
    inspectorAvailable,
    terminalFocus: inTerminal,
    inputFocus: inInput && !inTerminal,
  };
}

type CycleState = { order: string[]; index: number } | null;

/**
 * The one keydown listener for app shortcuts. It runs in the capture phase so it sees ⌃` before xterm
 * does, and resolves the chord against the keymap table. Control+Tab cycles tabs by recent use: the
 * cycle commits when Control is released.
 */
export function useKeybindings(input: {
  context: () => KeyContext;
  run: (command: CommandId) => boolean;
}): void {
  const latest = useRef(input);
  latest.current = input;

  useEffect(() => {
    let cycle: CycleState = null;
    const commitCycle = () => {
      if (!cycle) return;
      const tabId = cycle.order[cycle.index];
      cycle = null;
      workbench.dispatch({ type: "activate", tabId, commit: true });
    };
    const stepCycle = (command: "workbench.tab.nextRecent" | "workbench.tab.previousRecent") => {
      const { tabs, mru } = workbench.getState().agents;
      if (tabs.length < 2) return false;
      const step = command === "workbench.tab.nextRecent" ? 1 : -1;
      if (!cycle) cycle = { order: [...mru], index: step === 1 ? 1 : mru.length - 1 };
      else cycle.index = (cycle.index + step + cycle.order.length) % cycle.order.length;
      workbench.dispatch({ type: "activate", tabId: cycle.order[cycle.index], commit: false });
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
