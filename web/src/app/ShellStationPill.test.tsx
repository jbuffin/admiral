// The shell loads station names, and a ship's route shows its station and acts only on this station's ships.
import { render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { ships, shipsLoaded } from './shipsLink';
import { loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations } from './testStations';

beforeEach(() => {
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [], limits: {}, sentences: [] } as never];
  loaded.value = true;
});
afterEach(() => {
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const load = async () => {
  await loadStation();
  await loadStations();
};
const show = (path: string, list: Ship[]) => {
  ships.value = list;
  shipsLoaded.value = true;
  go(path, '?fleet=zulu');
  return render(<Shell />);
};
const header = (name: string) => screen.getByRole('heading', { name: new RegExp(`^${name}`) }).parentElement!;
const readOnlyLine = () => screen.getByText((_, el) => el?.tagName === 'P' && /Studio/.test(el.textContent ?? '') && /board/i.test(el.textContent ?? ''));
const naming = (sent: string[], session: string) => sent.filter((r) => new RegExp(`/api(/v1)?(/stations/[0-9a-f]{32})?/ships/${session}(/|$)`).test(r));

test('the shell loads the station list when it starts, and again for a ship from a station not in it', async () => {
  const server = stubStations({});
  await loadStation();
  show('/app/ships', [ship(SELF, 's-1', 'Nearby')]);
  const loads = () => server.sent.filter((r) => r === 'GET /api/v1/stations').length;
  await vi.waitFor(() => expect(loads()).toBeGreaterThan(0));
  const first = loads();
  server.paired = { [STUDIO]: 'Studio' };
  ships.value = [ship(SELF, 's-1', 'Nearby'), ship(STUDIO, 's-2', 'Faraway')];
  await vi.waitFor(() => expect(loads()).toBeGreaterThan(first));
  await vi.waitFor(() => expect(screen.getByText('Studio')).toBeTruthy());
  expect(screen.getByText('MacBook Pro')).toBeTruthy();
});

test('a local route finds this station’s ship, not a remote one of the same session, and its flotilla names no station', async () => {
  stubStations();
  await load();
  const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, launched: '2026-11-01T10:00:00Z' };
  show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby', { crew: [boat], crew_live: 1 })]);
  expect(within(header('Nearby')).getByText('MacBook Pro')).toBeTruthy();
  const flotilla = screen.getByRole('radiogroup', { name: 'Flotilla' });
  expect(flotilla.textContent).not.toContain('MacBook Pro');
  expect(screen.queryByRole('heading', { name: /Faraway/ })).toBeNull();
});

test('a ship with no station is this station’s', async () => {
  stubStations();
  await load();
  show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(undefined, 's-1', 'Nearby')]);
  expect(screen.getByRole('heading', { name: /^Nearby/ })).toBeTruthy();
});

test('a remote ship’s route is read-only and sends no request naming its session', async () => {
  const server = stubStations();
  await load();
  show(`/app/stations/${STUDIO}/ships/s-1`, [ship(STUDIO, 's-1', 'Faraway', { status: 'moored', stack_ready: true })]);
  expect(readOnlyLine()).toBeTruthy();
  expect(within(header('Faraway')).getByText('Studio')).toBeTruthy();
  const main = screen.getByRole('main');
  expect(main.textContent).toContain('Moored');
  expect(main.textContent).not.toContain('Ready to merge');
  expect(within(main).queryByRole('tablist')).toBeNull();
  expect(within(main).queryByRole('textbox')).toBeNull();
  expect(within(main).queryByRole('button', { name: /Wake|Dismiss|Merge|Stop/ })).toBeNull();
  await new Promise((r) => setTimeout(r));
  expect(naming(server.sent, 's-1')).toEqual([]);
});

test('leaving a remote ship’s route marks nothing seen', async () => {
  const server = stubStations();
  await load();
  const stop = { status: 'needs_you', reason: 'permission:Bash', stop_since: '2026-11-01T10:05:00Z' } as const;
  const view = show(`/app/stations/${STUDIO}/ships/s-1`, [ship(SELF, 's-1', 'Nearby', stop), ship(STUDIO, 's-1', 'Faraway', stop)]);
  expect(readOnlyLine()).toBeTruthy();
  view.unmount();
  await new Promise((r) => setTimeout(r));
  expect(naming(server.sent, 's-1')).toEqual([]);
});

test('leaving a local route marks the local stop seen though a remote ship shares its session', async () => {
  const server = stubStations();
  await load();
  const view = show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby', { status: 'needs_you', reason: 'permission:Bash', stop_since: '2026-11-01T10:05:00Z' })]);
  view.unmount();
  await vi.waitFor(() => expect(server.sent).toContain('POST /api/v1/ships/s-1/seen'));
});
