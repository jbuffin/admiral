/** The Inbox's "To review" order and its toggle, on the page and in both rails. */
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import { Icon } from './Icon';
import type { InboxItem } from './inbox';
import type { Surface } from './surfaces';

const STORE = 'admiral.app.inbox.reviewOrder';
const surface = { id: 'inbox', title: 'Inbox', scoped: false, line: '' } as unknown as Surface;
const chatSurface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;

// The preference loads when its module does, so each test builds a fresh module graph; the queue is a singleton inside it.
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
const toggle = () => screen.getByRole('button', { name: /^To review: (newest|oldest) first$/ });
const NEWEST = [REVIEWS[2], REVIEWS[1], REVIEWS[0]];
const OLDEST = [REVIEWS[0], REVIEWS[1], REVIEWS[2]];

async function page(phone = false, items?: (g: Graph) => InboxItem[]) {
  const g = await graph();
  g.loc.value = { path: '/app/inbox', search: '' };
  seed(g, items?.(g) ?? queue((n) => `s-${n}`));
  const view = render(<g.InboxPanel surface={surface} title phone={phone} />);
  return { g, view };
}

test.each([false, true])('with no stored choice the To review group lists the newest first and Needs an answer the oldest first (phone: %s)', async (phone) => {
  await page(phone);
  expect(toReview()).toEqual(NEWEST);
  expect(needsAnswer()).toEqual(QUESTIONS);
});

test.each([false, true])('the toggle is a button on the page that flips To review to oldest first and back, leaving Needs an answer alone (phone: %s)', async (phone) => {
  await page(phone);
  const before = toggle().getAttribute('aria-label') ?? toggle().textContent;
  fireEvent.click(toggle());
  expect(toReview()).toEqual(OLDEST);
  expect(needsAnswer()).toEqual(QUESTIONS);
  expect(toggle().getAttribute('aria-label') ?? toggle().textContent).not.toBe(before);
  fireEvent.click(toggle());
  expect(toReview()).toEqual(NEWEST);
  expect(toggle().getAttribute('aria-label') ?? toggle().textContent).toBe(before);
});

test.each([false, true])('the one toggle is an icon on the Needs an answer heading line, with the order as its name and tooltip (phone: %s)', async (phone) => {
  await page(phone);
  expect(screen.getAllByRole('button', { name: /^To review: / })).toHaveLength(1);
  const head = screen.getByRole('heading', { name: /^Needs an answer/ });
  expect(head.parentElement!.contains(toggle())).toBe(true);
  expect(head.contains(toggle())).toBe(false);
  expect(toggle().textContent?.trim()).toBe('');
  expect(toggle().getAttribute('aria-label')).toBe('To review: newest first');
  expect(toggle().getAttribute('title')).toBe('To review: newest first');
});

test.each([false, true])('with nothing to answer the toggle sits on the To review heading line (phone: %s)', async (phone) => {
  await page(phone, () => queue((n) => `s-${n}`).filter((i) => i.kind === 'review'));
  expect(screen.queryByRole('heading', { name: /^Needs an answer/ })).toBeNull();
  expect(screen.getAllByRole('button', { name: /^To review: / })).toHaveLength(1);
  expect(screen.getByRole('heading', { name: /^To review/ }).parentElement!.contains(toggle())).toBe(true);
});

test('the icon changes with the order', async () => {
  await page();
  const glyph = () => toggle().querySelector('svg')!.innerHTML;
  const drawn = (name: 'sort-newest' | 'sort-oldest') => render(<Icon name={name} size={16} />).container.querySelector('svg')!.innerHTML;
  const newest = drawn('sort-newest');
  const oldest = drawn('sort-oldest');
  expect(newest).not.toBe(oldest);
  expect(glyph()).toBe(newest);
  fireEvent.click(toggle());
  expect(toggle().getAttribute('aria-label')).toBe('To review: oldest first');
  expect(toggle().getAttribute('title')).toBe('To review: oldest first');
  expect(glyph()).toBe(oldest);
});

test('the choice is kept in localStorage as newest or oldest', async () => {
  await page();
  fireEvent.click(toggle());
  expect(localStorage.getItem(STORE)).toBe('oldest');
  fireEvent.click(toggle());
  expect(localStorage.getItem(STORE)).toBe('newest');
});

test('a reload in the same browser shows the choice the toggle made', async () => {
  const first = await page();
  fireEvent.click(toggle());
  first.view.unmount();
  await page();
  expect(toReview()).toEqual(OLDEST);
});

test('a stored oldest shows To review oldest first with no click, and a stored newest shows it newest first', async () => {
  localStorage.setItem(STORE, 'oldest');
  const first = await page();
  expect(toReview()).toEqual(OLDEST);
  first.view.unmount();
  localStorage.setItem(STORE, 'newest');
  await page();
  expect(toReview()).toEqual(NEWEST);
});

