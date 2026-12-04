// An Inbox row names the station of this station's ship, never of a remote ship sharing its session.
import { render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { InboxPanel } from './InboxPanel';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, ships, shipsLoaded } from './shipsLink';
import { loadStations } from './stations';
import { surfaceById } from './surfaces';
import { SELF, ship, STUDIO, stubStations } from './testStations';

afterEach(() => {
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  inboxItems.value = [];
  inboxLoaded.value = false;
  vi.unstubAllGlobals();
});

test('an Inbox row that names a ship shows this station beside it', async () => {
  stubStations();
  await loadStation();
  await loadStations();
  ships.value = [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby')];
  shipsLoaded.value = true;
  inboxItems.value = [{ version: 1, id: 'q-1', session: 's-1', kind: 'question', created: '2026-11-01T10:00:00Z', title: 'Which port?', name: 'Nearby' } as never];
  inboxLoaded.value = true;
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  const row = screen.getByRole('link', { name: /Which port/ });
  expect(row.textContent).toContain('Nearby');
  expect(row.textContent).toContain('MacBook Pro');
  expect(row.textContent).not.toContain('Studio');
});
