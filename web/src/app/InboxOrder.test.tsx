/** Each Inbox group's sort icon on the page, the AdmiralBot chat rail's own icon, and the ship rail that follows the page. */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import { Icon } from './Icon';
import type { InboxItem } from './inbox';
import type { Surface } from './surfaces';

const REVIEW_STORE = 'admiral.app.inbox.reviewOrder';
const ANSWER_STORE = 'admiral.app.inbox.answerOrder';
const surface = { id: 'inbox', title: 'Inbox', scoped: false, line: '' } as unknown as Surface;
const chatSurface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;

// The preferences load when their module does, so each test builds a fresh module graph; the queue is a singleton inside it.
async function graph() {
  vi.resetModules();
  const link = await import('./shipsLink');
  const panel = await import('./InboxPanel');
  const ship = await import('./ShipInboxRail');
  const chat = await import('./ChatPanel');
  const fleets = await import('./fleets');
  const router = await import('./router');
  return { link, ...panel, ...ship, ...chat, ...fleets, ...router };
}
type Graph = Awaited<ReturnType<typeof graph>>;

beforeEach(() => {
  localStorage.clear();
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const QUESTIONS = ['Question at eight', 'Question at twelve'];
const REVIEWS = ['Review at nine', 'Review at ten', 'Review at eleven'];
const TITLES = [...QUESTIONS, ...REVIEWS];

const item = (session: string, id: string, kind: 'question' | 'review', title: string, hour: number) =>
  ({
    id,
    session,
    name: session,
    kind,
    title,
    version: 1,
    created: `2026-01-01T${String(hour).padStart(2, '0')}:00:00Z`,
    ...(kind === 'question' ? { question: { questions: [{ id: 'p', text: title, options: [{ label: 'Yes' }, { label: 'No' }] }] } } : { review: { summary: title } }),
  }) as unknown as InboxItem;

// Questions at 8 and 12 and reviews at 9, 10 and 11, so any mix of the two groups by time shows.
const queue = (session: (n: number) => string) => [
  item(session(0), 'q-8', 'question', QUESTIONS[0], 8),
  item(session(1), 'q-12', 'question', QUESTIONS[1], 12),
  item(session(2), 'r-9', 'review', REVIEWS[0], 9),
  item(session(3), 'r-10', 'review', REVIEWS[1], 10),
  item(session(4), 'r-11', 'review', REVIEWS[2], 11),
];

function seed(g: Graph, items: InboxItem[], ships: Ship[] = []) {
  g.link.ships.value = ships;
  g.link.inboxItems.value = items;
  g.link.shipsLoaded.value = true;
  g.link.inboxLoaded.value = true;
}

// The titles of a list's rows, in the order shown.
const order = (list: HTMLElement) => within(list).getAllByRole('listitem').map((li) => TITLES.find((t) => li.textContent?.includes(t)));
const section = (name: RegExp) => screen.getByRole('heading', { name }).closest('section')!;
const toReview = () => order(section(/^To review/));
const needsAnswer = () => order(section(/^Needs an answer/));
const heading = (group: string) => screen.getByRole('heading', { name: new RegExp(`^${group}`) });
const icon = (group: string) => screen.getByRole('button', { name: new RegExp(`^${group}: (newest|oldest) first$`) });
const name = (group: string) => icon(group).getAttribute('aria-label');
const ANSWER = 'Needs an answer';
const REVIEW = 'To review';
const Q_NEWEST = [QUESTIONS[1], QUESTIONS[0]];
const Q_OLDEST = [QUESTIONS[0], QUESTIONS[1]];
const R_NEWEST = [REVIEWS[2], REVIEWS[1], REVIEWS[0]];
const R_OLDEST = [REVIEWS[0], REVIEWS[1], REVIEWS[2]];

async function page(phone = false, items?: (g: Graph) => InboxItem[]) {
  const g = await graph();
  g.loc.value = { path: '/app/inbox', search: '' };
  seed(g, items?.(g) ?? queue((n) => `s-${n}`));
  const view = render(<g.InboxPanel surface={surface} title phone={phone} />);
  return { g, view };
}

test.each([false, true])('with nothing stored both groups list the newest first (phone: %s)', async (phone) => {
  await page(phone);
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_NEWEST);
});

test.each([
  [ANSWER, false],
  [ANSWER, true],
  [REVIEW, false],
  [REVIEW, true],
])('the %s heading line carries one icon-only sort button named for its order (phone: %s)', async (group, phone) => {
  await page(phone);
  expect(screen.getAllByRole('button', { name: new RegExp(`^${group}: `) })).toHaveLength(1);
  const head = heading(group);
  expect(head.parentElement!.contains(icon(group))).toBe(true);
  expect(head.contains(icon(group))).toBe(false);
  expect(icon(group).textContent?.trim()).toBe('');
  expect(name(group)).toBe(`${group}: newest first`);
  expect(icon(group).getAttribute('title')).toBe(`${group}: newest first`);
});

test('an empty group is not shown and neither is its icon; the other group keeps its own icon', async () => {
  for (const [gone, kept] of [[ANSWER, REVIEW], [REVIEW, ANSWER]]) {
    const kind = gone === ANSWER ? 'review' : 'question';
    const { view } = await page(false, () => queue((n) => `s-${n}`).filter((i) => i.kind === kind));
    expect(screen.queryByRole('heading', { name: new RegExp(`^${gone}`) })).toBeNull();
    expect(screen.queryByRole('button', { name: new RegExp(`^${gone}: `) })).toBeNull();
    expect(heading(kept).parentElement!.contains(icon(kept))).toBe(true);
    expect(name(kept)).toBe(`${kept}: newest first`);
    view.unmount();
  }
});

test.each([false, true])('the Needs an answer icon reverses only that group and a second tap restores it (phone: %s)', async (phone) => {
  await page(phone);
  fireEvent.click(icon(ANSWER));
  expect(needsAnswer()).toEqual(Q_OLDEST);
  expect(toReview()).toEqual(R_NEWEST);
  expect(name(ANSWER)).toBe('Needs an answer: oldest first');
  expect(name(REVIEW)).toBe('To review: newest first');
  fireEvent.click(icon(ANSWER));
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_NEWEST);
});

