import { defineConfig } from "@playwright/test";

// Captures the design lab's plates into docs/desktop-2.0/design-lab/ (design-lab/capture.lab.ts; the
// .lab.ts name keeps it out of Vitest and the regression suite). Run it when a plate or a token it
// shows changes:  npx playwright test -c playwright.lab.config.ts
export default defineConfig({
  testDir: "./design-lab",
  testMatch: /\.lab\.ts$/,
  timeout: 60_000,
  workers: 1,
  reporter: [["list"]],
  use: {
    baseURL: "http://127.0.0.1:34115",
    browserName: "chromium",
    reducedMotion: "reduce",
    deviceScaleFactor: 2,
  },
  webServer: {
    command: "npm run dev",
    url: "http://127.0.0.1:34115/design-lab.html",
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
