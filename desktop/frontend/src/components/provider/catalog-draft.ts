import { isScalar, parseDocument, stringify, visit } from "yaml";
import schema from "../../../../docs/lumencortex.schema.json";
import type { AgentEffort, AgentModelItem, ProviderCatalog, ProviderPackage, RoleChain } from "../../types";

export const standardRoles = ["default", "slow", "plan", "task", "smol"];
export const roleName = new RegExp(schema.properties.roles.propertyNames.pattern);
const candidate = new RegExp(schema.$defs.candidate.pattern);
const apiKeyReference = new RegExp(schema.$defs.provider.properties.settings.properties.apiKey.pattern);

const anthropicTiers = schema.$defs.serviceTier.enum.filter((tier) => !tier || tier === "none" || tier === "priority");

export function tierChoices(pkg?: ProviderPackage) {
  if (pkg && !schema.$defs.provider.properties.package.enum.includes(pkg)) return [""];
  return pkg === "anthropic-messages" ? anthropicTiers : schema.$defs.serviceTier.enum;
}

export function cacheChoices(pkg?: ProviderPackage) {
  const unsupported = pkg === "anthropic-messages" ? "24h" : "1h";
  return schema.$defs.promptCache.enum.filter((policy) => policy !== unsupported);
}

export function candidates(chain: RoleChain | undefined, catalog: ProviderCatalog): AgentModelItem[] {
  if (!chain) return [];
  return (Array.isArray(chain) ? chain : [chain]).map((value) => {
    const [provider, key] = value.split("/");
    if (Object.hasOwn(catalog.providers[provider]?.models ?? {}, key)) return { model: value };
    const index = value.lastIndexOf(":");
    const effort = value.slice(index + 1);
    return index > value.indexOf("/") && schema.$defs.effortRequest.enum.includes(effort)
      ? { model: value.slice(0, index), effort: effort as AgentEffort } : { model: value };
  });
}

export function withRole(catalog: ProviderCatalog, role: string, entries: AgentModelItem[]): ProviderCatalog {
  const roles = { ...catalog.roles };
  const chain = entries.map(({ model, effort }) => effort ? `${model}:${effort}` : model);
  if (chain.length) roles[role] = chain.length === 1 ? chain[0] : chain;
  else delete roles[role];
  return { ...catalog, roles: Object.keys(roles).length ? roles : undefined };
}

/** Follow a rename without overwriting the order or effort of any role. */
export function renameRoleModels(catalog: ProviderCatalog, rename: (model: string) => string) {
  for (const [name, chain] of Object.entries(catalog.roles ?? {})) {
    const next = candidates(chain, catalog).map(({ model, effort }) => rename(model) + (effort ? `:${effort}` : ""));
    catalog.roles![name] = Array.isArray(chain) ? next : next[0];
  }
}

export function catalogText(catalog: ProviderCatalog, yaml: boolean): string {
  return yaml ? stringify(catalog, { lineWidth: 0 }) : JSON.stringify(catalog, null, 2);
}

// Only the editable subset is sent through Wails. Reject unknown keys *before* the Go DTO
// decoder can discard them, and never include raw parser diagnostics (possibly a key) in errors.
type RecordValue = Record<string, unknown>;
function object(value: unknown, allowed?: string[]): value is RecordValue {
  return value !== null && typeof value === "object" && !Array.isArray(value) &&
    (!allowed || Object.keys(value).every((key) => allowed.includes(key)));
}
function optionalString(value: unknown) { return value === undefined || typeof value === "string"; }
function validProvider(provider: unknown, inherited?: ProviderPackage) {
  if (!object(provider, ["name", "package", "settings", "models"]) || !optionalString(provider.name) || !optionalString(provider.package)) return false;
  const settings = provider.settings;
  const pkg = (provider.package || inherited) as ProviderPackage | undefined;
  const tiers = tierChoices(pkg);
  const cache = cacheChoices(pkg);
  if (settings !== undefined) {
    if (!object(settings, ["baseURL", "endpoint", "apiKey", "serviceTier", "promptCache"]) || !Object.values(settings).every(optionalString)) return false;
    if (settings.promptCache !== undefined && !cache.includes(String(settings.promptCache))) return false;
    if (settings.apiKey !== undefined && !apiKeyReference.test(String(settings.apiKey))) return false;
    if (settings.serviceTier !== undefined && !tiers.includes(String(settings.serviceTier))) return false;
  }
  if (provider.models === undefined) return true;
  if (!object(provider.models)) return false;
  return Object.values(provider.models).every((model) => {
    if (!object(model, ["name", "modelID", "serviceTier", "promptCache", "limit", "reasoning"]) || !optionalString(model.name) || !optionalString(model.modelID)) return false;
    if (model.promptCache !== undefined && (typeof model.promptCache !== "string" || !cache.includes(model.promptCache))) return false;
    if (model.serviceTier !== undefined && (typeof model.serviceTier !== "string" || !tiers.includes(model.serviceTier))) return false;
    if (model.limit !== undefined && (!object(model.limit, ["context", "output"]) || !Object.values(model.limit).every((n) => typeof n === "number" && Number.isSafeInteger(n) && n > 0))) return false;
    if (model.reasoning === undefined) return true;
    if (!object(model.reasoning, ["format", "efforts"]) || !optionalString(model.reasoning.format)) return false;
    const efforts = model.reasoning.efforts;
    return efforts === undefined || (Array.isArray(efforts) && efforts.every((level) => schema.$defs.effort.enum.includes(level)));
  });
}

export function parseCatalog(text: string, yaml: boolean, packages?: ReadonlyMap<string, ProviderPackage> | null): ProviderCatalog | undefined {
  try {
    if (text.length > 1024 * 1024) return;
    // JSON.parse enforces JSON syntax for legacy files. The syntax tree also catches duplicate
    // keys, non-string mapping keys, tags and alias expansion before conversion to JS objects.
    if (!yaml) JSON.parse(text);
    const doc = parseDocument(text, { prettyErrors: false, schema: yaml ? "core" : "json", logLevel: "silent" });
    if (doc.errors.length || doc.warnings.length) return;
    visit(doc, {
      Alias() { throw new Error("unsupported alias"); },
      Value(_, node) {
        if (node.anchor || node.tag) throw new Error("unsupported YAML annotation");
      },
      Pair(_, { key }) {
        if (!isScalar(key) || typeof key.value !== "string" || key.value === "<<") throw new Error("invalid mapping key");
      },
    });
    const raw: unknown = doc.toJS({ maxAliasCount: 0 });
    if (!object(raw, yaml ? ["$schema", "roles", "providers"] : ["$schema", "model", "roles", "providers"]) || !optionalString(raw.$schema) || !optionalString(raw.model)) return;
    if (!object(raw.providers) || !Object.entries(raw.providers).every(([id, entry]) => validProvider(entry, packages?.get(id)))) return;
    if (raw.roles !== undefined) {
      if (!object(raw.roles)) return;
      for (const [name, value] of Object.entries(raw.roles)) {
        const chain = Array.isArray(value) ? value : [value];
        if (!roleName.test(name) || !chain.length || new Set(chain).size !== chain.length || !chain.every((item) => typeof item === "string" && candidate.test(item))) return;
      }
    }
    return raw as ProviderCatalog;
  } catch {
    return;
  }
}
