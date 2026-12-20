// The Inbox shows another station's items and ships, and what is done to them goes to their station.
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import type { InboxItem } from './inbox';
import { InboxPanel } from './InboxPanel';
import { go, loc } from './router';
import { loadStation, thisStation } from './shipAddress';
import { chats, inboxItems, inboxLoaded,ships, shipsLoaded, watchShips } from './shipsLink';
import { loadStations } from './stations';
import { surfaceById } from './surfaces';
import { SELF, ship, STUDIO, stubStations } from './testStations';

// Answers a conversation_open as the server does, so a Peek reads the page and a message can send.
class Socket {
  readyState = 1;
  onmessage?: (e: { data: string }) => void;
  send(data: string) {
    const { type, ship, station } = JSON.parse(data);
    if (type === 'conversation_open') queueMicrotask(() => this.onmessage?.({ data: JSON.stringify({ type: 'conversation_opened', ship, station }) }));
  }
  close() {}
}
let unwatch = () => {};

afterEach(() => {
  cleanup();
  unwatch();
  go('/app/inbox', '');
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  inboxItems.value = [];
  inboxLoaded.value = false;
  chats.value = {};
  vi.unstubAllGlobals();
});

const relayed = `/api/v1/stations/${STUDIO}`;

async function open(path: string, list: Ship[], items: InboxItem[] = [], routes: Record<string, unknown> = {}) {
  const server = stubStations(undefined, routes);
  vi.stubGlobal('WebSocket', Socket);
  unwatch = watchShips();
  await loadStation();
  await loadStations();
  ships.value = list;
  shipsLoaded.value = true;
  inboxItems.value = items;
  inboxLoaded.value = true;
  go(path, '');
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  return server;
}

const question = (session: string, id: string, name = 'Faraway'): InboxItem => ({
  version: 1,
  station: STUDIO,
  session,
  id,
  kind: 'question',
  created: '2026-11-01T10:00:00Z',
  title: 'Which port?',
  name,
  question: { questions: [{ id: 'p', text: 'Which port?', options: [{ label: '80' }, { label: '8080' }] }] },
});

const stop = (station: string, session: string, name: string) => ship(station, session, name, { status: 'needs_you', reason: 'stop', stop_since: '2026-11-01T10:00:00Z' });

const send = async (text: string) => {
  const box = await screen.findByRole('textbox', { name: 'Message' });
  fireEvent.input(box, { target: { value: text } });
  fireEvent.keyDown(box, { key: 'Enter' });
};

