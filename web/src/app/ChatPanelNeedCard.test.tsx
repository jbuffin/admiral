import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import type { NeedCard } from './chat';
import type { InboxItem } from './inbox';
import { ChatPanel } from './ChatPanel';
import { fleets } from './fleets';
import { chatMessagePath, loc } from './router';
import { loadStation, thisStation } from './shipAddress';
import { chats, inboxItems, offline, ships } from './shipsLink';
import { loadStations } from './stations';
import type { Surface } from './surfaces';
import { SELF, stubStations, STUDIO } from './testStations';

const nav = vi.hoisted(() => ({ go: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: nav.go }));

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const alpha = { key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } } as unknown as Fleet;

const port = { id: 'port', text: 'Which port?', options: [{ label: 'Harbor', description: 'the **calm** one' }, { label: 'Bay' }] };
const mode = { id: 'mode', text: 'Which modes?', multi: true, options: [{ label: 'Fast' }, { label: 'Safe' }] };
const card: NeedCard = { ship: 'calm-otter', item: 'q-port', item_kind: 'question', questions: [port], state: 'open' };
const live = (over: Partial<Ship> = {}) => ({ session: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z', status: 'working', ...over }) as Ship;

const entry = (id: string, text: string, c: Partial<NeedCard> = {}) => ({ id, kind: 'need_card', text, at: '2026-01-02T03:04:05Z', card: { ...card, ...c } });

// A session read serves the current entries; an answer POST is recorded and answered with `answer`.
function serve(entries: () => unknown[], answer: () => Response = () => new Response(JSON.stringify({ answered: 'q-port' }))) {
  const posts: { url: string; body: unknown }[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST' && url.includes('/need-cards/')) {
      posts.push({ url, body: JSON.parse(String(init.body)) });
      return answer();
    }
    return url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', questions: [], messages: entries() })) : new Response('{}');
  });
  return posts;
}

const start = { loc: loc.value, fleets: fleets.value, ships: ships.value, chats: chats.value };
const scroll = Element.prototype.scrollIntoView;
beforeEach(() => {
  nav.go.mockClear();
  fleets.value = [alpha];
  ships.value = [live()];
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
});
// The station list outlives a test, so each one that pairs stations ends by listing none.
const pair = async (paired: Parameters<typeof stubStations>[0]) => {
  stubStations(paired);
  await loadStation();
  await loadStations();
};
afterEach(async () => {
  vi.restoreAllMocks();
  await pair({});
  thisStation.value = '';
  offline.value = {};
  vi.unstubAllGlobals();
  Element.prototype.scrollIntoView = scroll;
  chats.value = start.chats;
  loc.value = start.loc;
  fleets.value = start.fleets;
  ships.value = start.ships;
  inboxItems.value = [];
});

const shown = async () => {
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelector('.chat-card')).not.toBeNull());
  return document.querySelector('.chat-card') as HTMLElement;
};

test('an open need card shows the ship, the title and its choices', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('Calm Otter');
  expect(el.textContent).toContain('Pick a port');
  expect(screen.getByRole('radio', { name: /Harbor/ })).not.toBeNull();
  expect(screen.getByRole('radio', { name: /Bay/ })).not.toBeNull();
  expect(screen.getByRole('button', { name: 'Send answers' })).not.toBeNull();
});

const FAR = 'b'.repeat(32);
const farOtter = () => [live({ name: 'Near Otter' }), live({ name: 'Far Otter', station: FAR })];

test("a crossed ship's card names it and opens it on its own station", async () => {
  ships.value = farOtter();
  serve(() => [entry('need-1', 'Far Otter asks to run a tool', { item: 'p-1', item_kind: 'permission', tool: 'Bash', answerable: true, station: FAR })]);
  const el = await shown();
  expect(el.textContent).not.toContain('Near Otter');
  const open = screen.getByRole('link', { name: 'Open ship Far Otter' });
  expect(open.getAttribute('href')).toContain(`/app/stations/${FAR}/ships/calm-otter`);
  fireEvent.click(open, { button: 0 });
  expect(nav.go).toHaveBeenCalledWith(`/app/stations/${FAR}/ships/calm-otter`, expect.anything());
});

test("a crossed ship's review card shows the summary from its ship's station, not a same-id local item's", async () => {
  ships.value = farOtter();
  const item = (summary: string, station?: string) => ({ station, id: 'r1', session: 'calm-otter', name: 'Calm Otter', kind: 'review', title: 'Review', version: 1, created: '2026-01-02T03:04:05Z', review: { pr_url: 'https://github.com/acme/api/pull/7', summary } }) as unknown as InboxItem;
  inboxItems.value = [item('The near summary.'), item('The far summary.', FAR)];
  serve(() => [entry('need-1', 'Review the change', { item: 'r1', item_kind: 'review', pr_url: 'https://github.com/acme/api/pull/7', station: FAR } as Partial<NeedCard>)]);
  const el = await shown();
  await waitFor(() => expect(el.textContent).toContain('The far summary.'));
  expect(el.textContent).not.toContain('The near summary.');
});

