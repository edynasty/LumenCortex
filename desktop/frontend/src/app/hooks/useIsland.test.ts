import { act, renderHook } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { takeSettingsReveal, useSettingsRevealRequest } from "../../components/settings/settings-reveal-request";
import type { IslandOpenTarget } from "../../lib/bridge";
import { setIslandPreference } from "../../lib/island-preference";
import type { IslandConfig } from "../../types";
import { useIsland } from "./useIsland";

const mocks = vi.hoisted(() => ({ configure: vi.fn(), listeners: new Set<(target: IslandOpenTarget) => void>() }));
vi.mock("../../lib/bridge", () => ({
  bridge: { configureIsland: mocks.configure },
  onIslandOpen: (callback: (target: IslandOpenTarget) => void) => {
    mocks.listeners.add(callback);
    return () => mocks.listeners.delete(callback);
  },
}));

function emit(target: IslandOpenTarget) {
  act(() => mocks.listeners.forEach((listener) => listener(target)));
}

const input = {
  locale: "zh-CN" as const, policy: "workspace" as const, maxSteps: 40,
  workspace: "/p", projects: { loosePath: "/loose" }, settings: { open: false },
  onGo: vi.fn(), onNewTaskInFolder: vi.fn(), onPaletteOpenChange: vi.fn(), onSidebarDrawerOpenChange: vi.fn(),
};
const navigation = {
  openSettings: vi.fn(), closeSettings: vi.fn(), closeQuickOpen: vi.fn(), closeAuxiliary: vi.fn(),
  inAgents: (go: () => void) => go(),
};

beforeEach(() => {
  vi.clearAllMocks();
  mocks.configure.mockResolvedValue(undefined);
  mocks.listeners.clear();
  setIslandPreference({ enabled: true, display: "front" });
});

it("sends settings one after the other, so the last one stands", async () => {
  const answers: { config: IslandConfig; settle: (error?: Error) => void }[] = [];
  mocks.configure.mockImplementation((config: IslandConfig) => {
    const { promise, resolve, reject } = Promise.withResolvers<void>();
    answers.push({ config, settle: (error) => (error ? reject(error) : resolve()) });
    return promise;
  });
  const { rerender } = renderHook((props) => useIsland(props, navigation), { initialProps: { ...input, locale: "zh-CN" as "zh-CN" | "en" } });
  await act(async () => undefined);
  act(() => setIslandPreference({ enabled: false }));
  rerender({ ...input, locale: "en" });
  await act(async () => undefined);
  expect(answers).toHaveLength(1);
  expect(answers[0].config).toMatchObject({
    enabled: true, display: "front", run: { policy: "workspace", maxSteps: 40 },
    labels: { empty: "还没有会话", idle: "暂无活跃会话", updateTitle: "LumenCortex {version} 已就绪" },
  });
  // One that fails does not hold up the next.
  await act(async () => answers[0].settle(new Error("closing")));
  await act(async () => answers[1].settle());
  expect(answers).toHaveLength(3);
  expect(answers[2].config).toMatchObject({
    enabled: false, labels: { approve: "Approve", newChat: "New chat", openApp: "Open LumenCortex", updateTitle: "LumenCortex {version} is ready" },
  });
});

it("opens a complete thread in conversation view with the latest handler, and stops with the window", () => {
  const onGo = vi.fn();
  const { rerender, unmount } = renderHook((props) => useIsland(props, navigation), { initialProps: input });
  rerender({ ...input, onGo });
  emit({ path: "", sessionId: "s" });
  emit({ path: "/p", sessionId: " " });
  expect(navigation.closeQuickOpen).not.toHaveBeenCalled();
  emit({ path: "/other", sessionId: "s" });
  expect(input.onGo).not.toHaveBeenCalled();
  expect(onGo).toHaveBeenCalledExactlyOnceWith("/other", { kind: "thread", sessionId: "s", view: "conversation" });
  unmount();
  expect(mocks.listeners.size).toBe(0);
});

it("navigates to the current project's new composer or the welcome screen's no-project composer", () => {
  const { rerender } = renderHook((props) => useIsland(props, navigation), { initialProps: input });
  rerender({ ...input, workspace: "/next" });
  emit({ action: "new", path: "", sessionId: "" });
  expect(input.onGo).toHaveBeenCalledExactlyOnceWith("/next", { kind: "new-task" });
  rerender({ ...input, workspace: "", settings: { open: true } });
  emit({ action: "new", path: "", sessionId: "" });
  expect(navigation.closeSettings).toHaveBeenCalledOnce();
  expect(input.onGo).toHaveBeenLastCalledWith("/loose", { kind: "new-task" });
  expect(input.onNewTaskInFolder).not.toHaveBeenCalled();
  rerender({ ...input, workspace: "", projects: { loosePath: "" } });
  emit({ action: "new", path: "", sessionId: "" });
  expect(input.onNewTaskInFolder).toHaveBeenCalledOnce();
  expect(input.onGo).toHaveBeenCalledTimes(2);
});

it("reveals Software Update in the current settings host without opening a conversation", () => {
  const openSettings = vi.fn();
  const { result, rerender } = renderHook((actions) => {
    useIsland(input, actions);
    return useSettingsRevealRequest();
  }, { initialProps: navigation });
  rerender({ ...navigation, openSettings });
  emit({ action: "update", path: "", sessionId: "" });
  expect(navigation.openSettings).not.toHaveBeenCalled();
  expect(openSettings).toHaveBeenCalledExactlyOnceWith("about");
  expect(result.current?.id).toBe("about.update");
  expect(takeSettingsReveal(result.current!)).toBe(true);
  expect(input.onGo).not.toHaveBeenCalled();
  expect(input.onNewTaskInFolder).not.toHaveBeenCalled();
});
