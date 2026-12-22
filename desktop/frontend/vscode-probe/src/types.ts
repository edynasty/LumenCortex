export type LedgerSource = "bridge" | "fixture" | "fixture-auth" | "fixture-fallback";

export type LedgerEntry = {
  seq: number;
  at: number;
  op: string;
  path: string;
  source: LedgerSource;
  ok: boolean;
  ms?: number;
  error?: string;
  detail?: string;
};

export type ProbeBridge = {
  OpenWorkspace(path: string): Promise<{ workspace?: string } & Record<string, unknown>>;
  ListDir(path: string): Promise<{
    path: string;
    entries: { name: string; path: string; kind: string; size?: number }[];
    truncated: boolean;
  }>;
  ProbeWebContentStats?: () => Promise<unknown>;
};

export type ProbeApi = {
  version: number;
  ready(): boolean;
  state(): Record<string, unknown>;
  start(options?: { projectPath?: string | null }): Promise<unknown>;
  setTheme(mode: "light" | "dark"): Promise<unknown>;
  toggleTheme(): Promise<"light" | "dark">;
  measureHosts(): Promise<unknown>;
  resizeHost(slot: string, size: { width?: number; height?: number }): Promise<unknown>;
  keybindingReport(): Promise<unknown>;
  memorySnapshot(label: string): Promise<unknown>;
  ledger(): LedgerEntry[];
  errors(): Record<string, unknown>[];
  workerRecords(): Record<string, unknown>[];
  networkRecords(): Record<string, unknown>[];
  setHud(visible: boolean): boolean;
  setSlotLabels(visible: boolean): string | undefined;
};

declare global {
  interface Window {
    go?: { main?: { App?: ProbeBridge } };
    __lcProbe: ProbeApi;
    __lcProbeStarted?: boolean;
    __lcProbeInternals: {
      appendLedger(entry: LedgerEntry): void;
      recordError(kind: string, error: unknown): void;
      workers: Record<string, unknown>[];
      errors: Record<string, unknown>[];
      network: Record<string, unknown>[];
    };
    MonacoEnvironment?: {
      getWorker(moduleId: string, label: string): Worker;
      getWorkerUrl?(moduleId: string, label: string): string | undefined;
    };
  }
}