test("a crossed ship's settled card names that ship", async () => {
  ships.value = farOtter();
  serve(() => [entry('need-1', 'Far Otter asks to run a tool', { item: 'p-1', item_kind: 'permission', tool: 'Bash', answerable: true, state: 'moved_on', station: FAR })]);
  const el = await shown();
  expect(el.textContent).toContain('Far Otter ·');
});

test('a ship not in the list shows by its session', async () => {
  ships.value = [];
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('calm-otter');
});

test('choosing then Send answers posts to the card route and nothing before', async () => {
  const posts = serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  expect(posts).toHaveLength(0);
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-1/answer');
  expect(posts[0].body).toEqual({ answers: { port: { choice: 'Harbor' } } });
});

test('a card with several questions sends once, with every answer, and only when all are answered', async () => {
  const posts = serve(() => [entry('need-1', 'Pick', { questions: [port, mode] })]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Bay/ }));
  expect((screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole('checkbox', { name: /Fast/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: /Safe/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({ answers: { port: { choice: 'Bay' }, mode: { choice: ['Fast', 'Safe'] } } });
});

test('typed Other text and a note go in the same send', async () => {
  const posts = serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Other/ }));
  fireEvent.input(screen.getByLabelText('Your answer to question 1'), { target: { value: 'Dock 9' } });
  fireEvent.input(screen.getByLabelText('Note (optional)'), { target: { value: 'soon' } });
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({ answers: { port: { other: 'Dock 9' } }, note: 'soon' });
});

test('a 409 shows no error, and the card shows answered once the next snapshot says so', async () => {
  let served: ReturnType<typeof entry> = entry('need-1', 'Pick a port');
  serve(
    () => [served],
    () => {
      served = entry('need-1', 'Pick a port', { state: 'answered', answered_in: 'inbox' });
      return new Response(JSON.stringify({ error: 'item q-port is already answered' }), { status: 409 });
    },
  );
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(document.querySelector('.chat-card.quiet')?.textContent).toContain('Answered in the Inbox'));
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.queryByText(/already answered/)).toBeNull();
});

test('a 409 with the card still open after the reread shows the server\'s message', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'item q-port is already answered' }), { status: 409 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('item q-port is already answered'));
});

test('any other failure shows its error on the card and keeps the choice', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'disk full' }), { status: 500 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('disk full'));
  expect(screen.getByRole('radio', { name: /Harbor/ }).getAttribute('aria-checked')).toBe('true');
});

test('two cards for one item id on different ships keep separate drafts', async () => {
  ships.value = [live(), live({ session: 'brisk-heron', name: 'Brisk Heron' })];
  serve(() => [entry('need-1', 'First'), entry('need-2', 'Second', { ship: 'brisk-heron' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card')).toHaveLength(2));
  fireEvent.click(screen.getAllByRole('radio', { name: /Harbor/ })[0]);
  expect(screen.getAllByRole('radio', { name: /Harbor/ })[0].getAttribute('aria-checked')).toBe('true');
  expect(screen.getAllByRole('radio', { name: /Harbor/ })[1].getAttribute('aria-checked')).toBe('false');
});

test.each([
  [{ state: 'answered', answered_in: 'chat' }, 'Answered in the chat'],
  [{ state: 'answered', answered_in: 'inbox' }, 'Answered in the Inbox'],
  [{ state: 'removed' }, 'Removed'],
] as [Partial<NeedCard>, string][])('a card served %j collapses to one line saying %s, with the title', async (over, words) => {
  serve(() => [entry('need-1', 'Pick a port', over)]);
  const el = await shown();
  expect(el.classList.contains('quiet')).toBe(true);
  expect(el.textContent).toContain('Pick a port');
  expect(el.textContent).toContain(words);
  expect(el.textContent).not.toContain(words === 'Removed' ? 'Answered' : 'Removed');
  expect(screen.queryByRole('radio')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Send answers' })).toBeNull();
});

test('an answered in the chat card does not say Inbox, and the other way round', async () => {
  serve(() => [entry('need-1', 'A', { state: 'answered', answered_in: 'chat' }), entry('need-2', 'B', { state: 'answered', answered_in: 'inbox' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card.quiet')).toHaveLength(2));
  const [a, b] = Array.from(document.querySelectorAll('.chat-card.quiet')).map((e) => e.textContent ?? '');
  expect(a).not.toContain('Inbox');
  expect(b).not.toContain('in the chat');
});

test('the choices are buttons, which iPad Safari taps', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  for (const name of [/Harbor/, /Bay/, /Other/]) expect(screen.getByRole('radio', { name }).tagName).toBe('BUTTON');
});

test('hostile ship-written text shows inert', async () => {
  const hostile = '<img src=x onerror="window.__xss=1"><script>window.__xss=1</script>';
  serve(() => [entry('need-1', hostile, { questions: [{ id: 'port', text: hostile, options: [{ label: hostile, description: hostile }] }] })]);
  const el = await shown();
  expect(el.textContent).toContain(hostile);
  expect(el.querySelector('img, script')).toBeNull();
  expect((window as unknown as { __xss?: number }).__xss).toBeUndefined();
});

test('an option description renders through the shared markdown renderer', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.querySelector('.inbox-option-desc strong')?.textContent).toBe('calm');
});

test('a title that equals the only question is shown once, and one that differs is still shown', async () => {
  serve(() => [entry('need-1', ' Which port? ')]);
  const el = await shown();
  expect(el.textContent?.split('Which port?')).toHaveLength(2);
});

test('a title that differs from the question is shown beside it', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('Pick a port');
  expect(el.textContent).toContain('Which port?');
});

test('a hidden character in the title shows by its code point, open and collapsed', async () => {
  serve(() => [entry('need-1', 'Pick\u202Ea port'), entry('need-2', 'Done\u202Eit', { state: 'removed' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card')).toHaveLength(2));
  const [open, quiet] = Array.from(document.querySelectorAll('.chat-card')).map((e) => e.textContent ?? '');
  expect(open).toContain('Pick⟨U+202E⟩a port');
  expect(quiet).toContain('Done⟨U+202E⟩it');
});

test('a 404 from the card route shows its error', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'no such card' }), { status: 404 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('no such card'));
});

// Stop cards: a permission prompt, a finished turn, or a ship that has not started.
const stop = (id: string, text: string, c: Partial<NeedCard>) => ({ id, kind: 'need_card', text, at: '2026-01-02T03:04:05Z', card: { ship: 'calm-otter', item: 'p-1', item_kind: 'permission', tool: 'Bash', answerable: true, state: 'open', ...c } });

test('an open permission card names the ship and tool and offers Allow once and Deny', async () => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})]);
  const el = await shown();
  expect(el.textContent).toContain('Calm Otter');
  expect(el.textContent).toContain('Bash');
  expect(screen.getByRole('button', { name: 'Allow once' })).not.toBeNull();
  expect(screen.getByRole('button', { name: 'Deny' })).not.toBeNull();
});

test.each([
  ['Allow once', 'allow'],
  ['Deny', 'deny'],
])('tapping %s posts the choice to the card route', async (label, choice) => {
  const posts = serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})], () => new Response(JSON.stringify({ answered: 'p-1' })));
  await shown();
  fireEvent.click(screen.getByRole('button', { name: label }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-p/answer');
  expect(posts[0].body).toEqual({ choice });
});

