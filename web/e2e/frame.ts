import type { Locator, Page } from '@playwright/test';
import { expect, type Admiral } from './fixtures';

export interface Visit {
  name: string;
  /** Read after the world is seeded, for a URL that holds something it launched. */
  url: () => string;
  /** Gets from the loaded URL to the layout, such as opening a peek. */
  open?: (page: Page) => Promise<void>;
  /** Visible once the page has drawn its long content. */
  ready: (page: Page) => Locator;
  /** The bottom-most thing of the content, which must be reachable by scrolling a section; `ready` when omitted. */
  last?: (page: Page) => Locator;
  /** The content already overflows its section at the project's own window size. */
  longAtDefault?: boolean;
  /** The short window's height when 500 would not overflow this surface. */
  shortHeight?: number;
}

export interface World {
  name: string;
  /** Seeds the Admiral, starts it and returns once every visit's content can draw. */
  seed: (a: Admiral) => Promise<void>;
  visits: Visit[];
}

const SHORT = 500;

interface Frame {
  doc: { scrollHeight: number; clientHeight: number; scrollTop: number };
  width: number;
  height: number;
}

const frame = (page: Page): Promise<Frame> =>
  page.evaluate(
    () =>
      new Promise<Frame>((done) =>
        // Two frames let a resize reflow before the measure.
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            const d = document.scrollingElement!;
            done({ doc: { scrollHeight: d.scrollHeight, clientHeight: d.clientHeight, scrollTop: d.scrollTop }, width: innerWidth, height: innerHeight });
          }),
        ),
      ),
  );

interface Section {
  found: boolean;
  scroller: string;
  overflow: string;
  moved: number;
  docTop: number;
  reachable: boolean;
  lastRow: boolean;
  where: string;
}

/** Scrolls the nearest scrolling ancestor of `target` to its end and reports whether `target` then shows. */
const scrollSection = (target: Locator): Promise<Section> =>
  target.evaluate((el): Section => {
    const describe = (n: Element) => `${n.tagName.toLowerCase()}${n.className && typeof n.className === 'string' ? '.' + n.className.trim().split(/\s+/).join('.') : ''}`;
    for (let n = el.parentElement; n && n !== document.body && n !== document.documentElement; n = n.parentElement) {
      if (!/(auto|scroll)/.test(getComputedStyle(n).overflowY) || n.scrollHeight <= n.clientHeight + 1) continue;
      n.scrollTop = n.scrollHeight;
      const r = el.getBoundingClientRect();
      // A row that others follow can be in view or not depending on how the data sorted.
      const row = el.closest('li, [role="listitem"]');
      const drawn = [...n.querySelectorAll('li, [role="listitem"]')].filter((x) => x.getClientRects().length > 0);
      // A row scrolled under the header is still inside the window, so the scroller's own box bounds the view.
      const box = n.getBoundingClientRect();
      const top = Math.max(0, box.top);
      const bottom = Math.min(innerHeight, box.bottom);
      const res: Section = {
        found: true,
        scroller: describe(n),
        overflow: `${n.scrollHeight}>${n.clientHeight}`,
        moved: n.scrollTop,
        docTop: document.scrollingElement!.scrollTop,
        // A target taller than the view cannot show its top once the end is reached.
        reachable: r.bottom <= bottom + 1 && r.bottom > top && (r.top >= top - 1 || r.height > bottom - top),
        lastRow: !row || row.contains(drawn[drawn.length - 1]),
        where: `target ${Math.round(r.top)}-${Math.round(r.bottom)}, view ${Math.round(top)}-${Math.round(bottom)}`,
      };
      n.scrollTop = 0;
      return res;
    }
    return { found: false, scroller: '', overflow: '', moved: 0, docTop: document.scrollingElement!.scrollTop, reachable: false, lastRow: false, where: '' };
  });

/** Measures the document's height, not just its scroll, so an `overflow: hidden` that only clips still fails; every check is soft so one run lists each surface. */
export async function expectFrameLocked(page: Page, visit: Visit, opts: { sectionMustScroll: boolean }) {
  const f = await frame(page);
  const at = `${visit.name} at ${f.width}x${f.height}`;
  expect.soft(f.doc.scrollHeight, `${at}: document is ${f.doc.scrollHeight}px tall in a ${f.doc.clientHeight}px window`).toBeLessThanOrEqual(f.doc.clientHeight);
  if (!opts.sectionMustScroll) return;
  const last = (visit.last ?? visit.ready)(page).last();
  const s = await scrollSection(last);
  expect.soft(s.found, `${at}: no section of the page scrolls to the end of the content`).toBe(true);
  if (!s.found) return;
  expect.soft(s.moved, `${at}: ${s.scroller} (${s.overflow}) did not move`).toBeGreaterThan(0);
  expect.soft(s.reachable, `${at}: the end of the content is not in view after scrolling ${s.scroller} (${s.where})`).toBe(true);
  expect.soft(s.lastRow, `${at}: the end of the content is a row that others follow in ${s.scroller}`).toBe(true);
  expect.soft(s.docTop, `${at}: scrolling ${s.scroller} moved the document`).toBe(0);
}

/** Visits each surface of a world at the project's window and again at a short one. */
export async function checkWorld(page: Page, a: Admiral, world: World) {
  await world.seed(a);
  const home = page.viewportSize()!;
  for (const visit of world.visits) {
    await page.setViewportSize(home);
    await page.goto(a.url + visit.url());
    await visit.open?.(page);
    await expect(visit.ready(page).last()).toBeVisible();
    await expectFrameLocked(page, visit, { sectionMustScroll: !!visit.longAtDefault });
    await page.setViewportSize({ width: home.width, height: visit.shortHeight ?? SHORT });
    await expectFrameLocked(page, visit, { sectionMustScroll: true });
  }
}
