import { splitCommandArgs } from "../../lib/command-line";
import type {
  DaemonMCPChange, DaemonMCPRecord, DaemonMCPRecordPatch, DaemonMCPScopeView, DaemonMCPSecretPatch,
  DaemonMCPTransport, MCPConfig,
} from "../../types";
import type { MCPForm } from "./useMCPWorkspaceController";

export type DaemonMCPBasis = Pick<DaemonMCPChange, "expectedDigest" | "attachmentId">;
export type DaemonMCPForm = {
  transport: DaemonMCPTransport;
  url: string;
  includeText: string;
  clearArgs?: boolean;
  basis?: DaemonMCPBasis;
};
export type MCPSecretEdits = Record<"env" | "headers", Record<string, string>>;
export const NO_SECRET_EDITS: MCPSecretEdits = { env: {}, headers: {} };

export const daemonMCPBasis = (view: DaemonMCPScopeView): DaemonMCPBasis => ({
  expectedDigest: view.scopeDigest,
  attachmentId: view.attachmentId,
});

export function daemonConfigForList(record: DaemonMCPRecord): MCPConfig {
  return {
    id: record.serverId, name: record.name, command: "", protocolMode: record.protocolMode,
    disabled: record.disabled, tools: record.tools, scope: record.scope === "workspace" ? "project" : "global",
    blockedByTrust: record.blockedByTrust,
  };
}

const REDACTED = "[redacted]";
export const isMCPReference = (value: string) => /^\{(?:env|secret):[^{}\s]+\}$/.test(value);

export function daemonMCPFormProblem(form: MCPForm, record: DaemonMCPRecord | undefined, edits: MCPSecretEdits) {
  if (form.daemon?.transport === "streamable-http") {
    if (form.daemon.url.trim() === REDACTED) return "invalidMaskedValue";
    if (!form.daemon.url.trim() && !record?.urlMasked) return "urlRequired";
  } else {
    if (form.command.trim() === REDACTED || splitCommandArgs(form.argsText).includes(REDACTED)) return "invalidMaskedValue";
    if (!form.command.trim() && !record?.commandMasked) return "commandRequired";
  }
  if (Object.values(edits).some((section) => Object.values(section).some((v) => v.trim() && !isMCPReference(v.trim())))) {
    return "invalidReference";
  }
  return undefined;
}

export function daemonMCPFormPatch(form: MCPForm, scoped: DaemonMCPRecord | undefined, edits: MCPSecretEdits): DaemonMCPRecordPatch {
  const fields = form.daemon!;
  const record: DaemonMCPRecordPatch = {
    serverId: form.id.trim(), name: form.name.trim(), disabled: form.disabled, protocolMode: form.protocolMode,
    include: fields.includeText.split(/\r?\n/).map((name) => name.trim()).filter(Boolean),
  };
  if (!scoped) record.transport = fields.transport;
  if (fields.transport === "streamable-http") {
    if (fields.url.trim()) record.url = fields.url.trim();
    record.headers = secretPatches(scoped?.headers, edits.headers);
  } else {
    if (form.command.trim()) record.command = form.command.trim();
    if (fields.clearArgs || form.argsText || !scoped?.argsMasked) record.args = fields.clearArgs ? [] : splitCommandArgs(form.argsText);
    record.env = secretPatches(scoped?.env, edits.env);
  }
  // Even an unusual record containing both kinds of fields keeps both sets of stored values.
  if (scoped?.env && record.env === undefined) record.env = secretPatches(scoped.env, edits.env);
  if (scoped?.headers && record.headers === undefined) record.headers = secretPatches(scoped.headers, edits.headers);
  return record;
}

function secretPatches(
  fields: DaemonMCPRecord["env"] | undefined,
  edits: Record<string, string>,
): Record<string, DaemonMCPSecretPatch> | undefined {
  const entries: [string, DaemonMCPSecretPatch][] = [];
  for (const key of Object.keys(fields ?? {})) entries.push([key, { preserveExisting: true }]);
  for (const [key, raw] of Object.entries(edits)) {
    const value = raw.trim();
    if (value) entries.push([key, { value }]);
  }
  return entries.length ? Object.fromEntries(entries) : undefined;
}
