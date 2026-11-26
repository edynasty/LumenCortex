import { useCallback, useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";
import { splitCommandArgs } from "../../lib/command-line";
import { lspServerLive, noLSPStatus, type LSPWorkspaceStatus } from "../../lib/lsp-status";
import type { LSPDiagnostic } from "../../types";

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

  useEffect(() => {
    localStorage.setItem("lcx-lsp-command", command);
    localStorage.setItem("lcx-lsp-args", args);
    localStorage.setItem("lcx-lsp-language", language);
  }, [args, command, language]);

  const refreshStatus = useCallback(async () => {
    if (!workspace) {
      setStatus(noLSPStatus());
      return;
    }
    try {
      setStatus({ servers: await bridge.lspStatus(selectedSessionId || ""), error: "" });
    } catch (err) {
      // A failed read is shown as such, not as a workspace without servers.
      setStatus({ servers: [], error: String(err) });
    }
  }, [selectedSessionId, workspace]);

  useEffect(() => {
    setDiagnostics([]);
    void refreshStatus();
  }, [refreshStatus]);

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
      await refreshStatus();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }, [args, busy, command, language, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

  const stop = useCallback(async () => {
    if (!workspace || busy) return;
    setBusy(true);
    setError("");
    try {
      await bridge.stopLSP(selectedSessionId || "");
      await refreshStatus();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }, [busy, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

  // A host's diagnostics request starts the file's server on demand, so no server needs a process
  // first. A workspace whose catalogue lists none has nothing that could serve the file.
  const hasServers = status.servers.length > 0;

  const refreshDiagnostics = useCallback(async () => {
    if (!workspace || !hasServers || !diagnosticPath.trim() || busy) return;
    setBusy(true);
    setError("");
    try {
      const items = await bridge.lspDiagnostics(selectedSessionId || "", diagnosticPath.trim());
      setDiagnostics(items);
      await refreshStatus();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }, [busy, diagnosticPath, hasServers, refreshStatus, selectedSessionId, setBusy, setError, workspace]);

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
    refreshStatus,
    start,
    stop,
    refreshDiagnostics,
  };
}
