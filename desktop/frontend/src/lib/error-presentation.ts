import type { AppCopy } from "./i18n/app-copy";
import { fill } from "./i18n/fill";
import { coreErrorKey, type CoreErrorKey } from "./core-errors";
import limits from "./core-limits.json";
import desktopMarkers from "./desktop-errors.json";
import { isStartOutcomeUnknown, startRefusalReason } from "./start-refusal";

export type ErrorLabels = Pick<
  AppCopy,
  | "runningElsewhereError"
  | "errWorktreeBusy"
  | "errDatabaseInUse"
  | "errSchemaTooNew"
  | "errLegacyNodeDatabase"
  | "errUnknownModel"
  | "errModelWithoutToolCalling"
  | "errInvalidEffort"
  | "errConflict"
  | "errInvalidConfig"
  | "errConfigFormats"
  | "errConfigSyntax"
  | "errNoWorkspace"
  | "errSubagentModelRetired"
  | "errUnknownAgent"
  | "errAgentNotForConversation"
  | "errAgentUseMismatch"
  | "errNoFingerprint"
  | "errUnknownCheck"
  | "errTaskProposalNotFound"
  | "errTaskProposalStarted"
  | "errTaskNeedsCommit"
  | "errChildLimit"
  | "errAgentLimit"
  | "errTooManyNotes"
  | "errUntrustedWorkspace"
  | "errStartIntentUnsupported"
  | "errStartPolicyChanged"
  | "errStartInvalidConfig"
  | "errStartCredentialMissing"
  | "errStartOutcomeUnknown"
  | "hostErrors"
  | "errArchiveActive"
  | "errGoalTooLarge"
>;
type TextErrorLabel = Exclude<keyof ErrorLabels, "hostErrors">;

const labelKey: Record<CoreErrorKey, TextErrorLabel> = {
  databaseInUse: "errDatabaseInUse",
  schemaTooNew: "errSchemaTooNew",
  legacyNodeDatabase: "errLegacyNodeDatabase",
  unknownModel: "errUnknownModel",
  modelWithoutToolCalls: "errModelWithoutToolCalling",
  invalidEffort: "errInvalidEffort",
  conflict: "errConflict",
  invalidConfig: "errInvalidConfig",
  subagentModelRetired: "errSubagentModelRetired",
  unknownAgent: "errUnknownAgent",
  agentNotForConversation: "errAgentNotForConversation",
  agentUseMismatch: "errAgentUseMismatch",
  runHeld: "runningElsewhereError",
  worktreeBusy: "errWorktreeBusy",
  noFingerprint: "errNoFingerprint",
  unknownCheck: "errUnknownCheck",
  taskProposalNotFound: "errTaskProposalNotFound",
  taskProposalStarted: "errTaskProposalStarted",
  taskNeedsCommit: "errTaskNeedsCommit",
  childLimit: "errChildLimit",
  agentLimit: "errAgentLimit",
  tooManyNotes: "errTooManyNotes",
  untrustedWorkspace: "errUntrustedWorkspace",
};

// The copy of each Start refusal reason (start-refusals.json; a test keeps the two lists equal).
export const startRefusalLabelKey: Record<string, TextErrorLabel> = {
  unknown_model: "errUnknownModel",
  model_without_tool_calling: "errModelWithoutToolCalling",
  unknown_agent: "errUnknownAgent",
  agent_ineligible: "errAgentNotForConversation",
  invalid_effort: "errInvalidEffort",
  intent_constraint_unsupported: "errStartIntentUnsupported",
  tool_policy_source_changed: "errStartPolicyChanged",
  invalid_configuration: "errStartInvalidConfig",
  credential_missing: "errStartCredentialMissing",
  retired_configuration: "errSubagentModelRetired",
};

// The Desktop backend's own refusals (desktop-errors.json; a Go test keeps it equal to the bridge's
// sentinels). They are matched after Core's, whose texts they wrap.
type DesktopErrorKey = keyof typeof desktopMarkers;
const desktopLabelKey: Record<DesktopErrorKey, TextErrorLabel> = {
  archiveActive: "errArchiveActive",
  goalTooLarge: "errGoalTooLarge",
};

function desktopErrorKey(error: string): DesktopErrorKey | null {
  for (const key of Object.keys(desktopMarkers) as DesktopErrorKey[]) {
    if (error.includes(desktopMarkers[key])) return key;
  }
  return null;
}

/** The Host's request bound, which a new thread's text must fit (HB-D11), as the copy shows it. */
function requestLimitText(): string {
  return `${Math.floor(limits.maxRequestBytes / 1024)} KB`;
}

// A Core error the UI knows is shown as actionable localized copy. Any other error keeps its text.
// An invalid configuration keeps Core's detail, because it names the entry to fix.
export function presentError(labels: ErrorLabels, error: string): string {
  const reason = startRefusalReason(error);
  if (reason) return labels[startRefusalLabelKey[reason]];
  if (isStartOutcomeUnknown(error)) return labels.errStartOutcomeUnknown;
  const hostCode = /^(?:Error: )?([A-Z_]+|cleanup_pending):/.exec(error)?.[1];
  const conflict = /ambiguous configuration: found both (.+?) and (.+?); keep only one format/.exec(error);
  if (conflict) return `${labels.errConfigFormats}\n${conflict[1]}\n${conflict[2]}`;
  if (hostCode === "SCHEMA_TOO_NEW") return labels.errSchemaTooNew;
  if (hostCode === "NOT_FOUND" && error.includes("workspace is not open")) return labels.errNoWorkspace;
  const detail = error.replace(/^(?:Error:\s*)?(?:[A-Z_]+:\s*)?/, "");
  const invalidFile = /^config (.+?): invalid configuration: (.+)$/s.exec(detail);
  if (invalidFile) return `${labels.errConfigSyntax}\n${invalidFile[1]}\n${invalidFile[2]}`;
  if (hostCode && Object.prototype.hasOwnProperty.call(labels.hostErrors, hostCode)) return labels.hostErrors[hostCode as keyof AppCopy["hostErrors"]];
  const desktop = desktopErrorKey(error);
  if (desktop) return fill(labels[desktopLabelKey[desktop]], { limit: requestLimitText() });
  const key = coreErrorKey(error);
  if (!key) return hostCode ? detail : error;
  const text = labels[labelKey[key]];
  if (key !== "invalidConfig") return text;
  return text + detail.replace(/^invalid configuration:\s*/, "");
}
