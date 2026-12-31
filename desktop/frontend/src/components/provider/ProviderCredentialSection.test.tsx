import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConfigState, CredentialStatus, ProviderCatalogDocument } from "../../types";
import { draftStore } from "../settings/draft-store";
import { ProviderSettingsPanel } from "./ProviderSettingsPanel";

const mocks = vi.hoisted(() => ({
  providerCatalogScope: vi.fn(),
  saveProviderCatalogScope: vi.fn(),
  providerCredentialStatus: vi.fn(),
  saveProviderCredential: vi.fn(),
  removeProviderCredential: vi.fn(),
  testProviderConnection: vi.fn(),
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
    testProviderConnection: mocks.testProviderConnection,
    discoverProviderModels: vi.fn(),
  },
}));

const KEY = "sk-live-NEVER-PRINT-9876543210";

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

function status(overrides: Partial<CredentialStatus> = {}): CredentialStatus {
  return {
    providerId: "deepseek",
    scope: "global",
    source: "none",
    set: false,
    ...overrides,
  };
}

function renderPanel() {
  return render(
    <ProviderSettingsPanel
      locale="en"
      workspace=""
      config={config}
      trusting={false}
      onTrust={() => undefined}
      onConfigChanged={() => undefined}
      onError={() => undefined}
    />
  );
}

/** The typed key must survive nowhere outside the password input while it is being typed. */
function expectKeyNowhereInDom() {
  expect(document.body.textContent).not.toContain(KEY);
  expect(document.body.innerHTML).not.toContain(KEY);
  for (const input of document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input, textarea")) {
    if (input.type === "password") continue;
    expect(input.value).not.toContain(KEY);
  }
}

/** A key is saved by its own action: no settings draft (the panel has no project here) ever holds it. */
function expectKeyInNoDraft() {
  const drafts = draftStore.editors("").map((editor) => draftStore.get("", editor));
  expect(JSON.stringify(drafts)).not.toContain(KEY);
}

