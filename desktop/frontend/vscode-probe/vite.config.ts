import { defineConfig } from "vite";

// Probe-only build. It is never referenced by frontend/vite.config.ts or the production scripts.
export default defineConfig({
  base: "./",
  clearScreen: false,
  worker: {
    // The library's worker entry points are ES modules; keep them modules so V1 records the real type.
    format: "es",
  },
  build: {
    target: "safari17",
    sourcemap: false,
    reportCompressedSize: true,
  },
});
