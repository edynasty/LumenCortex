import { useCallback, useEffect, useLayoutEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";
import { splitCommandArgs } from "../../lib/command-line";
import { noLSPStatus, type LSPWorkspaceStatus } from "../../lib/lsp-status";
import type { LSPDiagnostic, LSPDiagnosticsState } from "../../types";

export type LSPDiagnosticState = LSPDiagnosticsState | "";

type Options = {
  workspace: string;
  selectedSessionId: string;
  busy: boolean;
  setBusy: Dispatch<SetStateAction<boolean>>;
  setError: Dispatch<SetStateAction<string>>;
};

export function useLSPController({
  workspace,
  selectedSessionId,
  busy,
  setBusy,
  setError,
}: Options) {
  const [command, setCommand] = useState(() => localStorage.getItem("lcx-lsp-command") || "gopls");
  const [args, setArgs] = useState(() => localStorage.getItem("lcx-lsp-args") || "");
  const [language, setLanguage] = useState(() => localStorage.getItem("lcx-lsp-language") || "go");
  const [status, setStatus] = useState<LSPWorkspaceStatus>(noLSPStatus);
  const [diagnosticPath, setDiagnosticPath] = useState("");
  const [diagnostics, setDiagnostics] = useState<LSPDiagnostic[]>([]);
  const [diagnosticsState, setDiagnosticsState] = useState<LSPDiagnosticState>("");
  // A read belongs to the (workspace, session) it was sent for and to its own request number: an answer
  // that arrives after a switch, or after a newer read of the same kind, is dropped with its error.
  const owner = `${workspace}\u0000${selectedSessionId}`;
  const ownerRef = useRef(owner);
  ownerRef.current = owner;
  const statusSeq = useRef(0);
  const diagnosticsSeq = useRef(0);

  useEffect(() => {
    localStorage.setItem("lcx-lsp-command", command);
    localStorage.setItem("lcx-lsp-args", args);
    localStorage.setItem("lcx-lsp-language", language);
  }, [args, command, language]);

  const refreshStatus = useCallback(async () => {
    const mine = ++statusSeq.current;
    if (!workspace) {
      setStatus(noLSPStatus());
      return;
    }
    const current = () => mine === statusSeq.current && ownerRef.current === owner;
    try {
      const servers = await bridge.lspStatus(selectedSessionId || "");
      if (current()) setStatus({ servers, error: "" });
    } catch (err) {
      // A failed read is shown as such, not as a workspace without servers.
      if (current()) setStatus({ servers: [], error: String(err) });
    }
  }, [owner, selectedSessionId, workspace]);

  useEffect(() => {
    setStatus(noLSPStatus());
    void refreshStatus();
  }, [refreshStatus]);

  const requestedPath = diagnosticPath.trim();
  const requestedLanguage = language.trim();
  // The file field can change while a read is pending. Retire its result and request number
  // before painting the next target, even on an A → B → A edit. This does not fetch anything.
  useLayoutEffect(() => {
    setDiagnostics((previous) => previous.length ? [] : previous);
    setDiagnosticsState("");
    return () => { ++diagnosticsSeq.current; };
  }, [owner, requestedPath, requestedLanguage]);

  const start = useCallback(async () => {
    if (!workspace || busy || !command.trim()) return;
    setBusy(true);
    setError("");
    try {
      await bridge.startLSP(selectedSessionId || "", {
        name: command.trim(),
        command: command.trim(),
        args: splitCommandArgs(args),
        languageId: language.trim() || undefined,
      });
      // Core answers with the started server alone; the panel shows every server of the workspace.
      if (ownerRef.current === owner) await refreshStatus();
    } catch (err) {
      if (ownerRef.current === owner) setError(String(err));
    } finally {
      setBusy(false);
    }
  }, [args, busy, command, language, owner, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

  const stop = useCallback(async () => {
    if (!workspace || busy) return;
    setBusy(true);
    setError("");
    try {
      await bridge.stopLSP(selectedSessionId || "");
      if (ownerRef.current === owner) await refreshStatus();
    } catch (err) {
      if (ownerRef.current === owner) setError(String(err));
    } finally {
      setBusy(false);
    }
  }, [busy, owner, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

  // Reading status or diagnostics never starts a language server. Only explicit StartLSP starts one;
  // in daemon mode, disk sync runs only when the mapped server is already live and ready.
  const hasServers = status.servers.length > 0;

  const refreshDiagnostics = useCallback(async () => {
    if (!workspace || !hasServers || !requestedPath || busy) return;
    const mine = ++diagnosticsSeq.current;
    const current = () => mine === diagnosticsSeq.current && ownerRef.current === owner;
    setBusy(true);
    setError("");
    try {
      const res = await bridge.lspDiagnosticsStatus(
        selectedSessionId || "",
        requestedPath,
        requestedLanguage,
        true,
      );
      if (!current()) return;
      setDiagnostics(res.diagnostics);
      setDiagnosticsState(res.state);
      await refreshStatus();
    } catch (err) {
      if (current()) setError(String(err));
    } finally {
      // busy is the window's, not this owner's: it is always released.
      setBusy(false);
    }
  }, [busy, requestedPath, hasServers, requestedLanguage, owner, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

  return {
    command,
    setCommand,
    args,
    setArgs,
    language,
    setLanguage,
    status,
    diagnosticPath,
    setDiagnosticPath,
    diagnostics,
    diagnosticsState,
    refreshStatus,
    start,
    stop,
    refreshDiagnostics,
  };
}
