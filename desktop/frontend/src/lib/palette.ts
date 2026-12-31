// Palette Lab families. The stock palettes use the audited tokens in tokens.css;
// a user seed derives the same set of roles, not a second set of component styles.
export const styles = { natural: 1, muted: .58, macaron: .78, vivid: 1.4 };
export const harmonies = {
  split: [0, 150, 210, 55, -55], analogous: [0, 32, -32, 62, -58],
  complementary: [0, 180, 30, 210, -34], triadic: [0, 120, 240, 60, 180], monochrome: [0, 0, 0, 0, 0],
};

export type Recipe = { seed: string; vibrancy: keyof typeof styles; harmony: keyof typeof harmonies; tint: number };
export const families = {
  default:  { seed: "#1f6be6", vibrancy: "natural", harmony: "split", tint: 0 },
  graphite: { seed: "#465563", vibrancy: "muted", harmony: "monochrome", tint: 3 },
  ocean:    { seed: "#166387", vibrancy: "natural", harmony: "analogous", tint: 11 },
  jade:     { seed: "#20755e", vibrancy: "natural", harmony: "monochrome", tint: 16 },
  earth:    { seed: "#a15d32", vibrancy: "muted", harmony: "analogous", tint: 21 },
  morandi:  { seed: "#956d7c", vibrancy: "muted", harmony: "split", tint: 13 },
  macaron:  { seed: "#8875d6", vibrancy: "macaron", harmony: "split", tint: 12 },
  pop:      { seed: "#e64b31", vibrancy: "vivid", harmony: "triadic", tint: 4 },
  aurora:   { seed: "#39d0bb", vibrancy: "vivid", harmony: "analogous", tint: 18 },
} satisfies Record<string, Recipe>;

export function seedHex(text: string) {
  return /^#?[0-9a-f]{6}$/i.test(text) ? `#${text.slice(-6).toLowerCase()}` : undefined;
}

// Work in sRGB for the native window and terminal. Check contrast on the
// rounded 8-bit result, including at the black/white label crossover.
function rgb(hex: string) {
  const n = parseInt(hex.slice(1), 16);
  return [n >> 16, n >> 8 & 255, n & 255];
}
function luminance(hex: string) {
  const [r, g, b] = rgb(hex).map(c => {
    const x = c / 255;
    return x <= .04045 ? x / 12.92 : ((x + .055) / 1.055) ** 2.4;
  });
  return .2126 * r + .7152 * g + .0722 * b;
}

export function seedHSL(hex: string) {
  const [r, g, b] = rgb(hex).map(c => c / 255);
  const max = Math.max(r, g, b), min = Math.min(r, g, b), delta = max - min;
  const light = (max + min) / 2;
  const hue = !delta ? 0 : max === r ? (g - b) / delta : max === g ? (b - r) / delta + 2 : (r - g) / delta + 4;
  return { hue: (hue * 60 + 360) % 360, saturation: delta ? delta / (1 - Math.abs(2 * light - 1)) : 0, light };
}

function hsl(hue: number, saturation: number, light: number) {
  const chroma = saturation * Math.min(light, 1 - light);
  return "#" + [0, 8, 4].map(n => {
    const k = (n + (hue + 360) / 30) % 12;
    const c = light - chroma * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return Math.round(c * 255).toString(16).padStart(2, "0");
  }).join("");
}

export function rotateSeed(basis: ReturnType<typeof seedHSL>, hue: number) {
  return hsl(hue, Math.max(.25, basis.saturation), Math.max(.25, Math.min(.8, basis.light)));
}

export function paletteStops(recipe: Recipe) {
  const { hue, saturation } = seedHSL(recipe.seed);
  const s = Math.min(1, saturation * styles[recipe.vibrancy]);
  return harmonies[recipe.harmony].map((offset, i) => hsl(hue + offset, s, (.36 + .105 * i) + (recipe.vibrancy === "macaron" ? .08 : 0)));
}

export function paletteTokens(recipe: Recipe) {
  const { hue, saturation, light } = seedHSL(recipe.seed);
  const s = Math.min(1, saturation * styles[recipe.vibrancy]);
  const tint = saturation === 0 ? 0 : recipe.tint / 100;
  const groundHue = hue + harmonies[recipe.harmony][3] / 4;
  const raised = hsl(groundHue, tint, .116);
  const tone = (value: number) => hsl(hue, s, value);
  // A fixed direction and a bounded search preserve hue, even for very pale
  // yellows and near-black seeds. The light pressed state only gets darker.
  function fit(target: number, lighter: boolean) {
    const start = tone(light);
    if (lighter ? luminance(start) >= target : luminance(start) <= target) return start;
    let bad = light, good = lighter ? 1 : 0;
    for (let i = 0; i < 10; i++) {
      const mid = (good + bad) / 2, y = luminance(tone(mid));
      if (lighter ? y >= target : y <= target) good = mid;
      else bad = mid;
    }
    return tone(good);
  }
  const day = fit(1.05 / 4.6 - .05, false);
  const night = fit((luminance(raised) + .05) * 3.1 - .05, true);
  const mark = fit(.32, true);
  return {
    "--p-day": day, "--p-night": night, "--p-night-mark": mark,
    "--p-night-ink": luminance(night) > .18 ? "#000000" : "#ffffff",
    "--p-deep": fit(.105, false), "--p-soft": fit(.48, true),
    "--p-paper": hsl(groundHue, tint, .971), "--p-mist": hsl(groundHue, tint, .935),
    "--p-ground": hsl(groundHue, tint, .05), "--p-sheet": hsl(groundHue, tint, .084), "--p-raised": raised,
    "--p-day-selection": day + "2e", "--p-night-selection": mark + "4d",
  };
}
