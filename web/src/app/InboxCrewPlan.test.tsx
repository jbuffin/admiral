/** An accepted crew notes item leaves the queue, and its page stays open to say what was applied and offer Undo. */
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { InboxItem } from './inbox';
import { InboxPanel } from './InboxPanel';
import { loc } from './router';
import { inboxItems, inboxLoaded, ships, shipsLoaded } from './shipsLink';
import type { Surface } from './surfaces';

const surface = { id: 'inbox', title: 'Inbox', scoped: false, line: '' } as unknown as Surface;

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(async (path: string) => new Response(path.endsWith('/crew-notes/accept') ? '{"answered":"crew-notes-held"}' : '{}')));
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const item = {
  version: 1,
  id: 'crew-notes-held',
  session: '_admiral',
  name: 'Admiral',
  kind: 'crew_notes',
  title: 'Crew notes for Westwind',
  created: '2026-11-12T10:00:00Z',
  crew_notes: {
    fleet: 'zulu',
    ship: 'Dory',
    run_date: '2026-11-12',
    notes: [{ id: 'n1', member: 'ada', role: '', scope: 'fleet', note: 'the gate needs tmux', replaces: null }],
    scopes: [{ id: 's-ada', member: 'ada', role: '', scope: 'fleet', state: 'ready', basis: 'judge', plan: 'p-ada', before: 2, after: 3, limit: 30, changes: [{ id: 'c1', action: 'add', note: 'the gate needs tmux', proposals: ['n1'], saved: [], ships: ['Dory'], reason: 'new', covered_by: '' }] }],
  },
} as unknown as InboxItem;

test('the accepted item leaves the list and its page still offers Undo', async () => {
  loc.value = { path: '/app/inbox/_admiral/item/crew-notes-held', search: '' };
  ships.value = [];
  inboxItems.value = [item];
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  render(<InboxPanel surface={surface} title phone={false} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Accept all changes' }));
  await screen.findByRole('button', { name: 'Undo' });
  // The server's next push no longer holds the answered item.
  await act(async () => {
    inboxItems.value = [];
  });
  await waitFor(() => expect(screen.getByRole('region', { name: 'Peek' })).toBeTruthy());
  expect(screen.getByRole('button', { name: 'Undo' })).toBeTruthy();
});

test.each([
  ['being worked out', { tidy: true }],
  ['being worked out again after its plan was ready', { tidied: true }],
])('a page open on a tidy %s that then goes says so and offers no Accept and no Undo', async (_, flag) => {
  const tidying = { ...item, id: 'crew-notes-tidy', crew_notes: { fleet: 'zulu', ship: '', run_date: '', notes: [], scopes: [{ id: 's-ada', member: 'ada', role: '', scope: 'fleet', state: 'working', ...flag, before: 0, after: 0, limit: 30, changes: [] }] } } as unknown as InboxItem;
  loc.value = { path: '/app/inbox/_admiral/item/crew-notes-tidy', search: '' };
  ships.value = [];
  inboxItems.value = [tidying];
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  render(<InboxPanel surface={surface} title phone={false} />);
  await screen.findByRole('button', { name: /^Accept/ });
  await act(async () => {
    inboxItems.value = [];
  });
  expect((await screen.findByRole('alert')).textContent).toBe('This tidy is finished or was removed.');
  expect(screen.getByRole('region', { name: 'Peek' })).toBeTruthy();
  for (const name of [/^Accept/, /^Undo/, /^Remove/, /Tidy up/]) expect(screen.queryByRole('button', { name })).toBeNull();
});
