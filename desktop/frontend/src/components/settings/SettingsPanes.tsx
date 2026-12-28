import { useMemo, useState, type ChangeEvent } from "react";
import { bridge } from "../../lib/bridge";
import { buildRows, databaseLabel, useBuildInfo, versionSummary } from "../../lib/build-info";
import { coreErrorKey } from "../../lib/core-errors";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { ThemePreference } from "../../lib/theme";
import type { AgentConcurrency, ConfigState, Health } from "../../types";
import { AppIcon, BrandMark } from "../brand/A1Mark";
import { ConfigWarnings } from "../config/ConfigWarnings";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DefaultModelFast } from "../provider/ModelFast";
import { IconButton } from "../primitives/IconButton";
import { DaemonSection } from "./DaemonSection";
import { DraftBar, draftBarLabels } from "./DraftBar";
import { useDraft } from "./draft-store";
import { ScopeTag } from "./ScopeTag";

export function GeneralPane({ locale, labels, workspace, themePreference, config, configFailed, onLocaleChange, onThemePreferenceChange, onOpenModels, onConfigChanged, onError }: {
  configFailed?: boolean;
  locale: Locale;
  labels: AppCopy;
  /** The project Settings belongs to: drafts are kept per project. */
  workspace: string;
  themePreference: ThemePreference;
  config: ConfigState;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onOpenModels: () => void;
  onConfigChanged: () => void;
  onError: (message: string) => void;
}) {
  const themeOption = (value: ThemePreference, icon: "system" | "light" | "dark", label: string) => ({
    value,
    title: label,
    label: <><Icon name={icon} size={14} />{label}</>,
  });
  const where = { globalPath: config.globalPath, workspace };
  return (
    <div className="pane general-pane">
      <section className="pane-section">
        <h4><Icon name="system" size={16} />{labels.appearance}<ScopeTag scope="local" labels={labels} where={where} /></h4>
        <div className="setting-row" data-setting="general.theme">
          <span>{labels.theme}</span>
          <SegmentedControl
            ariaLabel={labels.theme}
            value={themePreference}
            onChange={onThemePreferenceChange}
            options={[
              themeOption("system", "system", labels.appearanceSystem),
              themeOption("light", "light", labels.appearanceLight),
              themeOption("dark", "dark", labels.appearanceDark),
            ]}
          />
        </div>
        <div className="setting-row" data-setting="general.language">
          <span>{labels.languageLabel}</span>
          <SegmentedControl
            ariaLabel={labels.languageLabel}
            value={locale}
            onChange={onLocaleChange}
            options={[{ value: "zh-CN", label: "简体中文" }, { value: "en", label: "English" }]}
          />
        </div>
      </section>
      {!configFailed && <section className="pane-section">
        <h4><Icon name="model" size={16} />{labels.settingsDefaults}</h4>
        {/* Set where the model is configured (Models & providers), globally or for the project. */}
        <div className="setting-row" data-setting="general.defaultModel">
          <span>{labels.settingsDefaultModel}</span>
          <span className="setting-value">
            <span className="mono" title={config.model}>{config.model || labels.settingsNoDefaultModel}</span>
            <IconButton icon={<Icon name="expand" size={15} />} label={labels.settingsModels} onClick={onOpenModels} />
          </span>
        </div>
        <DefaultModelFast locale={locale} workspace={workspace} config={config} onConfigChanged={onConfigChanged} onError={onError} />
      </section>}
      <ConcurrencySection labels={labels} workspace={workspace} config={config} onConfigChanged={onConfigChanged} onError={onError} />
    </div>
  );
}

type ConcurrencyTexts = Record<keyof AgentConcurrency, string>;
const CONCURRENCY_KEYS: (keyof AgentConcurrency)[] = ["maxAgents", "maxChildrenPerParent"];
const sameTexts = (a: ConcurrencyTexts, b: ConcurrencyTexts) =>
  a.maxAgents === b.maxAgents && a.maxChildrenPerParent === b.maxChildrenPerParent;
const textsOf = (value: AgentConcurrency): ConcurrencyTexts =>
  ({ maxAgents: String(value.maxAgents), maxChildrenPerParent: String(value.maxChildrenPerParent) });

