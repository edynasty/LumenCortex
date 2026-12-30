import { expect, test, type Page } from "@playwright/test";

async function openLog(page: Page, width: number) {
  await page.setViewportSize({ width, height: width < 600 ? 530 : 760 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`/visual.html?locale=en&theme=${width > 820 ? "dark" : "light"}`);
  await page.locator(".lc-window").waitFor();
  const scm = page.locator(".sidebar [data-page]").and(page.getByRole("button", { name: /^Source Control/ }));
  if (!await scm.isVisible()) await page.getByRole("button", { name: /Toggle sidebar/ }).click();
  await scm.click();
  await page.getByRole("radio", { name: "Git Log" }).click();
  await expect(page.getByRole("region", { name: "Commit details" })).toContainText("ProjectTree.tsx");
}

for (const width of [1440, 1180, 820, 560]) {
  test(`Git Log at ${width}: navigable histories, connected lanes and readable details`, async ({ page }) => {
    await openLog(page, width);
    const log = page.getByRole("region", { name: "Git Log" });
    const details = log.getByRole("region", { name: "Commit details" });
    const rows = log.getByRole("listbox", { name: "Commits" }).getByRole("option");
    const first = rows.first();
    await expect(first).toHaveAttribute("aria-selected", "true");
    await expect(first).toContainText("0f6c33a");
    await expect(first).toContainText("Mina Park");
    await expect(first.locator("time")).toBeVisible();
    await expect(details).toBeInViewport({ ratio: .99 });
    const graph = log.locator(".git-log-graph");
    await expect(graph).toBeVisible();
    const colors = await graph.locator("path").evaluateAll((lines) => lines.map((line) => getComputedStyle(line).stroke));
    expect(new Set(colors).size).toBeGreaterThanOrEqual(3);
    const delta = await graph.evaluate((svg) => {
      const curve = svg.querySelector("path")!;
      const target = curve.getPointAtLength(curve.getTotalLength()).matrixTransform(curve.getScreenCTM()!);
      const dot = svg.parentElement!.querySelectorAll(".git-log-lane > span")[1].getBoundingClientRect();
      return Math.hypot(target.x - dot.x - dot.width / 2, target.y - dot.y - dot.height / 2);
    });
    expect(delta).toBeLessThan(1);
    await first.press("ArrowDown");
    await expect(rows.nth(1)).toBeFocused();
    await expect(details).toContainText("docs/architecture.md");
    if (width > 820) {
      const branches = log.getByRole("navigation", { name: "Branches" });
      await expect(branches).toBeInViewport();
      await branches.getByRole("button", { name: "origin/terminal" }).click();
    } else {
      await log.getByRole("button", { name: "Branches" }).click();
      await log.getByRole("option", { name: "origin/terminal", exact: true }).click();
    }
    await expect(first).toContainText("97d1014");
    await expect(details).toContainText("TerminalTools.tsx");
    const overflow = await log.locator(".git-log-center, .git-log-detail, .git-log-scroll, .git-log-row").evaluateAll((elements) =>
      elements.some((element) => element.scrollWidth > element.clientWidth + 1));
    expect(overflow).toBe(false);
  });
}

test("Git Log keeps the selection on resize and clears project filters on a worktree switch", async ({ page }) => {
  await openLog(page, 1440);
  const search = page.getByRole("searchbox", { name: /Search message/ });
  await search.fill("keyboard navigation");
  const details = page.getByRole("region", { name: "Commit details" });
  await expect(details).toContainText("keymap.ts");
  await page.setViewportSize({ width: 560, height: 530 });
  await expect(details).toContainText("keymap.ts");
  await expect(search).toHaveValue("keyboard navigation");
  await page.getByRole("button", { name: "Checkout", exact: true }).click();
  await page.getByRole("option", { name: /lumencortex\/demo/ }).click();
  await expect(search).toHaveValue("");
  await expect(details).toContainText("ProviderSettingsPanel.tsx");
  await page.getByRole("radio", { name: "Changes & worktrees" }).click();
  await expect(page.locator(".scm-head h2")).toHaveText("lumencortex/demo");
});