test('a tap that gets 409 shows no error and the card reads what the next snapshot says', async () => {
  let served = stop('need-p', 'Calm Otter wants to run Bash', {});
  serve(
    () => [served],
    () => {
      served = stop('need-p', 'Calm Otter wants to run Bash', { state: 'settled_terminal' });
      return new Response(JSON.stringify({ error: 'item p-1 is already answered' }), { status: 409 });
    },
  );
  await shown();
  fireEvent.click(screen.getByRole('button', { name: 'Allow once' }));
  await waitFor(() => expect(document.querySelector('.chat-card.quiet')?.textContent).toContain('Settled in the terminal'));
  expect(screen.queryByRole('alert')).toBeNull();
});

test('a failed tap shows its error and keeps the buttons', async () => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})], () => new Response(JSON.stringify({ error: 'tmux is gone' }), { status: 500 }));
  await shown();
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('tmux is gone'));
  expect((screen.getByRole('button', { name: 'Deny' }) as HTMLButtonElement).disabled).toBe(false);
});

test('a permission card the menu cannot answer has no buttons and says to answer in the terminal', async () => {
  serve(() => [stop('need-p', 'Calm Otter asks a question', { tool: 'AskUserQuestion', answerable: false })]);
  const el = await shown();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull();
  expect(el.textContent).toMatch(/terminal/i);
});

// An ended turn and Admiral's nudges draw as one row for each ship, found here by what it says, never by its markup.
const VOYAGE = '2026-01-02T03:04:05Z';
const at = (n: number) => `2026-01-02T03:${String(n).padStart(2, '0')}:00Z`;
const nudge = (id: string, n: number, c: Record<string, unknown> = {}) => ({
  id,
  kind: 'admiralbot_message',
  text: 'Admiral found this ship stalled: nothing has woken it.',
  at: at(n),
  card: { ship: 'calm-otter', name: 'Calm Otter', first_launched: VOYAGE, status: 'delivered', nudge: 'open_task', ...c },
});
const ended = (id: string, n: number, c: Partial<NeedCard> = {}) => ({ ...stop(id, 'Calm Otter finished its turn', { item: id, item_kind: 'stop', tool: undefined, ...c } as Partial<NeedCard>), at: at(n) });
const resting = (over: Partial<Ship> = {}) => live({ status: 'standing_by', ...over } as Partial<Ship>);
const waitingOnMe = (over: Partial<Ship> = {}) => live({ status: 'needs_you', reason: 'stop', ...over } as Partial<Ship>);

