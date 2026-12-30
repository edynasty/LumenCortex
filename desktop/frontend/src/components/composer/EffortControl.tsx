import { useContext, useId, useState, useSyncExternalStore } from "react";
import type { AgentEffort } from "../../types";
import { AUTO_EFFORT, EFFORT_LABEL_KEY } from "../../app/model-selection";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { MenuPicker } from "./MenuPicker";
import { ComposerStatus } from "./ContextMeter";
import type { PickerOption } from "./ComposerPickers";

const storageKey = "lcx-effort-style";
const subscribe = (listener: () => void) => {
  window.addEventListener(storageKey, listener);
  return () => window.removeEventListener(storageKey, listener);
};
const readStyle = () => localStorage.getItem(storageKey) === "slider";

const glyphs: Record<AgentEffort, PickerOption["icon"]> = {
  none: "idle", minimal: "effort", low: "effort", medium: "plan", high: "workflow", xhigh: "checkRun", max: "checkRun", auto: "autoEffort",
};

type Props = {
  copy: AppCopy;
  value?: AgentEffort;
  options: string[];
  disabled: boolean;
  onChange: (effort: AgentEffort | undefined) => void;
};

/** The discrete slider uses the selected model's order, not a fixed number of levels. */
export function EffortControl({ copy, value, options, disabled, onChange }: Props) {
  const slider = useSyncExternalStore(subscribe, readStyle);
  const [open, setOpen] = useState(false);
  const id = useId();
  const choices: PickerOption[] = options.length ? [
    { value: "", label: copy.effortDefault, icon: "effort" },
    { value: AUTO_EFFORT, label: copy.effortAuto, icon: "autoEffort" },
    ...options.map((level) => ({ value: level, label: copy[EFFORT_LABEL_KEY[level as AgentEffort]], icon: glyphs[level as AgentEffort] })),
  ] : [];
  const choose = (next: string) => onChange(next ? next as AgentEffort : undefined);
  const changeStyle = () => {
    setOpen(false);
    localStorage.setItem(storageKey, slider ? "dropdown" : "slider");
    window.dispatchEvent(new Event(storageKey));
  };
  if (!slider || !choices.length) return (
    <MenuPicker ariaLabel={copy.effortLabel} collapsible placement="above-end" value={value ?? ""} placeholder={copy.effortNotConfigurable}
      disabled={disabled || !choices.length} disabledReason={choices.length ? undefined : copy.effortNotConfigurable}
      options={choices} onChange={choose} footer={choices.length ? { label: `${copy.effortAppearance} · ${copy.effortSlider}`, onSelect: changeStyle } : undefined} />
  );
  const index = Math.max(0, choices.findIndex((item) => item.value === (value ?? "")));
  const active = choices[index];
  return (
    <span className="popover-anchor effort-anchor">
      <button type="button" className="chip is-collapsible" disabled={disabled} aria-haspopup="dialog" aria-expanded={open}
        aria-label={`${copy.effortLabel}: ${active.label}`} title={active.label} onClick={() => setOpen(!open)}>
        <Icon name={active.icon ?? "effort"} size={14} /><span className="chip-label">{active.label}</span><Icon name="collapse" className="chip-caret" size={12} />
      </button>
      <AnchoredPopover open={open} onClose={() => setOpen(false)} placement="above-end" className="effort-popover" label={copy.effortLabel}>
        <div className="effort-legend"><label htmlFor={id}>{copy.effortLabel}</label><strong>{active.label}</strong></div>
        <input id={id} type="range" min={0} max={choices.length - 1} step={1} value={index} aria-valuetext={active.label}
          disabled={disabled} autoFocus={open} onChange={(event) => choose(choices[event.currentTarget.valueAsNumber].value)} />
        <div className="effort-stops">
          {choices.map((item, i) => <button key={item.value} type="button" title={item.label} aria-label={item.label} aria-pressed={i === index}
            disabled={disabled} onClick={() => choose(item.value)}><span>{item.label}</span></button>)}
        </div>
        <FastSwitch copy={copy} disabled={disabled} inSlider />
        <button type="button" className="popover-footer-link" onClick={changeStyle}><Icon name="tune" size={14} />{copy.effortAppearance} · {copy.effortDropdown}</button>
      </AnchoredPopover>
    </span>
  );
}

export function FastSwitch({ copy, disabled, inSlider = false, fixed = false }: { copy: AppCopy; disabled: boolean; inSlider?: boolean; fixed?: boolean }) {
  const fast = useContext(ComposerStatus)?.fast;
  const slider = useSyncExternalStore(subscribe, readStyle);
  if (!fast || (slider && !fixed) !== inSlider) return null;
  return (
    <button type="button" className="fast-mode" role="switch" aria-label={copy.fastLabel} aria-checked={fast.enabled} disabled={disabled}
      title={`${copy.fastLabel} · ${copy.fastDetail}`} onClick={() => fast.toggle(!fast.enabled)}>
      <Icon name="fast" size={14} /><span>Fast</span>
      {inSlider && <><small>{copy.fastDetail}</small><span className="fast-indicator" aria-hidden="true" /></>}
    </button>
  );
}
