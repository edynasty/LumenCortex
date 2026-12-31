import { useContext, useMemo, type Ref } from "react";
import { HarnessContext, harnessName, harnessOptionKind, type HarnessControls } from "../../app/hooks/useHarness";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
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

type RouteProps = { copy: AppCopy; control: HarnessControls & { busy: boolean }; source?: string };

function ProviderChoices({ copy, control, source, browse }: RouteProps & { browse: (id: string) => void }) {
  // Catalog rows may arrive before the registry. Registered peers without a catalog are still
  // browsable, but only an explicit choice in the right pane may start discovery.
  const sources = new Map([["lcx", harnessName("lcx")]]);
  for (const { id, label } of control.registry) sources.set(id, label || id);
  for (const { harness, label, status } of control.directory.entries) {
    if (status === "ready" && !sources.has(harness)) sources.set(harness, label || harness);
  }
  return <div className="model-routes" role="group" aria-label={copy.modelRoute}>
    {Array.from(sources, ([id, label]) => (
      <button key={id} type="button" className="icon-btn" aria-label={label} aria-pressed={id === source} disabled={control.busy}
        title={`${label} · ${id === "lcx" ? copy.harnessNative : `${id} · ${copy.harnessExternal}`}`}
        onClick={() => browse(id)}>
        <ProviderMark provider={id} name={label} size={17} fallback={<Icon name={id === "lcx" ? "agents" : "shell"} size={17} />} />
      </button>
    ))}
  </div>;
}

function SourceHeading({ copy, control, source, returnToNative }: RouteProps & { returnToNative?: () => void }) {
  if (control.pinned) return <div className="provider-fixed">
    <Icon name="lock" size={12} /><bdi>{harnessName(control.id, control.registry)}</bdi><span>{copy.harnessPinned}</span>
  </div>;
  const { refreshing, failed, entries } = control.directory;
  const name = source ? entries.find((entry) => entry.harness === source)?.label || harnessName(source, control.registry) : copy.harnessAllSources;
  const status = refreshing ? copy.harnessLoadingModels : failed ? copy.harnessCatalogFailed : undefined;
  return <div className="model-source-heading">
    <div>
      <bdi title={name}>{name}</bdi>
      {returnToNative && <button type="button" className="btn btn-sm btn-secondary" disabled={control.busy} onClick={returnToNative}>
        {fill(copy.harnessUse, { name: harnessName("lcx") })}
      </button>}
      {control.canInteract && status && <span role="status" title={status}>{status}</span>}
      {control.canInteract && <button type="button" className="icon-btn" aria-label={copy.harnessRefreshModels} title={copy.harnessRefreshModels}
        disabled={control.busy || refreshing === "all"} onClick={() => control.refreshCatalog("all")}>
        <Icon name="refresh" size={14} />
      </button>}
    </div>
    {control.registryFailed && <button type="button" className="link-btn" disabled={control.busy} onClick={control.reloadRegistry}>
      <Icon name="refresh" size={13} />{copy.harnessRegistryUnavailable}
    </button>}
  </div>;
}

/** A peer need not publish a model selector. Preserve its explicit setup/login path, even when
 * the shared catalog is unavailable. Never use a directory default as a permission choice. */
function EmptySource({ copy, control, source, close }: RouteProps & { source: string; close: () => void }) {
  const native = source === "lcx";
  const selected = source === control.id;
  const status = !control.canInteract ? "untrusted" : selected ? control.status
    : control.directory.entries.find((entry) => entry.harness === source)?.status;
  const reason = native ? copy.noModels : status === "auth_required" ? copy.harnessAuth : status === "setup_required" ? copy.harnessSetup
    : status === "missing" ? copy.harnessMissing : status === "untrusted" ? copy.harnessTrust : status === "checking" ? copy.harnessChecking
    : status === "protocol_error" ? copy.harnessProtocol : copy.harnessNoModels;
  const available = native || control.registry.some(({ id }) => id === source);
  return <div className="popover-empty model-empty">
    <p role="status">{reason}</p>
    {!selected && available && <button type="button" className="btn btn-sm btn-secondary" disabled={control.busy}
      onClick={() => { close(); control.select(source); }}>
      {fill(copy.harnessUse, { name: harnessName(source, control.registry) })}
    </button>}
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
    return rows.length ? models.concat(rows) : models;
  }, [models, entries, control?.canInteract, fixedPeer, model?.id, model?.options, peer?.ready]);
  return <ModelPicker ref={pickerRef} ariaLabel={copy.modelSelect}
    peer={peer ? { harness: peer.id, selector: model?.id, label: name || peer.id } : undefined}
    route={control ? {
      nativeLabel: harnessName("lcx"),
      rail: control.pinned ? undefined : (source, browse) => <ProviderChoices control={control} copy={copy} source={source} browse={browse} />,
      header: (source, close) => <SourceHeading control={control} copy={copy} source={source}
        returnToNative={source === "lcx" && peer && models.length > 0 && models.every(m => m.disabled)
          ? () => { close(); peer.select("lcx"); } : undefined} />,
      empty: (source, close) => <EmptySource control={control} copy={copy} source={source} close={close} />,
    } : undefined}
    onOpen={() => control?.refreshCatalog("stale")}
    value={peer ? model?.currentValue ?? "" : value} options={choices}
    placeholder={model?.currentValue || name || copy.noModels} searchLabel={copy.modelSearch}
    emptyLabel={fixedPeer && !choices.length ? peer?.status === "checking" ? copy.harnessChecking : copy.harnessDiscover : copy.noModelMatches}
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
