import type { DaemonMCPTransport } from "../../types";
import { DesktopSelect } from "../primitives/Select";
import type { ExtensionsLabels } from "./extensions-types";
import type { MCPWorkspaceController } from "./useMCPWorkspaceController";

export function MCPConnectionFields({ labels, controller }: { labels: ExtensionsLabels; controller: MCPWorkspaceController }) {
  const { form, setForm, maskedConfig, scopedMaskedConfig, secretEdits, setSecretEdits, busy, daemon } = controller;
  const copy = labels.mcpDaemon;
  const details = form.daemon;
  const http = details?.transport === "streamable-http";
  const maskHint = scopedMaskedConfig ? copy.masked : copy.maskedInherited;
  const fields = (["env", "headers"] as const).filter((kind) => Object.keys(maskedConfig?.[kind] ?? {}).length);

  return (
    <>
      {details && (
        <label className="field span-2">
          <span className="field-label">{copy.transport}</span>
          <DesktopSelect
            ariaLabel={copy.transport}
            value={details.transport}
            placeholder={copy.transport}
            disabled={busy || Boolean(scopedMaskedConfig)}
            options={[
              { value: "stdio", label: copy.stdio },
              { value: "streamable-http", label: copy.http },
            ]}
            onChange={(value) => setForm((current) => ({
              ...current, daemon: { ...current.daemon!, transport: value as DaemonMCPTransport },
            }))}
          />
        </label>
      )}
      {http ? (
        <label className="field span-2">
          <span className="field-label">{copy.url}{maskedConfig?.urlMasked && <small> · {maskHint}</small>}</span>
          <input
            className="input mono"
            value={details.url}
            disabled={busy}
            onChange={(event) => setForm((current) => ({ ...current, daemon: { ...current.daemon!, url: event.target.value } }))}
          />
        </label>
      ) : (
        <>
          <label className="field span-2">
            <span className="field-label">{labels.command}{maskedConfig?.commandMasked && <small> · {maskHint}</small>}</span>
            <input
              className="input mono"
              value={form.command}
              disabled={daemon && busy}
              onChange={(event) => setForm((current) => ({ ...current, command: event.target.value }))}
            />
          </label>
          <label className="field span-2">
            <span className="field-label">{labels.args}{maskedConfig?.argsMasked && <small> · {maskHint}</small>}</span>
            <input
              className="input mono"
              value={form.argsText}
              disabled={daemon && (busy || details?.clearArgs)}
              onChange={(event) => setForm((current) => ({ ...current, argsText: event.target.value }))}
            />
          </label>
          {scopedMaskedConfig?.argsMasked && (
            <label className="span-2 field-help">
              <input type="checkbox" checked={details?.clearArgs ?? false} disabled={busy} onChange={(event) => setForm((current) => ({
                ...current, argsText: "", daemon: { ...current.daemon!, clearArgs: event.target.checked || undefined },
              }))} /> {copy.clearArgs}
            </label>
          )}
        </>
      )}
      {details && (
        <label className="field span-2">
          <span className="field-label">{copy.include}</span>
          <textarea
            className="input mono"
            rows={2}
            value={details.includeText}
            disabled={busy}
            onChange={(event) => setForm((current) => ({ ...current, daemon: { ...current.daemon!, includeText: event.target.value } }))}
          />
          <small className="field-help">{copy.includeHint}</small>
        </label>
      )}
      {details && fields.map((kind) => (
        <fieldset className="field span-2 mcp-secret-fields" key={kind}>
          <legend className="field-label">{copy[kind]}</legend>
          {scopedMaskedConfig && <small className="field-help">{copy.referenceHint}</small>}
          {Object.entries(maskedConfig?.[kind] ?? {}).map(([key, value]) => (
            <label className="field" key={key}>
              <span className="field-label"><span className="mono">{key}</span>{value.masked && <small> · {scopedMaskedConfig ? copy.masked : copy.hidden}</small>}</span>
              {scopedMaskedConfig && (
                <input
                  className="input mono"
                  aria-label={key}
                  type="password"
                  autoComplete="off"
                  disabled={busy}
                  value={secretEdits[kind][key] ?? ""}
                  onChange={(event) => setSecretEdits({
                    ...secretEdits, [kind]: { ...secretEdits[kind], [key]: event.target.value },
                  })}
                />
              )}
            </label>
          ))}
        </fieldset>
      ))}
    </>
  );
}
