/**
 * Captures every design-lab plate in both themes into docs/desktop-2.0/design-lab/. Hover, press and
 * keyboard focus are forced on the state specimens through the DevTools protocol, so one image shows
 * them all with the production CSS; the drag specimen is a real mouse drag held while it is captured.
 *
 *   npx playwright test -c playwright.lab.config.ts
 */
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const OUT = resolve(process.cwd(), "../docs/desktop-2.0/design-lab");
const PLATES = ["heights", "tabs", "modes", "r2r3", "activity"] as const;
const THEMES = ["dark", "light"] as const;

async function forceStates(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("DOM.enable");
  await cdp.send("CSS.enable");
  const { root } = await cdp.send("DOM.getDocument", { depth: -1 });
  const states: Record<string, string[]> = { hover: ["hover"], active: ["active", "hover"], "focus-visible": ["focus", "focus-visible"] };
  for (const [force, classes] of Object.entries(states)) {
    const { nodeIds } = await cdp.send("DOM.querySelectorAll", { nodeId: root.nodeId, selector: `[data-force="${force}"] .tab` });
    for (const nodeId of nodeIds) await cdp.send("CSS.forcePseudoState", { nodeId, forcedPseudoClasses: classes });
  }
}

test.beforeAll(() => mkdirSync(OUT, { recursive: true }));

for (const theme of THEMES) {
  for (const plate of PLATES) {
    test(`${plate} · ${theme}`, async ({ page }) => {
      await page.setViewportSize({ width: 1180, height: 900 });
      await page.goto(`/design-lab.html?theme=${theme}&plate=${plate}`);
      await page.locator(`[data-plate="${plate}"]`).waitFor();
      await page.evaluate(() => document.fonts.ready);
      await page.waitForTimeout(200);
      // #root is the lab's scroller, and a strip's active tab scrolls itself into view, which scrolls #root
      // too: put it back at the top and grow the viewport to the plate, so no part of it is scrolled away.
      const bottom = await page.locator(`[data-plate="${plate}"]`).evaluate((el) => {
        document.getElementById("root")!.scrollTop = 0;
        return el.getBoundingClientRect().bottom;
      });
      if (bottom > 900) await page.setViewportSize({ width: 1180, height: Math.ceil(bottom) + 48 });
      if (plate === "tabs") await forceStates(page);
      await page.locator(`[data-plate="${plate}"]`).screenshot({ path: `${OUT}/${plate}-${theme}.png` });
    });
  }

  test(`tab drag · ${theme}`, async ({ page }) => {
    await page.setViewportSize({ width: 1180, height: 900 });
    await page.goto(`/design-lab.html?theme=${theme}&plate=r2r3`);
    const r3 = page.locator(".lab-specimen").nth(1);
    const tab = r3.getByRole("tab", { name: /Improve review diff rendering/ });
    const box = (await tab.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 90, box.y + box.height / 2, { steps: 8 });
    await expect(r3.locator(".tab.is-dragging")).toHaveCount(1);
    await r3.locator(".lab-window").screenshot({ path: `${OUT}/tab-drag-${theme}.png` });
    await page.mouse.up();
  });
}
