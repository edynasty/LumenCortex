import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { SearchResult } from "../../types";
import { fakeEndpoint } from "../../test/fake-endpoint";
import { SearchView } from "./SearchView";

const mocks = vi.hoisted(() => ({ searchText: vi.fn() }));
const ENDPOINT = fakeEndpoint("", { searchText: (query, path, limit) => mocks.searchText(query, path, limit) });

const labels = copy.en;
const answer = (...paths: string[]): SearchResult => ({
  matches: paths.map((path) => ({ path, line: 1, column: 1, text: "x" })),
  truncated: false,
} as SearchResult);

function view(scope: string) {
  return <SearchView workspace="/repo" endpoint={ENDPOINT} labels={labels} focusRequest={0} scope={scope} onScopeChange={() => {}} onOpenMatch={() => {}} />;
}

describe("SearchView scope", () => {
  beforeEach(() => mocks.searchText.mockReset());

  // The chip says where the results were searched. A one-character search (Enter) is not re-run as
  // you type, so a scope change must not leave the whole checkout's answer under a file's chip.
  it("does not show one scope's results under another scope's chip", async () => {
    mocks.searchText.mockResolvedValue(answer("a.ts", "b.ts"));
    const { rerender } = render(view(""));
    const box = screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
    fireEvent.change(box, { target: { value: "x" } });
    await act(async () => { fireEvent.keyDown(box, { key: "Enter" }); });
    expect(mocks.searchText).toHaveBeenCalledWith("x", "", 500);
    expect(screen.getByTitle("b.ts")).toBeInTheDocument();

    rerender(view("a.ts"));
    expect(screen.queryByTitle("b.ts")).toBeNull();
  });

  it("drops an answer that was asked for another scope", async () => {
    let resolve: (value: SearchResult) => void = () => {};
    mocks.searchText.mockReturnValue(new Promise<SearchResult>((r) => { resolve = r; }));
    const { rerender } = render(view(""));
    const box = screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
    fireEvent.change(box, { target: { value: "x" } });
    fireEvent.keyDown(box, { key: "Enter" });
    rerender(view("a.ts"));
    await act(async () => resolve(answer("a.ts", "b.ts")));
    expect(screen.queryByTitle("b.ts")).toBeNull();
  });
});
