// The chat of another station's fleet: what only that station can do is disabled, and a local fleet's is as before.
import { fireEvent, render, screen } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Surface } from './surfaces';
import { AWAY, boot, FakeSocket, fleet, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';
import { ship } from './testStations';

afterEach(stopAll);

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const chatOff = { on: false, off_reason: 'Chat is turned off.', harnesses: [], harness_options: [], models: [], efforts: [] };
const isDisabled = (el: HTMLElement) => el.hasAttribute('disabled') || el.getAttribute('aria-disabled') === 'true';
const control = (label: string) => screen.getByText(label).closest('a, button') as HTMLElement;
const heading = (name: string) => screen.findByRole('heading', { name: new RegExp(`AdmiralBot · ${name} fleet`) });
const reason = () => vi.waitFor(() => expect(screen.getByText(/Only on Studio itself/)).toBeTruthy());

async function show(url: string, { phone = false, setup = (_: ReturnType<typeof stubServer>) => {} } = {}) {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: phone && q === '(max-width: 640px)', addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  setup(server);
  const page = await boot(url);
  const { ChatPanel } = await import('./ChatPanel');
  render(<ChatPanel surface={surface} title phone={phone} />);
  return { server, ...page };
}
const remote = `/app/chat?fleet=${AWAY}`;

test.each([
  ['its config cannot be read', (server: ReturnType<typeof stubServer>) => delete server.configs[STUDIO]],
  ['its chat is off', (server: ReturnType<typeof stubServer>) => (server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { chat: chatOff })])],
])('disables AdmiralBot settings on a remote fleet when %s', async (_, setup) => {
  const page = await show(remote, { setup });
  await heading('Far harbor');
  await vi.waitFor(() => expect(isDisabled(control('AdmiralBot settings'))).toBe(true));
  fireEvent.click(control('AdmiralBot settings'));
  await reason();
  expect(page.router.loc.value.path).toBe('/app/chat');
  for (const line of document.querySelectorAll('.chat-off p')) expect(line.textContent?.trim()).not.toBe('');
});

test("disables Open terminal on a remote fleet's chat", async () => {
  const page = await show(remote);
  await heading('Far harbor');
  const open = await screen.findByRole('button', { name: 'Open terminal' });
  expect(isDisabled(open)).toBe(true);
  fireEvent.click(open);
  await reason();
  expect(page.router.loc.value.path).toBe('/app/chat');
  expect(FakeSocket.bridges()).toHaveLength(0);
});

test('disables the Open terminal menu item on a phone', async () => {
  const page = await show(remote, { phone: true });
  await heading('Far harbor');
  await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
  fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
  const item = await screen.findByRole('menuitem', { name: 'Open terminal' });
  expect(isDisabled(item)).toBe(true);
  fireEvent.click(item);
  await reason();
  expect(page.router.loc.value.path).toBe('/app/chat');
  expect(FakeSocket.bridges()).toHaveLength(0);
});

test("shows the conversation, not the terminal, at a remote fleet's terminal address", async () => {
  const page = await show(`/app/chat/${encodeURIComponent(AWAY)}/terminal?fleet=${AWAY}`);
  await heading('Far harbor');
  await vi.waitFor(() => expect(page.router.loc.value.path).toBe('/app/chat'));
  expect(await screen.findByRole('textbox', { name: 'Message AdmiralBot' })).toBeTruthy();
  expect(FakeSocket.bridges()).toHaveLength(0);
});

test('asks nothing of any fleet and offers no message box until the station list answers', async () => {
  let answer = () => {};
  const page = await show(remote, { setup: (server) => (answer = server.hold('/api/v1/stations')) });
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  await act(async () => {});
  expect(screen.queryByRole('textbox', { name: 'Message AdmiralBot' })).toBeNull();
  expect(page.server.sent.filter((r) => r.includes('/chat/'))).toEqual([]);
  answer();
  await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
  expect(page.server.sent.filter((r) => r.includes('/chat/alpha'))).toEqual([]);
});

const at = '2026-01-02T03:04:05Z';
const session = (...messages: unknown[]) => ({ fleet: 'zulu', running: true, state: 'idle', questions: [], messages });
const aged = { id: 'm1', kind: 'commitment', text: 'ferry the quartz', at, card: { commitment: 'c1', outcome: 'aged' } };

test.each([
  ['online', true],
  ['offline', false],
])("shows Review in Preferences off on an aged commitment of another station's chat that is %s", async (_, online) => {
  const page = await show(remote, {
    setup: (server) => {
      server.stations = [studio({ online })];
      server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(aged);
    },
  });
  const review = await screen.findByText('Review in Preferences');
  const el = review.closest('a, button') as HTMLElement;
  expect(isDisabled(el)).toBe(true);
  fireEvent.click(el);
  await reason();
  expect(page.router.loc.value.path).toBe('/app/chat');
});

test("links the ship on a remote chat's launch line and ship card with its station", async () => {
  const messages = [
    { id: 'm1', kind: 'launch_line', text: '', at, card: { kind: 'scout', ship: 's1', name: 'Faraway', first_launched: at, text: 'look' } },
    { id: 'm2', kind: 'ship_card', text: '', at, card: { skill_kind: 'scout', ship: 's1', name: 'Faraway', first_launched: at, result: 'done', prs: [] } },
  ];
  const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(...messages)) });
  await screen.findByText('Sent a scout');
  page.link.ships.value = [ship(STUDIO, 's1', 'Faraway', { first_launched: at })];
  const there = page.address.shipPath({ station: STUDIO, session: 's1' });
  await vi.waitFor(() => expect([...document.querySelectorAll('a')].filter((a) => a.getAttribute('href')?.split('?')[0] === there)).toHaveLength(2));
});

describe('a local fleet', () => {
  test('goes to its AdmiralBot settings', async () => {
    const page = await show('/app/chat?fleet=zulu', {
      setup: (server) => (server.local = [fleet('zulu', 'Westwind', { chat: chatOff })]),
    });
    await heading('Westwind');
    expect(isDisabled(control('AdmiralBot settings'))).toBe(false);
    fireEvent.click(control('AdmiralBot settings'));
    expect(page.router.loc.value.path).toBe('/app/preferences/zulu/admiralbot');
  });

  test('opens its terminal', async () => {
    const page = await show('/app/chat?fleet=zulu');
    const open = await screen.findByRole('button', { name: 'Open terminal' });
    expect(isDisabled(open)).toBe(false);
    fireEvent.click(open);
    expect(page.router.loc.value.path).toBe('/app/chat/zulu/terminal');
  });
});
