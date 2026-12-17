// The Accept screen for another station's fleet reads that station's list and records the acceptance there.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { Composer, useComposer, type Target } from './Composer';
import type { Conversation } from './conversation';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { ALL_IDS, jsonOf, putMergeToken, refused, riskEntry } from './riskFixtures';
import { pinnedPeek } from './riskPin';
import { go } from './router';
import { thisStation } from './shipAddress';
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
  pinnedPeek.value = '';
  fleets.value = [];
  thisStation.value = '';
  vi.unstubAllGlobals();
});

/** Studio's list and accept route, beside this station's own list, which holds nothing of Studio's fleet. */
function serve(opts: { platform?: string; accept?: () => Response; other?: (path: string) => Response | undefined } = {}) {
  const sent: Sent[] = [];
  const platform = opts.platform ?? 'darwin';
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      const u = new URL(url, 'http://admiral.test');
      const path = u.pathname.replace('/api/v1', '');
      sent.push({ method, path, query: u.search, token: new Headers(init.headers).get('X-Admiral-Merge-Token'), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (method === 'GET' && path.startsWith(`/stations/${STUDIO}/`) && path.includes('risk-acceptance')) return jsonOf({ platform, entries: ['darwin', 'windows'].map((p) => riskEntry({ platform: p })) });
      if (method === 'POST' && path.startsWith(`/stations/${STUDIO}/`) && path.includes('risk-acceptance')) return (opts.accept ?? (() => jsonOf(riskEntry({ platform, counts: true }))))();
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
  expect(posts(sent)).toEqual([]);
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
  fireEvent.click(await within(dialog).findByRole('button', { name: /^Accept/ }));
  await waitFor(() => expect(wakes).toBe(2));
  expect(posts(sent).map((p) => p.path)).toEqual([`/stations/${STUDIO}/ships/s1/wake`, ACCEPT, `/stations/${STUDIO}/ships/s1/wake`]);
  expect(posts(sent)[1]).toMatchObject({ token: 'fake-merge-token', body: { ids: ALL_IDS } });
});
