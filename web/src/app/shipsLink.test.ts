import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Ship } from './api';
import { thisStation } from './shipAddress';
import { inboxItems, openRemoteFleet, remoteSources, retryShips, servedAttention, servedBadge, ships, shipsLink, sources, sourcesLoaded, watchShips, chats, sessionHost, completeItems, completeShips } from './shipsLink';

class FakeSocket extends EventTarget {
  static all: FakeSocket[] = [];
  onopen: ((e: Event) => void) | null = null;
  onmessage: ((e: MessageEvent) => void) | null = null;
  onclose: ((e: Event) => void) | null = null;
  onerror: ((e: Event) => void) | null = null;
  closed = false;
  constructor(public url: string) {
    super();
    FakeSocket.all.push(this);
  }
  close() {
    this.closed = true;
  }
  private fire(type: string, e: Event, on: ((e: Event) => void) | null) {
    on?.call(this, e);
    this.dispatchEvent(e);
    return type;
  }
  open() {
    this.fire('open', new Event('open'), this.onopen);
  }
  send(msg: unknown) {
    const e = new MessageEvent('message', { data: JSON.stringify(msg) });
    this.fire('message', e, this.onmessage as ((e: Event) => void) | null);
  }
  drop() {
    this.fire('close', new Event('close'), this.onclose);
  }
}

const ship = (name: string, status: Ship['status'], tail = ''): Ship => ({
  session: `s-${name}`,
  name,
  fleet: 'zulu',
  harness: 'claude',
  status,
  order_id: '',
  title: '',
  tail,
  fleet_color: '',
  launched: '',
  crew_live: 0,
  dir: '',
  repo: '',
  exit_code: null,
  exit_signal: null,
  crew: [],
});

let fetches: string[];
let probeAnswer: () => Promise<Response>;
let stop: () => void;

beforeEach(() => {
  vi.useFakeTimers();
  FakeSocket.all = [];
  fetches = [];
  probeAnswer = async () => new Response(JSON.stringify({ ships: [] }), { status: 200 });
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('location', { protocol: 'http:', host: 'admiral.test' });
  vi.stubGlobal('fetch', (input: string | URL | Request) => {
    fetches.push(String(input));
    return probeAnswer();
  });
  ships.value = [];
  servedAttention.value = null;
  servedBadge.value = null;
});