test.each([false, true])('the To review icon reverses only that group and a second tap restores it (phone: %s)', async (phone) => {
  await page(phone);
  fireEvent.click(icon(REVIEW));
  expect(toReview()).toEqual(R_OLDEST);
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(name(REVIEW)).toBe('To review: oldest first');
  expect(name(ANSWER)).toBe('Needs an answer: newest first');
  fireEvent.click(icon(REVIEW));
  expect(toReview()).toEqual(R_NEWEST);
  expect(needsAnswer()).toEqual(Q_NEWEST);
});

test("an icon's title follows its order", async () => {
  await page();
  fireEvent.click(icon(ANSWER));
  expect(icon(ANSWER).getAttribute('title')).toBe('Needs an answer: oldest first');
  expect(icon(REVIEW).getAttribute('title')).toBe('To review: newest first');
});

// The glyph is the up/down sort pair; a component test sees its two arrows and which one is marked current, not path coordinates.
const arrows = (svg: Element) => ({
  up: svg.querySelectorAll('[data-arrow="up"]').length,
  down: svg.querySelectorAll('[data-arrow="down"]').length,
  current: [...svg.querySelectorAll('[data-arrow][data-current]')].map((a) => a.getAttribute('data-arrow')),
  // The arrow a person sees fainter than the other.
  dimmed: [...svg.querySelectorAll('[data-arrow]')].filter((a) => Number(a.getAttribute('opacity') ?? 1) < 1).map((a) => a.getAttribute('data-arrow')),
});
const drawn = (iconName: 'sort-newest' | 'sort-oldest') => render(<Icon name={iconName} size={16} />).container.querySelector('svg')!;

test('the sort icons each draw an up and a down arrow, the current arrow full strength and the other dimmed', () => {
  const newest = drawn('sort-newest');
  const oldest = drawn('sort-oldest');
  expect(arrows(newest)).toEqual({ up: 1, down: 1, current: ['down'], dimmed: ['up'] });
  expect(arrows(oldest)).toEqual({ up: 1, down: 1, current: ['up'], dimmed: ['down'] });
  expect(newest.innerHTML).not.toBe(oldest.innerHTML);
});

test("each group icon's glyph is the newest icon when newest first and the oldest icon when oldest first", async () => {
  await page();
  for (const group of [ANSWER, REVIEW]) {
    const glyph = () => icon(group).querySelector('svg')!.innerHTML;
    expect(glyph()).toBe(drawn('sort-newest').innerHTML);
    fireEvent.click(icon(group));
    expect(glyph()).toBe(drawn('sort-oldest').innerHTML);
  }
});

test('the To review order is still kept under the key main stored it in', async () => {
  await page();
  expect(localStorage.getItem(REVIEW_STORE)).toBeNull();
  fireEvent.click(icon(REVIEW));
  expect(localStorage.getItem(REVIEW_STORE)).toBe('oldest');
  fireEvent.click(icon(REVIEW));
  expect(localStorage.getItem(REVIEW_STORE)).toBe('newest');
});

