// The home fleet's Ships panel counts this station's ships, and shows its empty line only once it can tell which ones those are.
import { render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { ships, shipsLoaded } from './shipsLink';
import { FakeSocket, SELF, ship, stubStations } from './testStations';

beforeEach(() => {
  FakeSocket.all = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [], limits: {}, sentences: [] } as never];
  loaded.value = true;
});
afterEach(() => {
  ships.value = [];
  shipsLoaded.value = false;
  thisStation.value = '';
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const show = () => {
  ships.value = [ship(SELF, 's-1', 'Nearby')];
  shipsLoaded.value = true;
  go('/app/ships', '?fleet=zulu');
  return render(<Shell />);
};

test('before the station answers, the home fleet does not claim it has no ships', () => {
  stubStations();
  show();
  expect(thisStation.value).toBe('');
  expect(screen.queryByText('The ships sailing from this fleet will appear here.')).toBeNull();
});

test('once the station answers, the home fleet lists the ship that runs here', async () => {
  stubStations();
  show();
  await loadStation();
  await vi.waitFor(() => expect(screen.getByText('Nearby')).toBeTruthy());
});
