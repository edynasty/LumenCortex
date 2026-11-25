import { describe, expect, it } from "vitest";
import { revealOffset } from "./reveal";

// A 300px list over 1000px of tabs, faded 24px at a clipped edge.
const list = (scrollLeft: number) => ({ scrollLeft, clientWidth: 300, scrollWidth: 1000 });
const FADE = 24;

describe("revealOffset", () => {
  it("keeps the scroll when the tab is already clear of both fades", () => {
    expect(revealOffset(list(200), { left: 300, width: 100 }, FADE)).toBe(200);
  });

  it("brings a tab cut at the start in with the fade's width before it", () => {
    expect(revealOffset(list(400), { left: 380, width: 100 }, FADE)).toBe(356);
  });

  it("brings a tab under the end fade in with the fade's width after it", () => {
    // Inside the list (480 < 500) but its end sits in the last 24px.
    expect(revealOffset(list(200), { left: 380, width: 100 }, FADE)).toBe(204);
  });

  it("stops at either end of the list, where that side has no fade", () => {
    expect(revealOffset(list(300), { left: 0, width: 100 }, FADE)).toBe(0);
    expect(revealOffset(list(0), { left: 900, width: 100 }, FADE)).toBe(700);
  });

  it("centres a tab the list cannot hold with both fades", () => {
    const narrow = { scrollLeft: 0, clientWidth: 138, scrollWidth: 700 };
    // 34px of room: 17px either side, the same share for the icon and the close glyph.
    expect(revealOffset(narrow, { left: 300, width: 104 }, FADE)).toBe(283);
    expect(revealOffset(narrow, { left: 0, width: 104 }, FADE)).toBe(0);
  });

  it("never scrolls a list that does not overflow", () => {
    expect(revealOffset({ scrollLeft: 0, clientWidth: 300, scrollWidth: 300 }, { left: 250, width: 50 }, FADE)).toBe(0);
  });
});