test('answering another station’s question posts to that station’s item', async () => {
  const path = `${relayed}/inbox/s-answer/q-answer/answer`;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-answer/item/q-answer`, [], [question('s-answer', 'q-answer')], { [path]: {} });
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(server.sent).toContain(`POST ${path}`));
});

test('removing another station’s item posts to that station, and its folded row keeps the station pill', async () => {
  const path = `${relayed}/inbox/s-remove/q-remove/remove`;
  const server = await open('/app/inbox', [], [question('s-remove', 'q-remove', 'Gull')], { [path]: {} });
  const row = screen.getByRole('link', { name: /Which port/ });
  expect(row.textContent).toContain('Studio');
  expect(row.getAttribute('href')).toBe(`/app/stations/${STUDIO}/inbox/s-remove/item/q-remove`);
  fireEvent.click(row);
  fireEvent.click(await screen.findByRole('button', { name: 'Remove from inbox' }));
  fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
  await waitFor(() => expect(server.sent).toContain(`POST ${path}`));
  // The shared queue may still hold another test's folded row.
  const folded = () => screen.queryAllByRole('status').map((s) => s.closest('li')?.textContent ?? '').find((t) => t.includes('Gull'));
  await waitFor(() => expect(folded()).toContain('Studio'));
});

test('an Admiral-made item relayed from another station is listed with its station and opens its own Peek', async () => {
  const item = { version: 1, station: STUDIO, session: '_admiral', id: 'rp-far', kind: 'routine_proposal', created: '2026-11-01T10:00:00Z', title: 'Far sweep wants to run' } as unknown as InboxItem;
  await open('/app/inbox', [], [item]);
  const row = screen.getByRole('link', { name: /Far sweep wants to run/ });
  expect(row.textContent).toContain('Studio');
  expect(row.getAttribute('href')).toBe(`/app/stations/${STUDIO}/inbox/_admiral/item/rp-far`);
});

test('another station’s stop is listed with its station, and a message from its Peek goes there', async () => {
  const path = `${relayed}/ships/s-stop/messages`;
  const server = await open('/app/inbox', [stop(STUDIO, 's-stop', 'Faraway')], [], { [path]: {} });
  const row = screen.getByRole('link', { name: /Faraway/ });
  expect(row.textContent).toContain('Studio');
  fireEvent.click(row);
  await send('carry on');
  await waitFor(() => expect(server.sent).toContain(`POST ${path}`));
  expect(server.sent).not.toContain('POST /api/v1/ships/s-stop/messages');
});

test('two ships of one session each have a row, and each Peek messages its own station', async () => {
  const local = '/api/v1/ships/s-pair/messages';
  const remote = `${relayed}/ships/s-pair/messages`;
  const server = await open('/app/inbox', [stop(SELF, 's-pair', 'Nearby'), stop(STUDIO, 's-pair', 'Faraway')], [], { [local]: {}, [remote]: {} });
  const posts = () => server.sent.filter((s) => s.startsWith('POST') && s.endsWith('/messages'));
  expect(screen.getByRole('link', { name: /Nearby/ }).getAttribute('href')).toBe('/app/inbox/s-pair');
  expect(screen.getByRole('link', { name: /Faraway/ }).getAttribute('href')).toBe(`/app/stations/${STUDIO}/inbox/s-pair`);
  fireEvent.click(screen.getByRole('link', { name: /Nearby/ }));
  await send('near');
  await waitFor(() => expect(posts()).toEqual([`POST ${local}`]));
  go(`/app/stations/${STUDIO}/inbox/s-pair`, '');
  await screen.findByRole('heading', { name: /Faraway/ });
  await send('far');
  await waitFor(() => expect(posts()).toEqual([`POST ${local}`, `POST ${remote}`]));
});

test('leaving another station’s stop marks it seen on that station', async () => {
  const path = `${relayed}/ships/s-seen/seen`;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-seen`, [stop(STUDIO, 's-seen', 'Faraway')], [], { [path]: {} });
  await screen.findByRole('region', { name: 'Peek' });
  go('/app/inbox', '');
  await waitFor(() => expect(server.sent).toContain(`POST ${path}`));
});

test.each([
  ['another station’s', STUDIO, `${relayed}/inbox/s-mute/q-mute`, `${relayed}/fleets/zulu/routines/r-away/mute`, 'r-away'],
  ['this station’s', SELF, '/api/v1/inbox/s-mute/q-mute', '/api/v1/fleets/zulu/routines/r-here/mute', 'r-here'],
])('Mute rule on %s event proposal mutes the routine on that station', async (_, station, item, mute, routine) => {
  const proposal: InboxItem = { version: 1, station, session: 's-mute', id: 'q-mute', kind: 'event_proposal', created: '2026-11-01T10:00:00Z', title: 'Event waits', fleet: 'zulu', event_proposal: { fleet: 'zulu', routine } };
  const detail = { summary: 'A build broke', title: 'Build', sender: 'ci', link: '', metadata: false, mute_by: ['sender'] };
  const path = station === SELF ? '/app/inbox/s-mute/item/q-mute' : `/app/stations/${station}/inbox/s-mute/item/q-mute`;
  const server = await open(path, [], [proposal], { [`${item}/event`]: detail, [mute]: {} });
  fireEvent.click(await screen.findByRole('button', { name: 'Mute rule' }));
  fireEvent.click(screen.getByRole('button', { name: 'Mute this sender (ci)' }));
  await waitFor(() => expect(server.sent.filter((s) => s.endsWith('/mute'))).toEqual([`POST ${mute}`]));
});

