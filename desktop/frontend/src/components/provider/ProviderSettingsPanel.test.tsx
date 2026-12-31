import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConfigState, ProviderCatalogDocument, ProviderCatalogScope } from "../../types";
import { draftStore } from "../settings/draft-store";
import { DefaultModelFast } from "./ModelFast";
import { ProviderSettingsPanel } from "./ProviderSettingsPanel";

const mocks = vi.hoisted(() => ({
  providerCatalogScope: vi.fn(),
  saveProviderCatalogScope: vi.fn(),
  providerCredentialStatus: vi.fn(),
  saveProviderCredential: vi.fn(),
  removeProviderCredential: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: {
    providerCatalogScope: mocks.providerCatalogScope,
    saveProviderCatalogScope: mocks.saveProviderCatalogScope,
    // Core's reasoning vocabulary: the model form asks for both, so every panel render needs them.
    reasoningFormats: async (pkg: string) => (pkg === "anthropic-messages" ? ["", "adaptive"] : ["", "none", "reasoning-effort"]),
    reasoningEfforts: async () => ({ levels: ["none", "minimal", "low", "medium", "high", "xhigh", "max"], accepted: { "": ["none", "minimal", "low", "medium", "high", "xhigh", "max"], adaptive: ["low", "medium", "high", "xhigh", "max"] } }),
    providerCredentialStatus: mocks.providerCredentialStatus,
    saveProviderCredential: mocks.saveProviderCredential,
    removeProviderCredential: mocks.removeProviderCredential,
    testProviderConnection: vi.fn(),
    discoverProviderModels: vi.fn(),
  },
}));

const config: ConfigState = {
  workspace: "",
  trusted: false,
  model: "",
  failover: [],
  models: ["a", "b"].map(id => ({ ref: `p/${id}`, modelID: id, providerName: "p", modelName: id,
    context: 8192, output: 1024, apiKeySet: true, inputModalities: ["text"], reasoningFormat: "", toolCalling: true, supportsFast: true })),
  warnings: [],
  globalPath: "/home/.config/lumencortex/lumencortex.json",
  globalDigest: "sha256:g",
  concurrency: {
    current: { maxAgents: 16, maxChildrenPerParent: 8 },
    default: { maxAgents: 16, maxChildrenPerParent: 8 },
    max: { maxAgents: 64, maxChildrenPerParent: 32 },
  },
};

function fileDoc(digest: string, providers: ProviderCatalogDocument["catalog"]["providers"] = {}): ProviderCatalogDocument {
  return { scope: "global", path: "/home/.config/lumencortex/lumencortex.json", digest, catalog: { providers } };
}

function renderPanel(overrides: { workspace?: string; config?: ConfigState; onError?: (message: string) => void; onConfigChanged?: () => void; onTrust?: () => void } = {}) {
  return render(
    <ProviderSettingsPanel
      locale="en"
      workspace={overrides.workspace ?? ""}
      config={overrides.config ?? config}
      trusting={false}
      onTrust={overrides.onTrust ?? (() => undefined)}
      onConfigChanged={overrides.onConfigChanged ?? (() => undefined)}
      onError={overrides.onError ?? (() => undefined)}
    />
  );
}

