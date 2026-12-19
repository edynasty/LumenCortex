import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { copy, type AppCopy } from "../../lib/i18n/app-copy";
import { fakeEndpoint } from "../../test/fake-endpoint";
import type { FileRead } from "../../types";
import type { CheckoutEndpoint } from "./checkout-endpoint";
import { FileEditor } from "./editors";

// Keep the real file-read hook and visible editor states without starting VS Code in JSDOM.
vi.mock("./code/CodeView", () => ({
  CodeView: ({ file }: { file: FileRead["file"] }) => file ? <pre>{file.content}</pre> : null,
}));

function showFile(endpoint: CheckoutEndpoint, labels: AppCopy = copy.en) {
  return render(
    <FileEditor
      workspace="/repo"
      endpoint={endpoint}
      path="README.md"
      editorId="readme"
      revision={0}
      labels={labels}
      onOpenChange={vi.fn()}
      onSearchIn={vi.fn()}
      onReveal={vi.fn()}
    />,
  );
}

describe("FileEditor worktree reads", () => {
  it("shows a removed worktree, not the file-not-found state", async () => {
    showFile(fakeEndpoint("/removed", { readFile: async () => ({ problem: "worktree_missing" }) }));
    expect(await screen.findByRole("heading", { name: copy.en.ideFileWorktreeMissing })).toBeInTheDocument();
    expect(screen.queryByText(copy.en.ideFileNotFound)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: copy.en.retry })).not.toBeInTheDocument();
  });

  it("retries the same checkout when a worktree is not ready", async () => {
    const readFile = vi.fn<() => Promise<FileRead>>()
      .mockResolvedValueOnce({ problem: "worktree_not_ready" })
      .mockResolvedValueOnce({ file: { path: "README.md", revision: "r1", size: 4, content: "tree", binary: false, bom: false, eol: "" } });
    const labels = copy["zh-CN"];
    showFile(fakeEndpoint("/provisioning", { readFile }), labels);
    expect(await screen.findByRole("heading", { name: labels.ideFileWorktreeNotReady })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: labels.retry }));
    expect(await screen.findByText("tree")).toBeInTheDocument();
    expect(readFile).toHaveBeenLastCalledWith("README.md");
    expect(screen.queryByText(labels.ideFileWorktreeNotReady)).not.toBeInTheDocument();
  });
});