const rows = async (...entries: unknown[]) => {
  serve(() => entries);
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  await waitFor(() => expect(main.textContent).toContain('Calm Otter'));
  return main;
};
const otterLink = () => screen.getByRole('link', { name: 'Open ship Calm Otter' });
const textboxes = () => screen.queryAllByRole('textbox');
const composer = () => screen.getByRole('textbox', { name: 'Message AdmiralBot' });
const dimmed = (main: HTMLElement) => main.querySelector('.convo .quiet') !== null;
const COUNT = /nudged (once|\d+ times)/;

test('nudge, stop, nudge, stop, stop draws one entry with one ship link and no textbox but the composer', async () => {
  ships.value = [resting()];
  const main = await rows(nudge('n1', 1), ended('s1', 2, { state: 'moved_on' }), nudge('n2', 3), ended('s2', 4, { state: 'moved_on' }), ended('s3', 5));
  expect(screen.getAllByRole('link', { name: /^Open ship/ })).toHaveLength(1);
  expect(otterLink().textContent).toBe('Calm Otter');
  expect(textboxes()).toEqual([composer()]);
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain('nudged 2 times');
  expect(main.textContent).not.toContain('Admiral found');
  expect(main.textContent).not.toContain('Sent to');
  expect(main.textContent).not.toContain('Moved on');
});

test('Allow once, Deny and a question field of its own stay beside a folded entry', async () => {
  const main = await rows(nudge('n1', 1), ended('s1', 2), { ...stop('need-p', 'Calm Otter wants to run Bash', {}), at: at(3) }, { ...entry('need-q', 'Pick a port'), at: at(4) });
  expect(screen.getByRole('button', { name: 'Allow once' })).not.toBeNull();
  expect(screen.getByRole('button', { name: 'Deny' })).not.toBeNull();
  const before = textboxes().length;
  fireEvent.click(screen.getByRole('radio', { name: /Other/ }));
  expect(textboxes().length).toBeGreaterThan(before);
  expect(main.querySelector('input[aria-label^="Next prompt"]')).toBeNull();
  expect(main.textContent).toContain('nudged once');
});

test.each([
  ['an ended turn alone', () => [ended('s1', 1)]],
  ['a stop the server leaves to the terminal', () => [ended('s1', 1, { answerable: false } as Partial<NeedCard>)]],
  ['a nudge alone', () => [nudge('n1', 1)]],
])('%s has no textbox but the composer and no Open ship button', async (_k, make) => {
  ships.value = [resting()];
  await rows(...make());
  expect(textboxes()).toEqual([composer()]);
  expect(otterLink().textContent).toBe('Calm Otter');
  expect(screen.getByRole('main').textContent).not.toContain('Sent to');
});

test.each([
  ['a ship tail', 'Waiting on your sign-off'],
  ['no tail', ''],
])('an open stop the ship still waits on says Needs you, with %s, even under a newer nudge', async (_k, tail) => {
  ships.value = [waitingOnMe({ tail })];
  const main = await rows(ended('s1', 1), nudge('n1', 2));
  expect(main.textContent).toContain('Needs you');
  expect(main.textContent).toContain(tail);
  expect(main.textContent).toContain('nudged once');
  expect(main.textContent).not.toContain('looked stalled');
  expect(dimmed(main)).toBe(false);
});

test('a ship that only stands by does not say Needs you, so its newer nudge is what shows', async () => {
  ships.value = [resting()];
  const main = await rows(ended('s1', 1), nudge('n1', 2));
  expect(main.textContent).toContain('looked stalled, so Admiral nudged it');
  expect(main.textContent).not.toContain('Needs you');
  expect(main.textContent).not.toMatch(COUNT);
});

test('a settled newest stop does not say Needs you, whatever the ship waits on now', async () => {
  ships.value = [waitingOnMe()];
  const main = await rows(nudge('n1', 1), ended('s1', 2, { state: 'moved_on' }));
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain('Moved on');
  expect(main.textContent).toContain('nudged once');
  expect(main.textContent).not.toContain('Needs you');
});

test.each([
  ['delivered', ''],
  ['waiting', "Waiting for the ship's turn to end"],
  ['unconfirmed', 'Delivery unconfirmed'],
])('a newest nudge that is %s says the ship looked stalled, with that status while it matters', async (status, words) => {
  ships.value = [resting({ tail: 'a line from the ship' })];
  const main = await rows(nudge('n1', 1, { status }));
  expect(main.textContent).toContain('looked stalled, so Admiral nudged it');
  expect(main.textContent).toContain(words);
  expect(main.textContent).not.toContain('Delivered');
  expect(main.textContent).not.toContain('a line from the ship');
  expect(main.textContent).not.toMatch(COUNT);
});

test('an undelivered nudge after an open stop leaves the entry saying the turn finished', async () => {
  ships.value = [resting({ tail: 'All tests pass' })];
  const main = await rows(ended('s1', 1), nudge('n1', 2, { status: 'undelivered' }));
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain('All tests pass');
  expect(main.textContent).not.toContain('looked stalled');
  expect(main.textContent).not.toMatch(COUNT);
  expect(textboxes()).toEqual([composer()]);
});

