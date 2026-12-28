/*
 * The external daemon this window talks to in the daemon session (DT-08, LIFE-01/02): Core's
 * daemon.health and workspace.list views as Go relays them (internal/backend/daemon_status.go).
 */

/** What a managed workspace still holds; a stop is unconfirmed while any of it is active. */
export type DaemonInventory = {
  activeRunSessions: string[];
  activeJobs: number;
  admittingJobs: number;
  lspServers: number;
  mcpServers: number;
  runningPlugins: number;
  activeDebugSessions: number;
};

export type DaemonManagedWorkspace = {
  workspace: { workspaceId: string; path: string; displayName: string; trusted: boolean };
  state: string;
  attachments: number;
  keepOpen?: boolean;
  dbIncarnation?: string;
  faultCode?: string;
  inventory: DaemonInventory;
};

export type DaemonHealth = {
  serverInstanceId: string;
  hostApi: string;
  wireProtocol: string;
  productVersion: string;
  /** "ready", "degraded", "quiescing" or "stopping"; anything else is shown as received. */
  state: string;
  startedAt: string;
  workspaceCount: number;
  degradedCount: number;
  activeStreams: number;
  configGeneration: number;
};

export type DaemonStatus = {
  /** "embedded": this window runs Core in process and there is no daemon to show. */
  mode: "embedded" | "daemon";
  /** False while this window holds no live daemon connection; reading the status never starts the daemon. */
  connected: boolean;
  health?: DaemonHealth;
  restartRequired?: boolean;
  restartReason?: "stale" | "schema_too_new";
  restartBlocked?: "busy" | "unverified" | "newer" | "unconfirmed";
  companionVersion?: string;
  companionCommit?: string;
  daemonCommit?: string;
  workspaces: DaemonManagedWorkspace[];
  /** The refusal of the health or list read, as the Host gave it. */
  error?: string;
  /** The refusal of the last workspace.release (switch, window close, quit); cleared by the next success. */
  lastReleaseError?: string;
};

export type DaemonDrainAction = "quiesce" | "cancel_quiesce" | "stop" | "restart";

export type DaemonDrainOutcome = {
  state: string;
  /** The daemon did not confirm the transition (for a stop: resources still active, or not yet torn down). */
  unconfirmed?: boolean;
  workspaces: DaemonManagedWorkspace[];
};

/** Counts what is still active in a workspace's inventory. */
export function activeResources(inventory: DaemonInventory): number {
  return (inventory.activeRunSessions?.length ?? 0) + inventory.activeJobs + inventory.admittingJobs
    + inventory.lspServers + inventory.mcpServers + inventory.runningPlugins + inventory.activeDebugSessions;
}
