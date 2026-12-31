import { useLayoutEffect, useState } from "react";
import { setWindowBackground } from "./bridge";
import { families, harmonies, paletteTokens, seedHex, styles, type Recipe } from "./palette";

export type ThemePreference = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

const STORAGE_KEY = "lcx-theme";
const PALETTE_KEY = "lcx-palette";
const DARK_QUERY = "(prefers-color-scheme: dark)";

// The colour family is independent of the system/light/dark preference.
export type Palette = keyof typeof families;
export const PALETTES = Object.keys(families) as Palette[];
type Selection = Recipe & { family: Palette; locked: boolean };

function preset(family: Palette): Selection {
  return { family, ...families[family], locked: false };
}

function initialPalette(): Selection {
  const saved = localStorage.getItem(PALETTE_KEY);
  if (!saved?.startsWith("{")) return preset(PALETTES.find(id => id === saved) ?? "default");
  let value: Selection;
  try { value = JSON.parse(saved); } catch { return preset("default"); }
  const { family, seed, locked, vibrancy, harmony, tint } = value;
  if (!PALETTES.includes(family) || typeof seed !== "string" || seedHex(seed) !== seed || typeof locked !== "boolean" ||
      typeof vibrancy !== "string" || !Object.hasOwn(styles, vibrancy) || typeof harmony !== "string" || !Object.hasOwn(harmonies, harmony) ||
      !Number.isInteger(tint) || tint < 0 || tint > 35) return preset("default");
  return { family, seed, locked, vibrancy, harmony, tint };
}

function customized(p: Selection) {
  const base = families[p.family];
  return p.seed !== base.seed || p.vibrancy !== base.vibrancy || p.harmony !== base.harmony || p.tint !== base.tint;
}

export function initialThemePreference(): ThemePreference {
  const stored = localStorage.getItem(STORAGE_KEY);
  return stored === "light" || stored === "dark" || stored === "system" ? stored : "system";
}

export function resolveTheme(preference: ThemePreference, systemDark: boolean): ResolvedTheme {
  return preference === "system" ? (systemDark ? "dark" : "light") : preference;
}

function systemPrefersDark() {
  return typeof window.matchMedia === "function" && window.matchMedia(DARK_QUERY).matches;
}

/** "#rrggbb" to its channels; anything else (rgba(), empty before the stylesheet loads) is null. */
export function parseHexColour(value: string): [number, number, number] | null {
  const match = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(value.trim());
  return match ? [parseInt(match[1], 16), parseInt(match[2], 16), parseInt(match[3], 16)] : null;
}

/**
 * Paints the native window with the theme's own ground (--bg-window), the colour that shows where
 * the webview has not painted: launch, live resize, overscroll. The token is the single source, so
 * the native colour cannot drift from the CSS.
 */
function syncWindowGround() {
  const ground = parseHexColour(getComputedStyle(document.documentElement).getPropertyValue("--bg-window"));
  if (ground) setWindowBackground(...ground);
}

function paintPalette(palette: Selection) {
  const root = document.documentElement;
  if (customized(palette)) {
    root.dataset.palette = "custom";
    for (const [name, colour] of Object.entries(paletteTokens(palette))) root.style.setProperty(name, colour);
  } else {
    if (root.dataset.palette === "custom") {
      for (const name of Object.keys(paletteTokens(palette))) root.style.removeProperty(name);
    }
    if (palette.family === "default") delete root.dataset.palette;
    else root.dataset.palette = palette.family;
  }
  syncWindowGround();
}

export function usePalettePreference() {
  const [palette, setPalette] = useState(initialPalette);
  function apply(next: Selection) {
    localStorage.setItem(PALETTE_KEY, next.locked || customized(next) ? JSON.stringify(next) : next.family);
    paintPalette(next);
    setPalette(next);
  }
  function choose(family: Palette) {
    const next = preset(family);
    apply(palette.locked ? { ...next, seed: palette.seed, locked: true } : next);
  }
  return [palette.family, choose, palette, (patch: Partial<Recipe & { locked: boolean }>) => apply({ ...palette, ...patch }),
    () => apply(preset(palette.family)), customized(palette)] as const;
}

function setResolvedTheme(resolved: ResolvedTheme) {
  document.documentElement.dataset.theme = resolved;
  document.documentElement.style.colorScheme = resolved;
  paintPalette(initialPalette());
}

export function applyThemePreference(preference: ThemePreference) {
  const resolved = resolveTheme(preference, systemPrefersDark());
  setResolvedTheme(resolved);
  return resolved;
}

export function useThemePreference() {
  const [preference, setPreference] = useState<ThemePreference>(initialThemePreference);

  useLayoutEffect(() => {
    localStorage.setItem(STORAGE_KEY, preference);
    const media = typeof window.matchMedia === "function" ? window.matchMedia(DARK_QUERY) : null;
    const sync = () => {
      setResolvedTheme(resolveTheme(preference, Boolean(media?.matches)));
    };

    sync();
    if (preference !== "system" || !media) return;
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, [preference]);

  return [preference, setPreference] as const;
}
