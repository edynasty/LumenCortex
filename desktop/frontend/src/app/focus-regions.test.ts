import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { focusRegion, trackRegionFocus, visibleRegions } from "./focus-regions";

// jsdom lays nothing out: every element reports a 0×0 box unless given one. The shell's regions do.
function sized(element: Element, width = 100, height = 40) {
  element.getBoundingClientRect = () => ({ left: 0, top: 0, width, height, right: width, bottom: height, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
}

let untrack: () => void = () => undefined;

beforeEach(() => {
  document.body.innerHTML = `
    <header data-region="titlebar"><button id="tab">Tab</button></header>
    <nav data-region="rail"><button id="rail-a">A</button><button id="rail-b">B</button></nav>
    <div data-region="sidebar" aria-hidden="true"><button id="hidden-side">Side</button></div>
    <main data-region="main"><div role="separator" tabindex="0" id="handle"></div><textarea id="composer"></textarea></main>
    <section data-region="panel" hidden><button id="term">Terminal</button></section>
    <div data-region="auxiliary"><p>Nothing to focus</p></div>
    <button id="outside">Outside</button>
  `;
  for (const element of document.querySelectorAll("[data-region], button, textarea, [role=separator]")) sized(element);
  untrack = trackRegionFocus();
});

afterEach(() => {
  untrack();
  document.body.innerHTML = "";
});

const focused = () => (document.activeElement as HTMLElement | null)?.id || document.activeElement?.getAttribute("data-region");

describe("F6 region cycle", () => {
  it("counts only the regions on screen, in DOM order", () => {
    expect(visibleRegions().map((region) => region.dataset.region)).toEqual(["titlebar", "rail", "main", "auxiliary"]);
  });

  it("from outside every region goes to the main pane's first tabbable element, past a resize handle", () => {
    document.getElementById("outside")!.focus();
    expect(focusRegion(1)).toBe(true);
    expect(focused()).toBe("composer");
  });

  it("goes forward and back with wrap-around, focusing a region with nothing tabbable itself", () => {
    document.getElementById("composer")!.focus();
    focusRegion(1);
    expect(focused()).toBe("auxiliary");
    focusRegion(1);
    expect(focused()).toBe("tab");
    focusRegion(-1);
    expect(focused()).toBe("auxiliary");
    focusRegion(-1);
    expect(focused()).toBe("composer");
  });

  it("returns to what last had focus in a region", () => {
    document.getElementById("rail-b")!.focus();
    focusRegion(1);
    expect(focused()).toBe("composer");
    focusRegion(-1);
    expect(focused()).toBe("rail-b");
  });

  it("reports false when no region is on screen", () => {
    document.body.innerHTML = "<div data-region=\"main\" hidden></div>";
    expect(focusRegion(1)).toBe(false);
  });
});
