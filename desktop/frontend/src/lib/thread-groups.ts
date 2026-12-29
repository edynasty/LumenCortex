/*
 * The open project's threads by what they need: the tab strip, the command palette, the Focus Pulse and the
 * run announcement read them. Built by app/presentation-model.ts.
 */
import type { Session, SessionRuntimeView } from "../types";

export type GroupedThread = {
  session: Session;
  runtime: SessionRuntimeView;
  title: string;
  active: boolean;
  pinned: boolean;
  archived: boolean;
  attentionTone?: "warning" | "danger";
  statusLabel: string;
  /** "In <parent>" for a child session listed because it needs you. */
  parent?: string;
};

export type ThreadGroup = { key: string; label: string; sessions: GroupedThread[] };