test.each(['', 'sideways', 'OLDEST', '"oldest"', 'null'])('an unknown stored value %j reads as newest first', async (stored) => {
  localStorage.setItem(STORE, stored);
  await page();
  expect(toReview()).toEqual(NEWEST);
});

test('storage that cannot be read reads as newest first', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw new Error('blocked');
  });
  await page();
  expect(toReview()).toEqual(NEWEST);
});

test('storage that cannot be written still lets the toggle flip the order', async () => {
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new Error('blocked');
  });
  await page();
  fireEvent.click(toggle());
  expect(toReview()).toEqual(OLDEST);
});

test.each([false, true])('the page line says which order To review is in, in both modes (phone: %s)', async (phone) => {
  await page(phone);
  const line = () => screen.getByText(/^Needs an answer oldest first, /).textContent;
  expect(line()).toMatch(/to review newest first/i);
  fireEvent.click(toggle());
  expect(line()).toMatch(/to review oldest first/i);
});

test('j and k move through the rows in the order on screen, newest first', async () => {
  const { g } = await page();
  fireEvent.keyDown(document.body, { key: 'k' });
  expect(g.loc.value.path).toMatch(/\/item\/r-9$/);
});

test('j and k follow the toggle: oldest first puts the newest review last', async () => {
  const { g } = await page();
  fireEvent.click(toggle());
  fireEvent.keyDown(document.body, { key: 'k' });
  expect(g.loc.value.path).toMatch(/\/item\/r-11$/);
});

const ship = (session: string, name: string) => ({ session, name, harness: 'codex', status: 'underway', fleet: 'alpha', fleet_color: '#2a9d8f', launched: '2026-01-01T07:00:00Z', crew: [], prs: [] }) as unknown as Ship;
const rail = () => screen.findByRole('complementary', { name: 'Inbox' });
const railOrder = async () => order(await rail());
const FLAT_NEWEST = [...QUESTIONS, ...NEWEST];
const FLAT_OLDEST = [...QUESTIONS, ...OLDEST];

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

test("the ship's rail lists Needs an answer oldest first and then To review newest first", async () => {
  await shipRail();
  expect(await railOrder()).toEqual(FLAT_NEWEST);
});

test("the ship's rail title names the order of To review and follows the toggle", async () => {
  await shipRail(true);
  const title = async () => within(await rail()).getByRole('heading', { name: /^Inbox · Calm Otter/ }).textContent;
  expect(await title()).toMatch(/to review newest first/i);
  fireEvent.click(toggle());
  expect(await title()).toMatch(/to review oldest first/i);
});

test("the ship's rail lists To review oldest first when oldest first is stored", async () => {
  localStorage.setItem(STORE, 'oldest');
  await shipRail();
  expect(await railOrder()).toEqual(FLAT_OLDEST);
});

test("the ship's rail changes when the toggle on the page is clicked", async () => {
  await shipRail(true);
  expect(await railOrder()).toEqual(FLAT_NEWEST);
  fireEvent.click(toggle());
  expect(await railOrder()).toEqual(FLAT_OLDEST);
  fireEvent.click(toggle());
  expect(await railOrder()).toEqual(FLAT_NEWEST);
});

const alpha = () => ({ key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } }) as unknown as Fleet;

async function chatRail(withPage = false) {
  const g = await graph();
  vi.stubGlobal('fetch', async (url: string) => (url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', messages: [], questions: [] })) : new Response('{}')));
  g.fleets.value = [alpha()];
  g.loc.value = { path: '/app/chat', search: '?fleet=alpha' };
  seed(g, queue((n) => `chat-s-${n}`));
  render(
    <>
      <g.ChatPanel surface={chatSurface} title phone={false} />
      {withPage ? <g.InboxPanel surface={surface} title phone={false} /> : null}
    </>,
  );
  return g;
}

test("the chat panel's Inbox rail lists Needs an answer oldest first and then To review newest first", async () => {
  await chatRail();
  expect(await railOrder()).toEqual(FLAT_NEWEST);
});

test("the chat panel's Inbox rail title names the order of To review and follows the toggle", async () => {
  await chatRail(true);
  const title = async () => within(await rail()).getByRole('heading', { name: /^Inbox · All fleets/ }).textContent;
  expect(await title()).toMatch(/to review newest first/i);
  fireEvent.click(toggle());
  expect(await title()).toMatch(/to review oldest first/i);
});

test("the chat panel's Inbox rail lists To review oldest first when oldest first is stored", async () => {
  localStorage.setItem(STORE, 'oldest');
  await chatRail();
  expect(await railOrder()).toEqual(FLAT_OLDEST);
});

test("the chat panel's Inbox rail changes when the toggle on the page is clicked", async () => {
  await chatRail(true);
  expect(await railOrder()).toEqual(FLAT_NEWEST);
  fireEvent.click(toggle());
  expect(await railOrder()).toEqual(FLAT_OLDEST);
});
