import { useContext, useId, useState, useSyncExternalStore } from "react";
import type { AgentEffort } from "../../types";
import { AUTO_EFFORT, EFFORT_LABEL_KEY } from "../../app/model-selection";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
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
  none: "minus", minimal: "effortMinimal", low: "effortLow", medium: "effortMedium",
  high: "effortHigh", xhigh: "effortMax", max: "fast", auto: "autoEffort",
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
  const id = useId();
  const choices: PickerOption[] = options.length ? [
    { value: "", label: copy.effortDefault, icon: "effort" },
    { value: AUTO_EFFORT, label: copy.effortAuto, icon: "autoEffort" },
    ...options.map((level) => ({ value: level, label: copy[EFFORT_LABEL_KEY[level as AgentEffort]], icon: glyphs[level as AgentEffort] })),
  ] : [];
  const choose = (next: string) => onChange(next ? next as AgentEffort : undefined);
  const index = Math.max(0, choices.findIndex((item) => item.value === (value ?? "")));
  const controls = choices.length ? (
    <div className="effort-style">
      <span>{copy.effortAppearance}</span>
      <SegmentedControl size="sm" ariaLabel={copy.effortAppearance} value={slider ? "slider" : "dropdown"}
        options={[{ value: "dropdown", label: copy.effortDropdown }, { value: "slider", label: copy.effortSlider }]}
        onChange={(style) => {
          localStorage.setItem(storageKey, style);
          window.dispatchEvent(new Event(storageKey));
        }} />
    </div>
  ) : null;
  return (
    <MenuPicker ariaLabel={copy.effortLabel} collapsible placement="above-end" value={value ?? ""} placeholder={copy.effortNotConfigurable}
      disabled={disabled || !choices.length} disabledReason={choices.length ? undefined : copy.effortNotConfigurable}
      options={choices} onChange={choose} controls={controls}>
      {slider && choices.length ? (
        <div className="effort-scale">
          <div className="effort-legend"><label htmlFor={id}>{copy.effortLabel}</label><strong>{choices[index].label}</strong></div>
          <input id={id} type="range" min={0} max={choices.length - 1} step={1} value={index} aria-valuetext={choices[index].label}
            disabled={disabled} onChange={(event) => choose(choices[event.currentTarget.valueAsNumber].value)} />
          <div className="effort-stops">
            {choices.map((item, i) => <button key={item.value} type="button" title={item.label} aria-label={item.label} aria-pressed={i === index}
              disabled={disabled} onClick={() => choose(item.value)}>{item.label}</button>)}
          </div>
        </div>
      ) : null}
    </MenuPicker>
  );
}

export function FastSwitch({ copy, disabled }: { copy: AppCopy; disabled: boolean }) {
  const fast = useContext(ComposerStatus)?.fast;
  if (!fast) return null;
  return (
    <button type="button" className="fast-mode" role="switch" aria-label={copy.fastLabel} aria-checked={fast.enabled} disabled={disabled}
      title={`${copy.fastLabel} · ${copy.fastDetail}`} onClick={() => fast.toggle(!fast.enabled)}>
      <Icon name="fast" size={15} />
    </button>
  );
}
