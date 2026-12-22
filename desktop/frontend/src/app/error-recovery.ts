import { coreErrorKey } from "../lib/core-errors";
import { startRefusalReason } from "../lib/start-refusal";

// The recovery a Start refusal offers, by Core's typed reason. A reason without one offers none.
const startRecovery: Record<string, ErrorRecoveryKind> = {
  unknown_model: "provider",
  model_without_tool_calling: "provider",
  invalid_configuration: "provider",
  credential_missing: "provider",
  tool_policy_source_changed: "permissions",
};

export type ErrorRecoveryKind = "provider" | "permissions" | "workspace";

const providerPatterns = [
  "provider",
  "model reference",
  "provider model",
  "model not found",
  "api key",
  "apikey",
  "secret",
  "{env:",
];

const permissionPatterns = [
  "permission",
  "permission denied",
  "read-only",
  "read only",
  "tool disabled",
  "tool is disabled",
  "not allowed",
  "policy",
];

const workspacePatterns = [
  "no workspace",
  "workspace is not open",
  "workspace unavailable",
  "runtime unavailable",
  "runtime is not available",
  "runtime offline",
  "wails bridge is not available",
];

export function errorRecoveryKind(error: string): ErrorRecoveryKind | null {
  const value = error.trim().toLowerCase();
  if (!value) return null;
  const reason = startRefusalReason(error);
  if (reason) return startRecovery[reason] ?? null;
  const core = coreErrorKey(error);
  // Opening again retries the migration once the other process released the database.
  if (core === "databaseInUse") return "workspace";
  if (core === "unknownModel" || core === "modelWithoutToolCalls" || core === "invalidConfig" || core === "conflict") return "provider";
  if (core) return null;
  if (providerPatterns.some((pattern) => value.includes(pattern))) return "provider";
  if (permissionPatterns.some((pattern) => value.includes(pattern))) return "permissions";
  if (workspacePatterns.some((pattern) => value.includes(pattern))) return "workspace";
  return null;
}
