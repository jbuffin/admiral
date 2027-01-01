// Two stations and a stubbed server for the station pill and remote address tests.
import { vi } from 'vitest';
import type { Ship } from './api';

export const SELF = 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1';
export const STUDIO = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';
export const UNKNOWN = 'c3d4e5f6c3d4e5f6c3d4e5f6c3d4e5f6';

export const ship = (station: string | undefined, session: string, name: string, extra: Partial<Ship> = {}): Ship => ({
  station,
  fleet_color: '#336699',
  session,
  name,
  fleet: 'zulu',
  harness: 'claude',
  status: 'underway',
  order_id: '',
  title: '',
  tail: '',
  launched: '2026-11-01T10:00:00Z',
  crew_live: 0,
  dir: '',
  repo: '',
  exit_code: null,
  exit_signal: null,
  crew: [],
  ...extra,
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

/** Stubs fetch; `paired` may be changed between loads, `sent` records each request as "METHOD /path". */
export function stubStations(paired: Record<string, string | { name: string; online?: boolean; lastSeen?: string; reason?: string; missing?: string[]; fleets?: Record<string, unknown>[] }> = { [STUDIO]: 'Studio' }, routes: Record<string, unknown> = {}) {
  const server = { paired, sent: [] as string[] };
  const self = { id: SELF, name: 'MacBook Pro' };
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, 'http://admiral.test').pathname;
    server.sent.push(`${init.method ?? 'GET'} ${path}`);
    if (path === '/api/v1/version') return json({ station: self });
    if (path === '/api/v1/stations') return json({ self, stations: Object.entries(server.paired).map(([id, s]) => (typeof s === 'string' ? { id, name: s } : { id, ...s })) });
    const answer = routes[path];
    // A route given as a Response answers with its own status.
    if (answer instanceof Response) return answer.clone();
    return path in routes ? json(answer) : json({}, 404);
  });
  return server;
}

/** A WebSocket the test drives; `sent` holds what the page sent on it. */
export class FakeSocket {
  static OPEN = 1;
  static all: FakeSocket[] = [];
  /** The sockets of the ships list, and those of a terminal. */
  static ships = () => FakeSocket.all.filter((s) => !/bridge/.test(s.url));
  static bridges = () => FakeSocket.all.filter((s) => /bridge/.test(s.url));
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  readyState = 1;
  binaryType = '';
  sent: Record<string, unknown>[] = [];
  constructor(public url: string) {
    FakeSocket.all.push(this);
  }
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {}
  receive(msg: unknown) {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
  drop() {
    this.onclose?.();
  }
}
