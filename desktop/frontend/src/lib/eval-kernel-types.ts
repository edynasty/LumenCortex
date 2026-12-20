// Desktop view of Core's persistent eval kernels (python, javascript). Every field is Core's
// report: the enforcement labels are how a bound is really applied (hard, runtime, supervised,
// none), never a promise the host did not make.

export type EvalKernelBudget = {
  wallSeconds: number;
  cpuSeconds: number;
  memoryBytes: number;
  outputBytes: number;
  artifactBytes: number;
  diskBytes: number;
  maxWorkers: number;
  maxCallbacks: number;
  maxDepth: number;
};

export type EvalKernelEnforcement = {
  memory: string;
  cpu: string;
  disk: string;
  memoryLimitBytes?: number;
  memoryRuntimeCapBytes?: number;
  memoryPollMs?: number;
  notes?: string[] | null;
};

export type EvalKernel = {
  id: string;
  runtimeId: string;
  language: string;
  state: string;
  alive: boolean;
  generation: number;
  activeRequestId?: string;
  lastError?: string;
  label?: string;
  workspace?: string;
  // Absent in the daemon session, which reports enforcement, not the configured budget.
  budget?: EvalKernelBudget;
  enforcement: EvalKernelEnforcement;
  /**
   * The runtime's declared interrupt capability. `supported: false` means an interrupt cannot stop the
   * cell inside the kernel: the host terminates the worker and the kernel state is lost.
   */
  interrupt?: { name: string; supported: boolean; notes?: string };
  leaseUntil?: string;
  createdAt: string;
  updatedAt: string;
};

export type EvalKernelEntry = { name: string; type: string };

export type EvalKernelInspection = {
  sessionId: string;
  runtimeId: string;
  language: string;
  generation: number;
  pid?: number;
  alive: boolean;
  entries: EvalKernelEntry[];
  total: number;
  truncated?: boolean;
  enforcement: EvalKernelEnforcement;
};

export type EvalKernelInput = { sessionId: string; artifactId: string; name: string };

// One kernel execution's outcome. `lost` means the kernel died under the cell; `limit` and
// `enforcement` name the bound that stopped it and how that bound was applied.
export type EvalKernelResult = {
  requestId: string;
  sessionId: string;
  cellId?: string;
  runtimeId?: string;
  language?: string;
  status: string;
  stdout?: string;
  stderr?: string;
  error?: string;
  traceback?: string;
  stateStatus: string;
  lost?: boolean;
  generation: number;
  exitCode: number;
  partialEffects: boolean;
  displays?: { mime: string; encoding?: string; text?: string; artifactId?: string; size?: number }[];
  artifacts?: { id: string; mime: string; size: number; sha256: string }[];
  durationMs: number;
  usage: {
    wallMs: number;
    cpuMs: number;
    memoryPeakBytes?: number;
    outputBytes: number;
    outputTruncated?: boolean;
    artifactBytes: number;
    callbacks: number;
    toolCalls: number;
    depth: number;
  };
  limit?: string;
  enforcement?: string;
  startedAt?: string;
  completedAt?: string;
  // The daemon left output out of its answer for size.
  outputOmitted?: boolean;
};

export type EvalKernelInterruptOutcome = {
  status: string;
  requestId: string;
  generation?: number;
  resultStatus?: string;
  stateStatus?: string;
  activeRequestId?: string;
};

// One row of Core's supervised-process census for a session.
export type ProcessInfo = {
  owner: { sessionId?: string; runId?: string; component?: string; objectId?: string };
  pid: number;
  treePids?: number[];
  state: string;
  startedAt?: string;
  cpuMs?: number;
  rssBytes?: number;
  memoryPeakBytes?: number;
  memoryEnforcement: string;
  cpuEnforcement: string;
  diskEnforcement: string;
  memoryLimitBytes?: number;
  memoryRuntimeCapBytes?: number;
  memoryPollMs?: number;
  notes?: string[] | null;
};