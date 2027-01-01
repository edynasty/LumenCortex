import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Message } from "../../types";
import { MessageItem } from "./MessageItem";
import { groupEntries } from "./thread-entries";
import { formatByteSize } from "../../lib/omp-import";

const t = copy.en;
const labels = {
  roleUser: t.messageRoleUser,
  roleAssistant: t.messageRoleAssistant,
  roleTool: t.messageRoleTool,
  roleSystem: t.messageRoleSystem,
  copy: t.copy,
  copied: t.copied,
  runtimeNotice: t.runtimeNotice,
  messageThought: t.messageThought,
  messageWithheld: t.messageWithheld,
  originTaskResult: t.originTaskResult,
  messageOmitted: t.messageOmitted,
  messageOmittedBody: t.messageOmittedBody,
  originToolInterrupted: t.originToolInterrupted,
  originToolInterruptedBody: t.originToolInterruptedBody,
  originCompletionBlocked: t.originCompletionBlocked,
  originRepeatedSteps: t.originRepeatedSteps,
  originResume: t.originResume,
  originTurn: t.originTurn,
  originImported: t.originImported,
  originImportedNotice: t.originImportedNotice,
  originImportedMarker: t.originImportedMarker,
  originRuntimeRecord: t.originRuntimeRecord,
  workTitle: t.workTitle,
  workCalls: t.workCalls,
  showOutput: t.showOutput,
  hideOutput: t.hideOutput,
  remember: t.remember,
  remembered: t.remembered,
  rememberTitle: t.rememberTitle,
  rememberSave: t.rememberSave,
  rememberCancel: t.rememberCancel,
  rememberClipped: t.rememberClipped,
  taskNoteBytes: t.taskNoteBytes,
  quotes: t.quotes,
};

describe("MessageItem ⌘L excerpts (CP-F02)", () => {
  it("folds the excerpts a message was sent with under their header, in either language, and copies the message as sent", async () => {
    for (const header of [copy.en.quoteHeader, copy["zh-CN"].quoteHeader]) {
      const content = `why is this slow?\n\n${header}\n\nsrc/a.go:3-4 (Project checkout, revision abc when read)\n\`\`\`\`go\nx := "\`\`\`"\n\`\`\`\`\n`;
      const { container, unmount } = render(<MessageItem message={{ sessionId: "s", seq: 1, role: "user", json: { content } }} labels={labels} />);
      const bubble = container.querySelector(".msg-user-bubble")!;
      expect(bubble.firstChild?.textContent).toBe("why is this slow?");
      const details = container.querySelector("details.msg-user-quotes")!;
      expect(details.hasAttribute("open")).toBe(false);
      expect(details.querySelector("summary")).toHaveTextContent(t.quotes);
      expect(details.querySelector(".thread-code-block")).not.toBeNull();
      expect(details.textContent).toContain('x := "```"');
      unmount();
    }
  });

  it("leaves a message without an excerpt header as typed", () => {
    const { container } = render(<MessageItem message={{ sessionId: "s", seq: 1, role: "user", json: { content: "a\n\n```go\nb\n```" } }} labels={labels} />);
    expect(container.querySelector("details")).toBeNull();
    expect(container.querySelector(".msg-user-bubble")).toHaveTextContent("```go");
  });
});

it("Q8: never shows a user bubble for a raw row with a top-level runtime origin", () => {
  const message = row("user", { role: "user", content: "Runtime rejected completion", origin: "completion_blocked" });
  const { container, rerender } = render(<MessageItem labels={labels} message={message} />);
  expect(screen.getByRole("note")).toHaveTextContent(t.originCompletionBlocked);
  expect(container.querySelector(".msg-user-bubble")).toBeNull();
  rerender(<MessageItem labels={labels} message={row("user", { role: "user", content: "Runtime rejected completion", origin: "" })} />);
  expect(container.querySelector(".msg-user-bubble")).toHaveTextContent("Runtime rejected completion");
});

