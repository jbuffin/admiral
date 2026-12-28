import { type Browser, test as base, expect } from '@playwright/test';
import { type ChildProcess, spawn, spawnSync } from 'node:child_process';
import {
  chmodSync,
  closeSync,
  constants,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readFileSync,
  readdirSync,
  appendFileSync,
  readlinkSync,
  renameSync,
  rmSync,
  symlinkSync,
  writeFileSync,
  writeSync,
} from 'node:fs';
import { writeFile as writeFilePromise } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { cleanEnv } from './shipEnv';

const bin = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'bin', 'admiral');

const fakeGhDir = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'testdata', 'fakegh');
const fakeBrew = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'testdata', 'fakebrew', 'brew');
const fakeGitleaksDir = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'testdata', 'fakegitleaks');

const testPlugin = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'testplugin', 'plugin.py');

// The Go tests' leash script (internal/sessionhost/tmuxtest/leash.sh), shared so the two never drift.
const leashScript = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'internal', 'sessionhost', 'tmuxtest', 'leash.sh');

/**
 * Starts a leash over home: a shell in a session of its own (detached) that waits on a pipe this worker holds. If the
 * worker dies before stop() runs (a ^C, a killed run), the pipe closes and the leash kills the Admiral it was told
 * about and every tmux server under home, which would otherwise run for good.
 */
function startLeash(home: string): ChildProcess {
  const leash = spawn('/bin/sh', [leashScript, home, 'tmux'], { detached: true, stdio: ['pipe', 'ignore', 'ignore'] });
  leash.unref();
  (leash.stdin as unknown as { unref?: () => void }).unref?.();
  return leash;
}

// The test writes what the plugin should list or do here, and reads what it logged.
export interface Flags {
  /** The directory to put in the source's settings as `flagdir`. */
  dir: string;
  /** Orders per panel id, read on every orders.list. */
  orders(byPanel: Record<string, unknown[]>): void;
  /** Panels, read on every panels.list. */
  panels(list: { id: string; title: string }[]): void;
  /** A flag file (crash-on-initialize, slow-initialize…) or a do-<command> file. */
  put(name: string, content?: string): void;
  remove(name: string): void;
  starts(): number;
}

export interface FakeKeg {
  /** The Cellar copy to start Admiral from, as Homebrew would have run it. */
  binary: string;
  /** The `bin/admiral` link Homebrew keeps pointing at the newest keg: what a restart must run. */
  stable: string;
  /** What the link resolves to now, e.g. `.../Cellar/admiral/99.0.0/bin/admiral`. */
  target(): string;
  /** Admiral's environment: the fake brew, a PATH without Homebrew, and the version read from the Cellar directory. */
  env: Record<string, string>;
  /** The next `brew upgrade admiral` prints this and exits 1. */
  failWith(output: string): void;
  /** Lets a running `brew upgrade admiral` finish; resolves once it has started waiting and been released. */
  release(): Promise<void>;
}

/** Every socket an Admiral at home may have a tmux server on: the station's, then one per fleet. */
export function homeSocks(home: string) {
  const dir = join(home, 'tmux');
  const fleets = existsSync(dir) ? readdirSync(dir).filter((n) => n.endsWith('.sock')) : [];
  return [join(home, 'tmux.sock'), ...fleets.map((n) => join(dir, n))];
}

// Every risk id of internal/riskaccept's table; an id a harness has no list for is harmless in the record.
const riskIds = ['guard-unchecked', 'writer-no-sandbox', 'codex-reads-home', 'readonly-git-output', 'readonly-codex-rules', 'advisor-not-consulted', 'role-is-label'];

// Records the risk acceptance of every fleet in the home's config for Codex and Copilot, so a journey that is not about the gate launches those ships.
function acceptRisks(home: string) {
  const platform = { darwin: 'darwin', win32: 'windows', linux: 'linux' }[process.platform as string];
  if (!platform) return;
  let fleets: string[];
  try {
    fleets = Object.keys((JSON.parse(readFileSync(join(home, 'config.json'), 'utf8')) as { fleets?: object }).fleets ?? {});
  } catch {
    return;
  }
  const path = join(home, 'risk-acceptance.json');
  let record: { records?: unknown[] } = {};
  try {
    record = JSON.parse(readFileSync(path, 'utf8'));
  } catch {
    // no record yet
  }
  const date = new Date().toISOString();
  const kept = (record.records ?? []) as { fleet: string; harness: string; platform: string }[];
  const added = fleets.flatMap((fleet) => ['codex', 'copilot'].map((harness) => ({ fleet, harness, platform, ids: riskIds, version: 'e2e', date })));
  const rest = kept.filter((r) => !added.some((a) => a.fleet === r.fleet && a.harness === r.harness && a.platform === r.platform));
  const tmp = `${path}.tmp`;
  writeFileSync(tmp, JSON.stringify({ ...record, records: [...rest, ...added] }), { mode: 0o600 });
  renameSync(tmp, path);
}

