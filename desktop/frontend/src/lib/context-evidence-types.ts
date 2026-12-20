import type { ExecutionKernel } from "../types";

export type ContextNode = { id: string; kind: string; summary?: string; sourceRef: string; eventId?: string; status: string; validation: string; freshness: string };
export type AttentionItem = { nodeId: string; reason: string; summary: string; sourceRef: string; validation: string; freshness: string };
export type ContextGraphView = {
  sessionId: string; stateVersion: number; capturedAt: string;
  nodes: ContextNode[]; links: { from: string; to: string; kind: string }[];
  attention: AttentionItem[]; truncated: boolean; prunedThrough: number; rejectedCandidates: number;
  alertCoverage?: string;
};
export type ExecutionResource = {
  kernel: ExecutionKernel;
  health: { sessionId: string; runtimeId: string; state: string; generation: number; workerAlive: boolean; checkedAt: string; lastError?: string };
  // Absent in the daemon session, which reports no configured budget.
  limits?: { wallSeconds: number; cpuSeconds: number; memoryBytes: number; outputBytes: number; artifactBytes: number; diskBytes: number; memoryEnforcement: string; cpuEnforcement: string; diskEnforcement: string; notes?: string[] };
  lastUsage?: { wallMs: number; cpuMs: number; memoryPeakBytes?: number; outputBytes: number; artifactBytes: number; callbacks: number };
};
