import type { Page } from '@playwright/test';
import { crewNote, seedAdHocMember, seedCrew } from './crew';
import { expect, test } from './fixtures';
import { appendLines, INBOX_HOLD_MS, launchShip, line, received, rowLink, seedFleets, seedInboxItem, setReason, setState, withFakeGh } from './shell';

const peekOf = (page: Page) => page.getByRole('region', { name: 'Peek' });
const listRow = (page: Page, text: string) => page.getByRole('main').getByRole('listitem').filter({ hasText: text });

test('on the phone, a stop opens in Peek, is answered there, and the list comes back', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  await appendLines(admiral, ship, [line.user('Pick a color for the banner'), line.ask('toolu_q1', [{ question: 'Which color?', options: ['Red', 'Green', 'Blue'] }])]);
  setReason(admiral, ship, 'question');
  setState(admiral, ship, 'needs_you');
  await page.clock.install();
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');

  await rowLink(page, ship).tap();
  const peek = peekOf(page);
  await expect(peek).toBeVisible();
  await expect(peek.getByRole('textbox', { name: 'Message' })).toBeVisible();
  // A peek's box is not a chat screen's: focusing it leaves the tab bar where it is.
  await peek.getByRole('textbox', { name: 'Message' }).tap();
  await expect(peek.getByRole('textbox', { name: 'Message' })).toBeFocused();
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeInViewport();
  await peek.getByRole('textbox', { name: 'Message' }).blur();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  const green = peek.getByRole('button', { name: 'Green', exact: true });
  await expect(green).toBeInViewport();
  expect((await green.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await green.tap();
  await expect.poll(() => received(admiral, ship)).toBe('2');
  await expect(peekOf(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/inbox(\?|$)/);
  await expect(page.getByRole('navigation').getByRole('link', { name: 'Inbox', exact: true })).toBeVisible();
  await page.clock.fastForward(INBOX_HOLD_MS);
  await expect(listRow(page, ship.name)).toHaveCount(0);
});

test('on the phone, crew member and mission items show whole and their Keep and Drop stay reachable', async ({ page, admiral }) => {
  seedCrew(admiral);
  seedAdHocMember(admiral, 'deckhand', { id: 'crew-m1', run: 'run-c', notes: [crewNote('n1', 'deckhand', { note: 'Deckhand swabs before it paints' })], lines: 60 });
  await admiral.start();
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');
  await listRow(page, 'Keep ad hoc member deckhand?').getByRole('link').tap();
  const peek = peekOf(page);
  await expect(peek).toContainText('Work as deckhand; swab first.');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  const definition = peek.locator('pre').filter({ hasText: 'Work as deckhand; swab first.' });
  expect(await definition.evaluate((el) => el.scrollHeight <= el.clientHeight || ['auto', 'scroll'].includes(getComputedStyle(el).overflowY))).toBe(true);
  const last = peek.getByText('Rule 60 of the deck.');
  await last.scrollIntoViewIfNeeded();
  await expect(last).toBeInViewport();
  for (const name of ['Keep', 'Drop']) {
    const button = peek.getByRole('button', { name, exact: true });
    await button.scrollIntoViewIfNeeded();
    await expect(button).toBeInViewport();
    expect((await button.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  }
  await peek.getByRole('button', { name: 'Drop', exact: true }).tap();
  await expect(peek.getByRole('button', { name: 'Drop deckhand' })).toBeInViewport();

  // A proposed mission with a long name, and no stop rule so Keep is refused.
  const name = `a-very-long-mission-name-${'x'.repeat(39)}`;
  const steps = Array.from({ length: 12 }, (_, i) => `- Step ${i + 1}: swab the deck.`).join('\n');
  const text = `---\nname: ${name}\npick-me-when: Pick for the deck.\nsource-of-truth: The issue.\ntask-force: [implementer, reviewer]\nbuilder: implementer\nchecker: reviewer\ndelivery: One pull request.\n---\n\n${steps}\n`;
  seedInboxItem(admiral, '_admiral', { id: 'mission-long', kind: 'mission', title: 'A proposed mission', mission: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', name, scope: 'fleet', repo: null, text } });
  const button = (label: string) => peek.getByRole('button', { name: label, exact: true });
  const fits = async (label: string) => {
    const [box, panel] = await Promise.all([button(label).boundingBox(), peek.boundingBox()]);
    expect(box!.x + box!.width).toBeLessThanOrEqual(panel!.x + panel!.width);
    // A name cut off inside its button overflows it.
    expect(await button(label).evaluate((b) => b.scrollWidth - b.clientWidth)).toBeLessThanOrEqual(0);
  };
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');
  await listRow(page, 'A proposed mission').getByRole('link').tap();
  await button('Drop').tap();
  await fits(`Drop ${name}`);
  await button('Cancel').tap();
  await button('Keep').tap();
  await fits(`Keep ${name}`);
  await button(`Keep ${name}`).tap();
  const reason = peek.getByRole('alert');
  await expect(reason).toBeFocused();
  await expect(reason).toBeInViewport({ ratio: 1 });
  // In view is not enough: the phone's nav bar lies over the page's foot.
  expect(await reason.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.x + r.width / 2, r.bottom - 2));
  })).toBe(true);
});
