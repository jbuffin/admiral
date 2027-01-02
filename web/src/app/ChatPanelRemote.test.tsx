// The chat of another station's fleet: AdmiralBot's terminal opens through that station, what only it can do is disabled, and a local fleet's is as before.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Surface } from './surfaces';
import { askedStudio, AWAY, boot, FakeSocket, fleet, GONE, OFFLINE_LINE, reachedStudio, settled, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';
import { SELF, ship } from './testStations';
import type { InboxItem } from './inbox';

// xterm needs a real canvas; the sockets are what these tests look at, and `typed` stands for the person's keys.
const term = vi.hoisted(() => ({ typed: (_: string) => {} }));
vi.mock('../terminal', () => ({
  createTerminal: async () => ({
    setStdin() {},
    fit: () => undefined,
    dispose() {},
    text: () => '',
    onData: (fn: (data: string) => void) => (term.typed = fn),
    size: () => ({ cols: 80, rows: 24 }),
    join() {},
    follow() {},
    write() {},
    focus() {},
  }),
}));

afterEach(stopAll);

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const chatOff = { on: false, off_reason: 'Chat is turned off.', harnesses: [], harness_options: [], models: [], efforts: [] };
const isDisabled = (el: HTMLElement) => el.hasAttribute('disabled') || el.getAttribute('aria-disabled') === 'true';
const control = (label: string) => screen.getByText(label).closest('a, button') as HTMLElement;
const heading = (name: string) => screen.findByRole('heading', { name: new RegExp(`AdmiralBot · ${name} fleet`) });
const reason = () => vi.waitFor(() => expect(screen.getByText(/Only on Studio itself/)).toBeTruthy());

async function show(url: string, { phone = false, offline = undefined as Record<string, { seen?: string; reason?: string }> | undefined, setup = (_: ReturnType<typeof stubServer>) => {} } = {}) {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: phone && q === '(max-width: 640px)', addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  setup(server);
  const page = await boot(url, { offline });
  const { ChatPanel } = await import('./ChatPanel');
  render(<ChatPanel surface={surface} title phone={phone} />);
  return { server, ...page };
}
const remote = `/app/chat?fleet=${AWAY}`;

test("opens AdmiralBot settings on a remote fleet's own Preferences when its chat is off", async () => {
  const page = await show(remote, { setup: (server) => (server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { chat: chatOff })]) });
  await heading('Far harbor');
  await vi.waitFor(() => expect(isDisabled(control('AdmiralBot settings'))).toBe(false));
  fireEvent.click(control('AdmiralBot settings'));
  await vi.waitFor(() => expect(page.router.loc.value.path).toMatch(/^\/app\/preferences\//));
  expect(page.router.loc.value.path).toContain(STUDIO);
  expect(page.router.loc.value.path).toMatch(/admiralbot$/);
  expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
});

test('keeps AdmiralBot settings off on a remote fleet whose config cannot be read', async () => {
  const page = await show(remote, { setup: (server) => delete server.configs[STUDIO] });
  await heading('Far harbor');
  await vi.waitFor(() => expect(isDisabled(control('AdmiralBot settings'))).toBe(true));
  fireEvent.click(control('AdmiralBot settings'));
  await reason();
  expect(page.router.loc.value.path).toBe('/app/chat');
  for (const line of document.querySelectorAll('.chat-off p')) expect(line.textContent?.trim()).not.toBe('');
});

const FAR_BRIDGE = `/ws/v1/stations/${STUDIO}/chat/zulu/bridge`;
const farBridges = () => FakeSocket.bridges().filter((s) => new URL(s.url).pathname === FAR_BRIDGE);
const terminalPath = `/app/chat/${encodeURIComponent(AWAY)}/terminal`;

test("opens AdmiralBot's terminal on a remote fleet's chat through that station", async () => {
  const page = await show(remote);
  await heading('Far harbor');
  const open = await screen.findByRole('button', { name: 'Open terminal' });
  expect(isDisabled(open)).toBe(false);
  fireEvent.click(open);
  expect(page.router.loc.value.path).toBe(terminalPath);
  await vi.waitFor(() => expect(farBridges()).toHaveLength(1));
  expect(FakeSocket.bridges()).toHaveLength(1);
});

test("opens AdmiralBot's terminal from the Open terminal menu item on a phone", async () => {
  const page = await show(remote, { phone: true });
  await heading('Far harbor');
  await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
  fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
  const item = await screen.findByRole('menuitem', { name: 'Open terminal' });
  expect(isDisabled(item)).toBe(false);
  fireEvent.click(item);
  expect(page.router.loc.value.path).toBe(terminalPath);
  await vi.waitFor(() => expect(farBridges()).toHaveLength(1));
  expect(FakeSocket.bridges()).toHaveLength(1);
});

test("keeps a remote fleet's terminal address on the terminal, and types into that station's AdmiralBot", async () => {
  const page = await show(`${terminalPath}?fleet=${AWAY}`);
  await heading('Far harbor');
  await vi.waitFor(() => expect(farBridges()).toHaveLength(1));
  const bridge = farBridges()[0]!;
  act(() => {
    bridge.onopen?.();
    bridge.receive({ type: 'join', api: 1, size: { cols: 80, rows: 24 }, ship: { state: 'underway' } });
  });
  await vi.waitFor(() => expect(bridge.sent).toContainEqual({ type: 'join', api: 1, cols: 80, rows: 24 }));
  act(() => term.typed('hail'));
  await vi.waitFor(() => expect(bridge.sent).toContainEqual({ type: 'input', data: 'hail' }));
  expect(page.router.loc.value.path).toBe(terminalPath);
  expect(screen.queryByRole('textbox', { name: 'Message AdmiralBot' })).toBeNull();
});

test('Back to chat on a remote fleet\'s terminal returns to its conversation', async () => {
  const page = await show(`${terminalPath}?fleet=${AWAY}`);
  fireEvent.click(await screen.findByRole('button', { name: 'Back to chat' }));
  expect(page.router.loc.value.path).toBe('/app/chat');
  expect(await screen.findByRole('textbox', { name: 'Message AdmiralBot' })).toBeTruthy();
});

test('closes the terminal for the offline line when the station drops, and opens none while it is offline', async () => {
  const page = await show(`${terminalPath}?fleet=${AWAY}`);
  await vi.waitFor(() => expect(farBridges()).toHaveLength(1));
  const bridge = farBridges()[0]!;
  const closed = vi.fn();
  bridge.close = closed;
  await act(async () => {
    page.link.offline.value = GONE;
  });
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(closed).toHaveBeenCalled();
  expect(FakeSocket.bridges()).toHaveLength(1);
});

describe("a station that cannot carry AdmiralBot's terminal", () => {
  const lacking = (server: ReturnType<typeof stubServer>) => (server.stations = [studio({ missing: ['fleet-chat-bridge'] })]);

  test('disables Open terminal with the needs-update reason, and opens no socket', async () => {
    const page = await show(remote, { setup: lacking });
    await heading('Far harbor');
    const open = await screen.findByRole('button', { name: 'Open terminal' });
    await vi.waitFor(() => expect(isDisabled(open)).toBe(true));
    fireEvent.click(open);
    await vi.waitFor(() => expect(screen.getByText('Studio needs an update for this')).toBeTruthy());
    expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
    expect(page.router.loc.value.path).toBe('/app/chat');
    expect(FakeSocket.bridges()).toHaveLength(0);
  });

  test('disables the Open terminal menu item on a phone the same way', async () => {
    const page = await show(remote, { phone: true, setup: lacking });
    await heading('Far harbor');
    await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    const item = await screen.findByRole('menuitem', { name: 'Open terminal' });
    await vi.waitFor(() => expect(isDisabled(item)).toBe(true));
    fireEvent.click(item);
    await vi.waitFor(() => expect(screen.getByText('Studio needs an update for this')).toBeTruthy());
    expect(page.router.loc.value.path).toBe('/app/chat');
    expect(FakeSocket.bridges()).toHaveLength(0);
  });

  test("shows the conversation, not the terminal, at its terminal address", async () => {
    const page = await show(`${terminalPath}?fleet=${AWAY}`, { setup: lacking });
    await heading('Far harbor');
    await vi.waitFor(() => expect(page.router.loc.value.path).toBe('/app/chat'));
    expect(await screen.findByRole('textbox', { name: 'Message AdmiralBot' })).toBeTruthy();
    expect(FakeSocket.bridges()).toHaveLength(0);
  });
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

test("opens Review in Preferences on an aged commitment of another station's chat on that fleet's AdmiralBot page", async () => {
  const page = await show(remote, {
    setup: (server) => {
      server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(aged);
    },
  });
  const review = await screen.findByText('Review in Preferences');
  const el = review.closest('a, button') as HTMLElement;
  expect(isDisabled(el)).toBe(false);
  fireEvent.click(el);
  await vi.waitFor(() => expect(page.router.loc.value.path).toMatch(/^\/app\/preferences\//));
  expect(page.router.loc.value.path).toContain(STUDIO);
  expect(page.router.loc.value.path).toMatch(/admiralbot$/);
});

test("Stop on a launch card in another station's chat stops that station's ship", async () => {
  const card = { routine: 'r1', routine_name: 'Review watch', tier: 'T1', sender: 'alice', dedupe_key: 'k', mute_by: [], link: '', ship: 'calm-otter', level: 'A4' };
  const page = await show(remote, {
    setup: (server) => {
      server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session({ id: 'trig-1', kind: 'launch_card', text: 'Alice asks for a review.', at, card });
    },
  });
  await screen.findByText('Alice asks for a review.');
  act(() => {
    page.link.ships.value = [ship(SELF, 'calm-otter', 'Nearby'), ship(STUDIO, 'calm-otter', 'Faraway')];
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));
  await vi.waitFor(() => expect(page.server.sent.filter((r) => r.startsWith('POST ') && r.endsWith('/stop'))).toEqual([`POST /api/v1/stations/${STUDIO}/ships/calm-otter/stop`]));
});

const posted = (server: ReturnType<typeof stubServer>) => server.sent.filter((r) => r.startsWith('POST ') && r.includes('/chat/') && !r.endsWith('/start'));

test("sends a message on a remote fleet's chat to that station", async () => {
  const page = await show(remote);
  const box = await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
  fireEvent.input(box, { target: { value: 'hail' } });
  fireEvent.click(screen.getByRole('button', { name: 'Send' }));
  await vi.waitFor(() => expect(posted(page.server)).toEqual([`POST /api/v1/stations/${STUDIO}/chat/zulu/messages`]));
});

test("answers an allow-rules card on a remote fleet's chat at that station", async () => {
  const cards = [{ id: 'c1', harness: 'claude', tool: 'Bash', rule: 'make check', count: 1 }];
  const need = { id: 'n1', kind: 'need_card', text: 'Allow these?', at, card: { item: 'i1', item_kind: 'allow_rules', cards, state: 'open' } };
  const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(need)) });
  fireEvent.click(await screen.findByRole('button', { name: 'Add' }));
  fireEvent.click(within(document.querySelector('.chat-card') as HTMLElement).getByRole('button', { name: 'Send' }));
  await vi.waitFor(() => expect(posted(page.server)).toEqual([`POST /api/v1/stations/${STUDIO}/chat/zulu/need-cards/n1/answer`]));
});

const stopCard = { id: 's1', kind: 'need_card', text: 'Saltpaw finished its turn', at, card: { ship: 'saltpaw', item: 't1', item_kind: 'stop', answerable: true, state: 'open' } };
const sameSession = (extra: Record<string, unknown> = {}) => [ship(SELF, 'saltpaw', 'Nearby', { tail: 'a local ship line' }), ship(STUDIO, 'saltpaw', 'Faraway', { tail: 'the far ship line', ...extra })];

test("a stop card on another station's fleet chat shows that station's ship's tail, never a same-session local ship's", async () => {
  const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(stopCard)) });
  page.link.ships.value = sameSession();
  await vi.waitFor(() => expect(screen.getByRole('main').textContent).toContain('the far ship line'));
  expect(screen.getByRole('main').textContent).not.toContain('a local ship line');
});

