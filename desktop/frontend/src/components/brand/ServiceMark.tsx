import { useId, type ReactNode } from "react";
import { Icon } from "../primitives/Icon";
import { serviceArtwork } from "./service-artwork";
import "./service-marks.css";

type Brand = keyof typeof serviceArtwork;

// Match identities, never wire protocols: any gateway can speak OpenAI Compatible.
const services: Record<string, Brand> = {
  lumencortex: "lcx", "cursor-agent": "cursor", "jetbrains junie": "junie", "junie-cli": "junie",
  "openai-responses": "openai", "openai responses": "openai", "api.openai.com": "openai",
  "api.anthropic.com": "anthropic", "claude-code": "claude",
  "api.deepseek.com": "deepseek", "deepseek-ai": "deepseek", "openrouter.ai": "openrouter",
  "google-ai-ultra": "gemini", "google-ai-studio": "gemini", "generativelanguage.googleapis.com": "gemini",
  "z-ai": "zai", "z.ai": "zai", glm: "zai", "api.z.ai": "zai",
  moonshot: "kimi", moonshotai: "kimi", "api.moonshot.cn": "kimi", "api.moonshot.ai": "kimi",
  xai: "grok", "x.ai": "grok", "api.x.ai": "grok", agy: "antigravity",
};

function serviceBrand(value?: string): Brand | undefined {
  if (!value) return;
  const key = value.trim().toLowerCase();
  if (Object.hasOwn(serviceArtwork, key)) return key as Brand;
  // Multiple routes can point at the same named gateway, e.g. Local Sub2API (Anthropic).
  if (/^(?:local[ -])?sub2api(?: \([^)]+\))?$/.test(key)) return "sub2api";
  return Object.hasOwn(services, key) ? services[key] : undefined;
}

// Routed IDs can have several namespaces, e.g. combo/anthropic/claude-opus-5-6.
// Only examine the final model identity, not a display label, gateway or arbitrary substring.
function modelBrand(id: string): Brand | undefined {
  const leaf = id.slice(id.lastIndexOf("/") + 1).trim().toLowerCase();
  const family = /^[a-z]+(?=$|[\d._:@-])/.exec(leaf)?.[0];
  switch (family) {
    case "chatgpt": case "gpt": return "openai";
    case "o": return /^o[134](?:$|[-.:])/.test(leaf) ? "openai" : undefined;
    case "glm": case "chatglm": return "zai";
    case "llama": return "meta";
    case "claude": case "deepseek": case "gemini": case "qwen": case "kimi":
    case "codex": case "grok": case "mistral": case "minimax": return family;
  }
}

function Mark({ brand, size }: { brand: Brand; size: number }) {
  const id = useId().replace(/:/g, "");
  const artwork = serviceArtwork[brand];
  return (
    <svg aria-hidden="true" focusable="false" data-brand={brand} width={size} height={size}
      viewBox="0 0 24 24" fill="currentColor" style={{ flex: "none" }}>
      {typeof artwork === "function" ? artwork(id) : artwork}
    </svg>
  );
}

export function ProviderMark({ provider, name, host, size, fallback }: {
  provider: string; name?: string; host?: string; size: number; fallback?: ReactNode;
}) {
  const brand = serviceBrand(provider) ?? serviceBrand(name) ?? serviceBrand(host);
  return brand ? <Mark brand={brand} size={size} /> : fallback;
}

export function ModelMark({ modelRef, modelID, harness, size }: {
  modelRef: string; modelID?: string; harness?: string; size: number;
}) {
  const slash = modelRef.indexOf("/");
  const brand = modelBrand(modelID || modelRef) ?? (slash > 0 ? serviceBrand(modelRef.slice(0, slash)) : undefined) ?? serviceBrand(harness);
  return brand ? <Mark brand={brand} size={size} /> : <Icon name={harness ? "shell" : "model"} size={size} />;
}
