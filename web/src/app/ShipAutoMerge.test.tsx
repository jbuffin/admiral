// The ship page's Auto-merge switch: one on every ship that can merge, placed by whether the ship has a PR of its own.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { MooredPR, Ship } from './api';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { offline, ships, shipsLoaded } from './shipsLink';
import { loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations } from './testStations';

const TOKEN = 'fake-token-work-2';
beforeEach(() => {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = TOKEN;
  document.head.append(meta);
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [], limits: {}, sentences: [] } as never];
  loaded.value = true;
});
afterEach(() => {
  offline.value = {};
  document.querySelector('meta[name="admiral-merge-token"]')?.remove();
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

type Put = { path: string; body: string; token: string };
type Setup = { paired?: Parameters<typeof stubStations>[0]; put?: () => Response; gone?: boolean };

// Wraps the stubbed server so the auto-merge PUT is recorded with its body and merge token and answered by `put`.
async function open(path: string, list: Ship[], search = '?fleet=zulu', setup: Setup = {}) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  stubStations(setup.paired);
  const server = fetch;
  const puts: Put[] = [];
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    if (init.method === 'PUT' && String(url).endsWith('/auto-merge')) {
      puts.push({ path: new URL(url, 'http://admiral.test').pathname, body: String(init.body ?? ''), token: new Headers(init.headers).get('X-Admiral-Merge-Token') ?? '' });
      return (setup.put ?? (() => new Response('{"auto_merge":true}')))();
    }
    return server(url, init);
  });
  await loadStation();
  await loadStations();
  ships.value = list;
  shipsLoaded.value = true;
  go(path, search);
  render(<Shell />);
  // An offline station's ship has the banner and no tabs.
  if (setup.gone) await screen.findByText(/Studio is offline ·/);
  else await screen.findByRole('tablist', { name: /views$/ });
  return puts;
}

const switches = () => screen.queryAllByRole('switch', { name: 'Auto-merge' }) as HTMLButtonElement[];
const only = () => {
  expect(switches()).toHaveLength(1);
  return switches()[0];
};
const panel = () => screen.getByRole('tabpanel');
const own: MooredPR = { url: 'https://github.com/acme/api/pull/7', state: 'OPEN' } as MooredPR;
const reviewed = { ...own, url: 'https://github.com/acme/api/pull/9', reviewing: true } as MooredPR;
const withPR = (station: string | undefined, session: string, over: Partial<Ship> = {}) => ship(station, session, 'Nearby', { prs: [own], auto_merge: false, ...over } as Partial<Ship>);

test('a local ship with no PR shows one Auto-merge switch below its head, off', async () => {
  await open('/app/ships/am-1', [ship(SELF, 'am-1', 'Nearby', { auto_merge: false } as Partial<Ship>)]);
  const s = only();
  expect(s.getAttribute('aria-checked')).toBe('false');
  expect(panel().contains(s)).toBe(false);
});

test('a tap on the head switch sends one PUT with on and the merge token', async () => {
  const puts = await open('/app/ships/am-2', [ship(SELF, 'am-2', 'Nearby', { auto_merge: false } as Partial<Ship>)]);
  fireEvent.click(only());
  await waitFor(() => expect(puts).toHaveLength(1));
  expect(puts[0].path).toBe('/api/v1/ships/am-2/auto-merge');
  expect(JSON.parse(puts[0].body)).toEqual({ on: true });
  expect(puts[0].token).toBe(TOKEN);
  await waitFor(() => expect(only().getAttribute('aria-checked')).toBe('true'));
});

test('a refusal from the server shows as the head switch’s error and the switch stays off', async () => {
  await open('/app/ships/am-3', [ship(SELF, 'am-3', 'Nearby', { auto_merge: false } as Partial<Ship>)], '?fleet=zulu', {
    put: () => new Response(JSON.stringify({ error: 'this ship only reviews, so it has nothing to merge' }), { status: 409 }),
  });
  fireEvent.click(only());
  expect(await screen.findByText('this ship only reviews, so it has nothing to merge')).toBeTruthy();
  expect(only().getAttribute('aria-checked')).toBe('false');
});

test('a review-only ship shows no Auto-merge switch on any tab', async () => {
  await open('/app/ships/am-4', [withPR(SELF, 'am-4', { prs: [reviewed] })]);
  expect(switches()).toHaveLength(0);
  fireEvent.click(screen.getByRole('tab', { name: /^PR/ }));
  await waitFor(() => expect(screen.getByRole('tab', { name: /^PR/ }).getAttribute('aria-selected')).toBe('true'));
  expect(switches()).toHaveLength(0);
});