test("a stop card on another station's fleet chat opens that station's ship", async () => {
  const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(stopCard)) });
  page.link.ships.value = sameSession();
  const open = await screen.findByRole('link', { name: 'Open ship Faraway' });
  expect(open.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/ships/saltpaw(\\?|$)`));
  fireEvent.click(open);
  expect(page.router.loc.value.path).toBe(`/app/stations/${STUDIO}/ships/saltpaw`);
});

test("a closed card on another station's fleet chat names that station's ship, not a same-session local one", async () => {
  const closed = { ...stopCard, card: { ...stopCard.card, state: 'answered', answered_in: 'chat' } };
  const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(closed)) });
  page.link.ships.value = sameSession();
  const open = await screen.findByRole('link', { name: 'Open ship Faraway' });
  expect(open.textContent).toBe('Faraway');
  expect(open.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/ships/saltpaw(\\?|$)`));
  await vi.waitFor(() => expect(screen.getByRole('main').textContent).toContain('finished its turn'));
  expect(screen.getByRole('main').textContent).toContain('Answered in the chat');
  expect(screen.queryByText(/Nearby/)).toBeNull();
});

describe("a review card on another station's fleet chat", () => {
  const reviewCard = { id: 'rv1', kind: 'need_card', text: 'Review the change', at, card: { ship: 'saltpaw', item: 'r1', item_kind: 'review', pr_url: 'https://github.com/acme/api/pull/7', state: 'open' } };
  const item = (station: string) => ({ station, id: 'r1', session: 'saltpaw', name: 'Saltpaw', kind: 'review', title: 'Review', version: 1, created: at, review: { pr_url: 'https://github.com/acme/api/pull/7', summary: 'Tidy change, one nit.' } }) as unknown as InboxItem;
  const open = (items: InboxItem[], entry: typeof reviewCard & { card: { station?: string } } = reviewCard) => async () => {
    const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(entry)) });
    page.link.inboxItems.value = items;
    await screen.findByText('Review the change');
  };

  test("shows that station's review summary", async () => {
    await open([item(STUDIO)])();
    await vi.waitFor(() => expect(screen.getByText(/Tidy change, one nit\./)).toBeTruthy());
    expect(screen.queryByText('Details are in the Inbox')).toBeNull();
  });

  test("says the details are in the Inbox when only this station has an item of that session and id", async () => {
    await open([item(SELF)])();
    expect(await screen.findByText('Details are in the Inbox')).toBeTruthy();
    expect(screen.queryByText(/Tidy change, one nit\./)).toBeNull();
  });

  test("shows the review summary from the station the card says its ship runs on", async () => {
    await open([item(SELF)], { ...reviewCard, card: { ...reviewCard.card, station: SELF } })();
    await vi.waitFor(() => expect(screen.getByText(/Tidy change, one nit\./)).toBeTruthy());
  });
});

