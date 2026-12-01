/*
 * Token colours of VS Code's Dark+ / Light+ that fall under 4.5:1 on the code block surface (a translucent
 * surface over the window's gradient ground), each moved along its own hue to the nearest lightness that
 * passes. Shiki applies them through its colorReplacements option (lib/highlight.ts); the contrast test
 * in visual-tests/app.spec.ts checks every theme colour after replacement. Keys are lower case: Shiki
 * looks them up that way.
 */
export const CONTRAST_REPLACEMENTS = {
  "dark-plus": {
    "#000080": "#7171ff",
    "#646695": "#7e80a9",
    "#808080": "#838383",
  },
  "light-plus": {
    "#008000": "#007b00",
    "#098658": "#08784f",
    "#e50000": "#d60000",
    "#267f99": "#23758d",
    "#0070c1": "#006dbc",
    "#d16969": "#c13b3b",
    "#ee0000": "#da0000",
  },
} as const satisfies Record<string, Record<string, string>>;

/** The colour a token of `theme` is drawn in. */
export function replacedColour(theme: keyof typeof CONTRAST_REPLACEMENTS, colour: string): string {
  const lower = colour.toLowerCase();
  return (CONTRAST_REPLACEMENTS[theme] as Record<string, string>)[lower] ?? lower;
}
