import { useContext, useMemo, type Ref } from "react";
import { HarnessContext, harnessName, harnessOptionKind, type HarnessControls } from "../../app/hooks/useHarness";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { ProviderMark } from "../brand/ServiceMark";
import { Icon } from "../primitives/Icon";
import { HarnessTerminalContext, loginCommand } from "../terminal/harness-login";
import { ModelPicker, type ModelPickerHandle, type PickerOption } from "./ComposerPickers";
import type { ComposerCopy } from "./Composer";
import { MenuPicker } from "./MenuPicker";
import "./harness.css";

function primaryModel(control: HarnessControls) {
  return control.options.find((option) => harnessOptionKind(option.id, option.category) === "model");
}

/** Direct executor selection remains available for peers without a model list or needing setup. */
function ProviderChoices({ copy, control, close }: { copy: AppCopy; control: HarnessControls & { busy: boolean }; close: () => void }) {
  if (control.pinned) return <div className="provider-fixed">
    <Icon name="lock" size={12} /><bdi>{harnessName(control.id, control.registry)}</bdi><span>{copy.harnessPinned}</span>
  </div>;
  return <div className="model-routes" role="group" aria-label={copy.modelRoute}>
    {control.canInteract && <button type="button" aria-label={copy.harnessRefreshModels} title={copy.harnessRefreshModels}
      disabled={control.busy || control.directory.refreshing === "all"} onClick={() => control.refreshCatalog("all")}>
      <Icon name="refresh" size={14} />
    </button>}
    {["lcx", ...control.registry.map(({ id }) => id)].map((id) => (
      <button key={id} type="button" aria-pressed={id === control.id} disabled={control.busy}
        title={id === "lcx" ? copy.harnessNative : `${id} · ${copy.harnessExternal}`}
        onClick={() => { close(); if (control.id !== id) control.select(id); }}>
        <ProviderMark provider={id} size={13} fallback={<Icon name={id === "lcx" ? "agents" : "shell"} size={13} />} />
        <bdi>{harnessName(id, control.registry)}</bdi>
      </button>
    ))}
    {control.registryFailed && <button type="button" onClick={() => { close(); control.reloadRegistry(); }}>
      <Icon name="refresh" size={13} />{copy.harnessRegistryUnavailable}
    </button>}
    {control.canInteract && (control.directory.refreshing || control.directory.failed) &&
      <span role="status">{control.directory.refreshing ? copy.harnessLoadingModels : copy.harnessCatalogFailed}</span>}
  </div>;
}

export function RoutedModel({ copy, pickerRef, models, value, recent, pending, disabled, onChange, onSettings }: {
  copy: ComposerCopy; pickerRef: Ref<ModelPickerHandle>; models: PickerOption[]; value: string; recent: string[];
  pending?: boolean; disabled: boolean; onChange: (value: string) => void; onSettings: () => void;
}) {
  const control = useContext(HarnessContext);
  const peer = control?.external ? control : null;
  const model = peer && primaryModel(peer);
  const fixedPeer = peer?.pinned ? peer.id : undefined;
  const entries = control?.directory.entries;
  const name = peer ? entries?.find((entry) => entry.harness === peer.id)?.label || harnessName(peer.id, peer.registry) : undefined;
  const choices = useMemo(() => {
    if (fixedPeer) {
      const source = { harness: fixedPeer, selector: model?.id ?? "" };
      return (model?.options ?? []).map(({ value, name }) => ({ value, label: name || value, source, disabled: !peer?.ready }));
    }
    if (!entries?.length || !control?.canInteract) return models;
    const rows: PickerOption[] = [];
    for (const { harness, label, status, configOptions } of entries) {
      if (status !== "ready") continue;
      const model = configOptions?.find((option) => harnessOptionKind(option.id, option.category) === "model");
      if (!model?.options?.length) continue;
      const source = { harness, selector: model.id };
      const group = label.toLowerCase() === harness ? label : `${label} · ${harness}`;
      for (const { name, value } of model.options) rows.push({ value, label: name || value, group, source });
    }
    if (!rows.length) return models;
    const native = models.map((item) => ({ ...item, group: item.group ? `LumenCortex · ${item.group}` : "LumenCortex" }));
    return [...native, ...rows];
  }, [models, entries, control?.canInteract, fixedPeer, model?.id, model?.options, peer?.ready]);
  return <ModelPicker ref={pickerRef} ariaLabel={copy.modelSelect}
    peer={peer ? { harness: peer.id, selector: model?.id, label: name || peer.id } : undefined}
    route={control ? (close) => <ProviderChoices control={control} copy={copy} close={close} /> : undefined}
    onOpen={() => control?.refreshCatalog("stale")}
    value={peer ? model?.currentValue ?? "" : value} options={choices}
    placeholder={model?.currentValue || name || copy.noModels} searchLabel={copy.modelSearch}
    emptyLabel={peer && !choices.length ? peer.status === "checking" ? copy.harnessChecking : copy.harnessDiscover : copy.noModelMatches}
    recentLabel={copy.recentModels} recentRefs={fixedPeer ? noRecent : recent}
    pagination={{ previous: copy.harnessPrevious, next: copy.harnessNext }}
    pendingLabel={!peer && pending ? copy.modelPending : undefined} disabled={disabled}
    onChange={(next, source) => {
      if (source) {
        if (fixedPeer) peer?.change(source.selector, next);
        else control?.selectModel(source.harness, source.selector, next);
      } else {
        if (peer) peer.select("lcx");
        onChange(next);
      }
    }}
    footer={fixedPeer ? undefined : { label: copy.providerSettings, onSelect: onSettings }} />;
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
type OptionProps = { control: HarnessControls; copy: AppCopy; busy: boolean };

/** The peer owns the choices and IDs, including normalized booleans and legacy mode/model IDs. */
export function HarnessOptions(props: OptionProps) {
  const primary = primaryModel(props.control);
  return <div className="harness-options">
    {props.control.options.map((option) => option === primary ? null : <Option key={option.id} {...props} option={option} />)}
  </div>;
}

function Option({ option, control, copy, busy }: OptionProps & { option: HarnessControls["options"][number] }) {
  const kind = harnessOptionKind(option.id, option.category);
  const model = kind === "model";
  const mode = kind === "mode";
  const thinking = kind === "thought_level";
  const name = model ? copy.modelSelect : mode ? copy.harnessMode : thinking ? copy.harnessThought : option.name || option.id;
  const searchable = model || (option.options?.length ?? 0) > 128;
  const choices = useMemo(() => (option.options ?? []).map(({ value, name: label }) => ({
    value, label: label || value, description: searchable ? undefined : name,
    icon: model ? undefined : mode ? "tune" as const : thinking ? "effort" as const : "settings" as const,
  })), [option.options, model, mode, thinking, searchable, name]);
  const common = {
    ariaLabel: name, value: option.currentValue, placeholder: option.currentValue || name, options: choices,
    disabled: busy || !control.ready || !choices.length, onChange: (value: string) => control.change(option.id, value),
  };
  return searchable ? (
    <ModelPicker {...common} searchLabel={model ? copy.modelSearch : copy.harnessSearch}
      pagination={{ previous: copy.harnessPrevious, next: copy.harnessNext }}
      emptyLabel={model ? copy.noModelMatches : copy.noMatches} recentRefs={noRecent} recentLabel={copy.recentModels} />
  ) : <MenuPicker {...common} collapsible placement="above-end" />;
}
