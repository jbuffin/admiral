// Until this station's ID is known, no notification is closed and a tapped push waits.
import { afterEach, expect, it, vi } from 'vitest';
import { watchPush } from './pushLink';
import { loc } from './router';
import { peekPath, thisStation } from './shipAddress';
import { completeItems, completeShips, inboxFresh, inboxItems, paired, ships, shipsFresh, shipsLink } from './shipsLink';
import { staleNotices } from './staleNotices';
import { SELF, ship } from './testStations';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  const push = encodeURIComponent(JSON.stringify({ target: 'peek', session: 's1' }));
  const location = { pathname: '/app/inbox', search: `?push=${push}` };
  const move = (_: unknown, __: string, url: string) => {
    const to = new URL(url, 'http://admiral.test');
    Object.assign(location, { pathname: to.pathname, search: to.search });
  };
  vi.stubGlobal('location', location);
  vi.stubGlobal('history', { pushState: move, replaceState: move });
  vi.stubGlobal('addEventListener', () => {});
  vi.stubGlobal('navigator', {});
});

const needs = ship(SELF, 's1', 'Nearby', { status: 'needs_you', reason: 'permission:Bash' });

afterEach(() => {
  thisStation.value = '';
  ships.value = [];
  shipsFresh.value = false;
  inboxFresh.value = false;
  completeShips.value = [];
  completeItems.value = [];
  paired.value = null;
  vi.stubGlobal('navigator', {});
});

it('closes no notification of a ship it cannot yet tell is this station’s', () => {
  const note = { data: { target: 'peek', session: 's1' } };
  expect(staleNotices([note], { ships: [needs], items: [] })).toEqual([]);
});

it('holds a tapped push until this station’s ID arrives, then opens the ship’s stop', () => {
  ships.value = [needs];
  shipsLink.value = 'open';
  shipsFresh.value = true;
  inboxFresh.value = true;
  const stop = watchPush();
  expect(loc.value.path).toBe('/app/inbox');
  expect(loc.value.search).toContain('push=');
  thisStation.value = SELF;
  expect(loc.value.path).toBe(peekPath({ session: 's1' }));
  stop();
});

it('closes another station’s notice when its empty lists are held whole', async () => {
  const there = 'b'.repeat(32);
  const close = vi.fn();
  const note = { data: { target: 'peek', station: there, session: 's1', item: 'q-1' }, close };
  const registration = { getNotifications: () => Promise.resolve([note]) };
  vi.stubGlobal('navigator', { serviceWorker: { getRegistration: () => Promise.resolve(registration), addEventListener: () => {}, removeEventListener: () => {} } });
  vi.stubGlobal('ServiceWorker', class {});
  thisStation.value = SELF;
  shipsLink.value = 'open';
  shipsFresh.value = true;
  inboxFresh.value = true;
  paired.value = [there];
  // The tapped push in the address belongs to the test above, whichever runs first.
  const { search } = location;
  location.search = '';
  const stop = watchPush();
  location.search = search;
  completeShips.value = [there];
  completeItems.value = [there];
  inboxItems.value = [];
  await vi.waitFor(() => expect(close).toHaveBeenCalled());
  stop();
});
