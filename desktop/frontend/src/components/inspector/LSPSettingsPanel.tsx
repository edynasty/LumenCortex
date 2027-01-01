import type { ChangeEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { lspServerLive, type LSPWorkspaceStatus } from "../../lib/lsp-status";
import type { LSPDiagnostic } from "../../types";
import { InspectorSection } from "./Section";

export type LSPSettingsLabels = Pick<
  AppCopy,
  | "lsp"
  | "lspCommand"
  | "lspArgs"
  | "lspLanguage"
  | "lspStart"
  | "lspStop"
  | "lspNoServers"
  | "lspStateLabel"
  | "lspPid"
  | "lspServerStarted"
  | "lspLastUsed"
  | "lspDiagnosticPath"
  | "lspDiagnosticRefresh"
  | "lspNoDiagnostics"
  | "lspSeverityError"
  | "lspSeverityWarning"
  | "lspSeverityInfo"
  | "lspSeverityHint"
  | "lspLastError"
>;

type Props = {
  command: string;
  args: string;
  language: string;
  status: LSPWorkspaceStatus;
  diagnosticPath: string;
  diagnostics: LSPDiagnostic[];
  diagnosticsState?: "not-running" | "not-published" | "stale" | "clean" | "published" | "";
  busy: boolean;
  workspaceOpen: boolean;
  labels: LSPSettingsLabels;
  onCommandChange: (value: string) => void;
  onArgsChange: (value: string) => void;
  onLanguageChange: (value: string) => void;
  onDiagnosticPathChange: (value: string) => void;
  onRefreshDiagnostics: () => void;
  onStart: () => void;
  onStop: () => void;
};

// A server's time as a clock reading, the full date and time on hover; a time Core did not report
// (a server that has no process) reads as "—".
function LSPTime({ value }: { value?: string }) {
  const time = value ? new Date(value) : null;
  if (!time || Number.isNaN(time.getTime())) return <dd>—</dd>;
  return (
    <dd title={time.toLocaleString()}>
      {new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" }).format(time)}
    </dd>
  );
}

export function LSPSettingsPanel({
  command,
  args,
  language,
  status,
  diagnosticPath,
  diagnostics,
  diagnosticsState = "",
  busy,
  workspaceOpen,
  labels,
  onCommandChange,
  onArgsChange,
  onLanguageChange,
  onDiagnosticPathChange,
  onRefreshDiagnostics,
  onStart,
  onStop,
}: Props) {
  // Core lists every server of the workspace. Stopping needs one with a process; a file's diagnostics
  // only need a listed server, since the request starts that file's server on demand.
  const hasLiveServer = status.servers.some(lspServerLive);
  const hasServers = status.servers.length > 0;
  return (
    <InspectorSection title={labels.lsp}>
      <div className="lsp-server-list">
        {status.error ? (
          <p className="lsp-error"><strong>{labels.lspLastError}</strong> {status.error}</p>
        ) : status.servers.length === 0 ? (
          <p className="lsp-empty">{labels.lspNoServers}</p>
        ) : status.servers.map((server) => {
          const live = lspServerLive(server);
          return (
            <div className="lsp-server" key={`${server.language}:${server.root}`}>
              <div className="lsp-server-head">
                <strong title={server.command}>{server.name || server.language}</strong>
                {server.name && server.name !== server.language ? <code className="mono">{server.language}</code> : null}
                <span className={`lsp-status ${live ? "running" : "stopped"}`}>{labels.lspStateLabel(server.state)}</span>
              </div>
              {live ? (
                <dl className="lsp-stats">
                  <div><dt>{labels.lspPid}</dt><dd>{server.pid || "—"}</dd></div>
                  <div><dt>{labels.lspServerStarted}</dt><LSPTime value={server.startedAt} /></div>
                  <div><dt>{labels.lspLastUsed}</dt><LSPTime value={server.lastUsedAt} /></div>
                </dl>
              ) : null}
              {server.lastError ? (
                <p className="lsp-error"><strong>{labels.lspLastError}</strong> {server.lastError}</p>
              ) : null}
            </div>
          );
        })}
      </div>

      <label className="field">
        <span className="field-label">{labels.lspCommand}</span>
        <input
          className="input mono"
          value={command}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onCommandChange(event.target.value)}
          disabled={busy}
        />
      </label>

      <label className="field">
        <span className="field-label">{labels.lspArgs}</span>
        <input
          className="input mono"
          value={args}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onArgsChange(event.target.value)}
          disabled={busy}
        />
      </label>

      <label className="field">
        <span className="field-label">{labels.lspLanguage}</span>
        <input
          className="input mono"
          value={language}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onLanguageChange(event.target.value)}
          disabled={busy}
        />
      </label>

      <div className="lsp-actions">
        <button
          className="btn btn-sm btn-secondary"
          type="button"
          disabled={busy || !workspaceOpen || !command.trim()}
          onClick={onStart}
        >
          {labels.lspStart}
        </button>
        <button
          className="btn btn-sm btn-secondary"
          type="button"
          disabled={busy || !workspaceOpen || !hasLiveServer}
          onClick={onStop}
        >
          {labels.lspStop}
        </button>
      </div>

      <label className="field">
        <span className="field-label">{labels.lspDiagnosticPath}</span>
        <input
          className="input mono"
          value={diagnosticPath}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onDiagnosticPathChange(event.target.value)}
          placeholder="frontend/src/App.tsx"
          disabled={!workspaceOpen || !hasServers}
        />
      </label>

      <button
        className="btn btn-sm btn-secondary"
        type="button"
        disabled={busy || !workspaceOpen || !hasServers || !diagnosticPath.trim()}
        onClick={onRefreshDiagnostics}
      >
        {labels.lspDiagnosticRefresh}
      </button>

      {diagnosticPath.trim() && (diagnostics.length > 0 || (diagnosticsState !== "" && diagnosticsState !== "published")) && (
        <div className="lsp-diagnostic-list">
          {diagnosticsState === "not-running" ? (
            <p className="lsp-empty" data-lsp-state="not-running">
              {labels.lspStateLabel("stopped")}
            </p>
          ) : diagnosticsState === "not-published" ? (
            <p className="lsp-empty" data-lsp-state="not-published">
              {labels.lspStateLabel("not-published")}
            </p>
          ) : diagnosticsState === "stale" ? (
            <p className="lsp-error" data-lsp-state="stale">
              {labels.lspStateLabel("stale")}
            </p>
          ) : diagnostics.length ? diagnostics.map((item, index) => {
            const severity =
              item.severity === 1 ? labels.lspSeverityError :
              item.severity === 2 ? labels.lspSeverityWarning :
              item.severity === 3 ? labels.lspSeverityInfo :
              labels.lspSeverityHint;
            return (
              <div className="lsp-diagnostic-item" key={index}>
                <div>
                  <strong>{severity}</strong>
                  <code className="mono">{item.range.start.line + 1}:{item.range.start.character + 1}</code>
                </div>
                <p>{item.message}</p>
              </div>
            );
          }) : diagnosticsState === "clean" ? (
            <p className="lsp-empty" data-lsp-state="clean">{labels.lspNoDiagnostics}</p>
          ) : null}
        </div>
      )}
    </InspectorSection>
  );
}
