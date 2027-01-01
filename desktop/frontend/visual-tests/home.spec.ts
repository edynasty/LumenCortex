/**
 * The home page's session rows (module-2-agents DESIGN §4): one 36px line with the status mark, the
 * title, the status word, "what is going on" and the time. The title has priority: it only truncates
 * when the row cannot hold it, and "what is going on" gives way first.
 *
 * The tests replace the sessions Core reports with shapes that make the trade-off visible; the
 * fixture's titles are short enough to fit either way. A title wider than 60% of the row is the case
 * the board's own screenshots never reach.
 */
import { expect, test, type Page } from "@playwright/test";

/** A session row in the Host's shape (session.rows.*, Host API 1.2): a cause is a kind, never text. */
type Shape = {
  title: string;
  status: string;
  final?: string;
  cause?: { kind: string };
};

/** A final answer whose first line is far wider than the row's free space: the situation that must give way. */
const FINAL = "The provider configuration loader now resolves project scopes before global ones, and the migration keeps every existing catalog entry";
/** About 460–480px across macOS and Linux fonts: wider than 60% of the ~712px row (427px), narrower than its free space. */
const LONG_TITLE = "Refactor the provider configuration loader so that project scopes resolve first";

const SHAPES: Shape[] = [
  { title: LONG_TITLE, status: "completed" },
  { title: LONG_TITLE, status: "completed", final: FINAL },
  { title: "Provider failure", status: "failed", cause: { kind: "provider" } },
  { title: "Migration notes", status: "completed" },
];

/**
 * Replaces the sessions Core reports with `SHAPES` and lets the app re-read them the way a runtime
 * event does. The fixture's own sessions are replaced, not extended, so the measurements are these.
 */
async function openWithShapes(page: Page, width: number) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/visual.html?locale=zh-CN&chrome=mac-inset");
  await page.locator(".lc-window").waitFor();
  await page.evaluate((shapes) => {
    const app = window.go!.main.App;
    const original = app.GetState.bind(app);
    const base = Date.UTC(2026, 10, 1);
    app.GetState = async () => {
      const state = await original();
      return {
        ...state,
        activeRuns: [],
        sessions: shapes.map((shape, index) => ({
          id: `shape-${index}`,
          createdAt: new Date(base + index * 60_000).toISOString(),
          updatedAt: new Date(base + index * 60_000).toISOString(),
          status: shape.status,
          goal: shape.title,
          title: shape.title,
          final: shape.final,
          cause: shape.cause,
        })),
      };
    };
    void app.GetState().then((snapshot) => window.__lcxEmit("runtime:event", {
      type: "run.stopped", sessionId: "shape-0", workspaceGeneration: snapshot.workspaceGeneration ?? 0,
    }));
  }, SHAPES);
  await expect(page.locator(".home-rows .brief-row")).toHaveCount(SHAPES.length);
  // Narrow layouts intentionally hide the situation; wait for its data, not its visibility.
  await expect(page.locator(".home-rows .brief-row-situation").filter({ hasText: FINAL })).toHaveCount(1);
}

/** The rows' parts as the browser laid them out. */
function rows(page: Page) {
  return page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>(".home-rows .brief-row")].map((row) => {
      const part = (selector: string) => row.querySelector<HTMLElement>(selector);
      const cut = (el: HTMLElement | null) => (el ? Math.max(0, Math.round(el.scrollWidth - el.clientWidth)) : 0);
      const title = part(".brief-row-title")!;
      const status = part(".brief-row-status")!;
      const situation = part(".brief-row-situation");
      const time = part(".brief-row-time")!;
      const rowBox = row.getBoundingClientRect();
      return {
        title: row.getAttribute("title") ?? "",
        hasSituation: Boolean(situation),
        rowWidth: Math.round(rowBox.width),
        height: Math.round(rowBox.height),
        titleWidth: Math.round(title.getBoundingClientRect().width),
        titleCut: cut(title),
        statusCut: cut(status),
        situationWidth: situation ? Math.round(situation.getBoundingClientRect().width) : null,
        situationCut: cut(situation),
        timeCut: cut(time),
        timeInside: time.getBoundingClientRect().right <= rowBox.right + 1,
        overflow: row.scrollWidth - row.clientWidth,
      };
    }),
  );
}

test("@1440: an unshared title takes the room it needs instead of being capped at 60%", async ({ page }) => {
  await openWithShapes(page, 1440);
  const row = (await rows(page)).find((candidate) => candidate.title === LONG_TITLE && !candidate.hasSituation)!;
  // Nothing follows the title but the status word and the time: it keeps its whole text.
  expect(row.titleCut, "the title loses no text while the row has room for it").toBe(0);
  expect(row.titleWidth, "the title is not capped at a share of the row").toBeGreaterThan(row.rowWidth * 0.6);
  expect(row.height).toBe(36);
  expect(row.overflow).toBe(0);
});

test("@1440: the situation gives way before the title", async ({ page }) => {
  await openWithShapes(page, 1440);
  const row = (await rows(page)).find((candidate) => candidate.title === LONG_TITLE && candidate.hasSituation)!;
  expect(row.situationCut, "the situation is the part that truncates").toBeGreaterThan(0);
  expect(row.titleCut, "the title keeps its whole text while the situation gives way").toBe(0);
  expect(row.statusCut, "the status word is never cut").toBe(0);
  expect(row.timeInside, "the time stays inside the row").toBe(true);
  expect(row.overflow, "the row never scrolls sideways").toBe(0);
  expect(row.height).toBe(36);
});

for (const width of [1180, 820, 560] as const) {
  test(`@${width}: the row stays one 36px line, with the status word and the time whole`, async ({ page }) => {
    await openWithShapes(page, width);
    const measured = await rows(page);
    expect(measured).toHaveLength(SHAPES.length);
    for (const row of measured) {
      // The narrowest rows drop the situation entirely before the status word or the time is cut.
      const name = row.title.slice(0, 24);
      expect(row.statusCut, `${name}: status word whole`).toBe(0);
      expect(row.timeCut, `${name}: time whole`).toBe(0);
      expect(row.timeInside, `${name}: time inside the row`).toBe(true);
      expect(row.overflow, `${name}: no horizontal scrolling`).toBe(0);
      expect(row.height, `${name}: one 36px line`).toBe(36);
    }
    // A short title is never cut: the short row has room for everything it shows.
    const short = measured.find((row) => row.title === "Migration notes")!;
    expect(short.titleCut, "a short title keeps its text").toBe(0);
  });
}