describe("MessageItem display thoughts", () => {
  it("keeps the read-only disclosure out of the clipboard and the saved note", async () => {
    const user = userEvent.setup();
    const onRemember = vi.fn().mockResolvedValue("");
    const message = { ...row("assistant", { content: "the answer" }), displayThought: "[detail](https://example.org)" };
    render(<MessageItem labels={labels} message={message} onRemember={onRemember} />);
    expect(screen.queryByText(message.displayThought)).toBeNull();
    await user.click(screen.getByRole("button", { name: t.messageThought }));
    expect(screen.getByText(message.displayThought)).toBeVisible();
    expect(screen.queryByRole("link")).toBeNull();
    await user.click(screen.getByRole("button", { name: t.copy }));
    expect(await navigator.clipboard.readText()).toBe("the answer");
    await user.click(screen.getByRole("button", { name: t.rememberTitle }));
    await user.click(screen.getByRole("button", { name: t.rememberSave }));
    expect(onRemember).toHaveBeenCalledWith("the answer");
  });

  it("shows tool-only thinking without answer actions and hides it on withdrawal", async () => {
    const message = { ...row("assistant", { content: null, tool_calls: [{ id: "c1", type: "function", function: { name: "read_file" } }] }), displayThought: "checking files" };
    const { rerender } = render(<MessageItem labels={labels} message={message} onRemember={vi.fn()} />);
    await userEvent.click(screen.getByRole("button", { name: t.messageThought }));
    expect(screen.getByText(message.displayThought)).toBeTruthy();
    expect(screen.getAllByRole("button")).toHaveLength(1);
    rerender(<MessageItem labels={labels} message={{ ...message, withheld: true }} />);
    expect(screen.queryByText(message.displayThought)).toBeNull();
    expect(screen.getByRole("note")).toHaveTextContent(t.messageWithheld);
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("MessageItem Remember", () => {
  it("seeds the editor with the message cut to the note bound and saves the edited text", async () => {
    const onRemember = vi.fn().mockResolvedValue("");
    render(<MessageItem labels={labels} onRemember={onRemember} message={row("assistant", { role: "assistant", content: "x".repeat(600) })} />);

    await userEvent.click(screen.getByRole("button", { name: t.rememberTitle }));
    const field = screen.getByRole("textbox", { name: t.remember }) as HTMLTextAreaElement;
    expect(field.value).toBe("x".repeat(512));
    expect(screen.getByText(t.rememberClipped.replace("{max}", "512"))).toBeTruthy();

    await userEvent.clear(field);
    await userEvent.type(field, "  rel- prefix since 1.4  ");
    await userEvent.click(screen.getByRole("button", { name: t.rememberSave }));
    expect(onRemember).toHaveBeenCalledWith("rel- prefix since 1.4");
    expect(screen.queryByRole("textbox", { name: t.remember })).toBeNull();
    expect(screen.getByRole("button", { name: t.remembered })).toBeTruthy();
  });

  it("keeps the editor open with Core's refusal, and is not offered on runtime notices", async () => {
    const onRemember = vi.fn().mockResolvedValue("This thread already has 32 notes you wrote.");
    const { unmount } = render(<MessageItem labels={labels} onRemember={onRemember} message={row("user", { role: "user", content: "use the beta flag" })} />);
    await userEvent.click(screen.getByRole("button", { name: t.rememberTitle }));
    await userEvent.click(screen.getByRole("button", { name: t.rememberSave }));
    expect(onRemember).toHaveBeenCalledWith("use the beta flag");
    expect(screen.getByRole("alert").textContent).toContain("32 notes");
    expect(screen.getByRole("textbox", { name: t.remember })).toBeTruthy();
    unmount();

    render(<MessageItem labels={labels} onRemember={onRemember} message={row("user", { role: "user", origin: "completion_blocked", content: "blocked" })} />);
    expect(screen.queryByRole("button", { name: t.rememberTitle })).toBeNull();
  });
});

function row(role: string, json: Record<string, unknown>): Message {
  return { sessionId: "s", seq: 3, role, json };
}

describe("MessageItem runtime rows", () => {
  it("renders a tool_interrupted result as a notice, not a tool card", () => {
    const { container } = render(
      <MessageItem
        labels={labels}
        message={row("tool", { role: "tool", tool_call_id: "c1", origin: "tool_interrupted", content: "run ended before the tool result was saved" })}
      />,
    );
    expect(container.querySelector(".notice-line")).not.toBeNull();
    expect(container.querySelector(".work-log")).toBeNull();
    expect(screen.getByText(t.originToolInterrupted)).toBeTruthy();
    expect(screen.getByText(t.originToolInterruptedBody)).toBeTruthy();
  });

  it("distinguishes public notice markers without needing a body or claiming they are oversized", () => {
    const marker = { role: "system", origin: "runtime_notice", content: "" };
    const { rerender } = render(<MessageItem labels={labels} message={row("system", { ...marker, kind: "runtime_notice" })} />);
    expect(screen.getByRole("note").textContent).toBe(t.originRuntimeRecord);
    rerender(<MessageItem labels={labels} message={row("system", { ...marker, kind: "runtime_notice", origin: "repeated_steps" })} />);
    expect(screen.getByRole("note").textContent).toBe(t.originRepeatedSteps);
    rerender(<MessageItem labels={labels} message={row("system", { ...marker, kind: "task_result" })} />);
    expect(screen.getByRole("note").textContent).toBe(t.originTaskResult);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("renders completion_blocked as a notice with the stored reason, not as a user message", () => {
    const { container } = render(<MessageItem labels={labels} message={row("user", { role: "user", origin: "completion_blocked", content: "Workflow contract rejected completion: tests missing" })} />);
    expect(container.querySelector(".msg-user")).toBeNull();
    expect(screen.getByText(t.originCompletionBlocked)).toBeTruthy();
    expect(screen.getByText("Workflow contract rejected completion: tests missing")).toBeTruthy();
  });

  it("shows an unknown origin by its raw value", () => {
    render(<MessageItem labels={labels} message={row("user", { role: "user", origin: "future_origin", content: "hello" })} />);
    expect(screen.getByText("future_origin")).toBeTruthy();
  });

  it("renders the rows an OMP import wrote as notices with their own titles", () => {
    const { container } = render(
      <MessageItem labels={labels} message={row("user", { role: "user", origin: "imported_notice", content: "[OMP async-result]\nBackground task finished." })} />,
    );
    expect(container.querySelector(".notice-line")).not.toBeNull();
    expect(container.querySelector(".msg-user")).toBeNull();
    expect(screen.getByText(t.originImportedNotice)).toBeTruthy();
    expect(screen.getByText(/\[OMP async-result\]/)).toBeTruthy();
  });

  it("keeps ordinary user rows as quiet bubbles", () => {
    const { container } = render(<MessageItem labels={labels} message={row("user", { role: "user", content: "fix it" })} />);
    expect(container.querySelector(".msg-user-bubble")).not.toBeNull();
    expect(container.querySelector(".notice-line")).toBeNull();
  });

  it("shows a tool row whose call is not known as one line of a work log", () => {
    const { container } = render(<MessageItem labels={labels} message={row("tool", { role: "tool", name: "search_text", content: JSON.stringify({ path: "internal/backend/provider_config.go", ok: true }) })} />);
    expect(screen.getByText("internal/backend/provider_config.go")).toBeInTheDocument();
    expect(container.querySelector(".notice-line")).toBeNull();
  });

  it("shows nothing for an assistant row that only calls tools, so its JSON is neither text, copied nor remembered", () => {
    const { container } = render(
      <MessageItem
        labels={labels}
        onRemember={vi.fn()}
        message={row("assistant", { role: "assistant", tool_calls: [{ id: "c1", name: "wait_subagent", arguments: "{}" }] })}
      />,
    );
    expect(container.textContent).toBe("");
    expect(container.querySelector("button")).toBeNull();
  });

  it("keeps the text of an assistant row that also calls tools", () => {
    render(
      <MessageItem
        labels={labels}
        onRemember={vi.fn()}
        message={row("assistant", { role: "assistant", content: "Handing this to the auditor.", tool_calls: [{ id: "c1", name: "spawn_subagent", arguments: "{}" }] })}
      />,
    );
    expect(screen.getByText("Handing this to the auditor.")).toBeTruthy();
    expect(screen.getByRole("button", { name: t.rememberTitle })).toBeTruthy();
  });
});

describe("MessageItem rows the Host did not carry", () => {
  it("says a too-large row was not shown, with its size, instead of drawing its null JSON", () => {
    const { container } = render(
      <MessageItem labels={labels} onRemember={vi.fn()} message={{ sessionId: "s", seq: 4, role: "assistant", json: null, contentOmitted: true, contentBytes: 3 << 20 }} />,
    );
    expect(screen.getByRole("note").textContent).toContain(t.messageOmitted);
    expect(container.textContent).toContain(t.messageOmittedBody(formatByteSize(3 << 20)));
    expect(container.textContent).not.toContain("{}");
    expect(container.querySelector("button")).toBeNull();
  });
});

describe("groupEntries with a row the Host did not carry", () => {
  it("keeps a withheld tool out of work groups and hides any residual identity, output and thoughts", () => {
    const hidden = { ...row("tool", { name: "private-tool", content: "private output" }), withheld: true, displayThought: "private thought" };
    expect(groupEntries([hidden], true).map((entry) => entry.kind)).toEqual(["message"]);
    const { container } = render(<MessageItem labels={labels} message={hidden} onRemember={vi.fn()} />);
    expect(container.textContent).toBe(t.messageWithheld);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("keeps a too-large tool row out of the work group so it is not drawn as an empty call", () => {
    const call = row("tool", { role: "tool", name: "read_file", content: "{}" });
    const big: Message = { sessionId: "s", seq: 9, role: "tool", json: null, contentOmitted: true, contentBytes: 2 << 20 };
    const entries = groupEntries([call, big], false);
    expect(entries.map((entry) => entry.kind)).toEqual(["work", "message"]);
  });
});