test('another station’s expired chat question is not called answered because this station’s chat answered one', async () => {
  const asked: InboxItem = { ...question('_chat-zulu', 'q-chat', 'AdmiralBot'), fleet: 'zulu' };
  chats.value = { zulu: { questions: [{ id: 'q-chat', answer: { text: 'yes' } }] } } as unknown as typeof chats.value;
  await open(`/app/stations/${STUDIO}/inbox/_chat-zulu/item/q-chat`, [], [asked]);
  await screen.findByRole('radio', { name: '8080' });
  inboxItems.value = [];
  expect((await screen.findByRole('alert')).textContent).toBe('This question expired or was dismissed.');
});

test('another station’s ship opens under its own fleet, not this station’s of the same key', async () => {
  await open(`/app/stations/${STUDIO}/inbox/s-fleet`, [stop(STUDIO, 's-fleet', 'Faraway')]);
  const away = `?fleet=${STUDIO}%3Azulu`;
  expect((await screen.findByRole('link', { name: 'Open bridge' })).getAttribute('href')).toBe(`/app/stations/${STUDIO}/ships/s-fleet${away}`);
  fireEvent.keyDown(document.body, { key: 'Enter' });
  await waitFor(() => expect(loc.value.path).toBe(`/app/stations/${STUDIO}/ships/s-fleet`));
  expect(loc.value.search).toBe(away);
});

test('Enter on another station’s stop opens that station’s ship', async () => {
  await open(`/app/stations/${STUDIO}/inbox/s-enter`, [stop(STUDIO, 's-enter', 'Faraway'), ship(SELF, 's-enter', 'Nearby')]);
  await screen.findByRole('region', { name: 'Peek' });
  fireEvent.keyDown(document.body, { key: 'Enter' });
  await waitFor(() => expect(loc.value.path).toBe(`/app/stations/${STUDIO}/ships/s-enter`));
});

const REASON = 'Studio needs an update for this';
const stale = { [STUDIO]: { name: 'Studio', missing: ['fleet-relay'] } };

async function openStale(path: string, list: Ship[], items: InboxItem[] = []) {
  const server = stubStations(stale);
  vi.stubGlobal('WebSocket', Socket);
  unwatch = watchShips();
  await loadStation();
  await loadStations();
  ships.value = list;
  shipsLoaded.value = true;
  inboxItems.value = items;
  inboxLoaded.value = true;
  go(path, '');
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  return server;
}

test('an item of a station without the fleet relay keeps its actions, off, and a tap says why', async () => {
  const server = await openStale(`/app/stations/${STUDIO}/inbox/s-stale/item/q-stale`, [], [question('s-stale', 'q-stale')]);
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  const sendAnswers = screen.getByRole('button', { name: 'Send answers' });
  expect(sendAnswers.getAttribute('aria-disabled')).toBe('true');
  expect(screen.getByRole('button', { name: 'Remove from inbox' }).getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(sendAnswers);
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(server.sent.filter((s) => s.startsWith('POST'))).toEqual([]);
});

test('a stop of a station without the fleet relay keeps its message box, off, with the reason shown', async () => {
  const server = await openStale('/app/inbox', [stop(STUDIO, 's-stale-stop', 'Faraway')]);
  fireEvent.click(screen.getByRole('link', { name: /Faraway/ }));
  const box = (await screen.findByRole('textbox', { name: 'Message' })) as HTMLTextAreaElement;
  expect(box.disabled || box.getAttribute('aria-disabled') === 'true').toBe(true);
  expect(screen.getByRole('region', { name: 'Peek' }).textContent).toContain(REASON);
  fireEvent.keyDown(box, { key: 'Enter' });
  expect(server.sent.filter((s) => s.startsWith('POST'))).toEqual([]);
});

test('Dismiss on another station’s chat question posts remove to that station', async () => {
  const path = `${relayed}/inbox/_chat-zulu/q-dismiss/remove`;
  const asked: InboxItem = { ...question('_chat-zulu', 'q-dismiss', 'AdmiralBot'), fleet: 'zulu' };
  const server = await open(`/app/stations/${STUDIO}/inbox/_chat-zulu/item/q-dismiss`, [], [asked], { [path]: {} });
  fireEvent.click(await screen.findByRole('button', { name: 'Dismiss' }), { detail: 1 });
  await waitFor(() => expect(server.sent.filter((s) => s.endsWith('/remove'))).toEqual([`POST ${path}`]));
});
