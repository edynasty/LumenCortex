import { act, renderHook } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { IslandConfig } from "../../types";
import { setIslandPreference } from "../../lib/island-preference";
import { useIsland } from "./useIsland";

const mocks = vi.hoisted(() => ({ configure: vi.fn(), listeners: new Set<(target: { path: string; sessionId: string }) => void>() }));
vi.mock("../../lib/bridge", () => ({
  bridge: { configureIsland: mocks.configure },
  onIslandOpen: (callback: (target: { path: string; sessionId: string }) => void) => {
    mocks.listeners.add(callback);
    return () => mocks.listeners.delete(callback);
  },
}));

beforeEach(() => {
  mocks.configure.mockReset();
  mocks.listeners.clear();
  setIslandPreference({ enabled: true, display: "front" });
});

const input = { locale: "zh-CN" as const, policy: "workspace" as const, maxSteps: 40, onOpen: () => undefined };

it("sends settings one after the other, so the last one stands", async () => {
  const answers: { config: IslandConfig; settle: (error?: Error) => void }[] = [];
  mocks.configure.mockImplementation((config: IslandConfig) => new Promise<void>((resolve, reject) => {
    answers.push({ config, settle: (error) => (error ? reject(error) : resolve()) });
  }));
  const { rerender } = renderHook((props) => useIsland(props), { initialProps: { ...input, locale: "zh-CN" as "zh-CN" | "en" } });
  await act(async () => undefined);
  act(() => setIslandPreference({ enabled: false }));
  rerender({ ...input, locale: "en" });
  await act(async () => undefined);
  expect(answers).toHaveLength(1);
  expect(answers[0].config).toMatchObject({ enabled: true, display: "front", run: { policy: "workspace", maxSteps: 40 } });
  // One that fails does not hold up the next.
  await act(async () => answers[0].settle(new Error("closing")));
  await act(async () => answers[1].settle());
  expect(answers).toHaveLength(3);
  expect(answers[2].config).toMatchObject({ enabled: false, labels: { approve: "Approve" } });
});

it("opens with the newest callback and stops listening with the window", () => {
  mocks.configure.mockResolvedValue(undefined);
  const first = vi.fn();
  const second = vi.fn();
  const { rerender, unmount } = renderHook((props) => useIsland(props), { initialProps: { ...input, onOpen: first } });
  rerender({ ...input, onOpen: second });
  mocks.listeners.forEach((listener) => listener({ path: "/p", sessionId: "s" }));
  expect(first).not.toHaveBeenCalled();
  expect(second).toHaveBeenCalledWith("/p", "s");
  unmount();
  expect(mocks.listeners.size).toBe(0);
});
