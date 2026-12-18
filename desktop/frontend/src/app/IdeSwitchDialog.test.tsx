import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import { IdeSwitchDialog } from "./IdeSwitchDialog";

describe("IdeSwitchDialog", () => {
  it("names both checkouts verbatim, even with $ patterns and slot text in them", () => {
    const labels = copy.en;
    render(<IdeSwitchDialog ask={{ from: "a$&b$$c$'d", to: "x{from}$`y", confirm: () => {} }} labels={labels} onCancel={() => {}} />);
    expect(screen.getByText("The IDE is pinned to “a$&b$$c$'d”. Opening this needs “x{from}$`y”; the editors of the current checkout are kept.")).toBeInTheDocument();
  });
});
