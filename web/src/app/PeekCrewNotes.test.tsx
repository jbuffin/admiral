import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { go } from './router';
import { ships } from './shipsLink';

const ERROR = 'nothing was changed: that line is gone';
const line = (n: number) => `2026-11-01 (run-a): saved fact ${n}`;

// A button's pending key outlives its test, so each test gets its own item id.
let seq = 0;
let id: string;
let named: number;

beforeEach(() => {
  id = `crew-notes-peek-${++seq}`;
  ships.value = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] } as unknown as Fleet];
  go('/app/inbox', '?fleet=zulu');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const route = new URL(path, 'http://admiral.test').pathname.replace('/api/v1', '');
      const method = init.method ?? 'GET';
      if (route === '/fleets/zulu/crew') return new Response(JSON.stringify({ harness: 'claude', members: [{ name: 'ada', notes: { fleet: Array.from({ length: 30 }, (_, i) => line(i + 1)), repos: {} } }], unclaimed: [], warnings: [], errors: [] }));
      if (route === `/inbox/_admiral/${id}/crew-notes`) return new Response(JSON.stringify({ error: ERROR, saved: named }), { status: 409 });
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const entry = (): Entry =>
  ({
    key: `item:_admiral/${id}`,
    type: 'item',
    session: '_admiral',
    id,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Westwind', color: '#336699' },
    item: {
      id,
      kind: 'crew_notes',
      name: 'Admiral',
      title: 'Crew notes for Westwind',
      crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: [{ id: 'n1', member: 'ada', role: '', scope: 'fleet', note: 'ada fact one', replaces: null }] },
    },
  }) as unknown as Entry;

async function removeALineAndSend() {
  render(<Peek entry={entry()} fold={vi.fn()} />);
  const room = await screen.findByRole('region', { name: 'Make room for ada · Fleet' });
  const row = within(room).getByRole('group', { name: line(1) });
  fireEvent.click(within(row).getByRole('button', { name: 'Remove' }));
  fireEvent.click(screen.getByRole('button', { name: 'Send' }));
  await waitFor(() => expect(screen.queryAllByRole('alert')).not.toHaveLength(0));
  return row;
}

test('a refused saved change shows its error once, on its line', async () => {
  named = 0;
  const row = await removeALineAndSend();
  expect(screen.getAllByRole('alert')).toHaveLength(1);
  expect(within(row).getByRole('alert').textContent).toBe(ERROR);
});

test('a refusal naming no sent change shows its error once, off the lines', async () => {
  named = 5;
  const row = await removeALineAndSend();
  expect(screen.getAllByRole('alert')).toHaveLength(1);
  expect(screen.getByRole('alert').textContent).toBe(ERROR);
  expect(within(row).queryByRole('alert')).toBeNull();
});