test('each group keeps its own order: a stored oldest on one leaves the other newest', async () => {
  localStorage.setItem(ANSWER_STORE, 'oldest');
  const first = await page();
  expect(needsAnswer()).toEqual(Q_OLDEST);
  expect(toReview()).toEqual(R_NEWEST);
  first.view.unmount();
  localStorage.setItem(ANSWER_STORE, 'newest');
  localStorage.setItem(REVIEW_STORE, 'oldest');
  await page();
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_OLDEST);
});

test('a reload in the same browser shows the choices the icons made', async () => {
  const first = await page();
  fireEvent.click(icon(ANSWER));
  first.view.unmount();
  await page();
  expect(needsAnswer()).toEqual(Q_OLDEST);
  expect(toReview()).toEqual(R_NEWEST);
});

test.each(['', 'sideways', 'OLDEST', '"oldest"', 'null'])('an unknown stored value %j reads as newest first', async (stored) => {
  localStorage.setItem(ANSWER_STORE, stored);
  localStorage.setItem(REVIEW_STORE, stored);
  await page();
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_NEWEST);
});

test('storage that cannot be read reads as newest first', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw new Error('blocked');
  });
  await page();
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_NEWEST);
});

test('storage that cannot be written still lets each icon flip its order', async () => {
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new Error('blocked');
  });
  await page();
  fireEvent.click(icon(ANSWER));
  expect(needsAnswer()).toEqual(Q_OLDEST);
  fireEvent.click(icon(REVIEW));
  expect(toReview()).toEqual(R_OLDEST);
});

// The page itself carries no line naming the two orders; the phone shell draws the header, so the phone page renders without a title.
const ORDER_LINE = /needs an answer (newest|oldest) first/i;

test('the desktop page keeps its Inbox header and the first group follows it with no order line between', async () => {
  const { view } = await page(false);
  const main = view.container.querySelector('main')!;
  const h1 = main.querySelector('h1')!;
  expect(h1.textContent).toBe('Inbox');
  expect(h1.nextElementSibling?.matches('section.ship-group')).toBe(true);
  expect(screen.queryByText(ORDER_LINE)).toBeNull();
});

test('the phone page opens on its first group with no order line before it', async () => {
  const g = await graph();
  g.loc.value = { path: '/app/inbox', search: '' };
  seed(g, queue((n) => `s-${n}`));
  const { container } = render(<g.InboxPanel surface={surface} title={false} phone />);
  expect(container.querySelector('main')!.firstElementChild?.matches('section.ship-group')).toBe(true);
  expect(screen.queryByText(ORDER_LINE)).toBeNull();
});

test('j and k move through the rows in the order on screen, newest first in both groups', async () => {
  const { g } = await page();
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/q-12$/);
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/q-8$/);
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/r-11$/);
});

test('j and k follow both icons', async () => {
  const { g } = await page();
  fireEvent.click(icon(REVIEW));
  fireEvent.click(icon(ANSWER));
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/q-8$/);
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/q-12$/);
  fireEvent.keyDown(document.body, { key: 'j' });
  expect(g.loc.value.path).toMatch(/\/item\/r-9$/);
});

const ship = (session: string, name: string) => ({ session, name, harness: 'codex', status: 'underway', fleet: 'alpha', fleet_color: '#2a9d8f', launched: '2026-01-01T07:00:00Z', crew: [], prs: [] }) as unknown as Ship;
const rail = () => screen.findByRole('complementary', { name: 'Inbox' });
const railOrder = async () => order(await rail());
const FLAT = (answer: string[], review: string[]) => [...answer, ...review];

async function shipRail(withPage = false) {
  const g = await graph();
  g.loc.value = { path: '/app/ships', search: '' };
  const own = ship('rail-own', 'Calm Otter');
  seed(g, queue(() => 'rail-own'), [own]);
  render(
    <>
      <g.ShipInboxRail ship={own} phone={false} />
      {withPage ? <g.InboxPanel surface={surface} title phone={false} /> : null}
    </>,
  );
  return g;
}

test("the ship's rail has no sort button and follows the page's two icons, with its title naming both orders", async () => {
  await shipRail(true);
  const title = async () => within(await rail()).getByRole('heading', { name: /^Inbox · Calm Otter/ }).textContent!;
  expect(within(await rail()).queryByRole('button', { name: /first$/ })).toBeNull();
  expect(await railOrder()).toEqual(FLAT(Q_NEWEST, R_NEWEST));
  expect(await title()).toMatch(/needs an answer newest first.*to review newest first/i);
  fireEvent.click(icon(ANSWER));
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_NEWEST));
  expect(await title()).toMatch(/needs an answer oldest first.*to review newest first/i);
  fireEvent.click(icon(REVIEW));
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_OLDEST));
  expect(await title()).toMatch(/needs an answer oldest first.*to review oldest first/i);
});

