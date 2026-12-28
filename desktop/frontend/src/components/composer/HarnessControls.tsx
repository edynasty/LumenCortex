import { useContext, type Ref } from "react";
import { HarnessContext, harnessName, type HarnessControls } from "../../app/hooks/useHarness";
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
    return <span className="harness-pin" title={copy.harnessPinned}>
      <Icon name="lock" size={12} />{harnessName(control.id)}
    </span>;
  }
  return <span className="harness-picker">
    <MenuPicker ariaLabel={copy.harnessLabel} value={control.id} placeholder={copy.harnessLabel} disabled={disabled}
      placement="above-end" onChange={control.select}
      options={[
        { value: "lcx", label: harnessName("lcx"), description: copy.harnessNative, icon: "agents" },
        { value: "omp", label: harnessName("omp"), description: copy.harnessExternal, icon: "shell" },
        { value: "agy", label: harnessName("agy"), description: copy.harnessExternal, icon: "shell" },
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
    : status === "idle" ? copy.harnessIdle : status === "running" ? copy.running : copy.harnessProtocol;
  const login = (status === "auth_required" || status === "setup_required") && (id === "omp" || id === "agy") ? id : null;
  return (
    <div className="harness-status">
      <span role="status">{text}{version && ` · ${version}`}</span>
      {(status === "ready" || status === "running") && <span>{copy.harnessExternal}</span>}
      {status === "untrusted" && <button type="button" className="btn btn-sm btn-secondary" disabled={busy} onClick={control.onTrust}>{copy.settingsTrust}</button>}
      {login && terminal && <button type="button" className="btn btn-sm btn-secondary" disabled={busy || Boolean(terminal.request)}
        onClick={() => terminal.open(login)} title={copy.harnessLogin} aria-label={`${copy.harnessLogin}: ${loginCommand(login)}`}>
        <Icon name="shell" size={14} /><code>{loginCommand(login)}</code>
      </button>}
      {status !== "running" && <button type="button" className="icon-btn is-sm" disabled={busy || status === "checking"}
        title={copy.harnessRefresh} aria-label={copy.harnessRefresh} onClick={control.refresh}><Icon name="refresh" size={14} /></button>}
    </div>
  );
}

/** The peer owns the choices and IDs, including replacement catalogs and unfamiliar select kinds. */
export function HarnessOptions({ control, copy, modelRef, busy }: {
  control: HarnessControls; copy: AppCopy; modelRef: Ref<ModelPickerHandle>; busy: boolean;
}) {
  return (
    <div className="harness-options">
      {control.options.map((option) => {
        const category = option.category || option.id;
        const model = category === "model" || option.id === "model";
        const mode = category === "mode" || option.id === "mode";
        const thinking = [category, option.id].some((value) => value === "thinking" || value === "thought_level");
        const name = model ? copy.modelSelect : mode ? copy.harnessMode : thinking ? copy.harnessThought : option.name || option.id;
        const choices = (option.options ?? []).map(({ value, name }) => ({ value, label: name || value }));
        const common = {
          ariaLabel: name, value: option.currentValue, placeholder: option.currentValue || name,
          disabled: busy || !control.ready || !choices.length, onChange: (value: string) => control.change(option.id, value),
        };
        return model ? (
          <ModelPicker key={option.id} {...common} ref={modelRef} options={choices} searchLabel={copy.modelSearch}
            emptyLabel={copy.noModelMatches} recentRefs={[]} recentLabel={copy.recentModels} />
        ) : (
          <MenuPicker key={option.id} {...common} collapsible placement="above-end"
            options={choices.map((item) => ({ ...item, icon: mode ? "tune" : thinking ? "effort" : "settings", description: name }))} />
        );
      })}
    </div>
  );
}
