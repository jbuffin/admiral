// A ship's routes, API paths and keys, for this station and another.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { addressOfKey, bridgeSocketPath, chatPeekOf, chatBridgeSocketPath, chatPeekPath, itemApi, loadStation, peekOf, peekPath, shipAddressOf, shipApi, shipKey, shipPath, thisStation } from './shipAddress';

const HERE = 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1';
const THERE = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';

beforeEach(() => {
  thisStation.value = HERE;
});
afterEach(() => {
  thisStation.value = '';
  vi.unstubAllGlobals();
});

// Absent, and named by this station's own ID.
const here = [{ session: 's-abc' }, { station: HERE, session: 's-abc' }];
const there = { station: THERE, session: 's-abc' };

describe('this station', () => {
  it('is unknown until the version answer names it', async () => {
    thisStation.value = '';
    let body: unknown = { version: 'dev' };
    const urls: string[] = [];
    vi.stubGlobal('fetch', async (url: string) => {
      urls.push(url);
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
    });
    await loadStation();
    expect(thisStation.value).toBe('');
    body = { version: 'dev', station: { id: HERE, name: 'Mac Studio' } };
    await loadStation();
    expect(urls).toEqual(['/api/v1/version', '/api/v1/version']);
    expect(thisStation.value).toBe(HERE);
  });

  it('reads its own ID in a path as another station until the ID is known', () => {
    thisStation.value = '';
    const path = `/app/stations/${HERE}/ships/s-abc`;
    expect(shipAddressOf(path)).toEqual({ station: HERE, session: 's-abc' });
    thisStation.value = HERE;
    expect(shipAddressOf(path)).toEqual({ session: 's-abc' });
  });
});

