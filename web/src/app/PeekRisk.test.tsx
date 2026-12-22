import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { InboxPanel } from './InboxPanel';
import type { Surface } from './surfaces';
import { Peek } from './Peek';
import { go } from './router';
import { pinnedPeek } from './riskPin';
import { ALL_IDS, jsonOf, putMergeToken, riskEntry } from './riskFixtures';
import { inboxItems, inboxLoaded, ships } from './shipsLink';
import { thisStation } from './shipAddress';
import { SELF, STUDIO } from './testStations';

// The Inbox row of an unattended launch refused for unaccepted risks.
const fleetOf = (key: string, name: string) => ({ key, name, color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] }) as unknown as Fleet;

let seq = 0;
let id: string;
let sent: { method: string; path: string; body: unknown }[];
let accepted: unknown;
let fetchEntry: ReturnType<typeof riskEntry>;
let off: () => void;

beforeEach(() => {
  id = `risk-${++seq}`;
  sent = [];
  accepted = riskEntry({ counts: true });
  fetchEntry = riskEntry();
  ships.value = [];
  fleets.value = [fleetOf('zulu', 'Zulu')] as never;
  go('/app/inbox', '?fleet=zulu');
  thisStation.value = SELF;
  off = putMergeToken();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      const route = new URL(path, 'http://admiral.test').pathname.replace('/api/v1', '');
      sent.push({ method, path: route, body: init.body ? JSON.parse(init.body as string) : undefined });
      const own = route.replace(/^\/stations\/[^/]+/, '');
      if (method === 'GET' && /\/risk-acceptance(\?|$)/.test(own)) return jsonOf({ platform: 'darwin', entries: [fetchEntry] });
      if (method === 'POST' && own === '/fleets/zulu/risk-acceptance/copilot/darwin') return jsonOf(accepted);
      if (method === 'POST' && route.startsWith('/inbox/_admiral/')) return jsonOf({});
      if (method === 'GET' && route.startsWith('/inbox')) return jsonOf({ items: [] });
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
});
afterEach(() => {
  thisStation.value = '';
  off();
  inboxItems.value = [];
  inboxLoaded.value = false;
  pinnedPeek.value = '';
  cleanup();
  vi.unstubAllGlobals();
});

const entry = (risk: { held?: string[]; held_more?: number; waiting?: string[]; not_retried?: string[] } = {}): Entry =>
  ({
    key: `item:_admiral/${id}`,
    type: 'item',
    session: '_admiral',
    id,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Zulu', color: '#2a9d8f' },
    item: {
      id,
      kind: 'risk_unaccepted',
      title: "Couldn't launch Tighten the api limits on Copilot",
      body: "Nobody has accepted Copilot's risks on this Mac in this fleet.",
      fleet: 'zulu',
      fleet_name: 'Zulu',
      risk_unaccepted: { fleet: 'zulu', harness: 'copilot', platform: 'darwin', what: 'Tighten the api limits', at: '2026-12-15T09:00:00Z', ...risk },
    },
  }) as unknown as Entry;

const posts = () => sent.filter((s) => s.method === 'POST');

test('the row shows why the launch was refused with Accept… and one close action, Dismiss, never Remove as well', () => {
  render(<Peek entry={entry()} fold={vi.fn()} />);
  expect(screen.getByText(/Nobody has accepted Copilot's risks on this Mac/)).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Accept…' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Dismiss' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
});

test('Dismiss closes the item through /remove, never /dismiss', async () => {
  const fold = vi.fn();
  render(<Peek entry={entry()} fold={fold} />);
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(fold).toHaveBeenCalled());
  expect(posts().map((p) => p.path)).toEqual([`/inbox/_admiral/${id}/remove`]);
});

const open = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'Accept…' }));
  return screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
};

test('an item with nothing held keeps plain Accept and records the ids with no launch_held, so no launch is claimed', async () => {
  render(<Peek entry={entry({ waiting: ['Saltpaw'] })} fold={vi.fn()} />);
  const dialog = await open();
  expect(within(dialog).getAllByRole('listitem')).toHaveLength(5);
  expect(within(dialog).getByText(/Tighten the api limits/)).toBeTruthy();
  expect(within(dialog).queryByRole('button', { name: /Accept and launch/ })).toBeNull();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(posts()[0]).toMatchObject({ path: '/fleets/zulu/risk-acceptance/copilot/darwin', body: { ids: ALL_IDS } });
  expect(posts().map((p) => p.path).some((p) => p.endsWith('/launch'))).toBe(false);
  await waitFor(() => expect(sent.some((s) => s.method === 'GET' && s.path.startsWith('/inbox'))).toBe(true));
});

test("accepting the risks of another station's item reads no Inbox list of this station", async () => {
  render(<Peek entry={{ ...entry({ waiting: ['Saltpaw'] }), station: STUDIO } as Entry} fold={vi.fn()} />);
  const dialog = await open();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(posts()[0].path).toBe(`/stations/${STUDIO}/fleets/zulu/risk-acceptance/copilot/darwin`);
  await within(await screen.findByRole('dialog')).findByRole('button', { name: /Done|Close/ });
  expect(sent.filter((s) => s.method === 'GET' && s.path === '/inbox')).toEqual([]);
});

