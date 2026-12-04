// Until this station's ID is known, Peek does not call a local ship gone.
import { cleanup, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { thisStation } from './shipAddress';
import { ships, shipsLoaded } from './shipsLink';
import { SELF, ship } from './testStations';

afterEach(() => {
  cleanup();
  ships.value = [];
  shipsLoaded.value = false;
  thisStation.value = '';
  vi.unstubAllGlobals();
});

const entry = (type: 'item' | 'merge'): Entry => ({ key: `${type}:s1`, type, session: 's1', id: 'n1', folded: null, since: 0 });

test.each(['item', 'merge'] as const)('an %s Peek says the ship is gone only once this station’s ID is known', async (type) => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  ships.value = [ship(SELF, 's2', 'Nearby')];
  shipsLoaded.value = true;
  render(<Peek entry={entry(type)} fold={vi.fn()} />);
  expect(screen.queryByText('This ship is gone.')).toBeNull();
  thisStation.value = SELF;
  expect(await screen.findByText('This ship is gone.')).toBeTruthy();
});
