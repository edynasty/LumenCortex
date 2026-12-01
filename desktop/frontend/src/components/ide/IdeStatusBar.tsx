/*
 * The IDE's status bar (WORKBENCH_EXTENSION_DESIGN.md §4.4, DT-01e): 24px under the window, in the IDE
 * only. Every item has a real source and is absent when it has nothing to say; none shows a placeholder.
 *
 *   left   the checkout the IDE works on (the command center's menu), the debug session in view
 *   right  read-only and the cursor of the active group's code editor, the checkout's language servers
 *
 * The language servers are the IDE checkout's, read for its session (the project checkout's for ""),
 * never the Agents thread's: the IDE may be pinned to another checkout than the thread in front.
 *
 * Mounted once the IDE has been shown and hidden in Agents, like the IDE's other areas: a switch
 * between the workspaces asks nothing of Core.
 */
import { useCallback, useEffect, useRef, useState, type MouseEvent } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { lspServerLive, noLSPStatus, type LSPWorkspaceStatus } from "../../lib/lsp-status";
import { regionErrorKind } from "../../lib/region-error";
import type { ProgramDebugSession } from "../../lib/program-debug-types";
import { useEditorCursor } from "../../workbench/ide/editor-cursor-store";
import { Icon } from "../primitives/Icon";
import { useCheckoutMenu, type CheckoutSegmentProps } from "./CheckoutSegment";
import { stateWord } from "./debug/debug-copy";
import { isGone } from "./debug/debug-model";
import "./status-bar.css";

type Props = {
  /** False while Agents is in front (the slot around the bar hides it): the bar reads nothing. */
  shown: boolean;
  checkout: CheckoutSegmentProps;
  /** The group whose editor the cursor item follows. */
  activeGroupId: string;
  /** The debug session the Run and Debug view shows; the item is there only while it is live. */
  debugSession?: ProgramDebugSession;
  onShowDebug: () => void;
  labels: AppCopy;
};

export function IdeStatusBar({ shown, checkout, activeGroupId, debugSession, onShowDebug, labels }: Props) {
  const menu = useCheckoutMenu({ ...checkout, labels });
  const openMenu = (event: MouseEvent<HTMLButtonElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    menu.open({ x: rect.left, y: rect.bottom, endY: rect.top - 4 });
  };
  const debugLive = debugSession && !isGone(debugSession) ? debugSession : undefined;
  const session = checkout.checkout.key === "" ? "" : checkout.checkout.session;

  return (
    <footer className="ide-status-bar" role="contentinfo" aria-label={labels.ideStatusBar}>
      <div className="ide-status-start">
        <button
          type="button"
          className={`ide-status-item ${checkout.error ? "is-warn" : ""}`}
          aria-label={menu.ariaLabel}
          aria-haspopup="menu"
          aria-expanded={menu.expanded}
          title={menu.hint}
          onClick={openMenu}
        >
          <Icon name={checkout.error ? "stale" : checkout.checkout.key === "" ? "local" : "worktree"} size={12} />
          <span className="ide-status-text">{menu.name}</span>
          <Icon name={menu.following ? "link" : "pin"} size={11} />
        </button>
        {menu.menu}
        {debugLive ? (
          <button type="button" className="ide-status-item" title={labels.ideStatusDebugTitle} onClick={onShowDebug}>
            <Icon name="debug" size={12} />
            <span className="ide-status-text">{labels.ideStatusDebug(stateWord(debugLive.state, labels))}</span>
          </button>
        ) : null}
      </div>
      <div className="ide-status-end">
        <CursorItems groupId={activeGroupId} labels={labels} />
        <LanguageServers session={session} shown={shown} labels={labels} />
      </div>
    </footer>
  );
}

/**
 * Read-only and line/column, while the active group's code editor shows a file: the only part of the
 * bar a moving cursor re-renders.
 */
function CursorItems({ groupId, labels }: { groupId: string; labels: AppCopy }) {
  const cursor = useEditorCursor(groupId);
  if (!cursor) return null;
  return (
    <>
      <span className="ide-status-item is-static" title={labels.ideFileReadOnlyMessage}>
        <Icon name="lock" size={12} />
        <span className="ide-status-text">{labels.ideFileReadOnly}</span>
      </span>
      <span className="ide-status-item is-static">{labels.ideStatusCursor(cursor.line, cursor.column)}</span>
    </>
  );
}

/**
 * The checkout's language servers: read for its session, again on an `lsp.*` event and on a click. While
 * the bar is hidden nothing is read; on showing it again, only a new session or a missed event reads.
 */
function LanguageServers({ session, shown, labels }: { session: string; shown: boolean; labels: AppCopy }) {
  const [status, setStatus] = useState<LSPWorkspaceStatus>(noLSPStatus);
  const latest = useRef(0);
  const refresh = useCallback(async () => {
    const request = ++latest.current;
    try {
      const servers = await bridge.lspStatus(session);
      if (request === latest.current) setStatus({ servers, error: "" });
    } catch (err) {
      // A failed read says so; it is not a checkout without servers. The raw text stays in the console.
      if (request !== latest.current) return;
      console.warn("GetLSPStatus failed", err);
      setStatus({ servers: [], error: regionErrorKind(err) });
    }
  }, [session]);

  const readFor = useRef<string | null>(null);
  const missed = useRef(false);
  const shownRef = useRef(shown);
  shownRef.current = shown;

  useEffect(() => onRuntimeEvent((event) => {
    if (!event.type.startsWith("lsp.")) return;
    if (shownRef.current) void refresh();
    else missed.current = true;
  }), [refresh]);

  useEffect(() => {
    if (!shown || (readFor.current === session && !missed.current)) return;
    if (readFor.current !== session) setStatus(noLSPStatus());
    readFor.current = session;
    missed.current = false;
    void refresh();
  }, [shown, session, refresh]);

  if (!status.error && status.servers.length === 0) return null;
  const live = status.servers.filter(lspServerLive);
  const text = status.error ? "LSP" : live.length ? live.map((server) => server.name || server.language).join(", ") : `LSP · ${labels.lspStopped}`;
  const lines = status.error
    ? [status.error === "unsupported" ? labels.regionUnsupported : status.error === "denied" ? labels.regionDenied : labels.regionLoadFailed]
    : status.servers.map((server) => `${server.name || server.language} · ${labels.lspStateLabel(server.state)}${server.lastError ? ` · ${server.lastError}` : ""}`);
  return (
    <button
      type="button"
      className={`ide-status-item ${status.error ? "is-warn" : ""}`}
      title={[...lines, labels.ideStatusLspRefresh].join("\n")}
      aria-label={`${labels.ideStatusLsp}: ${text}. ${labels.ideStatusLspRefresh}`}
      onClick={() => void refresh()}
    >
      <Icon name={status.error ? "stale" : "lsp"} size={12} />
      <span className="ide-status-text">{text}</span>
    </button>
  );
}
