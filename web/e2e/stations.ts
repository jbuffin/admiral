import { type TestInfo } from '@playwright/test';
import { createServer, request, type IncomingHttpHeaders } from 'node:http';
import { connect, type AddressInfo, type Socket } from 'node:net';
import { readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { expect, Instance, test as base, type Admiral } from './fixtures';
import { fakeTailscale, seedFleets, setRemote, TS_LOGIN, withChat, withFakeGh, type TailnetNode } from './shell';

const testdata = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'testdata');

// Not the default, which both stations on this Mac share; long and unbroken so it can overflow a phone-wide sheet.
export const STATION_B = `Outpost${'x'.repeat(53)}`;

/** The opened station A (`admiral`) and station B, paired with it on a fake tailnet. */
export interface Stations {
  b: Admiral;
  /** B's station id. */
  id: string;
  /** Starts B again from `binary` (such as `b.fakeKeg`'s), with `env` over the environment it was paired with. */
  restartB(binary: string, env: Record<string, string>): Promise<void>;
}

/** What `tailscale serve` does for a call from `from`: it proxies to the Admiral on `port` and says who is calling. */
async function serveFront(port: () => string, from: TailnetNode) {
  const sockets = new Set<Socket>();
  const asCaller = (headers: IncomingHttpHeaders) => ({
    ...Object.fromEntries(Object.entries(headers).filter(([k]) => !k.startsWith('tailscale-user-'))),
    host: `127.0.0.1:${port()}`,
    'x-forwarded-for': from.ip,
    'tailscale-user-login': TS_LOGIN,
    'tailscale-user-name': 'alice',
  });
  const server = createServer((req, res) => {
    const up = request({ host: '127.0.0.1', port: port(), method: req.method, path: req.url, headers: asCaller(req.headers) }, (answer) => {
      res.writeHead(answer.statusCode!, answer.headers);
      answer.pipe(res);
    });
    up.on('error', () => res.destroy());
    res.on('close', () => up.destroy());
    req.pipe(up);
  });
  // The ships socket and the bridge cross the front too.
  server.on('upgrade', (req, socket, head) => {
    const up = connect(Number(port()), '127.0.0.1', () => {
      const lines = Object.entries(asCaller(req.headers)).flatMap(([k, v]) => [v ?? []].flat().map((one) => `${k}: ${one}`));
      up.write([`${req.method} ${req.url} HTTP/1.1`, ...lines, '', ''].join('\r\n'));
      up.write(head);
      socket.pipe(up).pipe(socket);
    });
    up.on('error', () => socket.destroy());
    socket.on('error', () => up.destroy());
    socket.on('close', () => up.destroy());
  });
  // closeAllConnections misses upgraded sockets.
  server.on('connection', (s) => {
    sockets.add(s);
    s.on('close', () => sockets.delete(s));
  });
  await new Promise<void>((done, fail) => {
    server.once('error', fail);
    server.listen(0, '127.0.0.1', done);
  });
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    close: () => {
      for (const s of sockets) s.destroy();
      return new Promise((done) => server.close(done));
    },
  };
}

