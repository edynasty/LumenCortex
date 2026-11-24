import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import { ThreadUnavailable } from "./ThreadUnavailable";

describe("ThreadUnavailable", () => {
  it("states that the thread is gone and offers one action that closes the tab", async () => {
    const onClose = vi.fn();
    render(<ThreadUnavailable labels={copy.en} onClose={onClose} />);
    expect(screen.getByText(copy.en.tabUnavailable)).toBeInTheDocument();
    expect(screen.getByText(copy.en.tabUnavailableBody)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: copy.en.tabClose }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.getAllByRole("button")).toHaveLength(1);
  });
});
