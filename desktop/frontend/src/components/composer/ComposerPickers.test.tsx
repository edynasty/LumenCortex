import { render, screen, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { composerModelOptions, pickerModelOptions } from "../../app/model-selection";
import { copy, type AppCopy } from "../../lib/i18n/app-copy";
import { ModelPicker, type PickerOption } from "./ComposerPickers";
import { filterPickerOptions, groupPickerOptions, pickerGroups } from "./picker-groups";
import { MenuPicker } from "./MenuPicker";

const t = copy.en;
const base: PickerOption = { value: "demo/coder", label: "Coder", group: "Demo", description: "upstream-coder · 64K ctx" };
const chat: PickerOption = { value: "other/chat", label: "Chat", group: "Other", description: "chat-model" };
const noTools: PickerOption = { value: "demo/plain", label: "Plain", group: "Demo", description: "", disabled: true, disabledReason: "No tool calling" };

const options = [base, chat, noTools];

describe("picker filtering and grouping", () => {
  it("filters by name, ref, provider and upstream id", () => {
    expect(filterPickerOptions(options, "coder").map((o) => o.value)).toEqual(["demo/coder"]);
    expect(filterPickerOptions(options, "demo/coder").map((o) => o.value)).toEqual(["demo/coder"]);
    expect(filterPickerOptions(options, "other").map((o) => o.value)).toEqual(["other/chat"]);
    expect(filterPickerOptions(options, "upstream").map((o) => o.value)).toEqual(["demo/coder"]);
    expect(filterPickerOptions(options, "  ").length).toBe(3);
    expect(filterPickerOptions(options, "zzz")).toEqual([]);
  });

  it("folds consecutive options under one provider header", () => {
    expect(groupPickerOptions([base, noTools, chat])).toEqual([
      { group: "Demo", options: [base, noTools] },
      { group: "Other", options: [chat] },
    ]);
    // Non-consecutive same-group options keep their own header (catalog order is preserved).
    expect(groupPickerOptions(options)).toHaveLength(3);
  });

  it("puts a bounded Recent group first, keeping only options the filter still shows", () => {
    const groups = pickerGroups(filterPickerOptions(options, ""), ["other/chat", "gone/x", "demo/coder"], "Recent");
    expect(groups[0]).toEqual({ key: "recent", label: "Recent", options: [chat, base] });
    const filtered = pickerGroups(filterPickerOptions(options, "demo"), ["other/chat"], "Recent");
    expect(filtered[0].key).toBe("group:0:Demo");
  });

  it("gives every run of a repeated provider label its own key", () => {
    const keys = pickerGroups(options, [], "Recent").map((group) => group.key);
    expect(keys).toEqual(["group:0:Demo", "group:0:Other", "group:1:Demo"]);
    // A label that looks like a run suffix cannot collide with a real repeat.
    const lookalike: PickerOption = { value: "x/y", label: "Y", group: "1:Demo" };
    const tricky = pickerGroups([base, chat, noTools, lookalike], [], "Recent").map((group) => group.key);
    expect(new Set(tricky).size).toBe(tricky.length);
  });
});

describe("model identities", () => {
  it("shows routed model artwork on the chip, Recent and catalog rows without rebranding the gateway", async () => {
    const ref = "sub2api/gpt-alias";
    const rows = composerModelOptions(pickerModelOptions({ model: ref, models: [{
      ref, modelID: "combo/google/Gemini-4-neon", providerName: "Proxy", modelName: "Fast",
      context: 128000, output: 8192, apiKeySet: true, toolCalling: true, inputModalities: ["text"], reasoningFormat: "",
    }] }, { missingKey: t.modelMissingKey, noToolCalling: t.modelNoToolCalling }), t);
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<ModelPicker
      ariaLabel={t.modelSelect} value={ref} options={rows} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[ref]} onChange={onChange}
    />);
    const chip = screen.getByRole("button", { name: "Model: Fast" });
    expect(chip.querySelector('[data-brand="gemini"]')).toHaveAttribute("aria-hidden", "true");
    await user.click(chip);
    expect(screen.getByRole("group", { name: "Proxy" }).querySelector('[data-brand="sub2api"]')).toBeInTheDocument();
    const matches = screen.getAllByRole("option", { name: /Fast/ });
    expect(matches).toHaveLength(2);
    for (const match of matches) expect(match.querySelector('[data-brand="gemini"]')).toBeInTheDocument();
    const gradients = Array.from(document.querySelectorAll("linearGradient"), (node) => node.id);
    expect(new Set(gradients).size).toBe(gradients.length);
    await user.click(matches[0]);
    expect(onChange).toHaveBeenCalledWith(ref);
  });

  it("distinguishes provider and family for nested model IDs and keeps unknown options generic", async () => {
    const routed = [
      ["combo/openai/GPT-6.3-astra", "openai"], ["combo/claude-haiku-5-5", "claude"],
      ["deepseek-ai/DeepSeek-R1-0528", "deepseek"], ["Qwen/Qwen3-VL-32B", "qwen"],
      ["z-ai/glm-5.2", "zai"], ["moonshotai/kimi-k3", "kimi"],
    ];
    const rows = routed.map(([value, label]) => ({ value: `antseed/${value}`, label, group: "AntSeed" }));
    const other = { value: "openai-compatible/another-gpt-wrapper", label: "Custom", group: "OpenAI Compatible" };
    render(<ModelPicker
      ariaLabel={t.modelSelect} value={other.value} options={[...rows, other]} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[]} onChange={vi.fn()}
    />);
    const chip = screen.getByRole("button", { name: "Model: Custom" });
    expect(chip.querySelector("[data-brand]")).toBeNull();
    await userEvent.setup().click(chip);
    expect(screen.getByRole("group", { name: "OpenAI Compatible" }).querySelector("[data-brand]")).toBeNull();
    expect(screen.getByRole("group", { name: "AntSeed" }).querySelector('[data-brand="antseed"]')).toBeInTheDocument();
    for (const [, brand] of routed) {
      expect(screen.getByRole("option", { name: new RegExp(`^${brand} `) }).querySelector("[data-brand]")).toHaveAttribute("data-brand", brand);
    }
  });
});

