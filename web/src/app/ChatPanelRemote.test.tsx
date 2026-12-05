// The chat of another station's fleet: what only that station can do is disabled, and a local fleet's is as before.
import { fireEvent, render, screen } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Surface } from './surfaces';
import { AWAY, boot, FakeSocket, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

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
