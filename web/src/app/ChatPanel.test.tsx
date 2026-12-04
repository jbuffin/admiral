import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import type { InboxItem } from './inbox';
import { ChatPanel } from './ChatPanel';
import { fleets } from './fleets';
import { loc } from './router';
import { thisStation } from './shipAddress';
import { chats, inboxItems, inboxLoaded, shipsLoaded } from './shipsLink';
import type { Surface } from './surfaces';

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const fleet = (key: string, name: string, chat: Partial<Fleet['chat']>) => ({ key, name, color: '#2a9d8f', docks: [], chat: { on: false, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [], ...chat } }) as unknown as Fleet;

beforeEach(() => {
  vi.stubGlobal('fetch', async (url: string) =>
    url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', messages: [], questions: [] })) : new Response('{}'),
  );
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
});
const start = { loc: loc.value, fleets: fleets.value, items: inboxItems.value, ships: shipsLoaded.value, inbox: inboxLoaded.value };

afterEach(() => {
  vi.unstubAllGlobals();
  loc.value = start.loc;
  fleets.value = start.fleets;
  inboxItems.value = start.items;
  shipsLoaded.value = start.ships;
  inboxLoaded.value = start.inbox;
  chats.value = {};
  thisStation.value = '';
});

test("a fleet whose chat is off shows the server's reason and a way to its settings, and has no Open terminal", () => {
  fleets.value = [fleet('alpha', 'Homeport', { on: false, off_reason: 'This fleet has no Claude Code dock, so AdmiralBot has nowhere to run.' })];
  render(<ChatPanel surface={surface} title phone />);
  const main = screen.getByRole('main');
  expect(main.textContent).toContain('no Claude Code dock');
  expect(screen.getByRole('heading', { name: 'AdmiralBot · Homeport fleet' })).toBeTruthy();
  expect(screen.getByRole('link', { name: 'AdmiralBot settings' }).getAttribute('href')).toBe('/app/preferences/alpha/admiralbot?fleet=alpha');
  expect(screen.queryByRole('button', { name: 'Open terminal' })).toBeNull();
});

test('a fleet whose chat is on offers the conversation box and Open terminal', async () => {
  fleets.value = [fleet('alpha', 'Homeport', { on: true })];
  render(<ChatPanel surface={surface} title phone />);
  fireEvent.click(await screen.findByRole('button', { name: 'More actions' }));
  expect(await screen.findByRole('menuitem', { name: 'Open terminal' })).toBeTruthy();
  expect(screen.getByRole('textbox', { name: 'Message AdmiralBot' })).toBeTruthy();
});

test("AdmiralBot's own waiting question sits in the rail beside the chat and links to its item in the chat's Peek", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  fleets.value = [fleet('alpha', 'Homeport', { on: true })];
  inboxItems.value = [{ id: 'q1', session: '_chat-alpha', name: 'AdmiralBot', kind: 'question', title: 'Which panel?', version: 1, created: new Date().toISOString(), question: { questions: [{ id: '1', text: 'Which panel?', options: [{ label: 'Freeform' }, { label: 'Work queue' }] }] } } as unknown as InboxItem];
  shipsLoaded.value = true;
  render(<ChatPanel surface={surface} title phone={false} />);
  const rail = (await screen.findAllByRole('listitem')).find((li) => li.textContent?.includes('Which panel?'))!;
  expect(rail.textContent).toContain('AdmiralBot');
  expect(rail.querySelector('a')?.getAttribute('href')).toMatch(/^\/app\/chat\/alpha\/item\/_chat-alpha\/q1(\?|$)/);
});