// Agent concurrency lives in the global configuration (ADR-0008). Core reads it at every run
// start, so a saved change applies to the next agent without reopening the project.
export function ConcurrencySection({ labels, workspace, config, onConfigChanged, onError }: {
  labels: AppCopy;
  workspace: string;
  config: ConfigState;
  onConfigChanged: () => void;
  onError: (message: string) => void;
}) {
  const state = config.concurrency;
  const { maxAgents, maxChildrenPerParent } = state.current;
  const baseline = useMemo(() => textsOf({ maxAgents, maxChildrenPerParent }), [maxAgents, maxChildrenPerParent]);
  // The draft keeps the typed text, so a field can be cleared and retyped; it is clamped on blur.
  const draft = useDraft({ project: workspace, editor: "concurrency", target: "global", baseline, equals: sameTexts });
  const [saving, setSaving] = useState(false);
  // The placeholder before Core's first answer has no bounds to edit against.
  if (state.max.maxAgents < 1) return null;

  const texts = draft.value;
  const label = (key: keyof AgentConcurrency) => (key === "maxAgents" ? labels.settingsMaxAgents : labels.settingsMaxChildren);
  const valid = (key: keyof AgentConcurrency) => {
    const raw = texts[key].trim();
    const n = Number(raw);
    return raw !== "" && Number.isInteger(n) && n >= 1 && n <= state.max[key];
  };
  const invalidKey = CONCURRENCY_KEYS.find((key) => !valid(key));
  const invalid = invalidKey
    ? fill(labels.settingsConcurrencyRange, { field: label(invalidKey), max: state.max[invalidKey] })
    : undefined;
  const defaults = textsOf(state.default);
  const change = (key: keyof AgentConcurrency) => (event: ChangeEvent<HTMLInputElement>) => {
    const text = event.target.value;
    draft.set((current) => ({ ...current, [key]: text }));
  };
  const clamp = (key: keyof AgentConcurrency) => () => draft.set((current) => {
    const raw = current[key].trim();
    const n = Math.round(Number(raw));
    const next = raw === "" || !Number.isFinite(n) ? state.current[key] : Math.min(Math.max(n, 1), state.max[key]);
    return { ...current, [key]: String(next) };
  });
  const save = async () => {
    setSaving(true);
    try {
      await bridge.saveConcurrency(config.globalDigest, { maxAgents: Number(texts.maxAgents), maxChildrenPerParent: Number(texts.maxChildrenPerParent) });
      // The reloaded configuration catches up with the draft, which then clears itself.
      onConfigChanged();
      return true;
    } catch (err) {
      const message = String(err);
      // Core wrote nothing on a conflict: reload so the user decides against the current file.
      if (coreErrorKey(message) === "conflict") onConfigChanged();
      onError(message);
      return false;
    } finally {
      setSaving(false);
    }
  };
  const step = (key: keyof AgentConcurrency, delta: number) => draft.set((current) => {
    const n = Math.round(Number(current[key] || state.current[key]));
    return { ...current, [key]: String(Math.min(state.max[key], Math.max(1, n + delta))) };
  });
  const row = (key: keyof AgentConcurrency, hint: string) => (
    <div className="setting-row">
      <span className="setting-list-main">
        <span>{label(key)}</span>
        <span className="pane-hint">{fill(hint, { value: state.default[key] })}</span>
      </span>
      <div className="number-stepper">
        <IconButton icon={<Icon name="minus" size={14} />} label={fill(labels.stepDown, { field: label(key) })}
          disabled={saving || Number(texts[key]) <= 1} onClick={() => step(key, -1)} />
        <input
          className="concurrency-input"
          type="number"
          min={1}
          max={state.max[key]}
          step={1}
          disabled={saving}
          aria-label={label(key)}
          aria-invalid={!valid(key)}
          value={texts[key]}
          onChange={change(key)}
          onBlur={clamp(key)}
        />
        <IconButton icon={<Icon name="plus" size={14} />} label={fill(labels.stepUp, { field: label(key) })}
          disabled={saving || Number(texts[key]) >= state.max[key]} onClick={() => step(key, 1)} />
      </div>
    </div>
  );

  return (
    <section className="pane-section" aria-labelledby="settings-concurrency" data-setting="general.concurrency">
      <h4 id="settings-concurrency">
        <Icon name="agents" size={16} />{labels.settingsConcurrency}
        <ScopeTag scope="global" labels={labels} where={{ globalPath: config.globalPath, workspace }} />
      </h4>
      {row("maxAgents", labels.settingsMaxAgentsHint)}
      {row("maxChildrenPerParent", labels.settingsMaxChildrenHint)}
      <p className="pane-hint">{labels.settingsConcurrencyNote}</p>
      <DraftBar
        labels={draftBarLabels(labels)}
        dirty={draft.dirty}
        saving={saving}
        invalid={invalid}
        effect={labels.effectNextRun}
        onSave={save}
        onDiscard={draft.discard}
        onRestoreDefaults={() => draft.set(defaults)}
        restoreDisabled={sameTexts(texts, defaults)}
      />
    </section>
  );
}

