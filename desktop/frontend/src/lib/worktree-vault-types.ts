export type WorktreeVaultItem = {
  quarantineId: string;
  state: string;
  sessionId?: string;
  branch?: string;
  quarantinedAt: string;
  currentEntries: number;
  currentBytes: number;
  unaccountable?: boolean;
  dispositionDue?: boolean;
};

export type WorktreeVault = {
  items: WorktreeVaultItem[];
  truncated?: boolean;
  usage: { entries: number; bytes: number; maxEntries: number; maxBytes: number; unaccountable?: boolean };
};