const alpha = () => ({ key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } }) as unknown as Fleet;

async function chatRail(withPage = false) {
  const g = await graph();
  vi.stubGlobal('fetch', async (url: string) => (url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', messages: [], questions: [] })) : new Response('{}')));
  g.fleets.value = [alpha()];
  g.loc.value = { path: '/app/chat', search: '?fleet=alpha' };
  seed(g, queue((n) => `chat-s-${n}`));
  const view = render(
    <>
      <g.ChatPanel surface={chatSurface} title phone={false} />
      {withPage ? <g.InboxPanel surface={surface} title phone={false} /> : null}
    </>,
  );
  return { g, view };
}

const railIcon = async () => within(await rail()).getByRole('button', { name: /^Inbox: (newest|oldest) first$/ });

test("the chat rail's title line carries one icon-only sort button named for its order, outside the heading", async () => {
  await chatRail();
  const button = await railIcon();
  const head = within(await rail()).getByRole('heading', { level: 2 });
  expect(within(await rail()).getAllByRole('button', { name: /first$/ })).toHaveLength(1);
  expect(head.parentElement!.contains(button)).toBe(true);
  expect(head.contains(button)).toBe(false);
  expect(button.textContent?.trim()).toBe('');
  expect(button.getAttribute('aria-label')).toBe('Inbox: newest first');
  expect(button.getAttribute('title')).toBe('Inbox: newest first');
  fireEvent.click(button);
  expect((await railIcon()).getAttribute('aria-label')).toBe('Inbox: oldest first');
  expect((await railIcon()).getAttribute('title')).toBe('Inbox: oldest first');
});

test("the chat rail lists Needs an answer above To review, newest first, and its icon flips both parts", async () => {
  await chatRail();
  expect(await railOrder()).toEqual(FLAT(Q_NEWEST, R_NEWEST));
  fireEvent.click(await railIcon());
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_OLDEST));
  fireEvent.click(await railIcon());
  expect(await railOrder()).toEqual(FLAT(Q_NEWEST, R_NEWEST));
});

test("the chat rail's glyph shows its order", async () => {
  await chatRail();
  const glyph = async () => (await railIcon()).querySelector('svg')!.innerHTML;
  expect(await glyph()).toBe(drawn('sort-newest').innerHTML);
  fireEvent.click(await railIcon());
  expect(await glyph()).toBe(drawn('sort-oldest').innerHTML);
});

test("the chat rail's order is its own: neither side's icons move the other", async () => {
  await chatRail(true);
  fireEvent.click(await railIcon());
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_OLDEST));
  expect(needsAnswer()).toEqual(Q_NEWEST);
  expect(toReview()).toEqual(R_NEWEST);
  fireEvent.click(icon(ANSWER));
  fireEvent.click(icon(REVIEW));
  expect(needsAnswer()).toEqual(Q_OLDEST);
  expect(toReview()).toEqual(R_OLDEST);
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_OLDEST));
  fireEvent.click(await railIcon());
  expect(await railOrder()).toEqual(FLAT(Q_NEWEST, R_NEWEST));
  expect(needsAnswer()).toEqual(Q_OLDEST);
  expect(toReview()).toEqual(R_OLDEST);
});

test('an empty chat rail shows its line and no sort icon', async () => {
  const g = await chatRail();
  g.g.link.inboxItems.value = [];
  expect(await within(await rail()).findByText('Nothing needs you.')).toBeTruthy();
  expect(within(await rail()).queryByRole('button', { name: /first$/ })).toBeNull();
});

test("the page's icons leave the chat rail unchanged", async () => {
  await chatRail(true);
  fireEvent.click(icon(ANSWER));
  fireEvent.click(icon(REVIEW));
  expect(await railOrder()).toEqual(FLAT(Q_NEWEST, R_NEWEST));
});

test("the chat rail's order is kept in localStorage and survives a reload", async () => {
  const first = await chatRail();
  fireEvent.click(await railIcon());
  first.view.unmount();
  await chatRail();
  expect(await railOrder()).toEqual(FLAT(Q_OLDEST, R_OLDEST));
  expect((await railIcon()).getAttribute('aria-label')).toBe('Inbox: oldest first');
});