const json = async <T>(url: string, body?: unknown, method = body === undefined ? 'GET' : 'POST'): Promise<T> => {
  const res = await fetch(url, { method, ...(body !== undefined && { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }) });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${url}: ${res.status} ${text}`);
  return (text ? JSON.parse(text) : undefined) as T;
};

async function pairStations(a: Admiral, b: Instance, copilotEnv: Record<string, string> | undefined, envB: Record<string, string>, info: TestInfo, use: (s: Stations) => Promise<void>) {
  const nodeA: TailnetNode = { dns: 'station-a.tailnet-fake.ts.net', ip: '100.64.0.11', peers: [] };
  const nodeB: TailnetNode = { dns: 'station-b.tailnet-fake.ts.net', ip: '100.64.0.12', peers: [] };
  nodeA.peers.push(nodeB);
  nodeB.peers.push(nodeA);
  const portOf = (x: Admiral) => () => new URL(x.url).port;
  const fronts: Awaited<ReturnType<typeof serveFront>>[] = [];
  // Each front carries the calls one way, stamped with the caller's identity.
  const front = async (to: Admiral, from: TailnetNode) => {
    const f = await serveFront(portOf(to), from);
    fronts.push(f);
    return f.url;
  };
  try {
    const toA = await front(a, nodeB);
    const toB = await front(b, nodeA);
    seedFleets(a, { live: true });
    seedFleets(b, { live: true, copilotEnv });
    // One launchable fleet on B, so the launch form has its fleet chosen with no question to answer.
    const config = JSON.parse(readFileSync(join(b.home, 'config.json'), 'utf8'));
    delete config.fleets.alpha;
    config.fleets.zulu.claude = withChat(b, 'zulu', config.fleets.zulu.claude);
    b.writeConfig(config);
    const joinTailnet = async (x: Admiral, node: TailnetNode, peer: TailnetNode, front: string, env: Record<string, string> = {}, binary?: string) => {
      setRemote(x, { tailscale: true, allowedLogins: [TS_LOGIN] });
      const ts = fakeTailscale(x, node);
      const gh = withFakeGh(x);
      // A PATH in `env`, such as a fake keg's without Homebrew, replaces this Mac's but keeps the fake tailscale.
      const PATH = [join(testdata, 'faketailscale'), ...(env.PATH ? [env.PATH] : [join(testdata, 'fakegh'), process.env.PATH])].join(':');
      await x.start({ binary, env: { ...gh, ...ts.env, ADMIRAL_STATION_TEST_PEERS: `${peer.dns}=${front}`, ...env, PATH } });
      ts.serve(portOf(x)());
      await expect.poll(async () => (await json<{ url?: string }>(`${x.url}api/remote`)).url).toBe(`https://${node.dns}/`);
    };
    await Promise.all([joinTailnet(a, nodeA, nodeB, toB), joinTailnet(b, nodeB, nodeA, toA, envB)]);
    const { id } = (await json<{ station: { id: string } }>(`${b.url}api/version`)).station;
    await json(`${b.url}api/v1/stations/${id}`, { name: STATION_B }, 'PATCH');
    const { code } = await json<{ code: string }>(`${a.url}api/v1/pairing-codes`, undefined, 'POST');
    await json(`${b.url}api/v1/stations`, { name: 'station-a', code });
    await expect.poll(async () => (await fetch(`${a.url}api/v1/stations/${id}/launch-orders/station`)).status).toBe(200);
    const restartB = async (binary: string, env: Record<string, string>) => {
      await b.stopServer();
      await joinTailnet(b, nodeB, nodeA, toA, { ...envB, ...env }, binary);
      await expect.poll(async () => (await json<{ stations: { id: string; online: boolean }[] }>(`${a.url}api/v1/stations`)).stations.find((s) => s.id === id)?.online).toBe(true);
    };
    await use({ b, id, restartB });
  } finally {
    try {
      await b.stop();
    } finally {
      await Promise.all(fronts.map((f) => f.close()));
      if (b.died || info.status !== info.expectedStatus) await info.attach('station B server log', { body: b.log || '(no output)', contentType: 'text/plain' });
    }
  }
  if (b.died) throw new Error(`station B: ${b.died}. Its output is attached as "station B server log":\n${b.log.slice(-4000)}`);
}

export const test = base.extend<{ stations: Stations; copilotEnvB: Record<string, string> | undefined; riskPlatformB: string | undefined }>({
  // Set with test.use to give B's zulu fleet a Copilot dock with this env.
  copilotEnvB: [undefined, { option: true }],
  // Set with test.use to have B's risk acceptance read as another platform's.
  riskPlatformB: [undefined, { option: true }],
  stations: async ({ admiral, context, copilotEnvB, riskPlatformB }, use, info) => {
    const b = new Instance();
    b.onDeath = () => void context.close().catch(() => {});
    await pairStations(admiral, b, copilotEnvB, riskPlatformB ? { ADMIRAL_RISK_TEST_PLATFORM: riskPlatformB } : {}, info, use);
  },
});
