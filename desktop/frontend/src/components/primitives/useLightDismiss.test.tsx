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

  it("does nothing while closed", () => {
    const onDismiss = vi.fn();
    render(<Surface open={false} onDismiss={onDismiss} />);
    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    fireEvent.pointerDown(screen.getByRole("button", { name: "Outside" }));
    expect(onDismiss).not.toHaveBeenCalled();
  });
});