export function WorkspacePane({ labels, workspace, config, trusting, onTrust }: {
  labels: AppCopy;
  workspace: string;
  config: ConfigState;
  trusting: boolean;
  onTrust: () => void;
}) {
  if (!workspace) return <p className="pane-intro">{labels.settingsNoProject}</p>;
  return (
    <div className="pane">
      <div className={`trust-card ${config.trusted ? "is-trusted" : ""}`}>
        <Icon name={config.trusted ? "verified" : "lock"} size={18} />
        <div>
          <strong>{config.trusted ? labels.settingsTrusted : labels.settingsUntrusted}</strong>
          <p>{config.trusted ? labels.settingsTrustedBody : labels.settingsUntrustedBody}</p>
          <p className="mono muted">{config.workspacePath || workspace}</p>
          {!config.trusted && (
            <div className="editor-actions">
              <Button size="sm" variant="primary" disabled={trusting} onClick={onTrust}>
                {trusting ? labels.configTrusting : labels.configTrustWorkspace}
              </Button>
            </div>
          )}
          <p className="muted">{labels.configTrustHint}</p>
        </div>
      </div>
      <ConfigWarnings labels={labels} warnings={config.warnings} trusting={trusting} onTrust={onTrust} />
      {config.globalPath && (
        <section className="pane-section">
          <h4>{labels.settingsGlobalConfig}</h4>
          <p className="mono muted">{config.globalPath}</p>
        </section>
      )}
    </div>
  );
}

export function AboutPane({ labels, locale, health, workspace, onError }: {
  labels: AppCopy;
  locale: Locale;
  health?: Health;
  workspace: string;
  onError: (message: string) => void;
}) {
  const build = useBuildInfo();
  const [copied, setCopied] = useState(false);
  const rows = build
    ? buildRows(build, labels, locale)
    : [{ key: "app", label: labels.aboutVersion, value: "—" }];
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(versionSummary(build, labels, locale, workspace, health?.database));
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      onError(String(err));
    }
  };
  return (
    <div className="pane about-pane">
      <section className="about-hero">
        <AppIcon size={96} />
        <div>
          <h4>LumenCortex</h4>
          <p className="muted">{labels.tagline}</p>
        </div>
      </section>
      <section className="pane-section">
        {rows.map((row) => (
          <div key={row.key} className="setting-row">
            <span>{row.label}</span>
            <span className="mono muted">{row.value}</span>
          </div>
        ))}
        <div className="setting-row"><span>{labels.aboutWorkspace}</span><span className="mono muted">{workspace || "—"}</span></div>
        <div className="setting-row"><span>{labels.aboutDatabase}</span><span className="mono muted">{databaseLabel(labels, workspace, health?.database)}</span></div>
      </section>
      <DaemonSection labels={labels} />
      <div className="editor-actions">
        <Button size="sm" variant="ghost" icon={<Icon name="copy" size={13} />} onClick={() => void copy()}>
          {copied ? labels.aboutCopiedVersion : labels.aboutCopyVersion}
        </Button>
      </div>
      <section className="pane-section">
        <h4>{labels.aboutIdentity}</h4>
        <p className="pane-intro">{labels.aboutIdentityNote}</p>
        <div className="icon-specimens">
          <figure><AppIcon size={128} /><figcaption>128</figcaption></figure>
          <figure className="small"><AppIcon size={64} /><AppIcon size={32} /><AppIcon size={16} /><figcaption>64 · 32 · 16</figcaption></figure>
          <figure className="small mark"><BrandMark size={48} variant="glass" /><BrandMark size={20} /><figcaption>glass · flat</figcaption></figure>
        </div>
      </section>
    </div>
  );
}
