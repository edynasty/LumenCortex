import { useRef } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useLightDismiss } from "./useLightDismiss";

function Surface({ open, onDismiss }: { open: boolean; onDismiss: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  useLightDismiss(open, (node) => Boolean(ref.current?.contains(node)), onDismiss);
  return (
    <>
      <div ref={ref}>
        <button type="button">Inside</button>
      </div>
      <button type="button">Outside</button>
    </>
  );
}

describe("useLightDismiss", () => {
  it("dismisses when the keyboard focus moves outside, not when it moves within", () => {
    const onDismiss = vi.fn();
    render(<Surface open onDismiss={onDismiss} />);
    act(() => screen.getByRole("button", { name: "Inside" }).focus());
    expect(onDismiss).not.toHaveBeenCalled();
    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("dismisses on a press outside, not on one inside", () => {
    const onDismiss = vi.fn();
    render(<Surface open onDismiss={onDismiss} />);
    fireEvent.pointerDown(screen.getByRole("button", { name: "Inside" }));
    expect(onDismiss).not.toHaveBeenCalled();
    fireEvent.pointerDown(screen.getByRole("button", { name: "Outside" }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("preserves a WebKit button press when the enclosing pane receives focus, but not a subsequent keyboard exit", () => {
    const onDismiss = vi.fn();
    render(<div tabIndex={-1} role="main"><Surface open onDismiss={onDismiss} /></div>);
    const button = screen.getByRole("button", { name: "Inside" });
    const pane = screen.getByRole("main");
    act(() => button.focus());
    fireEvent.pointerDown(button);
    act(() => pane.focus());
    fireEvent.pointerUp(button);
    expect(onDismiss).not.toHaveBeenCalled();
    act(() => button.focus());
    act(() => pane.focus());
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("still closes on a real focus transfer during a press or after pointer cancellation", () => {
    const onDismiss = vi.fn();
    render(<div tabIndex={-1} role="main"><Surface open onDismiss={onDismiss} /></div>);
    const button = screen.getByRole("button", { name: "Inside" });
    fireEvent.pointerDown(button);
    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    expect(onDismiss).toHaveBeenCalledTimes(1);
    fireEvent.pointerDown(button);
    fireEvent.pointerCancel(button);
    act(() => screen.getByRole("main").focus());
    expect(onDismiss).toHaveBeenCalledTimes(2);
  });

  it("does nothing while closed", () => {
    const onDismiss = vi.fn();
    render(<Surface open={false} onDismiss={onDismiss} />);
    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    fireEvent.pointerDown(screen.getByRole("button", { name: "Outside" }));
    expect(onDismiss).not.toHaveBeenCalled();
  });
});
