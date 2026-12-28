import { readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig, type DepOptimizationOptions, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

const root = dirname(fileURLToPath(import.meta.url));
type EsbuildPlugin = NonNullable<NonNullable<DepOptimizationOptions["esbuildOptions"]>["plugins"]>[number];

/*
 * The IDE editor's VS Code packages find their files (grammars, themes, onig.wasm) with
 * new URL("./…", import.meta.url). The dev server pre-bundles them into node_modules/.vite/deps, where
 * those relative URLs point nowhere (it answers with the page). This rewrites each relative URL to
 * the file's own path under the dev server's root before bundling. The production build is Rollup's,
 * which resolves the same URLs as assets and does not run this.
 */
const vscodeAssetUrls: EsbuildPlugin = {
  name: "lc-vscode-asset-urls",
  setup(build) {
    const pattern = /\bnew\s+URL\s*\(\s*(['"`])(\.{1,2}\/[^'"`]+)\1\s*,\s*import\.meta\.url\s*\)/g;
    build.onLoad({ filter: /[\\/]node_modules[\\/]@codingame[\\/].*\.js$/ }, (args) => {
      const code = readFileSync(args.path, "utf8");
      if (!code.includes("import.meta.url")) return undefined;
      const contents = code.replace(pattern, (_match, _quote: string, path: string) => {
        const file = relative(root, resolve(dirname(args.path), path)).split("\\").join("/");
        return `new URL(${JSON.stringify(`/${file}`)}, import.meta.url)`;
      });
      return { contents, loader: "js" };
    });
  },
};

/*
 * Vite's build keeps only the named bindings of a dynamic import it sees destructured. Its pattern
 * takes `const { a } = await import(x).then((n) => n.main)` for `const { a } = await import(x)` and
 * drops the `.then`, so VS Code's TextMate tokenizer gets `undefined` for vscode-textmate's functions
 * and no file is coloured in the packaged app (dev pre-bundling does not rewrite it). Written as
 * `(await import(x)).main`, the same expression is one Vite keeps correctly. It stays a dynamic import:
 * that is VS Code's own split, so vscode-textmate loads only when a file is first coloured. Each file
 * must still hold the expression: an upgrade that changes it fails the build instead of shipping a grey
 * editor.
 */
const TEXTMATE_IMPORT = "await import('@codingame/monaco-vscode-api/_virtual/main').then(function (n) { return n.main; })";
const textmateImportShape = (): Plugin => ({
  name: "lc-textmate-import-shape",
  enforce: "pre",
  transform(code, id) {
    if (!/monaco-vscode-textmate-service-override[\\/].*[\\/](textMateWorkerTokenizerController|textMateWorkerTokenizer)\.js$/.test(id)) return null;
    if (!code.includes(TEXTMATE_IMPORT)) this.error(`lc-textmate-import-shape: the expected import is no longer in ${id}; check Vite's dynamic-import tree-shaking before changing it`);
    return { code: code.replace(TEXTMATE_IMPORT, "(await import('@codingame/monaco-vscode-api/_virtual/main')).main"), map: null };
  },
});

export default defineConfig({
  plugins: [react(), textmateImportShape(), {
    name: "lc-embed-placeholder",
    apply: "build",
    // Vite still clears stale assets. Restore the tracked Go embed input with the build output.
    generateBundle() {
      this.emitFile({ type: "asset", fileName: ".keep", source: "" });
    },
  }],
  clearScreen: false,
  optimizeDeps: {
    esbuildOptions: { plugins: [vscodeAssetUrls] },
  },
  worker: {
    // The IDE editor's workers (editor, TextMate) import other modules, so they ship as ES module
    // workers; WKWebView runs module workers (module-3-ide/DESIGN.md §2.3, V1).
    format: "es",
    plugins: () => [textmateImportShape()],
  },
  server: {
    host: "127.0.0.1",
    port: 34115,
    strictPort: true
  }
});
