import type { AppCopy } from "./i18n/app-copy";
import { coreErrorKey, type CoreErrorKey } from "./core-errors";
import { isStartOutcomeUnknown, startRefusalReason } from "./start-refusal";

type ErrorLabels = Pick<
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
>;

const labelKey: Record<CoreErrorKey, keyof ErrorLabels> = {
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
export const startRefusalLabelKey: Record<string, keyof ErrorLabels> = {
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

// A Core error the UI knows is shown as actionable localized copy. Any other error keeps its text.
// An invalid configuration keeps Core's detail, because it names the entry to fix.
export function presentError(labels: ErrorLabels, error: string): string {
  const reason = startRefusalReason(error);
  if (reason) return labels[startRefusalLabelKey[reason]];
  if (isStartOutcomeUnknown(error)) return labels.errStartOutcomeUnknown;
  const key = coreErrorKey(error);
  if (!key) return error;
  const text = labels[labelKey[key]];
  if (key !== "invalidConfig") return text;
  const detail = error.replace(/^Error:\s*/, "").replace(/^invalid configuration:\s*/, "");
  return text + detail;
}