describe("ProviderCredentialSection (through the panel)", () => {
  beforeEach(() => {
    draftStore.reset();
    localStorage.clear();
    mocks.providerCatalogScope.mockReset();
    mocks.saveProviderCatalogScope.mockReset();
    mocks.providerCredentialStatus.mockReset();
    mocks.saveProviderCredential.mockReset();
    mocks.removeProviderCredential.mockReset();
    mocks.testProviderConnection.mockReset();
    mocks.providerCatalogScope.mockResolvedValue(
      fileDoc("sha256:one", {
        deepseek: { name: "DeepSeek", package: "openai-compatible", settings: { apiKey: "{env:DEEPSEEK_API_KEY}" }, models: {} },
      }),
    );
    mocks.providerCredentialStatus.mockResolvedValue(
      status({ source: "env", ref: "{env:DEEPSEEK_API_KEY}", set: false }),
    );
  });

  it("shows one field: the env reference as visible text with a set/not-set status", async () => {
    renderPanel();

    const field = await screen.findByLabelText("API key", { selector: "input" });
    // The placeholder text is not a secret, so the field renders it as plain text.
    // The field exists before the credential status answers, so wait for its value.
    await waitFor(() => expect(field).toHaveValue("${DEEPSEEK_API_KEY}"));
    expect(field).toHaveAttribute("type", "text");
    expect(await screen.findByText("Reads environment variable DEEPSEEK_API_KEY (not set)")).toHaveAttribute("aria-live", "polite");
    expect(screen.queryByRole("radiogroup", { name: "Source" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(screen.getByText("Key missing")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "API key actions" })).not.toBeInTheDocument();
  });

  it("saving an edited ${NAME} placeholder sends it and adopts the env status", async () => {
    const user = userEvent.setup();
    mocks.saveProviderCredential.mockResolvedValue(
      status({ source: "env", ref: "{env:DEEPSEEK_API_KEY}", set: true }),
    );
    renderPanel();

    const field = await screen.findByDisplayValue("${DEEPSEEK_API_KEY}");
    // Edit the loaded reference, not the transient blank password field before status resolves.
    fireEvent.change(field, { target: { value: "${MY_PROVIDER_KEY}" } });
    expect(field).toHaveAttribute("type", "text");

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(mocks.saveProviderCredential).toHaveBeenCalledWith("global", "deepseek", "${MY_PROVIDER_KEY}"));
    expect(await screen.findByText("Reads environment variable DEEPSEEK_API_KEY (set)")).toBeInTheDocument();
    expect(field).toHaveValue("${DEEPSEEK_API_KEY}");
  });

  it("a literal is masked while typed, stored on save, never rendered, and offered as Replace", async () => {
    const user = userEvent.setup();
    mocks.saveProviderCredential.mockResolvedValue(
      status({ source: "stored", ref: "{secret:provider.global.deepseek.a1b2c3d4}", set: true }),
    );
    renderPanel();

    const field = await screen.findByLabelText("API key", { selector: "input" });
    fireEvent.change(field, { target: { value: KEY } });
    // A literal stays masked (type=password) while it is the field's value.
    expect(field).toHaveAttribute("type", "password");
    expectKeyInNoDraft();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(mocks.saveProviderCredential).toHaveBeenCalledWith("global", "deepseek", KEY));

    // Cleared after the call; only the fixed status is shown, never the value. The stored
    // literal is not read back: the field falls back to the dot-mask placeholder.
    await waitFor(() => expect(field).toHaveValue(""));
    expect(field).toHaveAttribute("placeholder", "••••••••");
    expect(await screen.findByText("Saved locally")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Replace" })).toBeInTheDocument();
    expectKeyNowhereInDom();
  });

  it("save failure clears the input and shows only a redacted generic message", async () => {
    const user = userEvent.setup();
    // The rejection tries to smuggle the key back; the section must drop it.
    mocks.saveProviderCredential.mockRejectedValue(new Error(`credentials file refused: ${KEY}`));
    renderPanel();

    const field = await screen.findByLabelText("API key", { selector: "input" });
    fireEvent.change(field, { target: { value: KEY } });
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Saving the API key failed.")).toBeInTheDocument();
    // After a failed save the field falls back to the (visible) env reference, not the key.
    await waitFor(() => expect(field).toHaveValue("${DEEPSEEK_API_KEY}"));
    expectKeyNowhereInDom();
    expect(mocks.saveProviderCredential).toHaveBeenCalledTimes(1);
  });

  it("keeps provider deletion separate from clearing the local key through its actions menu", async () => {
    const user = userEvent.setup();
    mocks.providerCredentialStatus.mockResolvedValue(
      status({ source: "stored", ref: "{secret:provider.global.deepseek.a1b2c3d4}", set: true }),
    );
    mocks.removeProviderCredential.mockResolvedValue(status({ source: "none", set: false }));
    renderPanel();

    expect(await screen.findByText("Saved locally")).toBeInTheDocument();
    expect(screen.queryByText("Key ready")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
    expect(screen.queryByText("Clear saved API key")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete" }));
    const dialog = within(screen.getByRole("dialog", { name: "Delete" }));
    expect(dialog.getByText("Delete this provider and all of its models?")).toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Cancel" }));

    const actions = screen.getByRole("button", { name: "API key actions" });
    await user.click(actions);
    await user.click(screen.getByRole("menuitem", { name: "Clear saved API key" }));
    expect(screen.getByText("Clear the locally saved API key and keep the provider and its models?")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(actions).toHaveFocus();
    expect(screen.queryByRole("button", { name: "Confirm removal" })).not.toBeInTheDocument();
    expect(mocks.removeProviderCredential).not.toHaveBeenCalled();

    await user.keyboard("{Enter}{Enter}");
    await user.click(screen.getByRole("button", { name: "Confirm removal" }));
    await waitFor(() => expect(mocks.removeProviderCredential).toHaveBeenCalledWith("global", "deepseek"));
    expect(await screen.findByText("No API key configured")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "API key actions" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /DeepSeek .*0 models/ })).toBeInTheDocument();
    expect(mocks.saveProviderCatalogScope).not.toHaveBeenCalled();
  });

  it("keeps the saved key and offers a retry without leaking a failed removal's details", async () => {
    const user = userEvent.setup();
    mocks.providerCredentialStatus.mockResolvedValue(status({ source: "stored", set: true }));
    mocks.removeProviderCredential.mockRejectedValueOnce(new Error(KEY)).mockResolvedValueOnce(status());
    renderPanel();
    await user.click(await screen.findByRole("button", { name: "API key actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Clear saved API key" }));
    const confirm = screen.getByRole("button", { name: "Confirm removal" });
    await user.click(confirm);
    expect(await screen.findByRole("alert")).toHaveTextContent("Removing the API key failed.");
    expect(screen.getByText("Saved locally")).toBeInTheDocument();
    expectKeyNowhereInDom();
    await user.click(confirm);
    expect(await screen.findByText("No API key configured")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("tests the connection through the shared runtime action with a visible result", async () => {
    const user = userEvent.setup();
    const { promise, resolve } = Promise.withResolvers<{ ok: boolean; modelCount: number }>();
    mocks.testProviderConnection.mockImplementation(() => promise);
    renderPanel();

    await screen.findByText("Reads environment variable DEEPSEEK_API_KEY (not set)");
    const test = within(screen.getByRole("region", { name: "API key" })).getByRole("button", { name: "Test connection" });
    await user.click(test);
    expect(mocks.testProviderConnection).toHaveBeenCalledWith("global", "deepseek", "");
    await waitFor(() => expect(test).toBeDisabled());

    resolve({ ok: true, modelCount: 2 });
    expect(await screen.findByText("Connected, 2 models available")).toBeInTheDocument();
    await waitFor(() => expect(test).toBeEnabled());
  });

  it("tests the project's provider in the project scope, and keeps its answer there", async () => {
    const user = userEvent.setup();
    localStorage.setItem("lcx-provider-scope:/w", "workspace");
    mocks.testProviderConnection.mockRejectedValue(new Error("WORKSPACE_UNTRUSTED: the workspace is not trusted for this operation"));
    const onError = vi.fn();
    render(
      <ProviderSettingsPanel locale="en" workspace="/w" config={{ ...config, workspace: "/w" }} trusting={false}
        onTrust={() => undefined} onConfigChanged={() => undefined} onError={onError} />
    );

    await user.click(within(await screen.findByRole("region", { name: "API key" })).getByRole("button", { name: "Test connection" }));
    expect(mocks.testProviderConnection).toHaveBeenCalledWith("workspace", "deepseek", "");
    const answer = "The project is not trusted; trust it before testing";
    expect(await screen.findByText(answer)).toHaveClass("is-error");
    expect(onError).not.toHaveBeenCalled();

    await user.click(screen.getByRole("radio", { name: "Global" }));
    await screen.findByRole("region", { name: "API key" });
    await waitFor(() => expect(screen.queryByText(answer)).not.toBeInTheDocument());
  });

  it("tests a typed key without saving it, and explains a refusal", async () => {
    const user = userEvent.setup();
    mocks.testProviderConnection.mockResolvedValue({ ok: false, modelCount: 0, failure: { reason: "unauthorized", httpStatus: 401 } });
    renderPanel();

    await screen.findByText("Reads environment variable DEEPSEEK_API_KEY (not set)");
    const section = within(screen.getByRole("region", { name: "API key" }));
    const input = section.getByLabelText("API key");
    fireEvent.change(input, { target: { value: KEY } });
    await user.click(section.getByRole("button", { name: "Test connection" }));

    expect(mocks.testProviderConnection).toHaveBeenCalledWith("global", "deepseek", KEY);
    expect(await screen.findByText("The API key is invalid or not permitted (HTTP 401)")).toHaveClass("is-error");
    expect(mocks.saveProviderCredential).not.toHaveBeenCalled();
    expect(input).toHaveValue(KEY);
    expect(input).toHaveAttribute("type", "password");
    // The key is still in its own password input; nothing else on the page may carry it.
    const page = document.body.cloneNode(true) as HTMLElement;
    page.querySelectorAll('input[type="password"]').forEach((node) => node.remove());
    expect(page.innerHTML).not.toContain(KEY);
    expectKeyInNoDraft();

    // An unsaved reference cannot be tested: the daemon would try the saved one instead.
    fireEvent.change(input, { target: { value: "${OTHER_KEY}" } });
    expect(section.getByRole("button", { name: "Test connection" })).toBeDisabled();
  });
});