// One Admiral per test, so scenarios can each start from a different config.
export interface Admiral {
  home: string;
  url: string;
  /** Writes config.json atomically (temp file + rename), as an editor would. */
  writeConfig(config: unknown): void;
  /** Writes config.json atomically with this exact text, valid or not. */
  writeConfigText(text: string): void;
  fakeHarness(name: string): string;
  /** A path under home that is not there, for a dock whose executable is missing. */
  missingHarness(name: string): string;
  installTestPlugin(folder?: string): void;
  /** The test-only orders source as a config `sources` entry; `extra` sits beside its settings. */
  ordersSource(key?: string, name?: string, extra?: Record<string, unknown>): Record<string, unknown>;
  flags(label: string): Flags;
  /** The fake `gh` (e2e/testdata/fakegh) for the built-in GitHub source: pass `env` to `start`; `token` signs an account in ('' is the host's active one), `signOut` takes it away, `viewer` names the login, `count` canns a search count. */
  fakeGh(): {
    dir: string;
    env: Record<string, string>;
    token(user: string, value: string): void;
    signOut(user?: string): void;
    viewer(login: string): void;
    count(key: string, needle: string, answer: number | { fail: string }): void;
  };
  /** The fake `gitleaks` (e2e/testdata/fakegitleaks): pass `env` to `start`; `path` is the PATH to put it in front of, such as the fake gh's. */
  fakeGitleaks(path?: string, version?: string): { dir: string; env: Record<string, string> };
  /** A Homebrew keg under home holding a copy of this build as `version`, a fake `brew` that upgrades it to `newVersion`, and a PATH with no Homebrew dirs: start from `binary` with `env`. */
  fakeKeg(version?: string, newVersion?: string): FakeKeg;
  /** `lan` listens on 0.0.0.0, pairs a device and fills `lanUrl` and `token`; `env` wins over the server's environment; `binary` is the executable to run instead of this build. */
  start(opts?: { lan?: boolean; env?: Record<string, string>; binary?: string }): Promise<void>;
  /** With `start({ lan: true })`: a URL Admiral sees as the LAN (http://127.0.0.1:<lan port>/) and the token of a device paired from it. */
  lanUrl: string;
  token: string;
  /** Stops the server process only: the home, the ships and their tmux server stay. */
  stopServer(): Promise<void>;
  resumeServer(): Promise<void>;
  restart(): Promise<void>;
}

export class Instance implements Admiral {
  home = mkdtempSync(join(tmpdir(), 'admiral-ui-'));
  private leash = startLeash(this.home);
  url = '';
  private proc?: ChildProcess;
  log = '';
  /** Set when a server process exits without stopServer asking it to. */
  died = '';
  onDeath?: () => void;

  writeConfigText(text: string) {
    mkdirSync(this.home, { recursive: true });
    const tmp = join(this.home, 'config.json.tmp');
    writeFileSync(tmp, text, { mode: 0o600 });
    renameSync(tmp, join(this.home, 'config.json'));
    acceptRisks(this.home);
  }

  writeConfig(config: unknown) {
    this.writeConfigText(JSON.stringify(config, null, 2));
  }

  fakeHarness(name: string) {
    const dir = join(this.home, 'fake-bin');
    mkdirSync(dir, { recursive: true });
    const path = join(dir, name);
    writeFileSync(path, '#!/bin/sh\nexit 0\n');
    chmodSync(path, 0o755);
    return path;
  }

  missingHarness(name: string) {
    return join(this.home, 'no-such-dir', name);
  }

  installTestPlugin(folder = 'testplug') {
    const dir = join(this.home, 'plugins', folder);
    mkdirSync(dir, { recursive: true });
    copyFileSync(testPlugin, join(dir, 'plugin.py'));
    chmodSync(join(dir, 'plugin.py'), 0o755);
    writeFileSync(join(dir, 'icon.svg'), '<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>');
    writeFileSync(
      join(dir, 'plugin.json'),
      JSON.stringify({ name: folder, description: `Test plugin ${folder}`, command: './plugin.py', args: [], icon: 'icon.svg' }),
    );
  }