describe("ProviderSettingsPanel", () => {
  beforeEach(() => {
    draftStore.reset();
    localStorage.clear();
    mocks.providerCatalogScope.mockReset();
    mocks.saveProviderCatalogScope.mockReset();
    mocks.providerCredentialStatus.mockReset();
    mocks.saveProviderCredential.mockReset();
    mocks.removeProviderCredential.mockReset();
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:one"));
    mocks.providerCredentialStatus.mockResolvedValue({
      providerId: "deepseek",
      scope: "global",
      source: "none",
      set: false,
    });
  });
  it("identifies named gateway routes without inferring the provider from the protocol", async () => {
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:local", {
      local: { name: "Local Sub2API (OpenAI Chat)", package: "openai-compatible", models: {} },
      private: { name: "Another Sub2API proxy", package: "openai-compatible", models: {} },
    }));
    renderPanel();
    const route = await screen.findByRole("button", { name: /^Local Sub2API/ });
    expect(route.querySelector('[data-brand="sub2api"]')).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Another Sub2API/ }).querySelector("[data-brand]")).toBeNull();
  });

  it("uses each preset's service mark and the resolved family for a role on a custom gateway", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:gateway", {
      relay: {
        name: "Team gateway", package: "openai-compatible", settings: { baseURL: "https://api.openai.com.example.org/v1" },
        models: { quick: { modelID: "anthropic/claude-sonnet-5", name: "Quick" } },
      },
    });
    file.catalog.roles = { default: "relay/quick" };
    mocks.providerCatalogScope.mockResolvedValue(file);
    renderPanel();
    const provider = await screen.findByRole("button", { name: /Team gateway/ });
    expect(provider.querySelector(".setting-tile")).toHaveTextContent("T");
    expect(provider.querySelector("[data-brand]")).toBeNull();
    expect(screen.getByText("Quick").closest("li")?.querySelector('[data-brand="claude"]')).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Role routing.*JSON/ }));
    const role = screen.getByRole("button", { name: "Model candidates 1: relay/quick" });
    expect(role.querySelector('[data-brand="claude"]')).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add provider" }));
    for (const [name, brand] of [["OpenAI", "openai"], ["OpenAI Responses", "openai"], ["Anthropic", "anthropic"], ["OpenRouter", "openrouter"], ["DeepSeek", "deepseek"]]) {
      expect(screen.getByRole("button", { name }).querySelector("[data-brand]")).toHaveAttribute("data-brand", brand);
    }
  });
  it("edits YAML role order with per-candidate effort and saves it against the selected file", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:yaml", { p: { models: { a: {}, b: {} } } });
    file.path = "/work/selected/lumencortex.yml";
    file.catalog.roles = { default: ["p/a:low", "p/b:high"], audit: "p/a" };
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent) => ({ ...sent, digest: "sha256:next" }));
    renderPanel();
    await user.click(await screen.findByRole("button", { name: /Role routing.*YAML/ }));
    expect(screen.getByText(file.path)).toBeInTheDocument();
    const text = screen.getByRole("textbox", { name: /Role routing/ });
    expect((text as HTMLTextAreaElement).value).toContain("roles:");
    await user.click(screen.getByRole("button", { name: "Move down 1" }));
    await user.click(within(text.parentElement!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledWith("global", {
      ...file, catalog: { ...file.catalog, roles: { default: ["p/b:high", "p/a:low"], audit: "p/a" } },
    }));
  });

  it("switches standard and configured role tabs by keyboard without losing edits from either view", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:roles", { p: { models: { a: {}, b: {} } } });
    file.catalog.roles = { default: "p/a:low", audit: "p/b:high" };
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent) => ({ ...sent, digest: "sha256:next" }));
    renderPanel();
    await user.click(await screen.findByRole("button", { name: /Role routing.*JSON/ }));
    const tabs = within(screen.getByRole("tablist", { name: "Model role" }));
    const text = screen.getByRole("textbox", { name: /Role routing/ }) as HTMLTextAreaElement;
    const initial = tabs.getByRole("tab", { name: "@default", selected: true });
    await user.click(initial);
    await user.keyboard("{ArrowRight}");
    expect(tabs.getByRole("tab", { name: "@slow", selected: true })).toHaveFocus();
    await user.click(within(screen.getByRole("tabpanel", { name: "@slow" })).getByRole("button", { name: "Add model" }));
    expect(JSON.parse(text.value).roles).toEqual({ ...file.catalog.roles, slow: "p/a" });

    await user.click(tabs.getByRole("tab", { name: "@slow" }));
    await user.keyboard("{End}{ArrowLeft}");
    expect(tabs.getByRole("tab", { name: "@audit", selected: true })).toHaveFocus();
    expect(screen.getByRole("button", { name: "Model candidates 1: p/b" })).toBeInTheDocument();
    await user.keyboard("{Home}");
    expect(initial).toHaveFocus();
    const draft = JSON.parse(text.value);
    draft.roles.editor = "p/b";
    fireEvent.change(text, { target: { value: JSON.stringify(draft) } });
    await user.click(tabs.getByRole("tab", { name: "@editor" }));
    await user.click(within(screen.getByRole("tabpanel")).getByRole("button", { name: "Add model" }));
    await user.click(within(text.parentElement!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledWith("global", {
      ...file, catalog: { ...file.catalog, roles: { ...file.catalog.roles, slow: "p/a", editor: ["p/b", "p/a"] } },
    }));
  });

  it("validates new role names, creates a tab with the first candidate, and clears the last override", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:roles", { p: { models: { a: {}, b: {} } } });
    file.catalog.roles = { audit: "p/b" };
    mocks.providerCatalogScope.mockResolvedValue(file);
    renderPanel();
    await user.click(await screen.findByRole("button", { name: /Role routing.*JSON/ }));
    const text = screen.getByRole("textbox", { name: /Role routing/ }) as HTMLTextAreaElement;
    await user.click(screen.getByRole("tab", { name: "New role" }));
    const field = screen.getByRole("textbox", { name: "Custom role name" });
    const add = within(screen.getByRole("tabpanel")).getByRole("button", { name: "Add model" });
    expect(add).toBeDisabled();
    for (const value of ["-bad", "bad/name", "a".repeat(65), "audit", "plan"]) {
      fireEvent.change(field, { target: { value } });
      expect(field).toHaveAttribute("aria-invalid", "true");
      expect(add).toBeDisabled();
    }
    expect(screen.getByText("This role already exists. Select its tab instead.")).toBeInTheDocument();
    const name = "review.v2_1-x";
    fireEvent.change(field, { target: { value: name } });
    expect(JSON.parse(text.value)).toEqual(file.catalog);
    await user.click(add);
    expect(screen.getByRole("tab", { name: `@${name}`, selected: true })).toHaveFocus();
    expect(JSON.parse(text.value).roles).toEqual({ audit: "p/b", [name]: "p/a" });
    await user.click(screen.getByRole("tab", { name: "@audit" }));
    await user.click(screen.getByRole("tab", { name: `@${name}` }));
    await user.click(screen.getByRole("button", { name: "Remove 1" }));
    expect(screen.queryByRole("tab", { name: `@${name}` })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "@default", selected: true })).toHaveFocus();
    expect(JSON.parse(text.value)).toEqual(file.catalog);
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
  });

  it("rejects malformed or unsafe YAML without saving it or echoing a key into the draft store", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:yaml", { p: { models: { a: {} } } });
    file.path = "/work/selected/lumencortex.yaml";
    mocks.providerCatalogScope.mockResolvedValue(file);
    const onError = vi.fn();
    renderPanel({ onError });
    await user.click(await screen.findByRole("button", { name: /Role routing.*YAML/ }));
    const input = screen.getByRole("textbox", { name: /Role routing/ });
    const editor = within(input.parentElement!);
    for (const text of [
      "roles: {default: p/a}", "providers: {}\nmodel: p/a", "providers: {}\nproviders: {}",
      "providers: {p: {settings: {typo: 7}}}", "providers: {}\nroles: {smol: []}",
      "providers: {p: {settings: {apiKey: NEVER-PRINT}}}",
      "providers: {p: {settings: {promptCache: 1h}}}",
      "providers: {p: {package: anthropic-messages, models: {a: {promptCache: 24h}}}}",
      "providers: {p: {models: {a: {promptCache: false}}}}",
    ]) {
      fireEvent.change(input, { target: { value: text } });
      expect(input).toHaveAttribute("aria-invalid", "true");
      expect(editor.getByRole("button", { name: "Save" })).toBeDisabled();
    }
    expect(draftStore.get("", "advanced")).toBeUndefined();
    expect(onError).not.toHaveBeenCalled();
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
    fireEvent.change(input, { target: { value: "providers: {p: {models: {a: {}}}}\nroles: {default: p/a}" } });
    expect(editor.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("offers only Anthropic tiers and preserves the model override when editing the provider", async () => {
    const user = userEvent.setup();
    const file = fileDoc("sha256:one", { p: { package: "anthropic-messages", models: { a: { serviceTier: "none" } } } });
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent) => ({ ...sent, digest: "sha256:next" }));
    renderPanel();
    const edits = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(edits[0]);
    await user.click(screen.getByRole("button", { name: "Service tier" }));
    expect(screen.getAllByRole("option").map((item) => item.textContent)).toEqual(["Inherit", "Standard (omit)", "Priority"]);
    await user.click(screen.getByRole("option", { name: "Priority" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p).toMatchObject({
      settings: { serviceTier: "priority" }, models: { a: { serviceTier: "none" } },
    });
  });

  it("keeps inherited cache policies editable in YAML, without pinning the project protocol", async () => {
    const user = userEvent.setup();
    localStorage.setItem("lcx-provider-scope:/demo", "workspace");
    const global = fileDoc("g", { p: { package: "anthropic-messages", settings: { promptCache: "5m" } } });
    const project = { ...fileDoc("w", { p: { settings: { promptCache: "1h" }, models: { a: { promptCache: "off" } } } }),
      path: "/demo/lumencortex.yaml", scope: "workspace" };
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "workspace" ? project : global);
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => ({ ...doc, digest: "w2" }));
    renderPanel({ workspace: "/demo" });
    await user.click(await screen.findByRole("button", { name: /Role routing.*YAML/ }));
    const text = screen.getByRole("textbox", { name: /Role routing/ }) as HTMLTextAreaElement;
    const raw = text.value;
    expect(raw).toContain("promptCache: 1h");
    fireEvent.change(text, { target: { value: raw.replace("1h", "24h") } });
    expect(text).toHaveAttribute("aria-invalid", "true");
    fireEvent.change(text, { target: { value: raw.replace("off", "5m") } });
    await user.click(within(text.parentElement!).getByRole("button", { name: "Save" }));
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledWith("workspace", {
      ...project, catalog: { providers: { p: { settings: { promptCache: "1h" }, models: { a: { promptCache: "5m" } } } } },
    });
  });

  it("edits cache separately on providers and models and requires a compatible duration after a protocol change", async () => {
    const user = userEvent.setup();
    const file = fileDoc("v1", { p: { package: "openai-responses", settings: { promptCache: "24h", serviceTier: "priority" },
      models: { a: { serviceTier: "none", promptCache: "off" } } } });
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => ({ ...doc, digest: "v2" }));
    renderPanel();
    await user.click((await screen.findAllByRole("button", { name: "Edit" }))[0]);
    const cache = screen.getByRole("button", { name: "Prompt cache" });
    expect(cache).toHaveTextContent("24h");
    await user.click(cache);
    expect(screen.queryByRole("option", { name: "1h" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("option", { name: "24h" }));
    await user.click(screen.getByRole("radio", { name: "Anthropic Messages" }));
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(cache);
    expect(screen.queryByRole("option", { name: "24h" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("option", { name: "1h" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p).toMatchObject({
      settings: { promptCache: "1h", serviceTier: "priority" }, models: { a: { promptCache: "off", serviceTier: "none" } },
    });
    await user.click((await screen.findAllByRole("button", { name: "Edit" }))[1]);
    const modelCache = screen.getByRole("button", { name: "Prompt cache" });
    expect(modelCache).toHaveTextContent("Off");
    await user.click(modelCache);
    await user.click(screen.getByRole("option", { name: "Inherit" }));
    await user.click(within(document.querySelector(".provider-model-form")!).getByRole("button", { name: "Save" }));
    const saved = mocks.saveProviderCatalogScope.mock.calls[1][1].catalog.providers.p;
    expect(saved.settings.promptCache).toBe("1h");
    expect(saved.models.a.promptCache).toBeUndefined();
    expect(saved.models.a.serviceTier).toBe("none");
  });

  it("turns inherited Fast off for one exact model and refreshes the advanced draft and the next CAS digest", async () => {
    const user = userEvent.setup();
    const file = fileDoc("v1", {
      p: { package: "openai-responses", settings: { serviceTier: "priority" },
        models: { a: { promptCache: "24h", modelID: "shared" }, b: { serviceTier: "none" } } },
      q: { models: { a: { modelID: "shared", serviceTier: "flex" } } },
    });
    const onConfigChanged = vi.fn();
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => ({ ...doc, digest: "v2" }));
    renderPanel({ onConfigChanged });
    await user.click(await screen.findByRole("button", { name: /^p .*2 models/ }));
    const toggle = screen.getByRole("switch", { name: /Priority.*p\/a/ });
    expect(toggle).toBeChecked();
    expect(screen.getByRole("switch", { name: /Priority.*p\/b/ })).not.toBeChecked();
    await user.click(screen.getByRole("button", { name: /Role routing/ }));
    await user.click(toggle);
    expect(toggle).not.toBeChecked();
    const sent = mocks.saveProviderCatalogScope.mock.calls[0][1];
    expect(sent.digest).toBe("v1");
    expect(sent.catalog.providers.p).toEqual({ ...file.catalog.providers.p, models: {
      a: { promptCache: "24h", modelID: "shared", serviceTier: "none" }, b: { serviceTier: "none" },
    } });
    expect(sent.catalog.providers.q).toEqual(file.catalog.providers.q);
    expect(onConfigChanged).toHaveBeenCalledTimes(1);
    const text = screen.getByRole("textbox", { name: /Role routing/ }) as HTMLTextAreaElement;
    expect(JSON.parse(text.value)).toEqual(sent.catalog);
    await user.click(toggle);
    expect(mocks.saveProviderCatalogScope.mock.calls[1][1]).toMatchObject({ digest: "v2", catalog: { providers: { p: { models: { a: { serviceTier: "priority" } } } } } });
    expect(toggle).toBeChecked();
    fireEvent.change(text, { target: { value: text.value.replace("24h", "5m") } });
    expect(toggle).toBeDisabled();
    expect(draftStore.get("", "advanced")).toBeDefined();
  });

  it("uses the effective default tier without a project and reflects the confirmed change in the model list", async () => {
    const user = userEvent.setup();
    const onConfigChanged = vi.fn();
    let current = fileDoc(config.globalDigest, { p: { settings: { serviceTier: "priority", promptCache: "5m" }, models: { a: {}, b: {} } } });
    const active = { ...config, model: "p/a", models: [{ ...config.models[0], serviceTier: "priority" }, config.models[1]] };
    mocks.providerCatalogScope.mockImplementation(async () => current);
    const receipt = Promise.withResolvers<ProviderCatalogDocument>();
    mocks.saveProviderCatalogScope.mockReturnValueOnce(receipt.promise);
    const view = render(<DefaultModelFast locale="en" workspace="" config={active} onConfigChanged={onConfigChanged} onError={vi.fn()} />);
    const toggle = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    expect(toggle).toBeChecked();
    await user.click(toggle);
    expect(toggle).toBeDisabled();
    expect(toggle).toBeChecked();
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledWith("global", expect.objectContaining({ digest: config.globalDigest }));
    current = { ...mocks.saveProviderCatalogScope.mock.calls[0][1], digest: "v2" };
    await act(async () => { receipt.resolve(current); });
    expect(toggle).not.toBeChecked();
    expect(onConfigChanged).toHaveBeenCalledTimes(1);
    view.unmount();
    renderPanel({ config: active });
    expect(await screen.findByRole("switch", { name: /Priority.*p\/a/ })).not.toBeChecked();
    expect(screen.getByRole("switch", { name: /Priority.*p\/b/ })).toBeChecked();
    expect(mocks.providerCatalogScope).not.toHaveBeenCalledWith("workspace");
  });

  it("targets a role's first concrete model in the trusted project and keeps the global shortcut from shadowing it", async () => {
    const user = userEvent.setup();
    const global = fileDoc("g", { p: { package: "anthropic-messages", settings: { serviceTier: "priority" }, models: { a: {}, b: {} } } });
    global.catalog.roles = { default: ["p/a:high", "p/b"] };
    let project: ProviderCatalogDocument = { ...fileDoc("w", { p: { models: { a: { promptCache: "5m" } } } }),
      scope: "workspace", path: "/demo/lumencortex.yaml" };
    const info = { ...config.models[0], serviceTier: "priority" };
    const active = { ...config, workspace: "/demo", trusted: true, model: "@default", models: [info] };
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "workspace" ? project : global);
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => (project = { ...doc, digest: "w2" }));
    const view = render(<DefaultModelFast locale="en" workspace="/demo" config={active} onConfigChanged={vi.fn()} onError={vi.fn()} />);
    const toggle = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    expect(toggle).toBeChecked();
    await user.click(toggle);
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledWith("workspace", {
      ...project, digest: "w", catalog: { providers: { p: { models: { a: { promptCache: "5m", serviceTier: "none" } } } } },
    });
    expect(toggle).not.toBeChecked();
    view.unmount();
    renderPanel({ workspace: "/demo", config: active });
    const shadowed = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    expect(shadowed).toBeDisabled();
    expect(shadowed).not.toBeChecked();
    await user.click(screen.getByRole("radio", { name: "Project" }));
    expect(await screen.findByRole("switch", { name: /Priority.*p\/a/ })).toBeEnabled();
  });

  it("fences Fast while a new project-only override changes its write target", async () => {
    const global = fileDoc("g", { p: { models: { a: {} } } });
    const project = { ...fileDoc("w"), scope: "workspace" as const, path: "/demo/lumencortex.yaml" };
    const next = Promise.withResolvers<ProviderCatalogDocument>();
    let changed = false;
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "global" ? global : changed ? next.promise : project);
    const active = { ...config, workspace: "/demo", trusted: true, globalDigest: "g", model: "p/a" };
    const props = { locale: "en" as const, workspace: "/demo", onConfigChanged: vi.fn(), onError: vi.fn() };
    const view = render(<DefaultModelFast {...props} config={{ ...active, workspaceDigest: "w" }} />);
    expect(await screen.findByRole("switch")).not.toBeChecked();
    changed = true;
    view.rerender(<DefaultModelFast {...props} config={{ ...active, workspaceDigest: "w2" }} />);
    expect(screen.queryByRole("switch")).toBeNull();
    next.resolve({ ...project, digest: "w2", catalog: { providers: { p: { models: { a: { serviceTier: "priority" } } } } } });
    const toggle = await screen.findByRole("switch");
    expect(toggle).toBeChecked();
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => doc);
    await userEvent.click(toggle);
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledExactlyOnceWith("workspace", expect.objectContaining({ digest: "w2" }));
  });

  it("offers priority only to an eligible model and permits clearing a stale override", async () => {
    const user = userEvent.setup();
    const file = fileDoc("v1", { p: { package: "openai-responses", models: { a: {}, b: {}, retired: { serviceTier: "priority" } } } });
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_, doc) => ({ ...doc, digest: "v2" }));
    renderPanel({ config: { ...config, models: [config.models[0], { ...config.models[1], supportsFast: false }] } });
    expect(await screen.findByRole("switch", { name: /Priority.*p\/a/ })).not.toBeChecked();
    expect(screen.queryByRole("switch", { name: /Priority.*p\/b/ })).toBeNull();
    const stale = screen.getByRole("switch", { name: /Priority.*retired/ });
    expect(stale).toBeChecked();
    await user.click(stale);
    await waitFor(() => expect(screen.queryByRole("switch", { name: /Priority.*retired/ })).toBeNull());
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p.models.retired.serviceTier).toBe("none");
  });
  it("disables Fast for an unsupported protocol and never lets an untrusted project write a tier", async () => {
    const user = userEvent.setup();
    const unknown = { ...fileDoc("v1"), catalog: { providers: { p: { package: "unsupported", models: { a: {} } } } } };
    const project = { ...fileDoc("w", { p: { package: "openai-compatible", models: { a: { serviceTier: "priority" } } } }), scope: "workspace" };
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "workspace" ? project : unknown);
    renderPanel({ workspace: "/demo" });
    expect(await screen.findByRole("switch", { name: /Priority.*p\/a/ })).toBeDisabled();
    expect(screen.getByText(/protocol does not support priority processing/)).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "Project" }));
    const toggle = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    expect(toggle).not.toBeChecked();
    expect(toggle).toBeDisabled();
    expect(screen.getByText(/Trust this project to enable/)).toBeInTheDocument();
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
  });

  it("does not edit a partial catalog when the project read fails, then retries with both scopes", async () => {
    const user = userEvent.setup();
    const global = fileDoc("v1", { p: { models: { a: {} } } });
    const project = { ...fileDoc("w", { p: { models: { a: { serviceTier: "priority" } } } }), scope: "workspace" };
    const onError = vi.fn();
    mocks.providerCatalogScope.mockResolvedValueOnce(global).mockRejectedValueOnce(new Error("project unreadable"))
      .mockResolvedValueOnce(global).mockResolvedValueOnce(project);
    renderPanel({ workspace: "/demo", config: { ...config, trusted: true }, onError });
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not read the model catalog");
    expect(onError).toHaveBeenCalledWith(expect.stringContaining("project unreadable"));
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Retry" }));
    const toggle = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    expect(toggle).toBeChecked();
    expect(toggle).toBeDisabled();
  });

  it("does not report Fast as changed when a write is refused or let a shortcut invalidate an unsaved model", async () => {
    const user = userEvent.setup();
    const onError = vi.fn();
    const file = fileDoc("v1", { p: { models: { a: { serviceTier: "flex" }, b: {} } } });
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockRejectedValueOnce(new Error("write refused"));
    const view = renderPanel({ onError });
    const toggle = await screen.findByRole("switch", { name: /Priority.*p\/a/ });
    await user.click(toggle);
    expect(onError).toHaveBeenCalledWith(expect.stringContaining("write refused"));
    expect(toggle).not.toBeChecked();
    expect(screen.getByText("flex")).toBeInTheDocument();
    await user.click(screen.getAllByRole("button", { name: "Edit" })[2]);
    await user.type(screen.getByLabelText("Display name"), "unsaved");
    expect(toggle).toBeDisabled();
    view.unmount();
    const active = { ...config, model: "p/a" };
    render(<DefaultModelFast locale="zh-CN" workspace="" config={active} onConfigChanged={vi.fn()} onError={onError} />);
    expect(await screen.findByRole("switch", { name: /优先响应.*p\/a/ })).toBeDisabled();
    expect(draftStore.get("", "model")?.value).toMatchObject({ name: "unsaved" });
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1);
  });

  it("hydrates a safe DeepSeek preset without exposing a literal secret field", async () => {
    const user = userEvent.setup();
    renderPanel();

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalled());
    await user.click(screen.getByRole("button", { name: "DeepSeek" }));

    expect(screen.getByDisplayValue("deepseek")).toBeInTheDocument();
    expect(screen.getByDisplayValue("https://api.deepseek.com/v1")).toBeInTheDocument();
    expect(screen.getByDisplayValue("DEEPSEEK_API_KEY")).toBeInTheDocument();
    expect(screen.queryByDisplayValue(/sk-/i)).not.toBeInTheDocument();
  });

  it("saves a Responses preset and preserves the protocol when editing its display name", async () => {
    const user = userEvent.setup();
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent: ProviderCatalogDocument) => ({ ...sent, digest: "sha256:next" }));
    renderPanel();
    await screen.findByText("No providers yet");
    await user.click(screen.getByRole("button", { name: "OpenAI Responses" }));
    expect(screen.getByRole("radio", { name: "OpenAI Responses" })).toBeChecked();
    expect(screen.getByText(/sends \/v1\/responses requests/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More options" }));
    expect(screen.getByPlaceholderText("https://api.openai.com/v1/responses")).toHaveValue("");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.getByRole("radio", { name: "OpenAI Responses" })).toBeChecked();
    await user.type(screen.getByLabelText("Display name"), " gateway");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(2));
    expect(mocks.saveProviderCatalogScope.mock.calls[1][1].catalog.providers["openai-responses"]).toMatchObject({
      name: "OpenAI Responses gateway",
      package: "openai-responses",
      settings: { baseURL: "https://api.openai.com/v1", apiKey: "{env:OPENAI_API_KEY}" },
    });
  });

  it("displays an inherited protocol without pinning it or copying global settings into the project", async () => {
    const user = userEvent.setup();
    localStorage.setItem("lcx-provider-scope:/demo", "workspace");
    const project = { ...fileDoc("sha256:project", { p: { name: "Project provider" } }), scope: "workspace" };
    const global = fileDoc("sha256:global", { p: {
      package: "openai-responses", settings: { baseURL: "https://example.com/v1", apiKey: "{env:GLOBAL_KEY}" }, models: { remote: {} },
    } });
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "workspace" ? project : global);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent: ProviderCatalogDocument) => ({ ...sent, digest: "sha256:next" }));
    renderPanel({ workspace: "/demo" });
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.getByRole("radio", { name: "OpenAI Responses" })).toBeChecked();
    expect(screen.getByLabelText("Base URL")).toHaveValue("");
    expect(screen.getByLabelText(/API key environment variable/)).toHaveValue("");
    await user.type(screen.getByLabelText("Display name"), " edited");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    const [scope, sent] = mocks.saveProviderCatalogScope.mock.calls[0];
    expect(scope).toBe("workspace");
    expect(sent.catalog.providers.p).toEqual({ name: "Project provider edited", settings: {}, models: {} });

    // A rename breaks inheritance. Keep the protocol the user saw on the new id.
    await user.click(screen.getByRole("button", { name: "Edit" }));
    await user.type(screen.getByLabelText("Provider ID"), "2");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(2));
    expect(mocks.saveProviderCatalogScope.mock.calls[1][1].catalog.providers.p2).toMatchObject({
      package: "openai-responses", renamedFrom: "p",
    });
  });

  it("keeps a restored name draft on the current inherited protocol", async () => {
    const user = userEvent.setup();
    localStorage.setItem("lcx-provider-scope:/demo", "workspace");
    const project = { ...fileDoc("sha256:project", { p: { name: "Project" } }), scope: "workspace" };
    let global = fileDoc("sha256:first", { p: { package: "openai-responses" } });
    mocks.providerCatalogScope.mockImplementation(async (scope) => scope === "workspace" ? project : global);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent: ProviderCatalogDocument) => ({ ...sent, digest: "sha256:next" }));
    const { unmount } = renderPanel({ workspace: "/demo" });
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.getByRole("radio", { name: "OpenAI Responses" })).toBeChecked();
    await user.type(screen.getByLabelText("Display name"), " edited");
    unmount();
    global = fileDoc("sha256:second", { p: { package: "openai-compatible" } });
    renderPanel({ workspace: "/demo" });
    expect(await screen.findByDisplayValue("Project edited")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "OpenAI Compatible" })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p.package).toBeUndefined();
  });

  it("remembers the selected provider scope per workspace", async () => {
    const user = userEvent.setup();
    const { unmount } = renderPanel({ workspace: "/repo/demo" });

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalledWith("global"));
    await user.click(screen.getByRole("radio", { name: "Project" }));
    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalledWith("workspace"));
    unmount();
    mocks.providerCatalogScope.mockClear();
    renderPanel({ workspace: "/repo/demo" });

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalledWith("workspace"));
  });

  it("keeps provider scope memory isolated by workspace", async () => {
    localStorage.setItem("lcx-provider-scope:/repo/one", "workspace");
    renderPanel({ workspace: "/repo/two" });

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalledWith("global"));
  });

  it("keeps project scope disabled until a workspace is open", async () => {
    renderPanel();

    expect(await screen.findByRole("radio", { name: "Project" })).toBeDisabled();
  });

  it("saves with the digest it read and adopts the digest Core returns", async () => {
    const user = userEvent.setup();
    const onConfigChanged = vi.fn();
    mocks.saveProviderCatalogScope.mockResolvedValue(fileDoc("sha256:two", { deepseek: { name: "deepseek", models: {} } }));
    renderPanel({ onConfigChanged });

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalled());
    await user.click(screen.getByRole("button", { name: "DeepSeek" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    const [scope, sent] = mocks.saveProviderCatalogScope.mock.calls[0];
    expect(scope).toBe("global");
    expect(sent.digest).toBe("sha256:one");
    expect(Object.keys(sent.catalog.providers)).toEqual(["deepseek"]);
    expect(sent.catalog.providers.deepseek.settings.apiKey).toBe("{env:DEEPSEEK_API_KEY}");
    await waitFor(() => expect(onConfigChanged).toHaveBeenCalled());
  });

  it("reloads the file and reports the conflict when it changed on disk", async () => {
    const user = userEvent.setup();
    const onError = vi.fn();
    mocks.saveProviderCatalogScope.mockRejectedValue(new Error("config file changed since it was read: /home/lumencortex.json"));
    renderPanel({ onError });

    await waitFor(() => expect(mocks.providerCatalogScope).toHaveBeenCalledTimes(1));
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:disk", { external: { name: "External", models: {} } }));
    await user.click(screen.getByRole("button", { name: "DeepSeek" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onError).toHaveBeenCalledWith(expect.stringContaining("config file changed since it was read")));
    expect(mocks.providerCatalogScope).toHaveBeenCalledTimes(2);
    expect(await screen.findByText("External")).toBeInTheDocument();
  });

  it("keeps a provider form pinned to the conflicting file until cancelled", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValueOnce(fileDoc("v1", { p: { name: "Initial" } }))
      .mockResolvedValue(fileDoc("v2", { p: { name: "External" } }));
    mocks.saveProviderCatalogScope.mockRejectedValueOnce(new Error("config file changed since it was read: /cfg"));
    renderPanel();
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.type(screen.getByLabelText("Display name"), " local");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/file changed after you began editing/i)).toBeInTheDocument();
    await user.type(screen.getByLabelText("Display name"), " again");
    expect(screen.getByDisplayValue("Initial local again")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Edit" }));
    expect(screen.getByLabelText("Display name")).toHaveValue("External");
  });

  it.each(["provider", "model"] as const)("keeps newer %s edits accessible when an earlier save returns", async (editor) => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("v1", { p: { name: "Initial", models: { a: { name: "Initial" } } } }));
    const { promise, resolve } = Promise.withResolvers<ProviderCatalogDocument>();
    mocks.saveProviderCatalogScope.mockReturnValueOnce(promise);
    renderPanel();
    const edits = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(edits[editor === "provider" ? 0 : 1]);
    const form = within(document.querySelector<HTMLElement>(editor === "provider" ? ".provider-form" : ".provider-model-form")!);
    const input = form.getByLabelText("Display name");
    await user.type(input, " saved");
    await user.click(form.getByRole("button", { name: "Save" }));
    // Reverting to the old baseline also counts as a later edit, not a clean form.
    await user.type(input, editor === "provider" ? " later" : "{Backspace>6/}");
    await act(async () => { resolve({ ...mocks.saveProviderCatalogScope.mock.calls[0][1], digest: "v2" }); });
    expect(screen.getByLabelText("Display name")).toHaveValue(editor === "provider" ? "Initial saved later" : "Initial");
    expect(form.getByText(/file changed after you began editing/i)).toBeInTheDocument();
    expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(form.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByLabelText("Display name")).not.toBeInTheDocument();
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1);
  });

  it("does not rebase a dirty model after a separate default-model write refreshes the catalog", async () => {
    const user = userEvent.setup();
    const file = fileDoc("v1", { p: { models: { a: { name: "Initial" }, b: {} } } });
    mocks.providerCatalogScope.mockResolvedValue(file);
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, doc) => ({ ...doc, digest: "v2" }));
    renderPanel();
    await user.click((await screen.findAllByRole("button", { name: "Edit" }))[1]);
    await user.type(screen.getByLabelText("Display name"), " local");
    await user.click(screen.getByRole("button", { name: "Set default" }));
    expect(await screen.findByText(/file changed after you began editing/i)).toBeInTheDocument();
    expect(screen.getByDisplayValue("Initial local")).toBeInTheDocument();
    expect(within(document.querySelector(".provider-model-form")!).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1);
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p.models.a.name).toBe("Initial");
  });

  it.each(["path", "digest"] as const)("keeps a restored model draft pinned when its file %s changes", async (field) => {
    const user = userEvent.setup();
    const original = fileDoc("v1", { p: { models: { a: { name: "Initial" } } } });
    mocks.providerCatalogScope.mockResolvedValueOnce(original).mockResolvedValue({ ...original, [field]: "other" });
    const view = renderPanel();
    await user.click((await screen.findAllByRole("button", { name: "Edit" }))[1]);
    await user.type(screen.getByLabelText("Display name"), " local");
    view.unmount();
    renderPanel();
    await user.type(await screen.findByDisplayValue("Initial local"), " again");
    const form = within(document.querySelector(".provider-model-form")!);
    expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(form.getByText(/file changed after you began editing/i)).toBeInTheDocument();
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
  });

  // The backend keeps fields the panel does not show (headers, timeouts, toolCalling) only if a
  // rename says which entry the new key replaces.
  it("marks a provider rename and a model rename with the key they replace", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:one", { old: { name: "Old", models: { m: { name: "M" } } } }));
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope, sent: ProviderCatalogDocument) => ({ ...sent, digest: "sha256:next" }));
    renderPanel();

    const [providerEdit] = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(providerEdit);
    const providerId = screen.getByLabelText("Provider ID");
    await user.clear(providerId);
    await user.type(providerId, "new");
    await user.click(within(document.querySelector(".provider-form")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    const renamedProvider = mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers;
    expect(Object.keys(renamedProvider)).toEqual(["new"]);
    expect(renamedProvider.new.renamedFrom).toBe("old");

    // The renamed provider is listed with its model; rename that model.
    const [, modelEdit] = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(modelEdit);
    const modelId = screen.getByLabelText("Model ID");
    await user.clear(modelId);
    await user.type(modelId, "m2");
    await user.click(within(document.querySelector(".provider-model-form")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(2));
    const models = mocks.saveProviderCatalogScope.mock.calls[1][1].catalog.providers.new.models;
    expect(Object.keys(models)).toEqual(["m2"]);
    expect(models.m2.renamedFrom).toBe("m");
  });

  it("shows Core's configuration warnings and offers trust only when Core names the entry", async () => {
    const onTrust = vi.fn();
    const user = userEvent.setup();
    renderPanel({
      onTrust,
      config: {
        ...config,
        warnings: [
          { code: "untrusted_override", key: "providers.local", trustEntry: "/repo", trustFile: "/home/lumencortex.json", message: "m1" },
          { code: "untrusted_override", key: "checks.go-test", trustEntry: "/repo", trustFile: "/home/lumencortex.json", message: "m2" },
          { code: "default_limit", key: "a/b.context", message: "model a/b sets no context; using 32768" },
          { code: "future_code", message: "something Core reports that this build does not know" },
        ],
      },
    });

    expect(await screen.findByText("providers.local")).toBeInTheDocument();
    expect(screen.getByText("checks.go-test")).toBeInTheDocument();
    expect(screen.getByText("a/b.context is not set; the default is used.")).toBeInTheDocument();
    expect(screen.getByText("something Core reports that this build does not know")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Trust this project" }));
    expect(onTrust).toHaveBeenCalledTimes(1);
  });

  it("protocol change updates the base URL/endpoint hints and saves the selected package", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:one", { old: { name: "Old", models: {} } }));
    mocks.saveProviderCatalogScope.mockResolvedValue(fileDoc("sha256:two", { old: { name: "Old", models: {} } }));
    renderPanel();

    // A provider written before packages existed displays as OpenAI Compatible.
    const [providerEdit] = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(providerEdit);
    const group = screen.getByRole("radiogroup", { name: "Protocol" });
    expect(group).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "OpenAI Compatible" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByText(/sends \/chat\/completions requests/)).toBeInTheDocument();
    expect(screen.getByPlaceholderText("https://api.deepseek.com/v1")).toBeInTheDocument();

    // Switching protocol swaps the hints for the Anthropic Messages defaults.
    await user.click(screen.getByRole("radio", { name: "Anthropic Messages" }));
    expect(screen.getByText(/sends \/v1\/messages requests with the key in an x-api-key header/)).toBeInTheDocument();
    expect(screen.getByPlaceholderText("https://api.anthropic.com")).toBeInTheDocument();
    expect(screen.getByPlaceholderText("https://api.anthropic.com/v1/messages")).toBeInTheDocument();
    expect(screen.getByText("Defaults to baseURL + /v1/messages when empty.")).toBeInTheDocument();

    await user.click(within(document.querySelector(".provider-form")!).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.old.package).toBe("anthropic-messages");
  });

  it("saves a provider without a package unchanged until the user edits it", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(
      fileDoc("sha256:one", { old: { name: "Old", models: { m: { name: "M" } } } }),
    );
    mocks.saveProviderCatalogScope.mockImplementation(async (_scope: ProviderCatalogScope, sent: ProviderCatalogDocument) => ({ ...sent, digest: "sha256:two" }));
    renderPanel();

    // Setting a default model saves the catalog without touching the provider entry.
    await screen.findByRole("button", { name: /^Old .*1 model/ });
    await user.click(screen.getByRole("button", { name: "Set default" }));
    await waitFor(() => expect(mocks.saveProviderCatalogScope).toHaveBeenCalledTimes(1));
    const saved = mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.old;
    expect(saved.package).toBeUndefined();
    expect(saved.settings?.apiKey).toBeUndefined();
  });

  it("refuses a literal key pasted into the env-name field", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(fileDoc("sha256:one", { deepseek: { name: "DeepSeek", models: {} } }));
    renderPanel();

    const [providerEdit] = await screen.findAllByRole("button", { name: "Edit" });
    await user.click(providerEdit);
    const envField = screen.getByLabelText(/API key environment variable/);
    await user.clear(envField);
    await user.type(envField, "sk-live-NEVER-PRINT-9876543210");

    expect(within(document.querySelector(".provider-form")!).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByText(/may only contain letters, digits and underscores/)).toBeInTheDocument();
    expect(envField).toHaveAttribute("aria-invalid", "true");
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
    // The draft outlives the form, so the pasted text never enters it (DESIGN §7.3).
    const drafts = draftStore.editors("").map((editor) => draftStore.get("", editor));
    expect(JSON.stringify(drafts)).not.toContain("NEVER-PRINT");
  });

  // One API key control at a time (S2R-IR-F02). The section writes the file behind the panel's back and
  // reloads it; a provider form open at the same time keeps the env name it was opened with, and saving
  // that draft writes the stale {env:...} name back over the {secret:...} reference the section just
  // stored, leaving the provider with no key.
  it("shows the API key section only while the provider form is closed", async () => {
    const user = userEvent.setup();
    mocks.providerCatalogScope.mockResolvedValue(
      fileDoc("sha256:one", {
        deepseek: { name: "DeepSeek", package: "openai-compatible", settings: { apiKey: "{env:DEEPSEEK_API_KEY}" }, models: {} },
      }),
    );
    mocks.providerCredentialStatus.mockResolvedValue({
      providerId: "deepseek", scope: "global", source: "env", ref: "{env:DEEPSEEK_API_KEY}", set: false,
    });
    renderPanel();

    const credentialField = await screen.findByLabelText("API key", { selector: "input" });
    expect(credentialField).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit" }));
    // The form's env-name field is the draft's; the section, which writes the credentials file itself, is gone.
    expect(screen.getByLabelText(/API key environment variable/)).toBeInTheDocument();
    expect(screen.queryByLabelText("API key", { selector: "input" })).toBeNull();

    await user.click(within(document.querySelector(".provider-form")!).getByRole("button", { name: "Cancel" }));
    expect(await screen.findByLabelText("API key", { selector: "input" })).toBeInTheDocument();
  });
});
