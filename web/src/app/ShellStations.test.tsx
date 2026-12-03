// Another station's ship route never shows this station's ship of the same session.
import { render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { loc } from './router';
import { Shell } from './Shell';
import { ships, shipsLoaded } from './shipsLink';
import type { Ship } from './api';

afterEach(() => {
  ships.value = [];
  shipsLoaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

test('shows another station’s ship route as a ship that is not there', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  ships.value = [{ session: 's-abc', name: 'Zulu', status: 'underway' } as Ship];
  shipsLoaded.value = true;
  loc.value = { path: '/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc', search: '' };
  render(<Shell />);
  expect(screen.getByText('This ship is gone.')).toBeTruthy();
  expect(screen.queryByText('Zulu')).toBeNull();
});