test.each([
  ['removed', {}, 'Removed'],
  ['moved_on', {}, 'Moved on'],
  ['settled_terminal', {}, 'Settled in the terminal'],
  ['answered', { answered_in: 'inbox' }, 'Answered in the Inbox'],
  ['answered', { answered_in: 'admiralbot' }, 'Answered via AdmiralBot'],
  ['answered', { answered_in: 'chat' }, 'Answered in the chat'],
])('a newest stop that is %s %j reads finished its turn, "%s", dimmed', async (state, over, words) => {
  ships.value = [resting({ tail: 'a line from the ship' })];
  const main = await rows(nudge('n1', 1), ended('s1', 2, { state, ...over } as Partial<NeedCard>));
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain(words);
  expect(main.textContent).toContain('nudged once');
  expect(main.textContent).not.toContain('a line from the ship');
  expect(textboxes()).toEqual([composer()]);
  expect(dimmed(main)).toBe(true);
});

test('only undelivered nudges say the nudge was not delivered, dimmed', async () => {
  ships.value = [resting()];
  const main = await rows(nudge('n1', 1, { status: 'undelivered' }), nudge('n2', 2, { status: 'undelivered' }));
  expect(main.textContent).toMatch(/looked stalled; the nudge wasn.t delivered/);
  expect(main.textContent).not.toContain('the ship stopped running');
  expect(main.textContent).not.toMatch(COUNT);
  expect(screen.getAllByRole('link', { name: /^Open ship/ })).toHaveLength(1);
  expect(dimmed(main)).toBe(true);
});

test('the count takes delivered and unconfirmed nudges only', async () => {
  ships.value = [resting()];
  const main = await rows(nudge('n1', 1), nudge('n2', 2, { status: 'undelivered' }), nudge('n3', 3, { status: 'unconfirmed' }), nudge('n4', 4, { status: 'waiting' }), ended('s1', 5));
  expect(main.textContent).toContain('nudged 2 times');
});

test("a tail shows in quotation marks, so the ship's words don't read as Admiral's", async () => {
  ships.value = [resting({ tail: 'All tests pass' })];
  const main = await rows(ended('s1', 1));
  expect(main.textContent).toContain('“All tests pass”');
});

test("a tail's markdown is rendered", async () => {
  ships.value = [resting({ tail: 'Ran `go test ./...` and it passed' })];
  const main = await rows(ended('s1', 1));
  expect(main.textContent).toContain('Ran go test ./... and it passed');
  expect(main.querySelector('code')?.textContent).toBe('go test ./...');
});

test('hostile HTML in a tail stays inert', async () => {
  ships.value = [resting({ tail: '<img src=x onerror="window.__tailRan = 1"> done <script>window.__tailRan = 2</script>' })];
  const main = await rows(ended('s1', 1));
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain('done');
  expect(main.querySelector('.convo img, .convo script')).toBeNull();
  expect((window as unknown as { __tailRan?: number }).__tailRan).toBeUndefined();
  expect(textboxes()).toEqual([composer()]);
});

test('a tail with a bidi control written as a character reference shows no raw control', async () => {
  ships.value = [resting({ tail: 'safe &#x202E;txt.exe &#x2067; done' })];
  const main = await rows(ended('s1', 1));
  expect(main.textContent).not.toMatch(/[\u202E\u2067]/);
  expect(main.textContent).toContain('U+202E');
  expect(textboxes()).toEqual([composer()]);
});

test("a nudge from another voyage than the listed ship's names its own ship, with no link, tail or Needs you", async () => {
  ships.value = [resting({ name: 'Second Otter', first_launched: '2026-02-01T00:00:00Z', tail: 'a line from the new voyage' })];
  const main = await rows(nudge('n1', 1), ended('s1', 2));
  expect(screen.queryByRole('link', { name: /^Open ship/ })).toBeNull();
  expect(main.textContent).toContain('finished its turn');
  expect(main.textContent).toContain('nudged once');
  expect(main.textContent).not.toContain('Second Otter');
  expect(main.textContent).not.toContain('a line from the new voyage');
  expect(main.textContent).not.toContain('Needs you');
  expect(textboxes()).toEqual([composer()]);
});

test("a ship not in the list is named by its nudge, with no link and no tail", async () => {
  ships.value = [];
  const main = await rows(ended('s1', 1), nudge('n1', 2, { name: 'Calm Otter' }));
  expect(main.textContent).toContain('looked stalled');
  expect(screen.queryByRole('link', { name: /^Open ship/ })).toBeNull();
  expect(main.textContent).not.toContain('calm-otter');
});

test('an ended turn of a ship not in the list, with no nudge, goes by its session', async () => {
  ships.value = [];
  serve(() => [ended('s1', 1)]);
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  await waitFor(() => expect(main.textContent).toContain('finished its turn'));
  expect(main.textContent).toContain('calm-otter');
  expect(main.textContent).not.toContain('Calm Otter');
  expect(screen.queryByRole('link', { name: /^Open ship/ })).toBeNull();
});

