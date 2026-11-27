import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { IdeController } from "../../app/hooks/useIdeController";
import { copy } from "../../lib/i18n/app-copy";
import { fakeEndpoint } from "../../test/fake-endpoint";
import { initialIde } from "../../workbench/store/ide-reducer";
import { PROJECT_CHECKOUT } from "../../workbench/store/types";
import { IdeSideBar } from "./IdeSideBar";

const labels = copy.en;
const NAMED_BY_LABEL = new Set(["SECTION", "NAV", "BUTTON", "INPUT", "TEXTAREA", "SELECT"]);

describe("IdeSideBar", () => {
  // M1S3-IR-O4: an aria-label on an element without a role is ignored by assistive technology. Each
  // view names itself (a labelled section); nothing else in the side bar may carry an ignored name.
  it("names each view as a region and carries no aria-label that nothing reads", () => {
    const ide = {
      focusAsk: null,
      checkout: PROJECT_CHECKOUT,
      endpoint: fakeEndpoint(""),
      git: { decorations: { files: new Map(), dirs: new Set() } },
      tether: { error: "", resolving: false, retry: () => {} },
    } as unknown as IdeController;
    const { container } = render(<IdeSideBar workspace="/repo" state={{ ...initialIde(), view: "debug" }} ide={ide} shown labels={labels} />);
    expect(screen.getByRole("region", { name: labels.ideDebug })).toBeInTheDocument();
    const ignored = Array.from(container.querySelectorAll("[aria-label]"))
      .filter((element) => !element.hasAttribute("role") && !NAMED_BY_LABEL.has(element.tagName))
      .map((element) => element.className);
    expect(ignored).toEqual([]);
  });
});