describe("ModelPicker keyboard flow", () => {
  it("arrows skip disabled rows, Enter picks, Esc closes and returns focus to the chip", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<ModelPicker
      ariaLabel={t.modelSelect} value="" options={options} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[]} onChange={onChange}
    />);
    const trigger = screen.getByRole("button", { name: `${t.modelSelect}: ${t.noModels}` });
    await user.click(trigger);
    const search = screen.getByRole("textbox", { name: t.modelSearch });
    expect(search).toHaveFocus();

    // ArrowDown lands on the first enabled row; the disabled row is skipped by Enter.
    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChange).toHaveBeenCalledWith("other/chat");

    // Picking closes the menu; reopen, then Esc must close it and put focus back on the chip.
    await user.click(trigger);
    fireEvent.keyDown(screen.getByRole("textbox", { name: t.modelSearch }), { key: "Escape" });
    expect(screen.queryByRole("textbox", { name: t.modelSearch })).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("marks the current model, shows the pending tag, and refuses disabled rows by click", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<ModelPicker
      ariaLabel={t.modelSelect} value="demo/coder" options={options} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[]} pendingLabel={t.modelPending} onChange={onChange}
    />);
    expect(screen.getByText(t.modelPending)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: `${t.modelSelect}: Coder` }));
    const selected = screen.getAllByRole("option").find((o) => o.getAttribute("aria-selected") === "true");
    expect(selected).toHaveTextContent("Coder");

    const disabled = screen.getByRole("option", { name: /Plain/ });
    expect(disabled).toBeDisabled();
    await user.click(disabled);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("renders repeated labels and a Recent copy without duplicate keys, ids or active rows", async () => {
    const user = userEvent.setup();
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => undefined);
    try {
      render(<ModelPicker
        ariaLabel={t.modelSelect} value="" options={options} placeholder={t.noModels}
        searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
        recentRefs={["demo/coder"]} onChange={() => undefined}
      />);
      await user.click(screen.getByRole("button", { name: `${t.modelSelect}: ${t.noModels}` }));
      const rows = screen.getAllByRole("option");
      // Recent(Coder) + Demo(Coder) + Other(Chat) + Demo(Plain).
      expect(rows).toHaveLength(4);
      expect(new Set(rows.map((row) => row.id)).size).toBe(4);

      // Walk to the provider copy of Coder: only that row is active, not its Recent twin.
      const search = screen.getByRole("textbox", { name: t.modelSearch });
      fireEvent.keyDown(search, { key: "ArrowDown" });
      fireEvent.keyDown(search, { key: "ArrowDown" });
      const active = rows.filter((row) => row.classList.contains("is-active"));
      expect(active).toEqual([rows[1]]);
      expect(search).toHaveAttribute("aria-activedescendant", rows[1].id);

      const keyWarnings = consoleError.mock.calls.filter((call) => String(call[0]).includes("same key"));
      expect(keyWarnings).toEqual([]);
    } finally {
      consoleError.mockRestore();
    }
  });

  it.each([
    { keys: ["ArrowDown"], row: 1, expected: base.value },
    { keys: ["ArrowDown", "ArrowDown"], row: 3, expected: chat.value },
    { keys: ["ArrowDown", "ArrowUp"], row: 3, expected: chat.value },
    { keys: ["End", "Home"], row: 1, expected: base.value },
    { keys: ["End"], row: 3, expected: chat.value },
  ])("keeps $keys, focus and Enter aligned across disabled rows", async ({ keys, row, expected }) => {
    const onChange = vi.fn();
    // A previously used model can become unavailable. Both its Recent and provider rows stay visible.
    render(<ModelPicker
      ariaLabel={t.modelSelect} value="" options={[base, noTools, chat]} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[noTools.value]} onChange={onChange}
    />);
    await userEvent.setup().click(screen.getByRole("button", { name: `${t.modelSelect}: ${t.noModels}` }));
    const search = screen.getByRole("textbox", { name: t.modelSearch });
    const rows = screen.getAllByRole("option");
    expect(rows).toHaveLength(4);
    expect(rows[0]).toBeDisabled();
    expect(rows[2]).toBeDisabled();
    for (const key of keys) fireEvent.keyDown(search, { key });
    const active = rows.filter((option) => option.classList.contains("is-active")).map((option) => option.id);
    const descendant = search.getAttribute("aria-activedescendant");
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChange.mock.calls).toEqual([[expected]]);
    expect(active).toEqual([rows[row].id]);
    expect(descendant).toBe(rows[row].id);
  });

  it("clears the previous query and active row before a reopened search receives focus", async () => {
    const user = userEvent.setup();
    const focused: [string, string | null][] = [];
    render(
      <div onFocusCapture={({ target }) => {
        if (target instanceof HTMLInputElement) focused.push([target.value, target.getAttribute("aria-activedescendant")]);
      }}>
        <ModelPicker
          ariaLabel={t.modelSelect} value="" options={options} placeholder={t.noModels}
          searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
          recentRefs={[]} onChange={() => undefined}
        />
      </div>,
    );
    const trigger = screen.getByRole("button", { name: `${t.modelSelect}: ${t.noModels}` });
    await user.click(trigger);
    await user.keyboard("chat{ArrowDown}{Enter}");
    await user.click(trigger);
    expect(focused).toEqual([["", null], ["", null]]);
  });

  it("keeps an identical peer ref out of Recent and follows its keyboard row through a refresh", async () => {
    const onChange = vi.fn();
    const source = { harness: "custom-agent", selector: "deployment" };
    const peer = { ...base, group: "Review", source };
    const props = {
      ariaLabel: t.modelSelect, value: base.value, placeholder: t.noModels, searchLabel: t.modelSearch,
      emptyLabel: t.noModelMatches, recentLabel: t.recentModels, recentRefs: [base.value], onChange,
      peer: { ...source, label: "Review" },
    };
    const view = render(<ModelPicker {...props} options={[peer, base]} />);
    await userEvent.setup().click(screen.getByRole("button", { name: "Model: Coder" }));
    const rows = screen.getAllByRole("option");
    expect(rows.map((row) => row.getAttribute("aria-selected"))).toEqual(["false", "true", "false"]);
    const search = screen.getByRole("textbox", { name: t.modelSearch });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    view.rerender(<ModelPicker {...props} options={[chat, peer, base]} />);
    expect(search).toHaveAttribute("aria-activedescendant", screen.getByRole("option", { selected: true }).id);
    fireEvent.keyDown(search, { key: "Enter", isComposing: true });
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChange).toHaveBeenCalledExactlyOnceWith(base.value, source);
  });

  it("does not select a replacement row when the highlighted model disappears", async () => {
    const onChange = vi.fn();
    const props = {
      ariaLabel: t.modelSelect, value: "", placeholder: t.noModels, searchLabel: t.modelSearch, emptyLabel: t.noModelMatches,
      recentLabel: t.recentModels, recentRefs: [], onChange,
    };
    const view = render(<ModelPicker {...props} options={[chat, base]} />);
    await userEvent.setup().click(screen.getByRole("button"));
    const search = screen.getByRole("textbox", { name: t.modelSearch });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    view.rerender(<ModelPicker {...props} options={[base]} />);
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChange).not.toHaveBeenCalled();
    expect(search).toHaveFocus();
    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChange).toHaveBeenCalledExactlyOnceWith(base.value);
  });

  it("keeps pagination and the settings action reachable without committing a model", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onSelect = vi.fn();
    const rows = Array.from({ length: 129 }, (_, index) => ({ value: `demo/${index}`, label: `Choice ${index}` }));
    render(<ModelPicker ariaLabel={t.modelSelect} value="demo/0" options={rows} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels} recentRefs={[]}
      onChange={onChange} pagination={{ previous: t.harnessPrevious, next: t.harnessNext }}
      footer={{ label: t.providerSettings, onSelect }} />);
    await user.click(screen.getByRole("button", { name: "Model: Choice 0" }));
    const search = screen.getByRole("textbox", { name: t.modelSearch });
    await user.keyboard("{ArrowDown}");
    await user.click(screen.getByRole("button", { name: t.harnessNext }));
    expect(search).toHaveFocus();
    expect(search).not.toHaveAttribute("aria-activedescendant");
    expect(screen.getByRole("option")).toHaveTextContent("Choice 128");
    await user.keyboard("{PageUp}");
    expect(screen.getByRole("option", { selected: true })).toHaveTextContent("Choice 0");
    await user.keyboard("{PageDown}");
    await user.click(screen.getByRole("button", { name: t.harnessPrevious }));
    expect(screen.getByRole("option", { selected: true })).toHaveTextContent("Choice 0");
    await user.tab();
    expect(screen.getByRole("button", { name: t.harnessNext })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: t.providerSettings })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledOnce();
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows an empty state when nothing matches", async () => {
    const user = userEvent.setup();
    render(<ModelPicker
      ariaLabel={t.modelSelect} value="" options={options} placeholder={t.noModels}
      searchLabel={t.modelSearch} emptyLabel={t.noModelMatches} recentLabel={t.recentModels}
      recentRefs={[]} onChange={() => undefined}
    />);
    await user.click(screen.getByRole("button", { name: `${t.modelSelect}: ${t.noModels}` }));
    await user.type(screen.getByRole("textbox", { name: t.modelSearch }), "zzz");
    expect(screen.getByText(t.noModelMatches)).toBeInTheDocument();
  });
});