test("an entry's ship link names the listed ship, and a plain click opens it in the app", async () => {
  ships.value = [resting()];
  await rows(ended('s1', 1));
  const link = otterLink();
  expect(link.textContent).toBe('Calm Otter');
  expect(link.getAttribute('href')).toBe('/app/ships/calm-otter?fleet=alpha');
  fireEvent.click(link, { metaKey: true });
  fireEvent.click(link, { button: 1 });
  expect(fireEvent.click(link)).toBe(false);
  expect(nav.go.mock.calls).toEqual([['/app/ships/calm-otter', '?fleet=alpha']]);
});

test('an entry loses its ship link when the ship leaves the list', async () => {
  await rows(ended('s1', 1));
  expect(otterLink().textContent).toBe('Calm Otter');
  ships.value = [];
  await waitFor(() => expect(screen.queryByRole('link', { name: /^Open ship/ })).toBeNull());
});

test('an unmarked nudge from before the marker is drawn as a message sent to the ship', async () => {
  const { nudge: _sign, ...old } = nudge('n1', 1).card;
  const main = await rows({ ...nudge('n1', 1), card: old });
  expect(main.textContent).toContain('Sent to');
  expect(main.textContent).toContain('Admiral found this ship stalled: nothing has woken it.');
  expect(main.textContent).not.toContain('looked stalled');
});

// A live chat: the two session reads of opening it, then snapshots pushed as the socket does.
function liveChat(first: unknown[]) {
  let served = first;
  let reads = 0;
  vi.stubGlobal('fetch', async (url: string) => {
    if (!url.endsWith('/session')) return new Response('{}');
    reads++;
    return new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', questions: [], messages: served }));
  });
  return {
    settled: () => waitFor(() => expect(reads).toBe(2)),
    push: (messages: unknown[]) =>
      act(() => {
        served = messages;
        chats.value = { alpha: { fleet: 'alpha', running: true, state: 'idle', questions: [], messages } } as unknown as typeof chats.value;
      }),
  };
}

const spyScrolls = () => {
  const scrolled: Element[] = [];
  Element.prototype.scrollIntoView = function (this: Element) {
    scrolled.push(this);
  };
  return scrolled;
};

test.each(['n1', 's1', 'n2', 's2'])('opening the chat at folded member %s scrolls to its entry and lights it', async (id) => {
  const scrolled = spyScrolls();
  ships.value = [resting()];
  const heron = { ...ended('h1', 0), card: { ...ended('h1', 0).card, ship: 'brisk-heron' } };
  loc.value = { path: chatMessagePath('alpha', id), search: '?fleet=alpha' };
  await rows(heron, nudge('n1', 1), ended('s1', 2, { state: 'moved_on' }), nudge('n2', 3), ended('s2', 4));
  await waitFor(() => expect(scrolled).toHaveLength(1));
  expect(scrolled[0].contains(otterLink())).toBe(true);
  expect(scrolled[0].textContent).toContain('nudged 2 times');
  expect(scrolled[0].textContent).not.toContain('brisk-heron');
  expect(scrolled[0].classList.contains('flash')).toBe(true);
});

test.each([
  ['its stop settles', [nudge('n1', 1), ended('s1', 2, { state: 'moved_on' })], 'Moved on'],
  ['the fold grows', [nudge('n1', 1), ended('s1', 2, { state: 'moved_on' }), nudge('n2', 3)], 'looked stalled, so Admiral nudged it'],
  ["the fold grows past another ship's entry", [nudge('n1', 1), ended('s1', 2), { ...ended('h1', 3), card: { ...ended('h1', 3).card, ship: 'brisk-heron' } }, nudge('n2', 4)], 'looked stalled, so Admiral nudged it'],
])('focus stays on the ship link when %s', async (_k, next, words) => {
  ships.value = [resting()];
  const chat = liveChat([nudge('n1', 1), ended('s1', 2)]);
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  await waitFor(() => expect(main.textContent).toContain('nudged once'));
  await chat.settled();
  const link = otterLink();
  link.focus();
  await chat.push(next);
  expect(main.textContent).toContain(words);
  expect(otterLink()).toBe(link);
  expect(document.activeElement).toBe(link);
});

test('focus stays on the ship link when the entry moves below ones already drawn', async () => {
  ships.value = [resting()];
  const heron = (id: string, n: number) => ({ ...ended(id, n), card: { ...ended(id, n).card, ship: 'brisk-heron' } });
  const before = [nudge('n1', 1), ended('s1', 2), heron('h1', 3), { ...entry('need-q', 'Pick a port', { ship: 'brisk-heron' }), at: at(4) }];
  const chat = liveChat(before);
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  await waitFor(() => expect(main.textContent).toContain('nudged once'));
  await chat.settled();
  const link = otterLink();
  link.focus();
  await chat.push([...before, nudge('n2', 5)]);
  expect(main.textContent).toContain('looked stalled');
  expect(document.activeElement).toBe(link);
});

