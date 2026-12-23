import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Message } from "../../types";
import { groupEntries } from "./thread-entries";
import { WorkGroup } from "./WorkGroup";

const labels = { workTitle: "Work", workCalls: "{count} calls", showOutput: "Show", hideOutput: "Hide" };
const row = (seq: number, role: string, json: unknown): Message => ({ sessionId: "s", seq, role, json }) as Message;
const call = (id: string, args: unknown) => ({ id, name: "bash", arguments: args });
const result = (seq: number, id: string, content: string) => row(seq, "tool", { role: "tool", tool_call_id: id, name: "bash", content });

describe("WorkGroup command line", () => {
  const calls = row(1, "assistant", {
    role: "assistant",
    tool_calls: [call("a", { command: "go vet ./..." }), call("b", '{"command":"go test ./..."}'), call("c", { command: "rm -rf /" })],
  });
  const results = [
    result(2, "a", '{"exitCode":0,"stdout":{"head":"ok"}}'),
    result(3, "b", '{"exitCode":1}'),
    result(4, "c", '{"command":"echo replaced by a hook","exitCode":0}'),
    result(5, "missing", '{"exitCode":0,"note":"no call in this window"}'),
  ];

  it("names each call by the command it ran, not by its result", () => {
    const work = groupEntries([calls, ...results], true, new Map()).find((entry) => entry.kind === "work");
    if (work?.kind !== "work") throw new Error("the results did not fold into one group");
    render(<WorkGroup messages={work.messages} commands={work.commands} live={work.live} labels={labels} />);
    expect(screen.getByText("go vet ./...")).toBeInTheDocument();
    expect(screen.getByText("go test ./...")).toBeInTheDocument();
    expect(screen.getByText("echo replaced by a hook")).toBeInTheDocument();
    expect(screen.queryByText("rm -rf /")).toBeNull();
    expect(screen.getByText(/no call in this window/)).toBeInTheDocument();
  });

  it("pairs a result with the call before it when a later call reuses the id", () => {
    const step = (seq: number, command: string) => [
      row(seq, "assistant", { role: "assistant", tool_calls: [call("a", { command })] }),
      result(seq + 1, "a", '{"exitCode":0}'),
    ];
    const work = groupEntries([...step(1, "first"), ...step(3, "second")], false, new Map()).flatMap((entry) =>
      entry.kind === "work" ? [entry.commands.get("a")] : [],
    );
    expect(work).toEqual(["first", "second"]);
  });
});
