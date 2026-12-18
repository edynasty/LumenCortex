import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { SettingsSearchResults, type SettingsSearch } from "./SettingsSearch";

describe("SettingsSearchResults", () => {
  it("repeats a query that finds nothing verbatim, $ patterns included", () => {
    const query = "a$&b$$c$'d$1";
    const search: SettingsSearch = {
      entries: [], text: query, query, results: [], active: 0,
      setText: () => {}, setActive: () => {}, clear: () => {},
    };
    render(
      <SettingsSearchResults
        search={search}
        labels={copy.en}
        listId="results"
        where={{ globalPath: "", workspace: "" }}
        paneTitle={() => ""}
        paneIcon={() => "search"}
        onOpen={() => {}}
      />,
    );
    expect(screen.getByRole("status")).toHaveTextContent(`No setting matches “${query}”`);
  });
});
