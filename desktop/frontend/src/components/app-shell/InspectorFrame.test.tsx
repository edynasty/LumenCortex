import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { InspectorFrame } from "./InspectorFrame";

const agents = { mode: "agents", node: <p>agents column</p> };
const ide = { mode: "ide", node: <p>ide column</p> };

describe("InspectorFrame", () => {
  // A view moved in the DOM replays the CSS entrances inside it (WebKit), hidden, on every mode switch.
  it("hands the column to the other workspace without moving either view in the document", () => {
    const { container, rerender } = render(<InspectorFrame front={agents} kept={{ ...ide, width: 320 }} />);
    const frame = container.querySelector(".inspector-frame")!;
    const before = [...frame.children];
    const moves: MutationRecord[] = [];
    const observer = new MutationObserver((records) => moves.push(...records));
    observer.observe(frame, { childList: true });

    rerender(<InspectorFrame front={ide} kept={{ ...agents, width: 320 }} />);
    moves.push(...observer.takeRecords());
    observer.disconnect();

    expect(moves).toEqual([]);
    expect([...frame.children]).toEqual(before);
    expect(frame.querySelector('[data-mode-view="ide"]')!.classList.contains("is-away")).toBe(false);
    expect(frame.querySelector('[data-mode-view="agents"]')!.classList.contains("is-away")).toBe(true);
  });
});