test.each([
  ['a thread at the bottom follows', false, 1200],
  ['a thread scrolled up stays put', true, 100],
])('when a fold grows, %s', async (_k, scrolledUp, top) => {
  let height = 900;
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockImplementation(() => height);
  ships.value = [resting()];
  const chat = liveChat([nudge('n1', 1), ended('s1', 2)]);
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  await waitFor(() => expect(main.textContent).toContain('nudged once'));
  await chat.settled();
  const convo = document.querySelector('.convo') as HTMLElement;
  expect(convo.scrollTop).toBe(900);
  if (scrolledUp) fireEvent.scroll(convo, { target: { scrollTop: 100 } });
  height = 1200;
  await chat.push([nudge('n1', 1), ended('s1', 2, { state: 'moved_on' }), nudge('n2', 3), ended('s2', 4)]);
  expect(main.textContent).toContain('nudged 2 times');
  expect(screen.getAllByRole('link', { name: /^Open ship/ })).toHaveLength(1);
  expect(convo.scrollTop).toBe(top);
});

test('a not-started card has no buttons or text box and points to the Terminal tab', async () => {
  serve(() => [stop('need-n', 'Calm Otter has not started', { item: 'n-1', item_kind: 'not_started', tool: undefined, answerable: false })]);
  const el = await shown();
  expect(within(el).queryByRole('button')).toBeNull();
  expect(within(el).queryByRole('textbox')).toBeNull();
  expect(el.textContent).toContain('Terminal tab');
  expect(within(el).getByRole('link', { name: 'Open ship Calm Otter' })).not.toBeNull();
});

test.each([
  [{ state: 'answered', answered_in: 'admiralbot' }, 'Answered via AdmiralBot'],
  [{ state: 'settled_terminal' }, 'Settled in the terminal'],
  [{ state: 'moved_on' }, 'Moved on'],
] as [Partial<NeedCard>, string][])('a stop card served %j collapses to one line saying %s', async (over, words) => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', over)]);
  const el = await shown();
  expect(el.classList.contains('quiet')).toBe(true);
  expect(el.textContent).toContain('Calm Otter wants to run Bash');
  expect(el.textContent).toContain(words);
  expect(within(el).queryByRole('button')).toBeNull();
  expect(within(el).queryByRole('textbox')).toBeNull();
});

// Allow once on a card whose answer the server holds until `reply` is called; only the click and after run on the fake clock.
async function tapHeld(over: Record<string, unknown>) {
  let reply = (_: Response) => {};
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST' && url.includes('/need-cards/')) {
      return new Promise<Response>((resolve, reject) => {
        reply = resolve;
        init.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
      });
    }
    return url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', questions: [], messages: [stop('need-p', 'Calm Otter wants to run Bash', over)] })) : new Response('{}');
  });
  await shown();
  const allow = () => screen.getByRole('button', { name: 'Allow once' }) as HTMLButtonElement;
  vi.useFakeTimers();
  fireEvent.click(allow());
  const wait = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
  await wait(0);
  return { allow, wait, reply: (r: Response) => reply(r) };
}

test("a crossed card's answer waits long enough to show the error that names its station", async () => {
  ships.value = farOtter();
  try {
    const held = await tapHeld({ station: FAR });
    await held.wait(3 * 60_000);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(held.allow().disabled).toBe(true);
    held.reply(new Response(JSON.stringify({ error: 'Studio did not answer in time' }), { status: 502 }));
    await held.wait(0);
    expect(screen.getByRole('alert').textContent).toContain('Studio did not answer in time');
  } finally {
    vi.useRealTimers();
  }
});

