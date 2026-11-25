/*
 * The mode switch (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-03, variant C): one click between the
 * Agents and IDE workspaces. A groove with a neutral raised thumb, the active tab's own material and
 * never the accent, so it does not read as a second row of tabs; 28pt like every title-row control.
 * Wide windows show icon and name, compact ones the icon only. The segment of the mode the person is
 * NOT in carries the Focus Pulse: a count plus the most urgent item's shape.
 * Keyboard: one tab stop; ←/→, Home and End choose (a radio group). ⌃⌘1 / ⌃⌘2 are global keys.
 * A switch made elsewhere (those keys, the menu, the palette) is spoken by a polite live region: focus
 * then moves into the workspace coming forward, and the element it lands on does not say which one.
 * A switch made on the switch itself is not: the radio's own change of state says it.
 */
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { Icon } from "../../components/primitives/Icon";
import type { IconName } from "../../components/primitives/icons";
import type { ModePulse, PulseKind } from "../pulse/focus-pulse";
import type { WorkbenchMode } from "../store/types";
import "./mode-switch.css";

export const MODES: readonly WorkbenchMode[] = ["agents", "ide"];
/** How long the switch's live region keeps its text: long enough to be read, then cleared. */
const ANNOUNCEMENT_MS = 4000;

const MODE_ICON: Record<WorkbenchMode, IconName> = { agents: "modeAgents", ide: "modeIde" };
const PULSE_ICON: Record<PulseKind, IconName> = {
  approval: "gate",
  failed: "failed",
  blocked: "interrupted",
  breakpoint: "breakpoint",
  ready: "done",
};

export type ModeSwitchLabels = {
  group: string;
  agents: string;
  ide: string;
  /** What is waiting, in words: the segment's accessible name and tooltip carry it. */
  pulse: (pulse: ModePulse) => string;
  /** The workspace's name as the live region speaks it after a switch made elsewhere. */
  views: Record<WorkbenchMode, string>;
};

export type ModeSwitchProps = {
  mode: WorkbenchMode;
  /** Icons only (narrow windows). */
  compact?: boolean;
  labels: ModeSwitchLabels;
  /** Shortcut shown in each segment's tooltip, e.g. "⌃⌘1". */
  shortcuts?: Partial<Record<WorkbenchMode, string>>;
  /** aria-keyshortcuts for each segment, e.g. "Control+Meta+1". */
  keyshortcuts?: Partial<Record<WorkbenchMode, string>>;
  /** Waiting items per mode; only the other mode's is shown. */
  pulse?: Partial<Record<WorkbenchMode, ModePulse | null>>;
  onChange: (mode: WorkbenchMode) => void;
};

