import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConfigState, ProviderCatalogDocument, ProviderCatalogScope } from "../../types";
import { draftStore } from "../settings/draft-store";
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
  models: [],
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
    expect(screen.getAllByRole("option").map((item) => item.textContent)).toEqual(["Inherit", "Standard (omit)", "Fast (priority)"]);
    await user.click(screen.getByRole("option", { name: "Fast (priority)" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(mocks.saveProviderCatalogScope.mock.calls[0][1].catalog.providers.p).toMatchObject({
      settings: { serviceTier: "priority" }, models: { a: { serviceTier: "none" } },
    });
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
    await screen.findByRole("button", { name: "Old old · 1 models" });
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