afterEach(() => {
  thisStation.value = '';
  stop?.();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const sockets = () => FakeSocket.all;
const last = () => {
  expect(FakeSocket.all, 'sockets opened').not.toHaveLength(0);
  return FakeSocket.all[FakeSocket.all.length - 1];
};
const tick = (ms: number) => vi.advanceTimersByTimeAsync(ms);

describe('watchShips', () => {
  it('opens the versioned socket and takes the ships of each message', () => {
    stop = watchShips();
    expect(sockets().map((s) => s.url)).toEqual(['ws://admiral.test/ws/v1']);
    last().open();
    expect(shipsLink.value).toBe('open');

    last().send({ type: 'ships', ships: [ship('a', 'needs_you', 'Which branch?')] });
    expect(ships.value.map((s) => [s.name, s.status, s.tail])).toEqual([['a', 'needs_you', 'Which branch?']]);

    last().send({ type: 'ships', ships: [ship('a', 'underway', 'Reading main.go')] });
    expect(ships.value.map((s) => [s.name, s.status, s.tail])).toEqual([['a', 'underway', 'Reading main.go']]);
  });

  it('takes which stations are held whole from each list, and none from a message that does not say', () => {
    stop = watchShips();
    last().open();
    const there = 'b'.repeat(32);
    last().send({ type: 'ships', ships: [], complete_stations: [there] });
    last().send({ type: 'inbox', items: [], complete_stations: [there] });
    expect([completeShips.value, completeItems.value]).toEqual([[there], [there]]);
    last().send({ type: 'ships', ships: [] });
    last().send({ type: 'inbox', items: [] });
    expect([completeShips.value, completeItems.value]).toEqual([[], []]);
  });

  it('ignores a message that is not the ships', () => {
    stop = watchShips();
    last().open();
    last().send({ type: 'ships', ships: [ship('a', 'underway')] });
    last().send({ type: 'inbox', items: [] });
    expect(ships.value.map((s) => s.name)).toEqual(['a']);
  });

  it('keeps the items of each inbox message, replacing the last, and leaves the ships alone', () => {
    stop = watchShips();
    last().open();
    expect(inboxItems.value).toEqual([]);
    last().send({ type: 'ships', ships: [ship('a', 'underway')] });
    last().send({ type: 'inbox', items: [{ id: 'q-1', session: 's-a' }, { id: 'r-1', session: 's-a' }] });
    expect(inboxItems.value.map((i) => i.id)).toEqual(['q-1', 'r-1']);
    last().send({ type: 'inbox', items: [{ id: 'r-1', session: 's-a' }] });
    expect(inboxItems.value.map((i) => i.id)).toEqual(['r-1']);
    expect(ships.value.map((s) => s.name)).toEqual(['a']);
  });

  it("keeps each fleet's chat apart: a chat message replaces only its own fleet's, and leaves the ships alone", () => {
    chats.value = {};
    stop = watchShips();
    last().open();
    last().send({ type: 'ships', ships: [ship('a', 'underway')] });
    last().send({ type: 'chat', fleet: 'alpha', running: true, state: 'idle', messages: [{ id: 'u-1', kind: 'message', role: 'user', text: 'alpha one', at: '' }], questions: [] });
    last().send({ type: 'chat', fleet: 'beta', running: true, state: 'idle', messages: [{ id: 'u-9', kind: 'message', role: 'user', text: 'beta one', at: '' }], questions: [] });
    expect(Object.keys(chats.value).sort()).toEqual(['alpha', 'beta']);
    expect(chats.value.alpha.messages.map((m) => m.text)).toEqual(['alpha one']);
    last().send({ type: 'chat', fleet: 'alpha', running: true, state: 'working', messages: [], questions: [] });
    expect(chats.value.alpha.state).toBe('working');
    expect(chats.value.beta.messages.map((m) => m.text)).toEqual(['beta one']);
    expect(ships.value.map((s) => s.name)).toEqual(['a']);
  });

  it("keeps another station's chat apart from the local fleet of the same key", () => {
    chats.value = {};
    thisStation.value = '0123456789abcdef0123456789abcdef';
    stop = watchShips();
    last().open();
    const said = (text: string) => ({ type: 'chat', fleet: 'alpha', running: true, state: 'idle', messages: [{ id: text, kind: 'message', role: 'user', text, at: '' }], questions: [] });
    last().send(said('from here'));
    last().send({ ...said('from away'), station: 'fedcba9876543210fedcba9876543210' });
    expect(chats.value.alpha.messages.map((m) => m.text)).toEqual(['from here']);
    expect(chats.value['fedcba9876543210fedcba9876543210:alpha']?.messages.map((m) => m.text)).toEqual(['from away']);
  });

  it("keeps another station's sources apart, replacing that station's list whole", () => {
    const AWAY = 'fedcba9876543210fedcba9876543210';
    thisStation.value = '0123456789abcdef0123456789abcdef';
    sources.value = [];
    sourcesLoaded.value = false;
    remoteSources.value = {};
    stop = watchShips();
    last().open();
    const keys = (list: { key: string }[] | undefined) => list?.map((s) => s.key);

    openRemoteFleet(AWAY, 'alpha');
    last().send({ type: 'sources', station: AWAY, sources: [{ key: 'far', fleet: 'alpha' }] });
    last().send({ type: 'fleet_opened', station: AWAY, fleet: 'alpha' });
    expect(sources.value).toEqual([]);
    expect(sourcesLoaded.value).toBe(false);
    expect(keys(remoteSources.value[AWAY])).toEqual(['far']);

    last().send({ type: 'sources', sources: [{ key: 'near' }] });
    expect(sourcesLoaded.value).toBe(true);
    last().send({ type: 'sources', station: AWAY, sources: [{ key: 'farther', fleet: 'alpha' }] });
    expect(keys(sources.value)).toEqual(['near']);
    expect(keys(remoteSources.value[AWAY])).toEqual(['farther']);
  });

  it("takes sources named with this station's own id as its own", () => {
    thisStation.value = '0123456789abcdef0123456789abcdef';
    sources.value = [];
    sourcesLoaded.value = false;
    remoteSources.value = {};
    stop = watchShips();
    last().open();
    last().send({ type: 'sources', station: thisStation.value, sources: [{ key: 'near' }] });
    expect(sources.value.map((s) => s.key)).toEqual(['near']);
    expect(sourcesLoaded.value).toBe(true);
    expect(remoteSources.value).toEqual({});
  });

  it('holds no session host state until the server reports one, and then the latest', () => {
    stop = watchShips();
    last().open();
    expect(sessionHost.value).toBeNull();

    last().send({ type: 'session_host', host: { state: 'outdated', version: '0.9.0', ships: 2 } });
    expect(sessionHost.value).toEqual({ state: 'outdated', version: '0.9.0', ships: 2 });

    last().send({ type: 'session_host', host: { state: 'ok', version: '1.0.0', ships: 0 } });
    expect(sessionHost.value?.state).toBe('ok');
  });

  it('holds no attention count until the server serves one, and then the latest, 0 included', () => {
    stop = watchShips();
    last().open();
    last().send({ type: 'ships', ships: [ship('a', 'needs_you')] });
    expect(servedAttention.value).toBeNull();
    last().send({ type: 'attention', count: 2 });
    expect(servedAttention.value).toBe(2);
    last().send({ type: 'attention', count: 0 });
    expect(servedAttention.value).toBe(0);
  });

  it('takes the badge count beside the count, 0 included, and holds none after a message without one', () => {
    stop = watchShips();
    last().open();
    last().send({ type: 'attention', count: 3, badge: 2 });
    expect([servedAttention.value, servedBadge.value]).toEqual([3, 2]);
    last().send({ type: 'attention', count: 3, badge: 0 });
    expect([servedAttention.value, servedBadge.value]).toEqual([3, 0]);
    last().send({ type: 'attention', count: 4 });
    expect([servedAttention.value, servedBadge.value]).toEqual([4, null]);
  });

  it('ignores an attention count that is negative or not a whole number', () => {
    stop = watchShips();
    last().open();
    last().send({ type: 'attention', count: 2 });
    last().send({ type: 'attention', count: -1 });
    last().send({ type: 'attention', count: 1.5 });
    expect(servedAttention.value).toBe(2);
  });

  it('keeps the last served attention count across a reconnect until the new connection serves one', async () => {
    stop = watchShips();
    last().open();
    last().send({ type: 'attention', count: 3 });
    last().drop();
    expect(servedAttention.value).toBe(3);
    await tick(1000);
    last().open();
    expect(servedAttention.value).toBe(3);
    last().send({ type: 'attention', count: 1 });
    expect(servedAttention.value).toBe(1);
  });

  it('uses wss on an https page', () => {
    vi.stubGlobal('location', { protocol: 'https:', host: 'admiral.test' });
    stop = watchShips();
    expect(last().url).toBe('wss://admiral.test/ws/v1');
  });

  it('probes /api/v1/ships after 1 s, then reopens the socket', async () => {
    stop = watchShips();
    last().open();
    last().drop();
    expect(shipsLink.value).toBe('reconnecting');

    await tick(999);
    expect(fetches).toEqual([]);
    await tick(1);
    expect(fetches).toEqual(['/api/v1/ships']);
    expect(sockets()).toHaveLength(2);
    expect(last().url).toBe('ws://admiral.test/ws/v1');
  });

  it('waits 1, 2, 4, 8 and then 10 s while the probe finds the server down, and starts over once it is open', async () => {
    probeAnswer = () => Promise.reject(new TypeError('connection refused'));
    stop = watchShips();
    last().open();
    last().drop();

    let probes = 0;
    for (const wait of [1000, 2000, 4000, 8000, 10000, 10000]) {
      await tick(wait - 1);
      expect(fetches, `before ${wait} ms`).toHaveLength(probes);
      await tick(1);
      probes++;
      expect(fetches, `at ${wait} ms`).toHaveLength(probes);
    }
    expect(sockets()).toHaveLength(1);

    probeAnswer = async () => new Response(JSON.stringify({ ships: [] }), { status: 200 });
    await tick(10000);
    expect(sockets()).toHaveLength(2);
    last().open();
    expect(shipsLink.value).toBe('open');
    last().drop();

    const before = fetches.length;
    await tick(999);
    expect(fetches).toHaveLength(before);
    await tick(1);
    expect(fetches).toHaveLength(before + 1);
  });

  it('stops as signed out when the probe answers 401', async () => {
    probeAnswer = async () => new Response('', { status: 401 });
    stop = watchShips();
    last().open();
    last().drop();
    await tick(1000);

    expect(shipsLink.value).toBe('signed-out');
    await tick(60_000);
    expect(fetches).toHaveLength(1);
    expect(sockets()).toHaveLength(1);
  });

  it('says the Mac cannot be reached when the probe fails to connect, and keeps probing', async () => {
    probeAnswer = () => Promise.reject(new TypeError('Load failed'));
    stop = watchShips();
    last().drop();
    await tick(1000);
    expect(shipsLink.value).toBe('unreachable');
    await tick(2000);
    expect(fetches).toHaveLength(2);
    expect(shipsLink.value).toBe('unreachable');
  });

  it('does not say unreachable when the server answers with an error', async () => {
    probeAnswer = async () => new Response('', { status: 500 });
    stop = watchShips();
    last().drop();
    await tick(1000);
    expect(shipsLink.value).toBe('reconnecting');
  });

  it('probes at once on retry and connects when the server answers', async () => {
    probeAnswer = () => Promise.reject(new TypeError('Load failed'));
    stop = watchShips();
    last().drop();
    await tick(1000);
    expect(shipsLink.value).toBe('unreachable');

    probeAnswer = async () => new Response(JSON.stringify({ ships: [] }), { status: 200 });
    const before = fetches.length;
    retryShips();
    await tick(0);
    expect(fetches).toHaveLength(before + 1);
    expect(sockets()).toHaveLength(2);
    last().open();
    expect(shipsLink.value).toBe('open');
  });

  it('opens one socket however often Retry is tapped while it connects', async () => {
    probeAnswer = () => Promise.reject(new TypeError('Load failed'));
    stop = watchShips();
    last().drop();
    await tick(1000);
    probeAnswer = async () => new Response(JSON.stringify({ ships: [] }), { status: 200 });
    retryShips();
    retryShips();
    await tick(0);
    retryShips();
    await tick(0);
    expect(sockets()).toHaveLength(2);
    last().open();
    expect(shipsLink.value).toBe('open');
  });

  it('stays unreachable when a retry still cannot connect', async () => {
    probeAnswer = () => Promise.reject(new TypeError('Load failed'));
    stop = watchShips();
    last().drop();
    await tick(1000);
    retryShips();
    await tick(0);
    expect(shipsLink.value).toBe('unreachable');
    expect(sockets()).toHaveLength(1);
  });

  it('closes its socket and stops retrying when stopped', async () => {
    stop = watchShips();
    const first = last();
    first.open();
    stop();
    expect(first.closed).toBe(true);

    first.drop();
    await tick(60_000);
    expect(fetches).toEqual([]);
    expect(sockets()).toHaveLength(1);
  });
});
