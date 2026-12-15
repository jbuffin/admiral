import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { go } from './router';
import { ALL_IDS, jsonOf, putMergeToken, riskEntry } from './riskFixtures';
import { ships } from './shipsLink';

// The Inbox row of an unattended launch refused for unaccepted risks.
const fleetOf = (key: string, name: string) => ({ key, name, color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] }) as unknown as Fleet;

let seq = 0;
let id: string;
let sent: { method: string; path: string; body: unknown }[];
let off: () => void;

beforeEach(() => {
  id = `risk-${++seq}`;
  sent = [];
  ships.value = [];
  fleets.value = [fleetOf('zulu', 'Zulu')] as never;
  go('/app/inbox', '?fleet=zulu');
  off = putMergeToken();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      const route = new URL(path, 'http://admiral.test').pathname.replace('/api/v1', '');
      sent.push({ method, path: route, body: init.body ? JSON.parse(init.body as string) : undefined });
      if (method === 'GET' && /\/risk-acceptance(\?|$)/.test(route)) return jsonOf({ platform: 'darwin', entries: [riskEntry()] });
      if (method === 'POST' && route === '/fleets/zulu/risk-acceptance/copilot/darwin') return jsonOf(riskEntry({ counts: true }));
      if (method === 'POST' && route.startsWith('/inbox/_admiral/')) return jsonOf({});
      if (method === 'GET' && route.startsWith('/inbox')) return jsonOf({ items: [] });
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
});
afterEach(() => {
  off();
  cleanup();
  vi.unstubAllGlobals();
});

const entry = (proposal?: string): Entry =>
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
      risk_unaccepted: { fleet: 'zulu', harness: 'copilot', platform: 'darwin', what: 'Tighten the api limits', at: '2026-12-15T09:00:00Z', ...(proposal && { proposal }) },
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

test('Accept… opens the sheet with the Inbox lead; Accept records the ids, says the held launch runs next time it is tried, and launches nothing', async () => {
  render(<Peek entry={entry()} fold={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Accept…' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  expect(within(dialog).getAllByRole('listitem')).toHaveLength(5);
  expect(within(dialog).getByText(/Tighten the api limits/)).toBeTruthy();

  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(screen.getByText(/runs the next time it is tried/)).toBeTruthy());
  expect(posts().map((p) => p.path)).toEqual(['/fleets/zulu/risk-acceptance/copilot/darwin']);
  expect(posts()[0].body).toEqual({ ids: ALL_IDS });
  // The server closes the item on the gate's next pass; the sheet refetches the Inbox to show it.
  expect(sent.some((s) => s.method === 'GET' && s.path.startsWith('/inbox'))).toBe(true);
});

test('an item that carries a proposal offers "Accept and launch the held ship" and launches the proposal after recording', async () => {
  render(<Peek entry={entry('prop-1')} fold={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Accept…' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept and launch the held ship' }));
  await waitFor(() => expect(posts()).toHaveLength(2));
  expect(posts().map((p) => p.path)).toEqual(['/fleets/zulu/risk-acceptance/copilot/darwin', '/inbox/_admiral/prop-1/launch']);
});