export function ModeSwitch({ mode, compact = false, labels, shortcuts = {}, keyshortcuts = {}, pulse = {}, onChange }: ModeSwitchProps) {
  const groupRef = useRef<HTMLDivElement>(null);
  const [ready, setReady] = useState(false);
  // Followed per mode, whichever is in front: a switch shows the other segment's badge, which is not
  // an arrival (feeding one tracker "the other mode's pulse" read every switch back as one).
  const fresh: Record<WorkbenchMode, boolean> = { agents: useArrival(pulse.agents ?? null), ide: useArrival(pulse.ide ?? null) };
  const [spoken, setSpoken] = useState("");
  const shown = useRef(mode);

  // Before the workspace's own focus handling moves the caret (a parent's layout effect, run after
  // this one), so focus still says where the switch was made. Modes alternate, so two spoken switches
  // in a row differ, and an unspoken one clears the region: each spoken switch changes its text.
  useLayoutEffect(() => {
    if (shown.current === mode) return;
    shown.current = mode;
    const onSwitch = groupRef.current?.contains(document.activeElement) ?? false;
    setSpoken(onSwitch ? "" : labels.views[mode]);
  }, [mode, labels]);
  useEffect(() => {
    if (!spoken) return;
    const timer = window.setTimeout(() => setSpoken(""), ANNOUNCEMENT_MS);
    return () => window.clearTimeout(timer);
  }, [spoken]);

  // The thumb sits under the checked segment. Measured, not computed: segment widths follow the
  // labels, the locale, the font and the badge. It slides only after the first placement.
  useLayoutEffect(() => {
    const group = groupRef.current;
    if (!group) return;
    const place = () => {
      const checked = group.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]');
      if (!checked) return;
      group.style.setProperty("--thumb-x", `${checked.offsetLeft}px`);
      group.style.setProperty("--thumb-w", `${checked.offsetWidth}px`);
    };
    place();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(place);
    observer.observe(group);
    group.querySelectorAll('[role="radio"]').forEach((segment) => observer.observe(segment));
    return () => observer.disconnect();
  }, [mode, compact]);
  useEffect(() => {
    const frame = requestAnimationFrame(() => setReady(true));
    return () => cancelAnimationFrame(frame);
  }, []);

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const index = MODES.indexOf(mode);
    const next =
      event.key === "ArrowLeft" ? MODES[Math.max(0, index - 1)]
        : event.key === "ArrowRight" ? MODES[Math.min(MODES.length - 1, index + 1)]
          : event.key === "Home" ? MODES[0]
            : event.key === "End" ? MODES[MODES.length - 1]
              : null;
    if (!next) return;
    event.preventDefault();
    if (next !== mode) onChange(next);
    groupRef.current?.querySelector<HTMLElement>(`[data-mode="${next}"]`)?.focus();
  };

  return (
    <>
      <div
        ref={groupRef}
        className={`mode-switch no-drag${compact ? " is-compact" : ""}${ready ? " is-ready" : ""}`}
        role="radiogroup"
        aria-label={labels.group}
      >
        <span className="mode-switch-thumb" aria-hidden="true" />
        {MODES.map((item) => {
          const checked = item === mode;
          const name = labels[item];
          const waiting = checked ? null : pulse[item] ?? null;
          const said = waiting ? `${name}, ${labels.pulse(waiting)}` : name;
          const shortcut = shortcuts[item];
          return (
            <button
              key={item}
              type="button"
              role="radio"
              data-mode={item}
              className="mode-seg"
              aria-checked={checked}
              aria-label={said}
              aria-keyshortcuts={keyshortcuts[item]}
              title={shortcut ? `${said} ${shortcut}` : said}
              tabIndex={checked ? 0 : -1}
              onClick={() => {
                if (!checked) onChange(item);
              }}
              onKeyDown={onKeyDown}
            >
              <Icon name={MODE_ICON[item]} size={16} />
              {!compact && <span className="mode-seg-label">{name}</span>}
              {waiting && (
                <span className={`mode-pulse is-${waiting.top}${fresh[item] ? " is-fresh" : ""}`} aria-hidden="true">
                  {!compact && <Icon name={PULSE_ICON[waiting.top]} size={12} />}
                  {waiting.total > 99 ? "99+" : waiting.total}
                </span>
              )}
            </button>
          );
        })}
      </div>
      <span className="sr-only" role="status" aria-live="polite">{spoken}</span>
    </>
  );
}

/**
 * True for one arrival animation after the waiting set gains an item; false again once the animation
 * has had its time, and never for a shrinking set (an item handled is not news).
 */
function useArrival(pulse: ModePulse | null): boolean {
  const seen = useRef<{ signature: string; total: number } | null>(null);
  const [fresh, setFresh] = useState(false);
  // Outlives a later change of the set: an item handled while the mark is on must not cancel its
  // removal, or the mark stays and every later showing of the badge replays the arrival.
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const signature = pulse?.signature ?? "";
  const total = pulse?.total ?? 0;
  useEffect(() => {
    const before = seen.current;
    seen.current = { signature, total };
    // The first value is the state the person sees on arrival, not a change.
    if (!before || signature === before.signature || total <= before.total) return;
    setFresh(true);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setFresh(false), 400);
  }, [signature, total]);
  return fresh;
}
