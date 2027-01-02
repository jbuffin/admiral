// The Accept screen for another station's fleet reads that station's list and records the acceptance there.
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, onTestFinished, test, vi } from 'vitest';
import { type Fleet, LAUNCH_TIMEOUT_MS } from './api';
import { Composer, useComposer, type Target } from './Composer';
import type { Conversation } from './conversation';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { ALL_IDS, jsonOf, putMergeToken, refused, riskEntry } from './riskFixtures';
import { pinnedPeek } from './riskPin';
import { go } from './router';
import { thisStation } from './shipAddress';
import { offline as offlineStations } from './shipsLink';
import { FixSheet } from './Fix';
import type { Ship } from './api';
import { loadStations } from './stations';
import { SELF, STUDIO, stubStations } from './testStations';

const ACCEPT = `/stations/${STUDIO}/fleets/zulu/risk-acceptance/copilot/darwin`;

interface Sent {
  method: string;
  path: string;
  query: string;
  token: string | null;
  body: unknown;
}

let off: () => void;
beforeEach(async () => {
  off = putMergeToken();
  stubStations();
  await loadStations();
  thisStation.value = SELF;
  fleets.value = [{ key: 'zulu', name: 'Zulu', color: '#336699', station: STUDIO, ink: '#fff', docks: [{ harness: 'claude' }] } as unknown as Fleet];
});
afterEach(() => {
  off();
  cleanup();
  offlineStations.value = {};
  pinnedPeek.value = '';
  fleets.value = [];
  thisStation.value = '';
  vi.unstubAllGlobals();
});

/** Studio's list and accept route, beside this station's own list, which holds nothing of Studio's fleet. */
function serve(opts: { platform?: string; list?: () => Response; accept?: (signal: AbortSignal) => Response | Promise<Response>; other?: (path: string) => Response | undefined } = {}) {
  const sent: Sent[] = [];
  const platform = opts.platform ?? 'darwin';
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      const u = new URL(url, 'http://admiral.test');
      const path = u.pathname.replace('/api/v1', '');
      sent.push({ method, path, query: u.search, token: new Headers(init.headers).get('X-Admiral-Merge-Token'), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (method === 'GET' && path.startsWith(`/stations/${STUDIO}/`) && path.includes('risk-acceptance')) return (opts.list ?? (() => jsonOf({ platform, entries: ['darwin', 'windows'].map((p) => riskEntry({ platform: p })) })))();
      if (method === 'POST' && path.startsWith(`/stations/${STUDIO}/`) && path.includes('risk-acceptance')) return (opts.accept ?? (() => jsonOf(riskEntry({ platform, counts: true }))))(init.signal!);
      if (method === 'GET' && path === '/risk-acceptance') return jsonOf({ platform: 'darwin', entries: [] });
      const other = opts.other?.(path);
      if (other) return other;
      if (method === 'GET' && path.startsWith('/inbox')) return jsonOf({ items: [] });
      throw new Error(`unstubbed ${method} ${url}`);
    }),
  );
  return sent;
}
const posts = (sent: Sent[]) => sent.filter((s) => s.method === 'POST');
const offline = () => jsonOf({ error: 'Studio is offline' }, 502);

/** The Inbox item of an unattended launch Studio held. */
const item = (platform: string): Entry =>
  ({
    key: 'item:_admiral/held-1',
    type: 'item',
    session: '_admiral',
    id: 'held-1',
    station: STUDIO,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Zulu', color: '#336699', station: STUDIO },
    item: {
      id: 'held-1',
      station: STUDIO,
      kind: 'risk_unaccepted',
      title: "Couldn't launch Tighten the api limits on Copilot",
      body: "Nobody has accepted Copilot's risks here in this fleet.",
      fleet: 'zulu',
      fleet_name: 'Zulu',
      risk_unaccepted: { fleet: 'zulu', harness: 'copilot', platform, what: 'Tighten the api limits', at: '2026-12-15T09:00:00Z', held: ['Tighten the api limits'] },
    },
  }) as unknown as Entry;