test("a local card's answer still gives up after 30 seconds", async () => {
  try {
    const held = await tapHeld({});
    await held.wait(29_000);
    expect(screen.queryByRole('alert')).toBeNull();
    await held.wait(1_000);
    expect(screen.queryByRole('alert')).not.toBeNull();
    expect(held.allow().disabled).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

const HARBOR = 'e5'.repeat(16);
const both = { [STUDIO]: 'Studio', [HARBOR]: 'Harbor Mac' };
const pills = (el: Element) => Array.from(el.querySelectorAll('.station-pill'), (p) => p.textContent);
const farStop = { item: 'p-1', item_kind: 'permission', tool: 'Bash', answerable: true } as const;
const elsewhere = (state: NeedCard['state'], station?: string) => {
  ships.value = [live(), live({ station: STUDIO })];
  serve(() => [entry('need-1', 'Calm Otter asks to run a tool', { ...farStop, state, station })]);
};

test.each(['open', 'moved_on'] as const)("a %s card names its ship's station, this one for a ship here", async (state) => {
  await pair(both);
  elsewhere(state, STUDIO);
  expect(pills(await shown())).toEqual(['Studio']);
  cleanup();
  elsewhere(state);
  expect(pills(await shown())).toEqual(['MacBook Pro']);
});

test.each(['open', 'moved_on'] as const)('a %s card names no station until one is paired', async (state) => {
  await pair({});
  elsewhere(state);
  expect(pills(await shown())).toEqual([]);
});

test('a card of a ship on an offline station says so', async () => {
  await pair(both);
  offline.value = { [STUDIO]: {} };
  elsewhere('open', STUDIO);
  expect(pills(await shown())).toEqual(['Studiooffline']);
});

test("a card for the fleet's own item names no station", async () => {
  await pair(both);
  serve(() => [{ id: 'need-1', kind: 'need_card', text: 'Run this routine?', at: '2026-01-02T03:04:05Z', card: { item: 'r-1', item_kind: 'routine_proposal', action: 'run', reason: 'due', state: 'open' } }]);
  expect(pills(await shown())).toEqual([]);
});

// The opened fleet is Studio's, and the ship runs on `station`.
const opened = (station: string, c: Partial<NeedCard>) => {
  fleets.value = [{ ...alpha, station: STUDIO }];
  loc.value = { path: '/app/chat', search: `?fleet=${STUDIO}:alpha` };
  ships.value = [live({ station })];
  serve(() => [entry('need-1', 'Calm Otter needs an answer', { ...c, station })]);
};
const controls = () => ['Allow once', 'Deny', 'Send answers'].filter((name) => screen.queryByRole('button', { name }));

test.each([
  ['permission', farStop as Partial<NeedCard>],
  ['question', {} as Partial<NeedCard>],
])("a third station's %s card says where to answer and offers no answer", async (_, c) => {
  await pair(both);
  opened(HARBOR, c);
  const el = await shown();
  expect(el.textContent).toContain('Answer this on Harbor Mac or Studio');
  expect(controls()).toEqual([]);
  expect(screen.queryByRole('radio')).toBeNull();
  expect(screen.getByRole('link', { name: 'Open ship Calm Otter' }).getAttribute('href')).toContain(`/app/stations/${HARBOR}/ships/calm-otter`);
  expect(screen.getByRole('textbox', { name: 'Reply to AdmiralBot' })).not.toBeNull();
  expect(pills(el)).toEqual(['Harbor Mac']);
});

test("the ship's own station answers a card in another station's chat", async () => {
  await pair(both);
  opened(SELF, farStop);
  await shown();
  expect(controls()).toEqual(['Allow once', 'Deny']);
  expect(off('Allow once')).toBe(false);
});

test('the launching station answers a card for a ship elsewhere', async () => {
  await pair(both);
  elsewhere('open', STUDIO);
  await shown();
  expect(controls()).toEqual(['Allow once', 'Deny']);
  expect(off('Allow once')).toBe(false);
});

// The composer has a Send of its own, so a button is looked for in the card.
const inCard = (name: string) => within(document.querySelector<HTMLElement>('.chat-card')!).getByRole('button', { name });
const off = (name: string) => inCard(name).getAttribute('aria-disabled') === 'true';
const replyOn = () => {
  fireEvent.input(screen.getByRole('textbox', { name: 'Reply to AdmiralBot' }), { target: { value: 'wait' } });
  return !off('Send reply') && !inCard('Send reply').hasAttribute('disabled');
};
const finding = { id: 'c1', source: 'alice', quote: 'Rename this.', verdict: 'agree', reason: 'Clearer.', proposal: { kind: 'diff', content: '-a\n+b' }, evidence: [] };

test.each([
  ['permission', farStop as Partial<NeedCard>, ['Allow once', 'Deny']],
  ['review', { item_kind: 'review', pr_url: 'https://github.com/o/r/pull/1' } as Partial<NeedCard>, ['Submit', 'Discard']],
  ['findings', { item_kind: 'findings', cards: [finding] } as Partial<NeedCard>, ['Send']],
])("a %s card's answers are off while its ship's station is offline", async (_, c, names) => {
  await pair(both);
  offline.value = { [STUDIO]: {} };
  ships.value = [live({ station: STUDIO })];
  serve(() => [entry('need-1', 'Calm Otter needs an answer', { ...c, station: STUDIO })]);
  await shown();
  if (names.includes('Send')) fireEvent.click(inCard('Approve'));
  expect(names.map(off)).toEqual(names.map(() => true));
  fireEvent.click(inCard(names[0]));
  expect(screen.getByRole('tooltip').textContent).toBe('Studio is offline');
  expect(replyOn()).toBe(true);
});

test("a question card keeps its typed answer and can send once the ship's station is back", async () => {
  await pair(both);
  ships.value = [live({ station: STUDIO })];
  serve(() => [entry('need-1', 'Which port?', { station: STUDIO })]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Other/ }));
  fireEvent.input(screen.getByRole('textbox', { name: 'Your answer to question 1' }), { target: { value: '9090' } });
  await act(async () => void (offline.value = { [STUDIO]: {} }));
  expect(off('Send answers')).toBe(true);
  await act(async () => void (offline.value = {}));
  expect(off('Send answers')).toBe(false);
  expect(inCard('Send answers').hasAttribute('disabled')).toBe(false);
  expect((screen.getByRole('textbox', { name: 'Your answer to question 1' }) as HTMLInputElement).value).toBe('9090');
});
