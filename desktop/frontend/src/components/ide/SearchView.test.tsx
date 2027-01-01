import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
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

  it("does not say there are no matches when the Host stopped searching early", async () => {
    mocks.searchText.mockResolvedValue({ ...answer(), truncated: true });
    render(view(""));
    const box = screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
    fireEvent.change(box, { target: { value: "x" } });
    await act(async () => { fireEvent.keyDown(box, { key: "Enter" }); });
    expect(screen.getByText(labels.ideSearchTruncated)).toBeInTheDocument();
    expect(screen.queryByText(labels.ideSearchEmpty)).not.toBeInTheDocument();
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

describe("SearchView query ownership (D-05)", () => {
  beforeEach(() => {
    mocks.searchText.mockReset();
    vi.useFakeTimers();
  });
  afterEach(() => vi.useRealTimers());
  const el = () => screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
  const enter = () => fireEvent.keyDown(el(), { key: "Enter" });
  const type = (value: string) => fireEvent.change(el(), { target: { value } });
  const debounce = () => act(async () => { await vi.advanceTimersByTimeAsync(300); });

  it("D-05: shortening a completed query clears its old results and needs Enter for one character", async () => {
    mocks.searchText.mockResolvedValueOnce(answer("old.ts")).mockResolvedValueOnce(answer("one.ts"));
    render(view(""));
    type("xy");
    await debounce();
    expect(screen.getByTitle("old.ts")).toBeInTheDocument();
    type("x");
    expect(screen.queryByTitle("old.ts")).toBeNull();
    await debounce();
    expect(mocks.searchText).toHaveBeenCalledTimes(1);
    await act(async () => { enter(); });
    expect(mocks.searchText).toHaveBeenLastCalledWith("x", "", 500);
    expect(screen.getByTitle("one.ts")).toBeInTheDocument();
  });

  it("D-05: a pending query cannot install its result while the next query is debouncing", async () => {
    const { promise, resolve } = Promise.withResolvers<SearchResult>();
    mocks.searchText.mockReturnValueOnce(promise).mockResolvedValueOnce(answer("new.ts"));
    render(view(""));
    type("old");
    await debounce();
    type("new");
    await act(async () => { resolve(answer("old.ts")); });
    expect(screen.queryByTitle("old.ts")).toBeNull();
    expect(mocks.searchText).toHaveBeenCalledTimes(1);
    await debounce();
    expect(mocks.searchText).toHaveBeenLastCalledWith("new", "", 500);
    expect(screen.getByTitle("new.ts")).toBeInTheDocument();
  });

  it.each(["Enter", "refresh"] as const)("D-05: explicit %s consumes a pending typed search", async (action) => {
    mocks.searchText.mockResolvedValue(answer("a.ts"));
    render(view("src"));
    type("word");
    await act(async () => {
      if (action === "Enter") enter();
      else fireEvent.click(screen.getByRole("button", { name: labels.filesRefresh }));
    });
    expect(mocks.searchText).toHaveBeenCalledExactlyOnceWith("word", "src", 500);
    await debounce();
    expect(mocks.searchText).toHaveBeenCalledTimes(1);
    expect(screen.getByTitle("a.ts")).toBeInTheDocument();
  });

  it("D-05: whitespace-only edits preserve the normalized query without repeating the search", async () => {
    mocks.searchText.mockResolvedValue(answer("a.ts"));
    render(view(""));
    type("word");
    await debounce();
    expect(mocks.searchText).toHaveBeenCalledExactlyOnceWith("word", "", 500);
    type("  word  ");
    expect(screen.getByTitle("a.ts")).toBeInTheDocument();
    await debounce();
    expect(mocks.searchText).toHaveBeenCalledTimes(1);
  });
});

describe("SearchView clearing (CP-F09)", () => {
  beforeEach(() => mocks.searchText.mockReset());

  it("drops the results when the field is emptied, by typing or the clear button, and leaves Escape alone", async () => {
    mocks.searchText.mockResolvedValue(answer("a.ts"));
    render(view(""));
    const box = screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
    const search = async () => {
      fireEvent.change(box, { target: { value: "xy" } });
      await act(async () => { fireEvent.keyDown(box, { key: "Enter" }); });
      expect(screen.getByTitle("a.ts")).toBeInTheDocument();
    };

    await search();
    fireEvent.change(box, { target: { value: "" } });
    expect(screen.queryByTitle("a.ts")).toBeNull();
    expect(screen.queryByRole("button", { name: labels.ideSearchClear })).toBeNull();

    await search();
    fireEvent.click(screen.getByRole("button", { name: labels.ideSearchClear }));
    expect(box).toHaveValue("");
    expect(box).toHaveFocus();
    expect(screen.queryByTitle("a.ts")).toBeNull();

    // Escape belongs to the side bar's drawer (it closes and keeps the search, workspace-modes.spec.ts).
    await search();
    fireEvent.keyDown(box, { key: "Escape" });
    expect(box).toHaveValue("xy");
    expect(screen.getByTitle("a.ts")).toBeInTheDocument();
  });

  it("drops an answer still on its way when the field is emptied", async () => {
    let resolve: (value: SearchResult) => void = () => {};
    mocks.searchText.mockReturnValue(new Promise((done) => { resolve = done; }));
    render(view(""));
    const box = screen.getByRole("textbox", { name: labels.ideSearchPlaceholder });
    fireEvent.change(box, { target: { value: "xy" } });
    fireEvent.keyDown(box, { key: "Enter" });
    fireEvent.change(box, { target: { value: "" } });
    await act(async () => resolve(answer("a.ts")));
    expect(screen.queryByTitle("a.ts")).toBeNull();
  });
});
