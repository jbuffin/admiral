// Until this station's ID is known, no notification is closed and a tapped push waits.
import { afterEach, expect, it, vi } from 'vitest';
import { watchPush } from './pushLink';
import { loc } from './router';
import { peekPath, thisStation } from './shipAddress';
import { inboxFresh, ships, shipsFresh, shipsLink } from './shipsLink';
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