describe("an AdmiralBot message on another station's fleet chat", () => {
  const told = { id: 'a1', kind: 'message', role: 'assistant', text: 'Saltpaw is on it.', at: '2026-01-02T03:04:06Z' };
  const bot = (station: string | undefined, session: string, extra: Record<string, unknown> = {}) => ship(station, session, 'Saltpaw', { via: 'admiralbot', fleet: 'zulu', launched: '2026-01-02T03:00:00Z', ...extra });

  test("links that station's ship of that name to its ship view, and not a same-named local ship", async () => {
    const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(told)) });
    page.link.ships.value = [bot(SELF, 'near-1'), bot(STUDIO, 'far-1')];
    const link = await screen.findByRole('link', { name: 'Saltpaw' });
    expect(link.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/ships/far-1(\\?|$)`));
    expect(document.querySelectorAll('a[href*="near-1"]')).toHaveLength(0);
  });

  test("does not link a local ship when only this station has a ship of that name", async () => {
    const page = await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(told)) });
    page.link.ships.value = [bot(SELF, 'near-1')];
    await screen.findByText(/is on it/);
    expect(screen.queryByRole('link', { name: 'Saltpaw' })).toBeNull();
  });

  test("does not link another station's ship of that name on this station's fleet chat of the same key", async () => {
    const page = await show('/app/chat?fleet=zulu', { setup: (server) => (server.answers['/api/v1/chat/zulu/session'] = session(told)) });
    page.link.ships.value = [bot(STUDIO, 'far-1')];
    await screen.findByText(/is on it/);
    expect(screen.queryByRole('link', { name: 'Saltpaw' })).toBeNull();
  });
});

test("a Following card on a remote fleet's chat links the campaign in that fleet", async () => {
  const following = { id: 'f1', kind: 'following_card', text: 'Following the campaign', at, card: { ship: 'saltpaw', campaign_id: 'c-7', title: 'Chart the reef' } };
  await show(remote, { setup: (server) => (server.answers[`/api/v1/stations/${STUDIO}/chat/zulu/session`] = session(following)) });
  const link = await screen.findByRole('link', { name: 'Open the campaign' });
  expect(link.getAttribute('href')).toBe(`/app/campaigns/c-7?fleet=${encodeURIComponent(AWAY)}`);
});

describe('a local fleet', () => {
  test('opens its terminal on the local bridge socket', async () => {
    await show('/app/chat/zulu/terminal?fleet=zulu');
    await vi.waitFor(() => expect(FakeSocket.bridges().map((s) => new URL(s.url).pathname)).toEqual(['/ws/v1/bridge/_chat-zulu']));
  });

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

describe('an offline station', () => {
  const composer = () => screen.queryByRole('textbox', { name: 'Message AdmiralBot' });

  test("reads that it is offline in the fleet's chat, and asks the station for nothing", async () => {
    const { server, ...page } = await show(remote, { offline: GONE });
    await settled(page);
    expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
    expect(composer()).toBeNull();
    expect(document.querySelector('.chat-off')).toBeNull();
    expect(reachedStudio(server)).toEqual([]);
    expect(askedStudio()).toEqual([]);
  });

  test('keeps the Inbox rail beside the line', async () => {
    const page = await show(remote, { offline: GONE });
    await settled(page);
    await screen.findByText(OFFLINE_LINE);
    expect(screen.getByText('Inbox · All fleets')).toBeTruthy();
    expect(screen.getAllByRole('main')).toHaveLength(1);
  });

  test('puts the line in place of a conversation that was open when the station dropped', async () => {
    const page = await show(remote);
    await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
    await act(async () => {
      page.link.offline.value = GONE;
    });
    expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
    expect(composer()).toBeNull();
  });

  test('loads the conversation again, with no reload, once the station returns', async () => {
    const { server, ...page } = await show(remote, { offline: GONE });
    await settled(page);
    await screen.findByText(OFFLINE_LINE);
    await act(async () => {
      page.link.offline.value = {};
    });
    await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
    expect(screen.queryByText(OFFLINE_LINE)).toBeNull();
    await vi.waitFor(() => expect(reachedStudio(server).some((r) => r.startsWith('POST ') && r.endsWith('/start'))).toBe(true));
  });

  test("leaves another station's chat alone", async () => {
    const page = await show(remote, { offline: { [`${STUDIO.replace(/b/g, 'd')}`]: { reason: 'elsewhere' } } });
    await settled(page);
    await screen.findByRole('textbox', { name: 'Message AdmiralBot' });
    expect(document.body.textContent).not.toContain('is offline');
  });
});
