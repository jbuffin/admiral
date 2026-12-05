// The ships socket keeps each station's order sources apart, stamped with the station that sent them.
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ATTIC, FakeSocket, SELF, STUDIO } from './testRemoteFleets';

let link: typeof import('./shipsLink');
let stop = () => {};
const socket = () => FakeSocket.all[FakeSocket.all.length - 1];

beforeEach(async () => {
  vi.resetModules();
  vi.stubGlobal('location', new URL('http://admiral.test/app/inbox'));
  vi.stubGlobal('WebSocket', FakeSocket);
  (await import('./shipAddress')).thisStation.value = SELF;
  link = await import('./shipsLink');
  stop = link.watchShips();
  socket().onopen?.();
  link.openRemoteFleet(STUDIO, 'zulu');
  link.openRemoteFleet(ATTIC, 'zulu');
});

afterEach(() => {
  stop();
  FakeSocket.all = [];
  vi.unstubAllGlobals();
});

const src = (key: string, extra: Record<string, unknown> = {}) => ({ key, fleet: 'zulu', ...extra });
const from = (station: string | undefined, ...list: Record<string, unknown>[]) => socket().receive({ type: 'sources', station, sources: list });
const opened = (station: string, fleet = 'zulu') => socket().receive({ type: 'fleet_opened', station, fleet });
/** A station's whole answer to an open. */
const answer = (station: string, ...list: Record<string, unknown>[]) => {
  from(station, ...list);
  opened(station);
};
const studioKeys = () => link.remoteSources.value[STUDIO]?.map((s) => s.key);

test("stamps another station's sources with the station the message names, whatever a source claims", () => {
  answer(STUDIO, src('orders'), src('deploys', { station: ATTIC }));
  expect(link.remoteSources.value[STUDIO].map((s) => s.station)).toEqual([STUDIO, STUDIO]);
});

test("drops a station's sources when its fleet is closed, and takes no more of them", () => {
  answer(STUDIO, src('orders'));
  answer(ATTIC, src('orders'));
  link.closeRemoteFleet(STUDIO, 'zulu');
  from(STUDIO, src('orders'));
  expect(Object.keys(link.remoteSources.value)).toEqual([ATTIC]);
  expect(socket().sent).toContainEqual({ type: 'fleet_close', station: STUDIO, fleet: 'zulu' });
});

test("shows a station's sources only once it says the fleet open here is the one it opened", () => {
  link.closeRemoteFleet(STUDIO, 'zulu');
  link.openRemoteFleet(STUDIO, 'yankee');
  from(STUDIO, src('orders'));
  opened(STUDIO, 'zulu');
  expect(studioKeys()).toBeUndefined();

  from(STUDIO, src('deploys', { fleet: 'yankee' }), src('orders'));
  expect(studioKeys()).toBeUndefined();
  opened(STUDIO, 'yankee');
  expect(studioKeys()).toEqual(['deploys']);
});

test("replaces only that station's sources with its next message", () => {
  from(undefined, src('gh'));
  answer(STUDIO, src('orders'));
  from(STUDIO, src('deploys'));
  expect(studioKeys()).toEqual(['deploys']);
  expect(link.sources.value.map((s) => s.key)).toEqual(['gh']);
});

test("counts this station's sources as loaded only on its own message, and leaves another station's alone", () => {
  answer(STUDIO, src('orders'));
  expect(link.sourcesLoaded.value).toBe(false);
  from(SELF, src('gh'));
  expect(link.sourcesLoaded.value).toBe(true);
  expect(studioKeys()).toEqual(['orders']);
});

test("keeps another station's sources across a reconnect until its next snapshot", () => {
  answer(STUDIO, src('orders'));
  link.retryShips();
  socket().onopen?.();
  link.openRemoteFleet(STUDIO, 'zulu');
  expect(studioKeys()).toEqual(['orders']);
});
