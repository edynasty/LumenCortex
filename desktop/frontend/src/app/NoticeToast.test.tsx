import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NOTICE_MS, NoticeToast, type AppNotice } from "./NoticeToast";

function Harness({ initial }: { initial: AppNotice | null }) {
  const [notice, setNotice] = useState<AppNotice | null>(initial);
  return (
    <>
      <button type="button">before</button>
      <button type="button" onClick={() => setNotice({ text: "Restoring 1 of 4", busy: true })}>progress</button>
      <NoticeToast notice={notice} closeLabel="Close" onDismiss={() => setNotice(null)} />
    </>
  );
}

const archived: AppNotice = { text: "Archived 4 sessions", action: { label: "Undo", run: () => {} } };
const toast = () => document.querySelector(".notice-toast");
const open = () => toast()?.getAttribute("data-state") === "open";

describe("NoticeToast", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("announces the result once and closes by itself after its time", () => {
    render(<Harness initial={archived} />);
    expect(screen.getByRole("status")).toHaveTextContent("Archived 4 sessions");
    act(() => vi.advanceTimersByTime(NOTICE_MS - 1));
    expect(open()).toBe(true);
    act(() => vi.advanceTimersByTime(1));
    expect(open()).toBe(false);
    expect(screen.getByRole("status")).toHaveTextContent("");
  });

  it("stays while the pointer is over it or the focus is in it (WCAG 2.2.1), and counts again after", () => {
    render(<Harness initial={archived} />);
    fireEvent.pointerEnter(toast()!);
    act(() => vi.advanceTimersByTime(NOTICE_MS * 2));
    expect(open()).toBe(true);
    fireEvent.pointerLeave(toast()!);
    // Testing Library's focus events are the focusin / focusout React listens to.
    const undo = screen.getByRole("button", { name: "Undo" });
    fireEvent.focus(undo);
    act(() => vi.advanceTimersByTime(NOTICE_MS * 2));
    expect(open()).toBe(true);
    fireEvent.blur(undo, { relatedTarget: screen.getByRole("button", { name: "before" }) });
    act(() => vi.advanceTimersByTime(NOTICE_MS));
    expect(open()).toBe(false);
  });

  it("Esc closes it from inside and gives the focus back where it came from", () => {
    render(<Harness initial={archived} />);
    const before = screen.getByRole("button", { name: "before" });
    before.focus();
    const undo = screen.getByRole("button", { name: "Undo" });
    fireEvent.focus(undo, { relatedTarget: before });
    undo.focus();
    fireEvent.keyDown(undo, { key: "Escape" });
    expect(open()).toBe(false);
    expect(document.activeElement).toBe(before);
  });

  it("progress keeps it open without a timer or an action, and is not announced", () => {
    render(<Harness initial={archived} />);
    fireEvent.click(screen.getByRole("button", { name: "progress" }));
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent("");
    act(() => vi.advanceTimersByTime(NOTICE_MS * 3));
    expect(open()).toBe(true);
    expect(toast()).toHaveTextContent("Restoring 1 of 4");
  });
});
