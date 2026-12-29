import { fireEvent, render } from "@testing-library/react";
import { expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { changesCopy } from "./changes-copy";
import { DiffLines } from "./DiffLines";
import { parseHunks } from "./patch";
import { buildRows } from "./rows";

it("puts the lines back at the left when wrapping takes the sideways scroller away", () => {
  const rows = buildRows(parseHunks("@@ -1 +1 @@\n-one\n+two\n"), "unified", { canUnfold: false });
  const view = (wrapAt?: number) => <DiffLines rows={rows} mode="unified" wrapAt={wrapAt} language="text" copy={changesCopy(copy.en)} />;
  const { container, rerender } = render(view());
  const shift = () => container.querySelector<HTMLElement>(".diff-lines")!.style.getPropertyValue("--shift");
  const scroller = container.querySelector<HTMLElement>(".diff-sideways")!;
  scroller.scrollLeft = 300;
  fireEvent.scroll(scroller);
  expect(shift()).toBe("-300px");
  rerender(view(80));
  rerender(view());
  expect(shift()).toBe("");
});