describe("MenuPicker", () => {
  it("moves through the menu with arrows and Enter picks", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<MenuPicker
      ariaLabel={t.agentsPolicy} value="workspace" placeholder={t.workspace}
      options={[
        { value: "read-only", label: t.readOnly },
        { value: "workspace", label: t.workspace },
      ]}
      onChange={onChange}
    />);
    const chip = screen.getByRole("button", { name: `${t.agentsPolicy}: ${t.workspace}` });
    await user.click(chip);
    const items = screen.getAllByRole("menuitemradio");
    // Opening puts focus on the checked option.
    expect(items[1]).toHaveFocus();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowDown" });
    expect(items[0]).toHaveFocus();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowDown" });
    expect(items[1]).toHaveFocus();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowUp" });
    expect(items[0]).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledWith("read-only");
    expect(chip).toHaveFocus();
  });

  it("opens from the chip with ArrowDown and Esc returns focus to it", async () => {
    const user = userEvent.setup();
    render(<MenuPicker
      ariaLabel={t.agentsPolicy} value="read-only" placeholder={t.readOnly}
      options={[
        { value: "read-only", label: t.readOnly },
        { value: "workspace", label: t.workspace },
      ]}
      onChange={() => undefined}
    />);
    const chip = screen.getByRole("button", { name: `${t.agentsPolicy}: ${t.readOnly}` });
    chip.focus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menu")).toBeInTheDocument();
    expect(screen.getAllByRole("menuitemradio")[0]).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(chip).toHaveFocus();
  });

  it("shows why a capped control is disabled", () => {
    render(<MenuPicker
      ariaLabel={t.policy} value="full" placeholder={t.full} disabled disabledReason={t.agentsDelegationFixed}
      options={[{ value: "full", label: t.full }]} onChange={() => undefined}
    />);
    const chip = screen.getByRole("button", { name: `${t.policy}: ${t.full}` });
    expect(chip).toBeDisabled();
    expect(chip).toHaveAttribute("title", t.agentsDelegationFixed);
  });
});