test('when a ship opens its first PR the switch leaves the head, so Conversation shows none', async () => {
  await open('/app/ships/am-5', [ship(SELF, 'am-5', 'Nearby', { auto_merge: false } as Partial<Ship>)]);
  only();
  ships.value = [withPR(SELF, 'am-5')];
  await waitFor(() => expect(switches()).toHaveLength(0));
});

test('a ship with its own PR shows exactly one switch, in the PR tab, when the PR tab is open', async () => {
  await open('/app/ships/am-6', [withPR(SELF, 'am-6')], '?fleet=zulu&tab=pr');
  const s = only();
  expect(within(panel()).getByRole('switch', { name: 'Auto-merge' })).toBe(s);
});

test('a ship that carries its own PR and one it reviews keeps its switch in the PR tab only', async () => {
  await open('/app/ships/am-7', [withPR(SELF, 'am-7', { prs: [own, reviewed] })], '?fleet=zulu&tab=pr');
  expect(within(panel()).getByRole('switch', { name: 'Auto-merge' })).toBe(only());
});

test('another station’s ship shows one switch and a tap goes to its station route', async () => {
  const puts = await open(`/app/stations/${STUDIO}/ships/am-8`, [ship(STUDIO, 'am-8', 'Faraway', { auto_merge: false } as Partial<Ship>)]);
  fireEvent.click(only());
  await waitFor(() => expect(puts).toHaveLength(1));
  expect(puts[0].path).toBe(`/api/v1/stations/${STUDIO}/ships/am-8/auto-merge`);
  expect(JSON.parse(puts[0].body)).toEqual({ on: true });
  expect(puts[0].token).toBe(TOKEN);
});

test('another station’s ship with its own PR still shows one switch, below the head, as it has no PR tab', async () => {
  await open(`/app/stations/${STUDIO}/ships/am-9`, [withPR(STUDIO, 'am-9')]);
  expect(panel().contains(only())).toBe(false);
});

test('another station’s review-only ship shows no switch', async () => {
  await open(`/app/stations/${STUDIO}/ships/am-10`, [withPR(STUDIO, 'am-10', { prs: [reviewed] })]);
  expect(switches()).toHaveLength(0);
});

test('an offline station’s ship page has no switch', async () => {
  offline.value = { [STUDIO]: {} };
  await open(`/app/stations/${STUDIO}/ships/am-11`, [ship(STUDIO, 'am-11', 'Faraway', { auto_merge: false } as Partial<Ship>)], '?fleet=zulu', { gone: true });
  expect(switches()).toHaveLength(0);
});

test('a station that needs an update disables the switch with that reason', async () => {
  await open(`/app/stations/${STUDIO}/ships/am-12`, [ship(STUDIO, 'am-12', 'Faraway', { auto_merge: false } as Partial<Ship>)], '?fleet=zulu', {
    paired: { [STUDIO]: { name: 'Studio', online: true, missing: ['fleet-relay'] } },
  });
  expect(only().disabled).toBe(true);
  expect(screen.getByText('Studio needs an update for this')).toBeTruthy();
});

test('off the Conversation tab the needs-update switch prints its own reason', async () => {
  await open(`/app/stations/${STUDIO}/ships/am-14`, [ship(STUDIO, 'am-14', 'Faraway', { auto_merge: false } as Partial<Ship>)], '?fleet=zulu&tab=agents', {
    paired: { [STUDIO]: { name: 'Studio', online: true, missing: ['fleet-relay'] } },
  });
  expect(only().disabled).toBe(true);
  expect(screen.getAllByText('Studio needs an update for this')).toHaveLength(1);
});

test('the head switch is one line: its hint stays as the description, not as visible text', async () => {
  await open('/app/ships/am-15', [ship(SELF, 'am-15', 'Nearby', { auto_merge: false } as Partial<Ship>)]);
  const s = only();
  const hint = document.getElementById(s.getAttribute('aria-describedby') ?? '');
  expect(hint?.textContent).toContain('Merges PRs this ship opened');
  expect(hint?.classList.contains('visually-hidden')).toBe(true);
});

test('a relayed refusal, a 502 that the station may need an update, shows as the switch’s error', async () => {
  await open(`/app/stations/${STUDIO}/ships/am-13`, [ship(STUDIO, 'am-13', 'Faraway', { auto_merge: false } as Partial<Ship>)], '?fleet=zulu', {
    put: () => new Response(JSON.stringify({ error: 'Studio may need an update' }), { status: 502 }),
  });
  fireEvent.click(only());
  expect(await screen.findByText('Studio may need an update')).toBeTruthy();
  expect(only().getAttribute('aria-checked')).toBe('false');
});
