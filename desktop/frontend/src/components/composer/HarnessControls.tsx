import { useContext, useMemo, type Ref } from "react";
import { HarnessContext, harnessName, harnessOptionKind, type HarnessControls } from "../../app/hooks/useHarness";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import { HarnessTerminalContext, loginCommand } from "../terminal/harness-login";
import { ModelPicker, type ModelPickerHandle } from "./ComposerPickers";
import { MenuPicker } from "./MenuPicker";
import "./harness.css";

export function HarnessPicker({ copy, disabled }: { copy: AppCopy; disabled: boolean }) {
  const control = useContext(HarnessContext);
  if (!control) return null;
  if (control.pinned) {
    const name = harnessName(control.id, control.registry);
    return <span className="harness-pin" title={`${name} · ${copy.harnessPinned}`}>
      <Icon name="lock" size={12} /><bdi>{name}</bdi>
    </span>;
  }
  return <span className="harness-picker">
    <MenuPicker ariaLabel={copy.harnessLabel} value={control.id} placeholder={control.id} disabled={disabled}
      placement="below-end" onChange={control.select}
      footer={control.registryFailed ? { label: copy.harnessRegistryUnavailable, onSelect: control.reloadRegistry } : undefined}
      options={[
        { value: "lcx", label: harnessName("lcx"), description: copy.harnessNative, icon: "agents" },
        ...control.registry.map(({ id, label }) => ({ value: id, label: label || id, description: `${id} · ${copy.harnessExternal}`, icon: "shell" as const })),
      ]} />
  </span>;
}

export function HarnessStatus({ copy }: { copy: AppCopy }) {
  const control = useContext(HarnessContext);
  const terminal = useContext(HarnessTerminalContext);
  if (!control?.external) return null;
  const { id, status, version, busy } = control;
  const text = status === "ready" ? copy.harnessReady : status === "checking" ? copy.harnessChecking
    : status === "auth_required" ? copy.harnessAuth : status === "setup_required" ? copy.harnessSetup
    : status === "missing" ? copy.harnessMissing : status === "untrusted" ? copy.harnessTrust
    : status === "resume_unsupported" ? copy.harnessResumeUnsupported : status === "refusal" ? copy.harnessRefusal
    : status === "output_limit" ? copy.harnessOutputLimit : status === "running" ? copy.running
    : status === "idle" ? (control.ready ? copy.harnessIdle : copy.harnessDiscover) : copy.harnessProtocol;
  const login = control.canInteract && (status === "auth_required" || status === "setup_required")
    ? loginCommand(control.registry.find((item) => item.id === id)) : undefined;
  return (
    <div className="harness-status">
      <span role="status">{text}{version && ` · ${version}`}</span>
      {(control.ready || status === "running") && <span>{copy.harnessExternal}</span>}
      {status === "untrusted" && <button type="button" className="btn btn-sm btn-secondary" disabled={busy} onClick={control.onTrust}>{copy.settingsTrust}</button>}
      {login && terminal && <button type="button" className="btn btn-sm btn-secondary" disabled={busy || Boolean(terminal.request)}
        onClick={() => terminal.open(login)} title={copy.harnessLogin} aria-label={`${copy.harnessLogin}: ${login}`}>
        <Icon name="shell" size={14} /><code>{login}</code>
      </button>}
      {status !== "running" && status !== "untrusted" && <button type="button" className="icon-btn is-sm" disabled={busy || status === "checking"}
        title={copy.harnessRefresh} aria-label={copy.harnessRefresh} onClick={control.refresh}><Icon name="refresh" size={14} /></button>}
    </div>
  );
}

const noRecent: string[] = [];
type OptionProps = { control: HarnessControls; copy: AppCopy; modelRef: Ref<ModelPickerHandle>; busy: boolean };

/** The peer owns the choices and IDs, including normalized booleans and legacy mode/model IDs. */
export function HarnessOptions(props: OptionProps) {
  return <div className="harness-options">
    {props.control.options.map((option) => <Option key={option.id} {...props} option={option} />)}
  </div>;
}

function Option({ option, control, copy, modelRef, busy }: OptionProps & { option: HarnessControls["options"][number] }) {
  const kind = harnessOptionKind(option.id, option.category);
  const model = kind === "model";
  const mode = kind === "mode";
  const thinking = kind === "thought_level";
  const name = model ? copy.modelSelect : mode ? copy.harnessMode : thinking ? copy.harnessThought : option.name || option.id;
  const searchable = model || (option.options?.length ?? 0) > 128;
  const choices = useMemo(() => (option.options ?? []).map(({ value, name: label }) => ({
    value, label: label || value, description: searchable ? undefined : name,
    icon: mode ? "tune" as const : thinking ? "effort" as const : "settings" as const,
  })), [option.options, mode, thinking, searchable, name]);
  const common = {
    ariaLabel: name, value: option.currentValue, placeholder: option.currentValue || name, options: choices,
    disabled: busy || !control.ready || !choices.length, onChange: (value: string) => control.change(option.id, value),
  };
  return searchable ? (
    <ModelPicker {...common} ref={model ? modelRef : undefined} searchLabel={model ? copy.modelSearch : copy.harnessSearch}
      pagination={{ previous: copy.harnessPrevious, next: copy.harnessNext }}
      emptyLabel={model ? copy.noModelMatches : copy.noMatches} recentRefs={noRecent} recentLabel={copy.recentModels} />
  ) : <MenuPicker {...common} collapsible placement="above-end" />;
}