async function openFromInbox(platform = 'darwin') {
  go('/app/inbox', '?fleet=zulu');
  render(<Peek entry={item(platform)} fold={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Accept…' }));
  return screen.findByRole('dialog', { name: /^Accept Copilot's risks/ });
}
const launchHeld = () => within(screen.getByRole('dialog')).findByRole('button', { name: 'Accept and launch the held ship' });

test("an Inbox refusal from another station reads that station's list and Accept records there, launching what it held", async () => {
  const sent = serve({ platform: 'windows', accept: () => jsonOf({ ...riskEntry({ platform: 'windows', counts: true }), held: [{ key: 'trg-1', what: 'Tighten the api limits', outcome: 'started', ship: 'saltpaw' }] }) });
  const dialog = await openFromInbox('windows');
  fireEvent.click(await launchHeld());
  await within(dialog).findByText(/started as saltpaw/);
  const read = sent.find((s) => s.method === 'GET' && s.path.startsWith(`/stations/${STUDIO}/`) && s.path.includes('risk-acceptance'))!;
  expect(read.path + read.query).toContain('zulu');
  expect(posts(sent)).toEqual([{ method: 'POST', path: `/stations/${STUDIO}/fleets/zulu/risk-acceptance/copilot/windows`, query: '', token: 'fake-merge-token', body: { ids: ALL_IDS, launch_held: true } }]);
});

test('accepting while the other station is offline says so and nothing reads as accepted', async () => {
  serve({ accept: offline });
  await openFromInbox();
  fireEvent.click(await launchHeld());
  expect((await screen.findByRole('alert')).textContent).toBe('Studio is offline');
  expect(screen.queryByText(/Accepted\./)).toBeNull();
  expect(screen.getByRole('button', { name: 'Accept and launch the held ship' })).toBeTruthy();
});

test("another station's list for a platform other than the refusal's stays read-only", async () => {
  const sent = serve({ platform: 'windows' });
  const dialog = await openFromInbox();
  await within(dialog).findByRole('list');
  expect(within(dialog).queryByRole('button', { name: /^Accept/ })).toBeNull();
  within(dialog).getByText('No station in this group can accept these from here: Studio records risks for Windows only.');
  expect(posts(sent)).toEqual([]);
});

const recorded = (date: string) => ({ ids: ALL_IDS, version: '1.0.126', date });
/** Studio's list, one read per record, the last one repeating. */
const lists =
  (...records: (ReturnType<typeof recorded> | null)[]) =>
  () => {
    const record = records.length > 1 ? records.shift()! : records[0]!;
    return jsonOf({ platform: 'darwin', entries: [riskEntry({ record, counts: !!record })] });
  };
const timedOut = () => jsonOf({ error: 'Studio did not answer in time' }, 504);

test('an accept that times out after the other station recorded it says it is accepted and still launching there', async () => {
  const sent = serve({ list: lists(null, recorded('2026-12-17T10:00:00Z')), accept: timedOut });
  const dialog = await openFromInbox();
  fireEvent.click(await launchHeld());
  await within(dialog).findByText('Accepted on Studio. The held ship is still launching there.');
  expect(screen.queryByRole('alert')).toBeNull();
  expect(within(dialog).queryByRole('button', { name: /^Accept/ })).toBeNull();
  expect(posts(sent)).toHaveLength(1);
});

test('an accept that times out with nothing recorded there keeps the error', async () => {
  const sent = serve({ list: lists(null), accept: timedOut });
  await openFromInbox();
  fireEvent.click(await launchHeld());
  expect((await screen.findByRole('alert')).textContent).toBe('Studio did not answer in time');
  expect(screen.queryByText(/Accepted on/)).toBeNull();
  expect(sent.filter((s) => s.method === 'GET' && s.path.startsWith(`/stations/${STUDIO}/`))).toHaveLength(2);
});

test('an accept that times out, and whose list cannot be read again, keeps the error naming the station', async () => {
  let reads = 0;
  serve({ list: () => (++reads === 1 ? lists(null)() : offline()), accept: timedOut });
  await openFromInbox();
  fireEvent.click(await launchHeld());
  expect((await screen.findByRole('alert')).textContent).toBe('Studio did not answer in time');
  expect(reads).toBe(2);
  expect(screen.getByRole('button', { name: 'Accept and launch the held ship' })).toBeTruthy();
});

test('an accept the page gives up on keeps an error naming the station', async () => {
  serve({ list: lists(null), accept: (signal) => new Promise<Response>((_, reject) => signal.addEventListener('abort', () => reject(new Error('aborted')))) });
  await openFromInbox();
  const accept = await launchHeld();
  vi.useFakeTimers();
  onTestFinished(() => void vi.useRealTimers());
  fireEvent.click(accept);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(LAUNCH_TIMEOUT_MS);
  });
  expect(screen.getByRole('alert').textContent).toBe('Studio did not answer in time');
});

const ship: Target = { session: 's1', station: STUDIO, state: { enabled: true }, interruptible: false, hasConversation: true, subject: 'This ship', wake: true };
const conv: Conversation = { state: 'ok', items: [], more: false };

test("waking another station's ship: Accept records on that station and sends the same wake once more", async () => {
  let wakes = 0;
  const sent = serve({ other: (path) => (path === `/stations/${STUDIO}/ships/s1/wake` ? (++wakes === 1 ? refused() : jsonOf({})) : undefined) });
  function Waker() {
    const box = useComposer(ship, conv);
    return <Composer target={ship} box={box} />;
  }
  render(<Waker />);
  fireEvent.input(screen.getByRole('textbox', { name: 'Message' }), { target: { value: 'Carry on' } });
  fireEvent.click(screen.getByRole('button', { name: 'Send' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  const accept = await within(dialog).findByRole('button', { name: /^Accept/ });
  expect(dialog.textContent).toContain('launches Copilot ships and crew boats on Studio,');
  fireEvent.click(accept);
  await waitFor(() => expect(wakes).toBe(2));
  expect(posts(sent).map((p) => p.path)).toEqual([`/stations/${STUDIO}/ships/s1/wake`, ACCEPT, `/stations/${STUDIO}/ships/s1/wake`]);
  expect(posts(sent)[1]).toMatchObject({ token: 'fake-merge-token', body: { ids: ALL_IDS } });
});

const leaves = {
  'is offline': { reason: 'Studio is offline', go: () => act(async () => void (offlineStations.value = { [STUDIO]: {} })) },
  'needs an update': {
    reason: 'Studio needs an update for this',
    go: () =>
      act(async () => {
        const sent = globalThis.fetch;
        stubStations({ [STUDIO]: { name: 'Studio', missing: ['fleet-relay'] } });
        await loadStations();
        vi.stubGlobal('fetch', sent);
      }),
  },
};

test.each(['is offline', 'needs an update'] as const)('Accept from the Inbox is off once the station %s, and Cancel still closes', async (state) => {
  const sent = serve();
  const dialog = await openFromInbox();
  await launchHeld();
  await leaves[state].go();
  // A reason wraps the button, which replaces its element.
  const accept = within(dialog).getByRole('button', { name: 'Accept and launch the held ship' });

  fireEvent.click(accept);

  expect(accept.getAttribute('aria-disabled')).toBe('true');
  expect(within(dialog).getByRole('tooltip').textContent).toBe(leaves[state].reason);
  expect(posts(sent)).toEqual([]);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('Accept after a refused Fix, opened where nothing shares a reason, is off while the station is offline', async () => {
  const sent = serve({ other: (path) => (path === `/stations/${STUDIO}/ships/s1/fix` ? refused() : undefined) });
  const broken = { session: 's1', station: STUDIO, name: 'Saltpaw', fix: { command: 'fix it', prs: [] } } as unknown as Ship;
  render(<FixSheet ship={broken} onClose={() => undefined} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: /^Fix/ }));
  const dialog = await screen.findByRole('dialog', { name: /^Accept Copilot's risks/ });
  await within(dialog).findByRole('button', { name: /^Accept/ });
  await leaves['is offline'].go();
  const accept = within(dialog).getByRole('button', { name: /^Accept/ });

  fireEvent.click(accept);

  expect(accept.getAttribute('aria-disabled')).toBe('true');
  expect(within(dialog).getByRole('tooltip').textContent).toBe('Studio is offline');
  expect(posts(sent)).toHaveLength(1);
});
