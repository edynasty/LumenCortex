import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ModelInfo, ProviderCatalog } from "../../types";
import { AgentModelList, type AgentModelOption } from "../agents/AgentModelList";
import "../agents/agents.css";
import { Icon } from "../primitives/Icon";
import { candidates, roleName, standardRoles, withRole } from "./catalog-draft";
import { providerCopy, type ProviderLocale } from "./provider-copy";

/** The form and advanced text share one versioned draft. No second set of role assignments. */
export function RoleEditor({ locale, catalog, models, workspace, labels, disabled, onChange }: {
  locale: ProviderLocale;
  catalog: ProviderCatalog;
  models: ModelInfo[];
  workspace: boolean;
  labels: AppCopy;
  disabled: boolean;
  onChange: (catalog: ProviderCatalog) => void;
}) {
  const t = providerCopy[locale];
  const id = useId();
  const [selection, select] = useState("default");
  const [custom, setCustom] = useState("");
  const names = new Set([...standardRoles, ...Object.keys(catalog.roles ?? {}).sort()]);
  // The empty tab names a role only once its first candidate is added. Empty chains are invalid.
  const tabs = [...names, ""];
  const active = selection && !names.has(selection) ? "default" : selection;
  const role = active || custom.trim();
  const error = active || !custom ? "" : !roleName.test(role) ? labels.roleInvalid : names.has(role) ? t.roleExists : "";
  const chain = active && Object.hasOwn(catalog.roles ?? {}, active) ? candidates(catalog.roles?.[active], catalog) : [];
  const focusTab = useRef(false);
  useLayoutEffect(() => {
    if (focusTab.current) document.getElementById(`${id}-tab-${active}`)?.focus();
    focusTab.current = false;
  }, [active, id]);

  function moveTab(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const last = tabs.length - 1;
    const next = event.key === "ArrowRight" ? (index === last ? 0 : index + 1)
      : event.key === "ArrowLeft" ? (index === 0 ? last : index - 1)
      : event.key === "Home" ? 0 : event.key === "End" ? last : -1;
    if (next < 0) return;
    event.preventDefault();
    if (next === index) return;
    focusTab.current = true;
    select(tabs[next]);
  }
  const known = new Map(models.map((model) => [model.ref, model]));
  const available = new Map<string, AgentModelOption>();
  for (const [providerId, provider] of Object.entries(catalog.providers)) {
    for (const [id, model] of Object.entries(provider.models ?? {})) {
      const ref = `${providerId}/${id}`;
      const info = known.get(ref);
      if (info && !info.toolCalling) continue;
      available.set(ref, { value: ref, label: ref, modelID: model.modelID || info?.modelID, efforts: model.reasoning?.efforts ?? info?.efforts });
    }
  }
  if (workspace) {
    for (const { ref, modelID, efforts, toolCalling } of models) {
      if (toolCalling && !available.has(ref)) available.set(ref, { value: ref, label: ref, modelID, efforts });
    }
  }
  return (
    <div className="provider-roles">
      <div className="field">
        <span className="field-label">{labels.modelRole}</span>
        <div className="provider-role-tabs" role="tablist" aria-label={labels.modelRole}>
          {tabs.map((name, index) => (
            <button
              key={name}
              type="button"
              role="tab"
              id={`${id}-tab-${name}`}
              aria-controls={`${id}-panel`}
              aria-selected={active === name}
              tabIndex={active === name ? 0 : -1}
              onClick={() => select(name)}
              onKeyDown={(event) => moveTab(event, index)}
            >
              {name ? `@${name}` : <><Icon name="plus" size={13} />{t.newRole}</>}
            </button>
          ))}
        </div>
      </div>
      <div className="provider-role-panel" role="tabpanel" id={`${id}-panel`} aria-labelledby={`${id}-tab-${active}`}>
        {!active && (
          <div className="field">
            <label htmlFor={`${id}-name`} className="field-label">{labels.roleCustom}</label>
            <input
              id={`${id}-name`}
              className="input mono"
              value={custom}
              disabled={disabled}
              autoComplete="off"
              spellCheck={false}
              aria-invalid={Boolean(error)}
              aria-describedby={`${id}-hint`}
              onChange={(event) => setCustom(event.target.value)}
            />
            <span id={`${id}-hint`} className={`field-help${error ? " is-error" : ""}`} aria-live="polite">
              {error || (available.size ? t.roleCreateHint : labels.noModels)}
            </span>
          </div>
        )}
        <AgentModelList
          key={active}
          roleChain
          labels={labels}
          models={Array.from(available.values())}
          recentModelRefs={[]}
          candidates={chain}
          efforts={chain.map(({ model }) => available.get(model)?.efforts)}
          readOnly={disabled || !role || Boolean(error)}
          onChange={(entries) => {
            onChange(withRole(catalog, role, entries));
            if (!active || (!entries.length && !standardRoles.includes(role))) {
              focusTab.current = true;
              select(entries.length ? role : "default");
              if (!active) setCustom("");
            }
          }}
        />
      </div>
    </div>
  );
}