test("opening that question's path shows it in Peek beside the chat, with its choices, while the chat stays", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  fleets.value = [fleet('alpha', 'Homeport', { on: true })];
  inboxItems.value = [{ id: 'q1', session: '_chat-alpha', name: 'AdmiralBot', kind: 'question', title: 'Which panel?', version: 1, created: new Date().toISOString(), question: { questions: [{ id: '1', text: 'Which panel?', options: [{ label: 'Freeform' }, { label: 'Work queue' }] }] } } as unknown as InboxItem];
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  loc.value = { path: '/app/chat/alpha/item/_chat-alpha/q1', search: '?fleet=alpha' };
  render(<ChatPanel surface={surface} title phone={false} />);
  expect(await screen.findByRole('radio', { name: 'Work queue' })).toBeTruthy();
  expect(screen.getByRole('heading', { name: 'AdmiralBot · Homeport fleet' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Send answers' })).toBeTruthy();
});

const showing = async (error: string, needsTerminal = false) => {
  vi.stubGlobal('fetch', async (url: string) =>
    url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', messages: [], questions: [], error, needsTerminal })) : new Response('{}'),
  );
  fleets.value = [fleet('alpha', 'Homeport', { on: true })];
  const { container } = render(<ChatPanel surface={surface} title phone />);
  await screen.findByText(error, { exact: false });
  return container.querySelector('.msg-note') as HTMLElement;
};

test('a chat the server says needs the terminal offers Open terminal beside its message', async () => {
  const note = await showing('Codex is asking you to trust Admiral\'s hooks: open the terminal and trust them', true);
  expect(within(note).getByRole('button', { name: 'Open terminal' })).toBeTruthy();
});

test('a chat error the server does not flag has no Open terminal beside it', async () => {
  const note = await showing("Admiral can't read this chat's transcript");
  expect(within(note).queryByRole('button', { name: 'Open terminal' })).toBeNull();
});

test("a paste with nothing editable focused fills AdmiralBot's message box", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  fleets.value = [fleet('alpha', 'Homeport', { on: true })];
  render(<ChatPanel surface={surface} title phone />);
  const box = (await screen.findByRole('textbox', { name: 'Message AdmiralBot' })) as HTMLTextAreaElement;
  const paste = (on: Element, text: string) => fireEvent.paste(on, { clipboardData: { getData: (t: string) => (t === 'text/plain' ? text : ''), files: [], types: ['text/plain'] } });

  expect(paste(document.body, 'ask about the ferry')).toBe(false);
  expect(box.value).toBe('ask about the ferry');
});

const head = () => document.querySelector('.chat-head') as HTMLElement;
const menuTrigger = () => within(head()).getByRole('button', { name: 'More actions' });
const menuItems = () => within(screen.getByRole('menu', { name: 'More actions' })).getAllByRole('menuitem').map((i) => i.textContent?.trim());

// Each test gets its own fleet: New chat's busy state is keyed by fleet and outlasts the request.
let nth = 0;
const chatOn = async (running: boolean, phone = true) => {
  const key = `menu${++nth}`;
  const posts: string[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') posts.push(url);
    return url.endsWith('/session') ? new Response(JSON.stringify({ fleet: key, running, state: 'idle', messages: [], questions: [] })) : new Response('{}');
  });
  fleets.value = [fleet(key, 'Homeport', { on: true })];
  loc.value = { path: '/app/chat', search: `?fleet=${key}` };
  render(<ChatPanel surface={surface} title phone={phone} />);
  await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
  return { key, posts };
};

test("on the phone AdmiralBot's head has one More actions menu holding Open terminal and New chat, with no buttons of its own", async () => {
  await chatOn(true);
  expect(within(head()).queryByRole('button', { name: 'Open terminal' })).toBeNull();
  expect(within(head()).queryByRole('button', { name: 'New chat' })).toBeNull();
  expect(menuTrigger().getAttribute('aria-haspopup')).toBe('menu');
  fireEvent.click(menuTrigger());
  expect(menuItems()).toEqual(['Open terminal', 'New chat']);
});

test('on the phone a chat that is not running offers only New chat in the menu', async () => {
  await chatOn(false);
  fireEvent.click(menuTrigger());
  expect(menuItems()).toEqual(['New chat']);
});

test('choosing Open terminal in the menu opens the fleet\'s terminal and closes the menu', async () => {
  const { key } = await chatOn(true);
  fireEvent.click(menuTrigger());
  fireEvent.click(screen.getByRole('menuitem', { name: 'Open terminal' }));
  expect(loc.value.path).toBe(`/app/chat/${key}/terminal`);
  expect(screen.queryByRole('menu')).toBeNull();
});

test('choosing New chat in the menu starts a new chat and closes the menu', async () => {
  const { key, posts } = await chatOn(true);
  fireEvent.click(menuTrigger());
  fireEvent.click(screen.getByRole('menuitem', { name: 'New chat' }));
  await waitFor(() => expect(posts.filter((p) => !p.endsWith('/start'))).toEqual([`/api/v1/chat/${key}/new`]));
  expect(screen.queryByRole('menu')).toBeNull();
});

test('off the phone the head keeps Open terminal and New chat as buttons with no menu', async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  await chatOn(true, false);
  expect(within(head()).getByRole('button', { name: 'Open terminal' })).toBeTruthy();
  expect(within(head()).getByRole('button', { name: 'New chat' })).toBeTruthy();
  expect(within(head()).queryByRole('button', { name: 'More actions' })).toBeNull();
});

test("a ref for another station's fleet reads its chat from that station", async () => {
  const station = 'fedcba9876543210fedcba9876543210';
  const seen: string[] = [];
  vi.stubGlobal('fetch', async (url: string) => {
    seen.push(url);
    return url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', messages: [], questions: [] })) : new Response('{}');
  });
  thisStation.value = '0123456789abcdef0123456789abcdef';
  const said = (text: string) => ({ fleet: 'alpha', running: true, state: 'idle', messages: [{ id: text, kind: 'message', role: 'user', text, at: '' }], questions: [] }) as unknown as (typeof chats.value)[string];
  chats.value = { alpha: said('said at home'), [`${station}:alpha`]: said('said far away') };
  fleets.value = [fleet('alpha', 'Homeport', { on: true }), { ...fleet('alpha', 'Far harbor', { on: true }), station }];
  loc.value = { path: '/app/chat', search: `?fleet=${encodeURIComponent(`${station}:alpha`)}` };
  render(<ChatPanel surface={surface} title phone />);
  expect(screen.getByRole('heading', { name: 'AdmiralBot · Far harbor fleet' })).toBeTruthy();
  await waitFor(() => expect(seen).toContain(`/api/v1/stations/${station}/chat/alpha/session`));
  expect(seen.filter((u) => u.startsWith('/api/v1/chat/'))).toEqual([]);
  expect(await screen.findByText('said far away')).toBeTruthy();
  expect(screen.queryByText('said at home')).toBeNull();
});