test('an item with one held launch offers "Accept and launch the held ship" and sends one request with launch_held, and no /launch call', async () => {
  accepted = { ...riskEntry({ counts: true }), held: [{ key: 'trg-1', what: 'Tighten the api limits', outcome: 'started', ship: 'saltpaw' }] };
  render(<Peek entry={entry({ held: ['Tighten the api limits'] })} fold={vi.fn()} />);
  const dialog = await open();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept and launch the held ship' }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(posts()[0]).toMatchObject({ path: '/fleets/zulu/risk-acceptance/copilot/darwin', body: { ids: ALL_IDS, launch_held: true } });
  await within(await screen.findByRole('dialog')).findByText(/started/i);
});

test('with more than one held launch the button says ships, counting the ones named and the rest', async () => {
  render(<Peek entry={entry({ held: ['Nightly sweep', 'Weekly digest', 'Fix the parser'], held_more: 2 })} fold={vi.fn()} />);
  const dialog = await open();
  expect(within(dialog).getByRole('button', { name: 'Accept and launch the held ships' })).toBeTruthy();
});

test('the done state lists each started, already started or dropped launch and each refusal with its message', async () => {
  accepted = {
    ...riskEntry({ counts: true }),
    held: [
      { key: 'a', what: 'Nightly sweep', outcome: 'started', ship: 'saltpaw' },
      { key: 'b', what: 'Fix the parser', outcome: 'already_started' },
      { key: 'c', what: 'Old campaign child', outcome: 'dropped', message: 'dropped: canceled' },
      { key: 'd', what: 'Weekly digest', outcome: 'refused', message: 'quota: the 5-hour window is full' },
    ],
  };
  render(<Peek entry={entry({ held: ['Nightly sweep', 'Fix the parser', 'Old campaign child', 'Weekly digest'] })} fold={vi.fn()} />);
  const dialog = await open();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept and launch the held ships' }));
  const text = async (re: RegExp) => (await within(await screen.findByRole('dialog')).findByText(re)).textContent ?? '';
  expect(await text(/Nightly sweep/)).toMatch(/started/i);
  expect(await text(/Fix the parser/)).toMatch(/already started/i);
  expect(await text(/Old campaign child/)).toMatch(/canceled/i);
  expect(await text(/Weekly digest/)).toContain('quota: the 5-hour window is full');
  expect(screen.getByRole('button', { name: 'Close' })).toBeTruthy();
});

test('the lead of an item whose launch was never named starts with a capital, never a bare lowercase "a ship"', async () => {
  const e = entry({ waiting: ['Saltpaw'] });
  (e.item as { risk_unaccepted: { what?: string } }).risk_unaccepted.what = 'a ship';
  render(<Peek entry={e} fold={vi.fn()} />);
  const dialog = await open();
  expect(dialog.querySelector('.hr-lead')?.textContent ?? '').toMatch(/^A ship was held/);
});

test('after a Settings accept the lead says the held launches are still waiting, not that nobody accepted', async () => {
  fetchEntry = riskEntry({ counts: true, record: { ids: ALL_IDS, version: '1.0.126', date: '2026-12-15T10:00:00Z' } });
  render(<Peek entry={entry({ held: ['Nightly sweep'] })} fold={vi.fn()} />);
  const dialog = await open();
  expect(dialog.querySelector('.hr-lead')?.textContent ?? '').toMatch(/still held/);
});

test('a wake nothing retries is named as not retried after the accept, while a waiting wake is said to run on its own', async () => {
  accepted = { ...riskEntry({ counts: true }), held: [{ key: 'trg-1', what: 'Nightly sweep', outcome: 'started', ship: 'saltpaw' }] };
  render(<Peek entry={entry({ held: ['Nightly sweep'], waiting: ['Saltpaw'], not_retried: ['Cleat'] })} fold={vi.fn()} />);
  const dialog = await open();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept and launch the held ship' }));
  const lead = await within(await screen.findByRole('dialog')).findByText(/Accepted\./);
  expect(lead.textContent).toContain('Saltpaw runs on its own at the next check.');
  expect(lead.textContent).toContain('Cleat is not retried; wake it again after accepting.');
});

test('the results stay on screen after the item closes under the open sheet, until the engineer closes it', async () => {
  accepted = { ...riskEntry({ counts: true }), held: [{ key: 'trg-1', what: 'Tighten the api limits', outcome: 'started', ship: 'saltpaw' }] };
  const it = entry({ held: ['Tighten the api limits'] }).item as never as InboxItemLike;
  inboxItems.value = [{ ...it, session: '_admiral', created: '2026-12-15T09:00:00Z' }] as never;
  inboxLoaded.value = true;
  go(`/app/inbox/_admiral/item/${id}`, '?fleet=zulu');
  render(<InboxPanel surface={{ id: 'inbox', title: 'Inbox', scoped: false, line: '' } as unknown as Surface} title phone={false} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Accept…' }));
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Accept and launch the held ship' }));
  await within(await screen.findByRole('dialog')).findByText(/started as saltpaw/);
  act(() => {
    inboxItems.value = [];
  });
  expect(within(screen.getByRole('dialog')).getByText(/started as saltpaw/)).toBeTruthy();
  await waitFor(() => expect((within(screen.getByRole('dialog')).getByRole('button', { name: 'Close' }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Close' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.queryByText(/started as saltpaw/)).toBeNull();
});

test('a Peek that unmounts with its sheet open leaves nothing pinned for the next one', async () => {
  render(<Peek entry={entry()} fold={vi.fn()} />);
  await open();
  expect(pinnedPeek.value).not.toBe('');
  act(() => cleanup());
  expect(pinnedPeek.value).toBe('');
});
type InboxItemLike = Record<string, unknown>;
