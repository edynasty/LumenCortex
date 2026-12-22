import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { editorCursor, setEditorCursor, useEditorCursor } from "./editor-cursor-store";

const renders = { parent: 0, child: 0 };

function Cursor({ groupId }: { groupId: string }) {
  renders.child += 1;
  const cursor = useEditorCursor(groupId);
  return <span data-testid="cursor">{cursor ? `${cursor.line}:${cursor.column}` : "none"}</span>;
}

function Shell({ groupId }: { groupId: string }) {
  renders.parent += 1;
  return <Cursor groupId={groupId} />;
}

afterEach(() => {
  setEditorCursor("g1", null);
  setEditorCursor("g2", null);
  renders.parent = 0;
  renders.child = 0;
});

describe("editor cursor store", () => {
  it("re-renders only the item that reads the cursor, and only when it moves", () => {
    render(<Shell groupId="g1" />);
    expect(screen.getByTestId("cursor").textContent).toBe("none");
    const base = { ...renders };

    act(() => setEditorCursor("g1", { line: 3, column: 7 }));
    expect(screen.getByTestId("cursor").textContent).toBe("3:7");
    expect(renders.parent).toBe(base.parent);
    expect(renders.child).toBe(base.child + 1);

    // The same position, or another group's cursor, renders nothing.
    act(() => setEditorCursor("g1", { line: 3, column: 7 }));
    act(() => setEditorCursor("g2", { line: 9, column: 1 }));
    expect(renders.child).toBe(base.child + 1);
    expect(editorCursor("g2")).toEqual({ line: 9, column: 1 });

    // The editor stops showing a file: the item goes.
    act(() => setEditorCursor("g1", null));
    expect(screen.getByTestId("cursor").textContent).toBe("none");
    expect(renders.parent).toBe(base.parent);
  });
});
