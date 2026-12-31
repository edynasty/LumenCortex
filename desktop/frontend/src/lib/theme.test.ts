import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const setWindowBackground = vi.fn();
vi.mock("./bridge", () => ({ setWindowBackground: (...rgb: number[]) => setWindowBackground(...rgb) }));

import { families, paletteTokens } from "./palette";
import { applyThemePreference, initialThemePreference, parseHexColour, resolveTheme, usePalettePreference } from "./theme";

describe("theme preference", () => {
  beforeEach(() => localStorage.clear());

  it("defaults to system and accepts stored overrides", () => {
    expect(initialThemePreference()).toBe("system");
    localStorage.setItem("lcx-theme", "dark");
    expect(initialThemePreference()).toBe("dark");
    localStorage.setItem("lcx-theme", "invalid");
    expect(initialThemePreference()).toBe("system");
  });

  it("resolves system preference without changing explicit overrides", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });

  it("restores only known palettes and repaints the native ground without changing the display mode", () => {
    const style = document.createElement("style");
    style.textContent = ':root { --bg-window: #111214 } :root[data-palette="jade"] { --bg-window: #0a0f0d }';
    document.head.append(style);
    try {
      localStorage.setItem("lcx-theme", "dark");
      localStorage.setItem("lcx-palette", "retired");
      applyThemePreference(initialThemePreference());
      const { result } = renderHook(usePalettePreference);
      expect(result.current[0]).toBe("default");
      expect(document.documentElement).not.toHaveAttribute("data-palette");
      act(() => result.current[1]("jade"));
      expect(setWindowBackground).toHaveBeenLastCalledWith(10, 15, 13);
      expect(initialThemePreference()).toBe("dark");
      expect(applyThemePreference(initialThemePreference())).toBe("dark");
      expect(document.documentElement).toHaveAttribute("data-palette", "jade");
      act(() => result.current[1]("default"));
      expect(setWindowBackground).toHaveBeenLastCalledWith(17, 18, 20);
      expect(document.documentElement).not.toHaveAttribute("data-palette");
    } finally {
      style.remove();
    }
  });

  it("keeps custom fills legible even for extreme seeds and maximum surface tint", () => {
    const y = (hex: string) => {
      const [r, g, b] = hex.slice(1).match(/../g)!.map(pair => {
        const v = Number.parseInt(pair, 16) / 255;
        return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const contrast = (a: string, b: string) => (Math.max(y(a), y(b)) + 0.05) / (Math.min(y(a), y(b)) + 0.05);
    for (const family of Object.values(families)) {
      for (const seed of ["#ffffff", "#000000", "#ffef00", "#00ffff", "#1122ff", "#787878", "#fd0080"]) {
        const p = paletteTokens({ ...family, seed, tint: 35 });
        const day = p["--p-day"], night = p["--p-night"];
        expect(contrast(day, "#ffffff")).toBeGreaterThanOrEqual(4.5);
        expect(contrast(night, p["--p-night-ink"])).toBeGreaterThanOrEqual(4.5);
        for (const bg of [p["--p-paper"], p["--p-mist"], "#ffffff"]) expect(contrast(day, bg)).toBeGreaterThanOrEqual(3);
        for (const bg of [p["--p-ground"], p["--p-sheet"], p["--p-raised"]]) expect(contrast(night, bg)).toBeGreaterThanOrEqual(3);
      }
    }
  });

  it("restores a tuned recipe across mode changes and ignores corrupted custom data", () => {
    const root = document.documentElement;
    const { result } = renderHook(() => usePalettePreference());
    act(() => result.current[3]({ seed: "#ffb61e", locked: true, tint: 28 }));
    const expected = root.style.getPropertyValue("--p-ground");
    expect(expected).toMatch(/^#[0-9a-f]{6}$/i);
    root.style.removeProperty("--p-ground");
    applyThemePreference("dark");
    expect(root.dataset.palette).toBe("custom");
    expect(root.style.getPropertyValue("--p-ground")).toBe(expected);
    for (const invalid of ["{", "null", JSON.stringify({ ...result.current[2], seed: "url(x)" })]) {
      localStorage.setItem("lcx-palette", invalid);
      applyThemePreference("light");
      expect(root).not.toHaveAttribute("data-palette");
      expect(root.style.getPropertyValue("--p-ground")).toBe("");
    }
  });

  it("parses #rrggbb ground colours and refuses anything else", () => {
    expect(parseHexColour("#0b111c")).toEqual([11, 17, 28]);
    expect(parseHexColour(" #EEF2F8 ")).toEqual([238, 242, 248]);
    expect(parseHexColour("")).toBeNull();
    expect(parseHexColour("rgba(0, 0, 0, 0.5)")).toBeNull();
    expect(parseHexColour("#fff")).toBeNull();
  });

  it("paints the native window with the resolved theme's --bg-window", () => {
    setWindowBackground.mockClear();
    const style = document.createElement("style");
    style.textContent = ':root[data-theme="dark"] { --bg-window: #0b111c } :root[data-theme="light"] { --bg-window: #eef2f8 }';
    document.head.append(style);
    try {
      applyThemePreference("dark");
      expect(setWindowBackground).toHaveBeenLastCalledWith(11, 17, 28);
      applyThemePreference("light");
      expect(setWindowBackground).toHaveBeenLastCalledWith(238, 242, 248);
    } finally {
      style.remove();
    }
  });
});
