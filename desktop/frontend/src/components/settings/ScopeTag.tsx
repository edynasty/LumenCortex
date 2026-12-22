import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import type { SettingScope } from "./settings-registry";

/** The files a scope's values are kept in: the global configuration's path and the open project. */
export type ScopeWhere = { globalPath: string; workspace: string };

const ICON: Record<SettingScope, IconName> = { local: "local", global: "global", project: "project" };

export function scopeLabel(scope: SettingScope, labels: AppCopy): string {
  return scope === "local" ? labels.scopeLocal : scope === "global" ? labels.scopeGlobal : labels.scopeProject;
}

/** Where a scope keeps its values, for the tag's tooltip (module-1-shell DESIGN §7.7). */
export function scopeLocation(scope: SettingScope, labels: AppCopy, where: ScopeWhere): string {
  if (scope === "local") return labels.scopeLocalHint;
  if (scope === "global") return fill(labels.scopeGlobalHint, { path: where.globalPath || "~/.config/lumencortex" });
  return fill(labels.scopeProjectHint, { path: where.workspace || "—" });
}

/** Where a setting is kept, as an icon and a word; the tooltip names the place. */
export function ScopeTag({ scope, labels, where }: { scope: SettingScope; labels: AppCopy; where: ScopeWhere }) {
  return (
    <span className="badge scope-tag" title={scopeLocation(scope, labels, where)}>
      <Icon name={ICON[scope]} size={12} />
      {scopeLabel(scope, labels)}
    </span>
  );
}