  ordersSource(key = 'orders', name = 'Orders', extra: Record<string, unknown> = {}) {
    if (!existsSync(join(this.home, 'plugins', 'testplug', 'plugin.json'))) this.installTestPlugin();
    const f = this.flags(key);
    f.panels([{ id: 'orders', title: 'Orders' }]);
    return { plugin: 'testplug', fleet: 'work', name, settings: { flagdir: f.dir, storeOrders: true, capabilities: ['add', 'edit', 'remove'] }, ...extra };
  }

  flags(label: string): Flags {
    const dir = join(this.home, 'flags', label);
    mkdirSync(dir, { recursive: true });
    const write = (name: string, text: string) => {
      const tmp = join(dir, `.${name}.tmp`);
      writeFileSync(tmp, text);
      renameSync(tmp, join(dir, name));
    };
    return {
      dir,
      orders: (byPanel) => write('orders.json', JSON.stringify(byPanel)),
      panels: (list) => write('panels.json', JSON.stringify(list)),
      put: (name, content = '') => write(name, content),
      remove: (name) => rmSync(join(dir, name), { force: true }),
      starts: () => (existsSync(join(dir, 'starts')) ? readFileSync(join(dir, 'starts'), 'utf8').split('\n').filter(Boolean).length : 0),
    };
  }

  fakeGh() {
    const dir = join(this.home, 'fakegh');
    for (const d of ['calls', 'search', 'rest']) mkdirSync(join(dir, d), { recursive: true });
    return {
      dir,
      env: { FAKEGH_DIR: dir, PATH: `${fakeGhDir}:${process.env.PATH ?? ''}` },
      token: (user: string, value: string) => writeFileSync(join(dir, user === '' ? 'token' : `token-${user}`), value + '\n'),
      /** gh has no account for the host again. */
      signOut: (user = '') => rmSync(join(dir, user === '' ? 'token' : `token-${user}`), { force: true }),
      viewer: (login: string) => writeFileSync(join(dir, 'viewer'), login + '\n'),
      /** A canned search count: the first key, in name order, whose needle is in the query answers with the total or the failure's text. */
      count: (key: string, needle: string, answer: number | { fail: string }) => {
        mkdirSync(join(dir, 'count'), { recursive: true });
        writeFileSync(join(dir, 'count', `${key}.match`), needle);
        if (typeof answer === 'number') {
          rmSync(join(dir, 'count', `${key}.fail`), { force: true });
          writeFileSync(join(dir, 'count', `${key}.json`), JSON.stringify({ data: { search: { issueCount: answer } } }));
        } else {
          writeFileSync(join(dir, 'count', `${key}.fail`), answer.fail);
        }
      },
    };
  }

