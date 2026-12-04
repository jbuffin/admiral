// Until this station's ID is known, a local ship's route is loading, not gone.
import { cleanup, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { loc } from './router';
import { Shell } from './Shell';
import { thisStation } from './shipAddress';
import { ships, shipsLoaded } from './shipsLink';
import { SELF, ship } from './testStations';

afterEach(() => {
  cleanup();
  ships.value = [];
  shipsLoaded.value = false;
  thisStation.value = '';
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

test('a local ship’s route does not say the ship is gone before this station’s ID arrives', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  ships.value = [ship(SELF, 's1', 'Nearby')];
  shipsLoaded.value = true;
  loc.value = { path: '/app/ships/s1', search: '' };
  render(<Shell />);
  expect(screen.queryByText('This ship is gone.')).toBeNull();
  expect(screen.getByText('Loading…')).toBeTruthy();
});