describe('the ship route', () => {
  it('is today’s path for this station and sits under the station for another', () => {
    for (const a of here) expect(shipPath(a)).toBe('/app/ships/s-abc');
    expect(shipPath(there)).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc');
  });

  it('parses both forms', () => {
    expect(shipAddressOf('/app/ships/s-abc/')).toEqual({ session: 's-abc' });
    expect(shipAddressOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc')).toEqual(there);
    expect(shipAddressOf('/app/stations/a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1/ships/s-abc')).toEqual({ session: 's-abc' });
  });

  it('escapes a session holding a slash, a percent sign, a space or unicode, and reads it back', () => {
    const session = 'a b/c%é';
    expect(shipPath({ session })).toBe('/app/ships/a%20b%2Fc%25%C3%A9');
    expect(shipPath({ station: THERE, session })).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/a%20b%2Fc%25%C3%A9');
    expect(shipAddressOf(shipPath({ session }))).toEqual({ session });
    expect(shipAddressOf(shipPath({ station: THERE, session }))).toEqual({ station: THERE, session });
  });

  it('names no ship for bad encoding or another shape of path', () => {
    expect(shipAddressOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc')).not.toBeNull();
    for (const p of ['/app/ships/%E0%A4%A', '/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/%E0%A4%A', '/app/stations/%E0%A4%A/ships/s-abc', '/app/ships', '/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2', '/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships', '/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc/more', '/app/ships/s-abc/more', '/app/inbox/s-abc']) {
      expect(shipAddressOf(p), p).toBeNull();
    }
  });
});

describe('the Peek routes', () => {
  it('keeps this station’s Inbox paths and puts another station’s under it', () => {
    for (const a of here) expect(peekPath({ ...a, item: 'q-1' })).toBe('/app/inbox/s-abc/item/q-1');
    expect(peekPath(there)).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc');
    expect(peekPath({ ...there, crew: 'scout' })).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/crew/scout');
    expect(peekPath({ ...there, item: 'q 1' })).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/item/q%201');
    expect(peekPath({ ...there, merge: true })).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/merge');
    expect(peekPath({ ...there, rereview: true })).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/rereview');
  });

  it('parses another station’s Inbox path, normalizing this station’s ID away', () => {
    expect(peekOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/item/q-1')).toEqual({ ...there, item: 'q-1' });
    expect(peekOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/merge')).toEqual({ ...there, merge: true });
    expect(peekOf('/app/stations/a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1/inbox/s-abc/crew/scout')).toEqual({ session: 's-abc', crew: 'scout' });
    expect(peekOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/a%2Fb')).toBeNull();
    expect(peekOf('/app/stations/%E0%A4%A/inbox/s-abc')).toBeNull();
  });

  it('does the same for the chat’s Peek', () => {
    for (const a of here) expect(chatPeekPath('harbor', a, 'q-1')).toBe('/app/chat/harbor/item/s-abc/q-1');
    expect(chatPeekPath('harbor', there, 'q-1')).toBe('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/chat/harbor/item/s-abc/q-1');
    expect(chatPeekOf('/app/chat/harbor/item/s-abc/q-1')).toEqual({ fleet: 'harbor', session: 's-abc', item: 'q-1' });
    expect(chatPeekOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/chat/harbor/item/s-abc/q-1')).toEqual({ ...there, fleet: 'harbor', item: 'q-1' });
    expect(chatPeekOf('/app/stations/a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1/chat/harbor/item/s-abc/q-1')).toEqual({ fleet: 'harbor', session: 's-abc', item: 'q-1' });
    expect(chatPeekOf('/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/chat/harbor/item/a%2Fb/q-1')).toBeNull();
  });
});

describe('a station segment that is not 32 lowercase hex characters', () => {
  it.each(['b', 'B2'.repeat(16), `${'b2'.repeat(15)}b`, `${'b2'.repeat(16)}b`, '..'])('%s names nothing', (station) => {
    expect(shipAddressOf(`/app/stations/${station}/ships/s-abc`)).toBeNull();
    expect(peekOf(`/app/stations/${station}/inbox/s-abc`)).toBeNull();
    expect(chatPeekOf(`/app/stations/${station}/chat/harbor/item/s-abc/q-1`)).toBeNull();
  });
});

describe('API and socket paths', () => {
  it('builds a ship’s API path, to follow /api/v1', () => {
    for (const a of here) expect(shipApi(a)).toBe('/ships/s-abc');
    expect(shipApi({ session: 'a b/c' }, '/stop')).toBe('/ships/a%20b%2Fc/stop');
    expect(shipApi(there)).toBe('/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc');
    expect(shipApi(there, '/pr?url=x')).toBe('/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc/pr?url=x');
  });

  it('builds an Inbox item’s API path, escaping the id', () => {
    for (const a of here) expect(itemApi(a, 'q 1/2', '/answer')).toBe('/inbox/s-abc/q%201%2F2/answer');
    expect(itemApi(there, 'q-1')).toBe('/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/q-1');
  });

  it('builds the bridge socket of a ship and of its crew boat', () => {
    for (const a of here) expect(bridgeSocketPath(a)).toBe('/ws/v1/bridge/s-abc');
    expect(bridgeSocketPath({ session: 's-abc' }, 'mate 2')).toBe('/ws/v1/bridge/s-abc/crew/mate%202');
    expect(bridgeSocketPath({ session: 's-abc' }, '')).toBe('/ws/v1/bridge/s-abc/crew/');
    expect(bridgeSocketPath(there)).toBe('/ws/v1/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/bridge/s-abc');
    expect(bridgeSocketPath(there, 'mate')).toBe('/ws/v1/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/bridge/s-abc/crew/mate');
  });

  it('builds AdmiralBot’s terminal socket, keeping the local path for a fleet addressed by this station', () => {
    expect(chatBridgeSocketPath(undefined, 'alpha')).toBe('/ws/v1/bridge/_chat-alpha');
    expect(chatBridgeSocketPath(HERE, 'alpha')).toBe('/ws/v1/bridge/_chat-alpha');
    expect(chatBridgeSocketPath('b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2', 'a b')).toBe('/ws/v1/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/chat/a%20b/bridge');
  });
});

describe('a path for a station that is not 32 lowercase hex characters', () => {
  const builders: [string, (station: string) => string][] = [
    ['shipApi', (station) => shipApi({ station, session: 's-abc' }, '/stop')],
    ['itemApi', (station) => itemApi({ station, session: 's-abc' }, 'q-1')],
    ['shipPath', (station) => shipPath({ station, session: 's-abc' })],
    ['peekPath', (station) => peekPath({ station, session: 's-abc' })],
    ['chatPeekPath', (station) => chatPeekPath('harbor', { station, session: 's-abc' }, 'q-1')],
    ['bridgeSocketPath', (station) => bridgeSocketPath({ station, session: 's-abc' })],
  ];

  it.each(builders)('is never built by %s', (_, build) => {
    expect(() => build(THERE)).not.toThrow();
    for (const station of ['..', 'a/../..', 'studio', 'B2'.repeat(16)]) expect(() => build(station), station).toThrow('not a station id');
  });
});

describe('the ship key', () => {
  it('is the bare session for this station’s ship', () => {
    for (const a of here) expect(shipKey(a)).toBe('s-abc');
    expect(addressOfKey('s-abc')).toEqual({ session: 's-abc' });
  });

  it('tells two stations’ ships of one session apart, and from this station’s, and reads back', () => {
    expect(shipKey(there)).toBe('b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2:s-abc');
    expect(shipKey({ station: 'c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3', session: 's-abc' })).toBe('c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3:s-abc');
    expect(addressOfKey('b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2:s-abc')).toEqual(there);
  });

  it('reads a station only from a prefix of 32 lowercase hex characters and a colon', () => {
    // tmux allows a colon in a session name.
    for (const session of ['x:y', `${'b2'.repeat(15)}b:y`, `${'b2'.repeat(16)}b:y`, `${'B2'.repeat(16)}:y`]) {
      expect(shipKey({ session }), session).toBe(session);
      expect(addressOfKey(session), session).toEqual({ session });
    }
    expect(addressOfKey(`${'b2'.repeat(16)}:x:y`)).toEqual({ station: 'b2'.repeat(16), session: 'x:y' });
  });
});