  fakeGitleaks(path = process.env.PATH ?? '', version = '8.21.2') {
    const dir = join(this.home, 'fakegitleaks');
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, 'version'), version + '\n');
    return { dir, env: { FAKEGITLEAKS_DIR: dir, PATH: `${fakeGitleaksDir}:${path}` } };
  }

  fakeKeg(version = '0.9.1', newVersion = '99.0.0'): FakeKeg {
    const prefix = join(this.home, 'brew');
    const state = join(prefix, '.fake');
    const run = join(prefix, 'Cellar', 'admiral', version, 'bin');
    const tools = join(this.home, 'keg-tools');
    for (const d of [run, join(prefix, 'bin'), join(prefix, 'opt'), state, tools]) mkdirSync(d, { recursive: true });
    copyFileSync(bin, join(run, 'admiral'));
    chmodSync(join(run, 'admiral'), 0o755);
    const stable = join(prefix, 'bin', 'admiral');
    symlinkSync(`../Cellar/admiral/${version}/bin/admiral`, stable);
    symlinkSync(`../Cellar/admiral/${version}`, join(prefix, 'opt', 'admiral'));
    const brew = join(prefix, 'bin', 'brew');
    copyFileSync(fakeBrew, brew);
    chmodSync(brew, 0o755);
    writeFileSync(join(state, 'prefix'), prefix + '\n');
    writeFileSync(join(state, 'new-version'), newVersion + '\n');
    copyFileSync(bin, join(state, 'new-binary'));
    const gate = join(state, 'gate');
    this.gates.push(gate);
    const made = spawnSync('mkfifo', [gate]);
    if (made.status !== 0) throw new Error(`mkfifo: ${made.stderr}`);
    // The PATH below holds no Homebrew directory, so link what Admiral and the test plugin run. Without the python3 link the
    // plugin gets macOS's /usr/bin/python3 shim, whose first run on a machine takes many seconds.
    for (const tool of ['tmux', 'git', 'python3']) {
      const found = (process.env.PATH ?? '').split(':').map((d) => join(d, tool)).find((p) => existsSync(p));
      if (found) symlinkSync(found, join(tools, tool));
    }
    return {
      binary: join(run, 'admiral'),
      stable,
      target: () => resolve(dirname(stable), readlinkSync(stable)),
      env: {
        ADMIRAL_E2E_BREW: brew,
        FAKEBREW_DIR: state,
        PATH: [fakeGhDir, tools, '/usr/bin', '/bin'].join(':'),
        ADMIRAL_UPDATE_TEST_VERSION: 'cellar',
      },
      failWith: (output) => writeFileSync(join(state, 'fail'), output),
      release: () => writeFilePromise(gate, 'go'),
    };
  }

  lanUrl = '';
  token = '';
  private binary = bin;
  private gates: string[] = [];
  private lan = false;
  private listen = '127.0.0.1:0';
  private lanPort = '';
  private extraEnv: Record<string, string> = {};

  async start(opts: { lan?: boolean; env?: Record<string, string>; binary?: string } = {}) {
    this.lan = !!opts.lan;
    this.extraEnv = opts.env ?? {};
    this.binary = opts.binary ?? bin;
    this.listen = this.lan ? '0.0.0.0:0' : '127.0.0.1:0';
    // Admiral takes its own listen port and LAN port from the kernel (:0) and reports the LAN port; a restart keeps both.
    this.lanPort = '0';
    await this.resumeServer();
    if (this.lan) this.token = await this.pairDevice();
  }

  // Mints a code over loopback and redeems it from the LAN address, the way a second device does.
  private async pairDevice() {
    const minted = await fetch(`${this.url}api/v1/pairing-codes`, { method: 'POST' });
    if (!minted.ok) throw new Error(`minting a pairing code: ${minted.status}`);
    const { code } = (await minted.json()) as { code: string };
    const paired = await fetch(`${this.lanUrl}api/v1/pair`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code, name: 'e2e' }),
    });
    if (!paired.ok) throw new Error(`redeeming the pairing code: ${paired.status}`);
    return ((await paired.json()) as { token: string }).token;
  }

  resumeServer() {
    return new Promise<void>((done, fail) => {
      // cleanEnv drops the ship and harness variables of the shell the tests run in.
      // The test build's LAN needs no network: while on 0.0.0.0, Admiral also serves 127.0.0.1:<lanPort> as a LAN peer (cmd/admiral/listen_tcp_e2e.go).
      acceptRisks(this.home);
      const lan = this.lan ? { ADMIRAL_LAN_IP: '192.0.2.10', ADMIRAL_E2E_LAN_PORT: this.lanPort } : {};
      const env: NodeJS.ProcessEnv = { ...cleanEnv(), ...lan, ...this.extraEnv, ADMIRAL_HOME: this.home };
      const proc = spawn(this.binary, ['--listen', this.listen], {
        env,
        stdio: ['ignore', 'pipe', 'pipe'],
      });
      this.proc = proc;
      // The leash kills this Admiral too if the worker dies, or it would start its tmux server again.
      if (proc.pid) appendFileSync(join(this.home, '.leash-pids'), `${proc.pid}\t${this.binary}\n`);
      let out = '';
      let running = false;
      proc.once('error', fail);
      // An exit stopServer did not ask for fails the test: before the URL, the
      // start fails; after it, the test's open pages close and teardown reports it.
      proc.once('exit', (code, signal) => {
        const how = signal ? `was killed by ${signal}` : `exited with ${code}`;
        if (!running) return fail(new Error(`admiral ${how}: ${out}`));
        this.died = `admiral ${how} during the test`;
        this.onDeath?.();
      });
      const record = (b: Buffer) => {
        out += b.toString();
        this.log += b.toString();
      };
      const ready = () => {
        const m = /Admiral is running at (http:\/\/127\.0\.0\.1:(\d+)\/)/.exec(out);
        if (running || !m) return;
        const other = /On other devices: (http:\/\/[\d.]+:\d+\/)/.exec(out);
        // The first start reports the LAN port the kernel gave; a restart asks for that port and reports nothing.
        const lanPort = /e2e LAN port: (\d+)/.exec(out)?.[1] ?? (this.lanPort === '0' ? '' : this.lanPort);
        if (this.lan && (!other || !lanPort)) return;
        running = true;
        this.url = m[1];
        // A restart comes back on the same port.
        this.listen = `${this.lan ? '0.0.0.0' : '127.0.0.1'}:${m[2]}`;
        if (lanPort) this.lanPort = lanPort;
        if (other) this.lanUrl = `http://127.0.0.1:${this.lanPort}/`;
        done();
      };
      proc.stdout!.on('data', (b: Buffer) => {
        record(b);
        ready();
      });
      proc.stderr!.on('data', (b: Buffer) => {
        record(b);
        ready();
      });
    });
  }

  async stopServer() {
    const proc = this.proc;
    if (proc && proc.exitCode === null && proc.signalCode === null) {
      proc.removeAllListeners('exit');
      const gone = new Promise((r) => proc.once('exit', r));
      proc.kill('SIGTERM');
      const hard = setTimeout(() => proc.kill('SIGKILL'), 3000);
      await gone;
      clearTimeout(hard);
    }
  }

  async restart() {
    await this.stopServer();
    await this.resumeServer();
  }

  async stop() {
    // A test that failed before releasing leaves a fake brew (or a release write) blocked on its gate; a read-write open never blocks.
    for (const gate of this.gates) {
      const fd = openSync(gate, constants.O_RDWR);
      writeSync(fd, 'x');
      closeSync(fd);
    }
    await this.stopServer();
    // Admiral starts tmux servers that outlive it; end this home's.
    // Admiral is gone by now, so nothing starts a new one; wait until each socket stops answering.
    for (const sock of homeSocks(this.home)) {
      spawnSync('tmux', ['-S', sock, 'kill-server']);
      for (let i = 0; i < 20 && spawnSync('tmux', ['-S', sock, 'list-sessions']).status === 0; i++) {
        await new Promise((r) => setTimeout(r, 100));
      }
    }
    // The leash ends what kill-server could not reach, such as a server whose socket is gone, and removes the home.
    if (this.leash.exitCode === null && this.leash.signalCode === null) {
      const reaped = new Promise((r) => this.leash.once('exit', r));
      this.leash.stdin!.end('reap\n');
      await reaped;
    }
    rmSync(this.home, { recursive: true, force: true });
  }
}

