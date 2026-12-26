import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ModelInfo, ProviderCatalog } from "../../types";
import { AgentModelList } from "../agents/AgentModelList";
import "../agents/agents.css";
import { DesktopSelect } from "../primitives/Select";
import { candidates, roleName, standardRoles, withRole } from "./catalog-draft";

/** The form and advanced text share one versioned draft. No second set of role assignments. */
export function RoleEditor({ catalog, models, workspace, labels, disabled, onChange }: {
  catalog: ProviderCatalog;
  models: ModelInfo[];
  workspace: boolean;
  labels: AppCopy;
  disabled: boolean;
  onChange: (catalog: ProviderCatalog) => void;
}) {
  const [selection, select] = useState("default");
  const [custom, setCustom] = useState("");
  const names = [...new Set([...standardRoles, ...Object.keys(catalog.roles ?? {}).sort()])];
  const role = selection || custom.trim();
  const valid = roleName.test(role);
  const chain = valid && Object.hasOwn(catalog.roles ?? {}, role) ? candidates(catalog.roles?.[role], catalog) : [];
  const known = new Map(models.map((model) => [model.ref, model]));
  const available = new Map<string, { value: string; label: string; efforts?: string[] }>();
  for (const [providerId, provider] of Object.entries(catalog.providers)) {
    for (const [id, model] of Object.entries(provider.models ?? {})) {
      const ref = `${providerId}/${id}`;
      const info = known.get(ref);
      if (info && !info.toolCalling) continue;
      available.set(ref, { value: ref, label: ref, efforts: model.reasoning?.efforts ?? info?.efforts });
    }
  }
  if (workspace) {
    for (const { ref, efforts, toolCalling } of models) {
      if (toolCalling && !available.has(ref)) available.set(ref, { value: ref, label: ref, efforts });
    }
  }
  return (
    <div className="provider-roles">
      <div className="field">
        <span className="field-label">{labels.modelRole}</span>
        <DesktopSelect
          ariaLabel={labels.modelRole}
          value={selection}
          placeholder={labels.roleCustom}
          options={[...names.map((name) => ({ value: name, label: `@${name}` })), { value: "", label: labels.roleCustom }]}
          onChange={select}
        />
      </div>
      {!selection && (
        <label className="field">
          <span className="field-label">{labels.roleCustom}</span>
          <input className="input" value={custom} aria-invalid={Boolean(custom && !valid)} onChange={(event) => setCustom(event.target.value)} />
          {custom && !valid && <span className="field-help is-error">{labels.roleInvalid}</span>}
        </label>
      )}
      <AgentModelList
        roleChain
        labels={labels}
        models={Array.from(available.values())}
        recentModelRefs={[]}
        candidates={chain}
        efforts={chain.map(({ model }) => available.get(model)?.efforts)}
        readOnly={disabled || !valid}
        onChange={(entries) => {
          onChange(withRole(catalog, role, entries));
          if (entries.length) select(role);
          else if (!standardRoles.includes(role)) select("default");
        }}
      />
    </div>
  );
}
