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
});

afterEach(() => {
  stop();
  FakeSocket.all = [];
  vi.unstubAllGlobals();
});

const src = (key: string, extra: Record<string, unknown> = {}) => ({ key, fleet: 'zulu', ...extra });
const from = (station: string | undefined, ...list: Record<string, unknown>[]) => socket().receive({ type: 'sources', station, sources: list });
const studioKeys = () => link.remoteSources.value[STUDIO]?.map((s) => s.key);

test("stamps another station's sources with the station the message names, whatever a source claims", () => {
  from(STUDIO, src('orders'), src('deploys', { station: ATTIC }));
  expect(link.remoteSources.value[STUDIO].map((s) => s.station)).toEqual([STUDIO, STUDIO]);
});

test("drops a station's sources when its fleet is closed", () => {
  from(STUDIO, src('orders'));
  from(ATTIC, src('orders'));
  link.sendShips({ type: 'fleet_close', station: STUDIO, fleet: 'zulu' });
  expect(Object.keys(link.remoteSources.value)).toEqual([ATTIC]);
});

test("replaces only that station's sources with its next message", () => {
  from(undefined, src('gh'));
  from(STUDIO, src('orders'));
  from(STUDIO, src('deploys'));
  expect(studioKeys()).toEqual(['deploys']);
  expect(link.sources.value.map((s) => s.key)).toEqual(['gh']);
});

test("counts this station's sources as loaded only on its own message, and leaves another station's alone", () => {
  from(STUDIO, src('orders'));
  expect(link.sourcesLoaded.value).toBe(false);
  from(SELF, src('gh'));
  expect(link.sourcesLoaded.value).toBe(true);
  expect(studioKeys()).toEqual(['orders']);
});

test("keeps another station's sources across a reconnect until its next snapshot", () => {
  from(STUDIO, src('orders'));
  link.retryShips();
  socket().onopen?.();
  expect(studioKeys()).toEqual(['orders']);
});