// WebKit has no mute launch flag, so every page's audio ends at a gain-0 node and the app's own code runs unchanged.
function silenceAudio() {
  const proto = (globalThis as unknown as { BaseAudioContext?: { prototype: object } }).BaseAudioContext?.prototype;
  const real = proto && Object.getOwnPropertyDescriptor(proto, 'destination');
  // A context can get this script twice (newContext and the context fixture), and a second patch would chain gain nodes.
  if (!proto || !real?.get || (real.get as { silenced?: boolean }).silenced) return;
  const nodes = new WeakMap<object, AudioNode>();
  const get = function (this: BaseAudioContext) {
    let node = nodes.get(this);
    if (!node) {
      const gain = this.createGain();
      gain.gain.value = 0;
      gain.connect(real.get!.call(this));
      node = gain;
      nodes.set(this, node);
    }
    return node;
  };
  (get as { silenced?: boolean }).silenced = true;
  Object.defineProperty(proto, 'destination', { configurable: true, get });
}

export const test = base.extend<{ admiral: Admiral }, { browser: Browser }>({
  browser: [
    async ({ browser }, use) => {
      const newContext = browser.newContext.bind(browser);
      browser.newContext = async (options) => {
        const context = await newContext(options);
        await context.addInitScript(silenceAudio);
        return context;
      };
      try {
        await use(browser);
      } finally {
        browser.newContext = newContext;
      }
    },
    { scope: 'worker' },
  ],
  // Context reuse (PW_TEST_REUSE_CONTEXT) hands out a context without calling browser.newContext.
  context: async ({ context }, use) => {
    await context.addInitScript(silenceAudio);
    await use(context);
  },
  admiral: async ({ context }, use, info) => {
    const a = new Instance();
    // Close the test's pages so whatever it awaits fails now, not at its timeout.
    a.onDeath = () => void context.close().catch(() => {});
    try {
      await use(a);
    } finally {
      await a.stop();
      if (a.died || info.status !== info.expectedStatus) await info.attach('admiral server log', { body: a.log || '(no output)', contentType: 'text/plain' });
    }
    if (a.died) throw new Error(`${a.died}. Its output is attached as "admiral server log":\n${a.log.slice(-4000)}`);
  },
});

/** What the running server calls the machine it is on, from the platform it reports: "Mac", "PC" or "computer". */
export async function machineNoun(admiral: Admiral): Promise<string> {
  const v = (await (await fetch(`${admiral.url}api/v1/version`)).json()) as { platform?: string };
  return v.platform === 'darwin' ? 'Mac' : v.platform === 'windows' ? 'PC' : 'computer';
}

export { expect };
