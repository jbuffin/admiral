// When a dropped terminal of another station's ship reconnects, stops or waits.
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { BridgeLink } from '../bridgeLink';
import { bridgeSocketPath, thisStation, type ShipAddress } from './shipAddress';
import { probeRemoteShip, ships, shipsFresh } from './shipsLink';
import { FakeSocket, SELF, ship, STUDIO } from './testStations';

const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null };
const there: ShipAddress = { station: STUDIO, session: 's-1' };
let answer: () => Response;
let links: BridgeLink[];

beforeEach(() => {
  vi.useFakeTimers();
  FakeSocket.all = [];
  links = [];
  // The opened station lists none of the other's ships on this route.
  answer = () => new Response(JSON.stringify({ ships: [] }));
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('location', { protocol: 'http:', host: 'admiral.test' });
  vi.stubGlobal('fetch', async () => answer());
  thisStation.value = SELF;
  shipsFresh.value = true;
});
afterEach(() => {
  links.forEach((l) => l.close());
  ships.value = [];
  shipsFresh.value = false;
  thisStation.value = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function drop(crew?: string) {
  const gone = vi.fn();
  const signedOut = vi.fn();
  links.push(new BridgeLink('s-1', { state() {}, join() {}, output() {}, size() {}, dims: () => ({ cols: 80, rows: 24 }), gone, signedOut, path: bridgeSocketPath(there, crew), probe: () => probeRemoteShip(there, crew) }, crew));
  FakeSocket.all[0].drop();
  return { gone, signedOut };
}
const wait = (ms = 1000) => vi.advanceTimersByTimeAsync(ms);
const urls = () => FakeSocket.all.map((s) => s.url);
const at = (crew = '') => `ws://admiral.test/ws/v1/stations/${STUDIO}/bridge/s-1${crew}`;

test.each([
  ['ship', undefined, ''],
  ['crew boat', 'scout', '/crew/scout'],
])('a dropped terminal of a %s its station still lists reconnects through the opened station', async (_, crew, under) => {
  ships.value = [ship(STUDIO, 's-1', 'Faraway', { crew: [boat] })];
  const { gone } = drop(crew);
  await wait();
  expect(urls()).toEqual([at(under), at(under)]);
  expect(gone).not.toHaveBeenCalled();
});

test('a ship its station no longer lists is gone, though this station has one of the same session', async () => {
  ships.value = [ship(SELF, 's-1', 'Nearby')];
  answer = () => new Response(JSON.stringify({ ships: [{ session: 's-1' }] }));
  const { gone } = drop();
  await wait();
  expect(gone).toHaveBeenCalledTimes(1);
  expect(FakeSocket.all).toHaveLength(1);
});

test('a boat that left the remote ship is gone, though a local ship of the session has one of the same name', async () => {
  ships.value = [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby', { crew: [boat] })];
  answer = () => new Response(JSON.stringify({ ships: [{ session: 's-1', crew: [boat] }] }));
  const { gone } = drop('scout');
  await wait();
  expect(gone).toHaveBeenCalledTimes(1);
  expect(FakeSocket.all).toHaveLength(1);
});

test('while the ships socket is down the link keeps retrying instead of trusting the list it holds', async () => {
  ships.value = [ship(STUDIO, 's-1', 'Faraway')];
  shipsFresh.value = false;
  const { gone } = drop();
  await wait();
  ships.value = [];
  await wait(2000);
  expect(FakeSocket.all).toHaveLength(1);
  expect(gone).not.toHaveBeenCalled();

  ships.value = [ship(STUDIO, 's-1', 'Faraway')];
  shipsFresh.value = true;
  await wait(4000);
  expect(urls()).toEqual([at(), at()]);
});

test('a server that does not answer is retried, and one that refuses the sign-in ends the link', async () => {
  ships.value = [ship(STUDIO, 's-1', 'Faraway')];
  answer = () => new Response('', { status: 503 });
  const { signedOut } = drop();
  await wait();
  expect(FakeSocket.all).toHaveLength(1);

  answer = () => new Response('', { status: 401 });
  await wait(2000);
  expect(signedOut).toHaveBeenCalledTimes(1);
  expect(FakeSocket.all).toHaveLength(1);
});
