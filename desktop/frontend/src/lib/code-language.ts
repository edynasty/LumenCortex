/*
 * The highlighting language of a file path or a Markdown fence, as a Shiki grammar id (DT-03b).
 * Kept apart from lib/highlight.ts so a caller can name a language without pulling the highlighter in.
 * "text" means no grammar: the code is shown plain.
 */

const EXTENSIONS: Record<string, string> = {
  ts: "typescript", mts: "typescript", cts: "typescript", tsx: "tsx",
  js: "javascript", mjs: "javascript", cjs: "javascript", jsx: "jsx",
  json: "json", jsonc: "json",
  go: "go", py: "python", rs: "rust",
  sh: "shellscript", bash: "shellscript", zsh: "shellscript",
  yaml: "yaml", yml: "yaml", toml: "toml",
  md: "markdown", mdx: "markdown",
  css: "css", scss: "scss", html: "html", htm: "html", xml: "xml", plist: "xml", svg: "xml",
  sql: "sql", diff: "diff", patch: "diff",
  java: "java", kt: "kotlin", kts: "kotlin", swift: "swift",
  c: "c", h: "c", cc: "cpp", cpp: "cpp", cxx: "cpp", hpp: "cpp", // cpp has no grammar: plain
  rb: "ruby", php: "php", ini: "ini", conf: "ini", // ruby has no grammar: plain
};

const NAMES: Record<string, string> = {
  dockerfile: "dockerfile",
  makefile: "shellscript",
};

const ALIASES: Record<string, string> = {
  ts: "typescript", typescript: "typescript", tsx: "tsx",
  js: "javascript", javascript: "javascript", jsx: "jsx", node: "javascript",
  json: "json", jsonc: "json", json5: "json",
  go: "go", golang: "go",
  py: "python", python: "python", python3: "python",
  rs: "rust", rust: "rust",
  sh: "shellscript", bash: "shellscript", zsh: "shellscript", shell: "shellscript", shellscript: "shellscript", console: "shellscript",
  yaml: "yaml", yml: "yaml", toml: "toml",
  md: "markdown", markdown: "markdown",
  css: "css", scss: "scss", html: "html", xml: "xml",
  sql: "sql", diff: "diff", patch: "diff",
  java: "java", kotlin: "kotlin", kt: "kotlin", swift: "swift",
  c: "c", cpp: "cpp", "c++": "cpp",
  ruby: "ruby", rb: "ruby", php: "php",
  dockerfile: "dockerfile", docker: "dockerfile",
  ini: "ini",
};

/** The grammar of a file, from its name or extension; "text" when none is known. */
export function languageFromPath(path: string): string {
  const name = path.slice(path.lastIndexOf("/") + 1).toLowerCase();
  if (NAMES[name]) return NAMES[name];
  const dot = name.lastIndexOf(".");
  return dot > 0 ? EXTENSIONS[name.slice(dot + 1)] ?? "text" : "text";
}

/** The grammar a Markdown fence names; an unknown name is kept as its label and shown plain. */
export function normalizeLanguage(value?: string): string {
  const lower = (value ?? "").trim().toLowerCase();
  return ALIASES[lower] ?? (lower || "text");
}
