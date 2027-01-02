import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { call, changeLink, fetchFleetsView, fetchStackShape, linkFleets, linkStack, mergeShip, probeShips, refreshSource, sourceAddress, saveDefaultFleet, saveHomeStation, unlink, campaignLaunchPath, createCampaign, fetchCampaign, fetchCampaigns, fetchFleetRepos, fetchModulePage, fetchSchema, fetchSources, getNotes, iconSrc, launchInFleet, launchShip, launchListsPath, muteRoutine, promoteRoutineRun, runModuleAction, saveStandingOrders, searchCampaigns, answerNeedCard, createRoutine, saveRoutine, deleteRoutine, setRoutineOn, sendChatMessage, setFleetHoldFire, acceptRisks, withdrawRisks, fetchRiskAcceptance, setMergeMethod, restartStation, setAutoMerge } from './api';
import { thisStation } from './shipAddress';

const answer = (status: number, body: unknown) => vi.stubGlobal('fetch', async () => new Response(typeof body === 'string' ? body : JSON.stringify(body), { status }));

afterEach(() => vi.unstubAllGlobals());

describe('call on a refusal', () => {
  it('carries the note id a 409 names, with its error', async () => {
    answer(409, { error: 'scope full', note: 'n2' });
    expect(await call('POST', '/inbox/_admiral/c-1/crew-notes', {})).toEqual({ ok: false, status: 409, error: 'scope full', note: 'n2' });
  });

  it('leaves note off a refusal that names none, and keeps field for the callers that read it', async () => {
    answer(409, { error: 'fleet is no longer configured' });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 409, error: 'fleet is no longer configured' });
    answer(400, { error: 'bad role', field: 'role' });
    expect(await call('PUT', '/x')).toEqual({ ok: false, status: 400, error: 'bad role', field: 'role' });
  });

  it('carries the code a 403 names, so a caller can tell no access from sharing off', async () => {
    answer(403, { error: 'You need access to a/b. Ask its owner to add you.', code: 'no_access' });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 403, error: 'You need access to a/b. Ask its owner to add you.', code: 'no_access' });
    answer(403, { error: 'Crew sharing is off for this fleet.' });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 403, error: 'Crew sharing is off for this fleet.' });
    answer(403, { error: 'nope', code: 4 });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 403, error: 'nope' });
  });

  it('ignores a note that is not a string', async () => {
    answer(409, { error: 'nope', note: 4 });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 409, error: 'nope' });
  });
});

describe('call on a draft refusal', () => {
  it('carries the failure kind a 502 names and the reason a 409 names', async () => {
    answer(502, { error: 'the judge timed out', kind: 'timeout' });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 502, error: 'the judge timed out', kind: 'timeout' });
    answer(409, { error: 'no judge harness', reason: 'claude has not passed the no-network check' });
    expect(await call('POST', '/x')).toEqual({ ok: false, status: 409, error: 'no judge harness', reason: 'claude has not passed the no-network check' });
  });
  it('carries the parent a 502 made and the issues it linked, and ignores them when they are the wrong type', async () => {
    answer(502, { error: 'link failed', parent: 'https://github.com/acme/widgets/issues/50', linked: ['https://github.com/acme/widgets/issues/41'] });
    expect(await call('POST', '/campaigns/create', {})).toEqual({
      ok: false,
      status: 502,
      error: 'link failed',
      parent: 'https://github.com/acme/widgets/issues/50',
      linked: ['https://github.com/acme/widgets/issues/41'],
    });
    answer(502, { error: 'no parent', parent: 4, linked: 'x' });
    expect(await call('POST', '/campaigns/create', {})).toEqual({ ok: false, status: 502, error: 'no parent' });
  });
  it('stops the request when the caller aborts it, and answers aborted', async () => {
    hangUntilAborted();
    const ctl = new AbortController();
    const pending = call('POST', '/x', {}, undefined, { signal: ctl.signal });
    ctl.abort();
    expect(await pending).toEqual({ ok: false, error: 'The request was stopped.', aborted: true });
  });
});

const hangUntilAborted = () =>
  vi.stubGlobal(
    'fetch',
    (_url: string, init: RequestInit) =>
      new Promise<Response>((_, reject) => {
        const stop = () => reject(new DOMException('The operation was aborted.', 'AbortError'));
        if (init.signal?.aborted) stop();
        init.signal?.addEventListener('abort', stop);
      }),
  );

const timedOut = (limit: string) => ({ ok: false, error: `Admiral didn't answer in ${limit}. It may still finish, so check before trying again.`, timedOut: true });

// The relay waits 13 min on a launch that clones and 3 on any other, and the page outwaits it so its answer arrives.
describe("a launch's limit", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    hangUntilAborted();
  });
  afterEach(() => vi.useRealTimers());

  const there = '33333333333333333333333333333333';
  const routes = {
    hand: (body: Record<string, unknown>) => launchShip(`/stations/${there}/ships`, body, { timeoutMs: 10 * 60_000 }),
    fleet: (body: Record<string, unknown>) => launchInFleet({ station: there, key: 'work' }, body),
    drafting: (body: Record<string, unknown>) => launchInFleet({ station: there, key: 'work' }, body, { timeoutMs: 10 * 60_000 }),
    campaign: (body: Record<string, unknown>) => launchShip(campaignLaunchPath({ station: there, id: 'c1' }), body),
  };

  it.each(Object.entries(routes))("gives another station's %s launch that clones 810 s", async (_name, send) => {
    let got: unknown;
    void send({ clone: true }).then((r) => (got = r));
    await vi.advanceTimersByTimeAsync(810_000);
    expect(got).toEqual(timedOut('810 s'));
  });

  it.each(Object.entries(routes))("gives another station's %s launch that doesn't clone 210 s", async (_name, send) => {
    let got: unknown;
    void send({}).then((r) => (got = r));
    await vi.advanceTimersByTimeAsync(210_000);
    expect(got).toEqual(timedOut('210 s'));
  });

  it('leaves a launch on this station the limit its caller asked for', async () => {
    let got: unknown;
    void launchShip('/ships', { clone: true }, { timeoutMs: 10 * 60_000 }).then((r) => (got = r));
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(got).toEqual(timedOut('10 min'));
  });
});

describe('call timeout', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('fails with the timeout message once the default 30 s passes, and not before', async () => {
    hangUntilAborted();
    let settled = false;
    const pending = call('GET', '/x').then((r) => {
      settled = true;
      return r;
    });
    await vi.advanceTimersByTimeAsync(29_999);
    expect(settled).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(await pending).toEqual(timedOut('30 s'));
  });

  it('does not call a timeout an abort', async () => {
    hangUntilAborted();
    const pending = call('GET', '/x');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(await pending).not.toHaveProperty('aborted');
  });

  it("lets a call's own limit replace the default and names that limit", async () => {
    hangUntilAborted();
    let settled = false;
    const pending = call('POST', '/x', {}, undefined, { timeoutMs: 180_000 }).then((r) => {
      settled = true;
      return r;
    });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(settled).toBe(false);
    await vi.advanceTimersByTimeAsync(150_000);
    expect(await pending).toEqual(timedOut('3 min'));
  });

  it('writes whole minutes as N min and anything else as N s', async () => {
    for (const [ms, label] of [[600_000, '10 min'], [60_000, '1 min'], [45_000, '45 s'], [90_000, '90 s']] as const) {
      hangUntilAborted();
      const pending = call('POST', '/x', {}, undefined, { timeoutMs: ms });
      await vi.advanceTimersByTimeAsync(ms);
      expect(await pending, label).toEqual(timedOut(label));
    }
  });

  it("keeps a caller's abort an abort when it comes before the limit", async () => {
    hangUntilAborted();
    const ctl = new AbortController();
    const pending = call('POST', '/x', {}, undefined, { signal: ctl.signal });
    await vi.advanceTimersByTimeAsync(10_000);
    ctl.abort();
    expect(await pending).toEqual({ ok: false, error: 'The request was stopped.', aborted: true });
  });

  it('leaves no timer behind once the request answers', async () => {
    answer(200, {});
    expect(await call('GET', '/x')).toEqual({ ok: true, data: {} });
    expect(vi.getTimerCount()).toBe(0);
  });

  it('gives the long routes their own limit and leaves the quick ones at the default', async () => {
    vi.stubGlobal('document', { querySelector: () => ({ content: 'fake-merge-token' }) });
    const limits: [string, () => Promise<unknown>, string][] = [
      ['mergeShip', () => mergeShip({ session: 's1' }), '3 min'],
      ['linkStack', () => linkStack({ session: 's1' }), '3 min'],
      ['fetchStackShape', () => fetchStackShape({ session: 's1' }), '30 s'],
    ];
    for (const [name, run, label] of limits) {
      hangUntilAborted();
      const pending = run();
      await vi.advanceTimersByTimeAsync(label === '30 s' ? 30_000 : 180_000);
      expect(await pending, name).toMatchObject(timedOut(label));
    }
  });
});

const answerWith = (impl: () => Promise<Response>) => vi.stubGlobal('fetch', impl);

describe('probeShips', () => {
  it('tells a server that answers from one that cannot be reached, and from a signed-out device', async () => {
    answerWith(async () => new Response('{}', { status: 200 }));
    expect(await probeShips()).toBe('ok');

    answerWith(async () => new Response('', { status: 401 }));
    expect(await probeShips()).toBe('signed-out');

    answerWith(() => Promise.reject(new TypeError('Load failed')));
    expect(await probeShips()).toBe('unreachable');

    for (const status of [502, 503, 504]) {
      answerWith(async () => new Response('', { status }));
      expect(await probeShips(), String(status)).toBe('unreachable');
    }

    answerWith(async () => new Response('', { status: 500 }));
    expect(await probeShips()).toBe('down');
  });
});

describe('refreshSource', () => {
  it('posts to the source key, URL-encoded, and reports success', async () => {
    const seen: { url: string; method?: string }[] = [];
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, method: init.method });
      return new Response(JSON.stringify({ refreshing: 'a b' }), { status: 200 });
    });
    const r = await refreshSource({ key: 'a b' });
    expect(r.ok).toBe(true);
    expect(seen).toEqual([{ url: '/api/v1/sources/a%20b/refresh', method: 'POST' }]);
  });

  it('answers the refusal instead of throwing on a 500, and on an unreachable server', async () => {
    answer(500, { error: 'boom' });
    expect(await refreshSource({ key: 'gh' })).toMatchObject({ ok: false, status: 500, error: 'boom' });
    vi.stubGlobal('fetch', async () => {
      throw new TypeError('Failed to fetch');
    });
    expect(await refreshSource({ key: 'gh' })).toMatchObject({ ok: false });
  });
});

describe('fetchFleetsView on a dock', () => {
  it('gives a dock the server sent no list for an empty one, as it does warnings', async () => {
    answer(200, { fleets: [{ key: 'zulu', docks: [{ harness: 'claude' }] }] });
    const dock = (await fetchFleetsView()).fleets[0]!.docks[0]!;
    expect(dock.models).toEqual([]);
    expect(dock.warnings).toEqual([]);
  });
});

describe('risk acceptance writes', () => {
  it('send the merge token the server put in the page', async () => {
    const seen: { url: string; method?: string; token?: string; body?: unknown }[] = [];
    vi.stubGlobal('document', { querySelector: (q: string) => (q === 'meta[name="admiral-merge-token"]' ? { content: 'fake-merge-token' } : null) });
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      const token = new Headers(init.headers).get('X-Admiral-Merge-Token') ?? undefined;
      seen.push({ url, method: init.method, token, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return new Response('{}', { status: 200 });
    });
    await acceptRisks({ key: 'work' }, 'codex', 'darwin', ['role-is-label']);
    await withdrawRisks({ key: 'work' }, 'codex', 'darwin');
    const url = '/api/v1/fleets/work/risk-acceptance/codex/darwin';
    expect(seen).toEqual([
      { url, method: 'POST', token: 'fake-merge-token', body: { ids: ['role-is-label'] } },
      { url, method: 'DELETE', token: 'fake-merge-token', body: undefined },
    ]);
  });
});

describe('fetchRiskAcceptance', () => {
  it('reads the versioned route', async () => {
    const seen: string[] = [];
    vi.stubGlobal('fetch', async (url: string) => {
      seen.push(url);
      return new Response('{"platform":"darwin","entries":[]}', { status: 200 });
    });
    await fetchRiskAcceptance();
    expect(seen).toEqual(['/api/v1/risk-acceptance']);
  });

  it('asks for one fleet when given its key', async () => {
    const seen: string[] = [];
    vi.stubGlobal('fetch', async (url: string) => {
      seen.push(url);
      return new Response('{"platform":"darwin","entries":[]}', { status: 200 });
    });
    await fetchRiskAcceptance('work');
    expect(seen).toEqual(['/api/v1/risk-acceptance?fleet=work']);
  });
});

describe('saveDefaultFleet', () => {
  it('PUTs the key and answers the fleets with the new default, so the caller loses neither', async () => {
    const seen: { url: string; method?: string; body?: unknown }[] = [];
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, method: init.method, body: JSON.parse(String(init.body)) });
      return new Response(JSON.stringify({ fleets: [{ key: 'bravo', docks: [{ harness: 'claude' }] }], default_fleet: 'bravo', default_fleet_fallback: false }), { status: 200 });
    });
    const r = await saveDefaultFleet({ key: 'bravo' });
    expect(seen).toEqual([{ url: '/api/v1/default-fleet', method: 'PUT', body: { fleet: 'bravo' } }]);
    if (!r.ok) throw new Error(r.error);
    expect(r.data).toMatchObject({ default_fleet: 'bravo', default_fleet_fallback: false });
    expect(r.data.fleets[0]!.docks[0]!.models).toEqual([]);
  });

  it('answers the server message and status on a 422', async () => {
    answer(422, { error: 'no such fleet' });
    expect(await saveDefaultFleet({ key: 'gone' })).toMatchObject({ ok: false, status: 422, error: 'no such fleet' });
  });
});

describe('saveHomeStation', () => {
  it.each(['s-dock', ''])('PUTs the station "%s" and answers the new config view', async (id) => {
    const seen: { url: string; method?: string; body?: unknown }[] = [];
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, method: init.method, body: JSON.parse(String(init.body)) });
      return new Response(JSON.stringify({ fleets: [{ key: 'bravo' }], default_fleet: 'bravo', default_fleet_fallback: false, home_station: id }), { status: 200 });
    });
    const r = await saveHomeStation(id);
    expect(seen).toEqual([{ url: '/api/v1/home-station', method: 'PUT', body: { station: id } }]);
    if (!r.ok) throw new Error(r.error);
    expect(r.data).toMatchObject({ home_station: id, default_fleet: 'bravo' });
    expect(r.data.fleets[0]!.key).toBe('bravo');
  });
});

describe('linked fleets', () => {
  const fleets = [
    { station: 's-self', fleet: 'home' },
    { station: 's-dock', fleet: 'work' },
  ];
  const record = (res: () => Response) => {
    const seen: { url: string; method?: string; body?: unknown }[] = [];
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, method: init.method, ...(init.body ? { body: JSON.parse(String(init.body)) } : {}) });
      return res();
    });
    return seen;
  };
  const linked = () => new Response(JSON.stringify({ id: 'a/b c', fleets }), { status: 200 });

  it('POSTs the fleets to link them', async () => {
    const seen = record(linked);
    expect(await linkFleets(fleets)).toMatchObject({ ok: true });
    expect(seen).toEqual([{ url: '/api/v1/stations/links', method: 'POST', body: { fleets } }]);
  });

  it('PATCHes a link’s fleets at its URL-encoded id', async () => {
    const seen = record(linked);
    expect(await changeLink('a/b c', fleets)).toMatchObject({ ok: true });
    expect(seen).toEqual([{ url: '/api/v1/stations/links/a%2Fb%20c', method: 'PATCH', body: { fleets } }]);
  });

  it.each(['.', '..'])('keeps a link id of "%s" on the links route', async (id) => {
    const seen = record(() => new Response(null, { status: 204 }));
    await unlink(id);
    expect(new URL(seen[0]!.url, 'http://admiral').pathname).toMatch(/^\/api\/v1\/stations\/links\/[^/]+$/);
  });

  it('DELETEs a link at its URL-encoded id and takes the empty 204 as success', async () => {
    const seen = record(() => new Response(null, { status: 204 }));
    expect(await unlink('a/b c')).toMatchObject({ ok: true });
    expect(seen).toEqual([{ url: '/api/v1/stations/links/a%2Fb%20c', method: 'DELETE' }]);
  });
});

const SELF = '0123456789abcdef0123456789abcdef';
const OTHER = 'fedcba9876543210fedcba9876543210';

// `path` follows /api/v1 on this station, and /api/v1/stations/<id> on another.
const relayed: { name: string; method: string; path: string; body?: unknown; send: (station?: string) => Promise<unknown> }[] = [
  { name: 'a chat message', method: 'POST', path: '/chat/work/messages', body: { text: 'hi' }, send: (station) => sendChatMessage({ station, key: 'work' }, { text: 'hi' }) },
  { name: "the chat's notes", method: 'GET', path: '/chat/work/notes', send: (station) => getNotes({ station, key: 'work' }) },
  { name: "a routine run's promote", method: 'POST', path: '/fleets/work/routines/r%201/runs/t%2F2/promote', send: (station) => promoteRoutineRun({ station, key: 'work' }, 'r 1', 't/2') },
  { name: 'a routine mute', method: 'POST', path: '/fleets/work/routines/r%201/mute', body: { by: 'sender', value: 'bot' }, send: (station) => muteRoutine({ station, key: 'work' }, 'r 1', { by: 'sender', value: 'bot' }) },
  { name: 'a need card answer', method: 'POST', path: '/chat/work/need-cards/n%201/answer', body: { answer: 'yes' }, send: (station) => answerNeedCard({ station, key: 'work' }, 'n 1', { answer: 'yes' }) },
  { name: 'a routine create', method: 'POST', path: '/fleets/work/routines', body: { name: 'sweep' }, send: (station) => createRoutine({ station, key: 'work' }, { name: 'sweep' }) },
  { name: 'a routine save', method: 'PUT', path: '/fleets/work/routines/r%201', body: { name: 'sweep' }, send: (station) => saveRoutine({ station, key: 'work' }, 'r 1', { name: 'sweep' }) },
  { name: 'a routine delete', method: 'DELETE', path: '/fleets/work/routines/r%201', send: (station) => deleteRoutine({ station, key: 'work' }, 'r 1') },
  { name: 'a routine switch', method: 'POST', path: '/fleets/work/routines/r%201/on', send: (station) => setRoutineOn({ station, key: 'work' }, 'r 1', true) },
  { name: "a fleet's Hold fire on", method: 'POST', path: '/fleets/work/hold-fire/on', send: (station) => setFleetHoldFire({ station, key: 'work' }, true) },
  { name: 'a standing orders save', method: 'PUT', path: '/fleets/work/standing-orders', body: { guidance: 'small PRs' }, send: (station) => saveStandingOrders({ station, key: 'work' }, { guidance: 'small PRs' }) },
  { name: 'a campaign search', method: 'GET', path: '/fleets/work/campaigns/search?q=a%26b', send: (station) => searchCampaigns({ station, key: 'work' }, 'a&b') },
  { name: 'a campaign by id', method: 'GET', path: '/campaigns/c%2F1', send: (station) => fetchCampaign({ station, id: 'c/1' }) },
  { name: 'the campaigns list', method: 'GET', path: '/campaigns', send: (station) => fetchCampaigns(station) },
  { name: 'a campaign create', method: 'POST', path: '/campaigns/create', body: { title: 't' }, send: (station) => createCampaign({ title: 't' }, station) },
  { name: "a fleet's repos", method: 'GET', path: '/fleets/work/repos', send: (station) => fetchFleetRepos({ station, key: 'work' }) },
  { name: "a source's page", method: 'GET', path: '/sources/a%20b/page', send: (station) => fetchModulePage({ station, key: 'a b' }) },
  { name: "a source's row action", method: 'POST', path: '/sources/a%20b/rows/r%2F1/actions/x%20y/run', body: { values: {} }, send: (station) => runModuleAction({ station, key: 'a b' }, { id: 'r/1' }, 'x y', {}) },
  { name: "a source's schema", method: 'GET', path: '/sources/a%20b/schema', send: (station) => fetchSchema({ station, key: 'a b' }) },
  { name: "a station's config", method: 'GET', path: '/config', send: (station) => fetchFleetsView(station) },
  { name: "a station's sources", method: 'GET', path: '/sources', send: (station) => fetchSources(station) },
];

describe('fleet, order source and campaign requests', () => {
  let seen: { url: string; method: string; body?: unknown }[] = [];
  beforeEach(() => {
    seen = [];
    thisStation.value = SELF;
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      seen.push({ url, method: init?.method ?? 'GET', ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}) });
      return new Response(url.endsWith('/sources') ? '[]' : '{}', { status: 200 });
    });
  });
  afterEach(() => {
    thisStation.value = '';
    vi.useRealTimers();
  });

  const request = (r: (typeof relayed)[number], url: string) => ({ url, method: r.method, ...(r.body ? { body: r.body } : {}) });

  it.each(relayed)("reaches another station's $name through the relay", async (r) => {
    await r.send(OTHER);
    expect(seen).toEqual([request(r, `/api/v1/stations/${OTHER}${r.path}`)]);
  });

  it.each(relayed)("sends $name to this station's own path", async (r) => {
    await r.send();
    await r.send(SELF);
    expect(seen).toEqual([request(r, `/api/v1${r.path}`), request(r, `/api/v1${r.path}`)]);
  });

  const launch = { fleet: 'work', harness: 'claude', text: 'fix it' };

  it("launches another station's fleet through that station's fleet-launch", async () => {
    await launchInFleet({ station: OTHER, key: 'work' }, launch);
    expect(seen).toEqual([{ url: `/api/v1/stations/${OTHER}/fleet-launch`, method: 'POST', body: launch }]);
  });

  it('launches a local fleet through /ships', async () => {
    await launchInFleet({ key: 'work' }, launch);
    await launchInFleet({ station: SELF, key: 'work' }, launch);
    expect(seen).toEqual(Array(2).fill({ url: '/api/v1/ships', method: 'POST', body: launch }));
  });

  it("reads another station's launch lists: dirs beside fleet-launch, skills and crew from its launch orders", () => {
    const a = { station: OTHER, key: 'work' };
    expect(launchListsPath(a, 'dirs')).toBe(`/stations/${OTHER}/fleet-launch/dirs`);
    expect(launchListsPath(a, 'skills')).toBe(`/stations/${OTHER}/launch-orders/skills`);
    expect(launchListsPath(a, 'crew')).toBe(`/stations/${OTHER}/launch-orders/crew`);
  });

  it("reads a local fleet's launch lists from its own launch orders", () => {
    for (const station of [undefined, SELF]) {
      const a = { station, key: 'work' };
      expect([launchListsPath(a, 'dirs'), launchListsPath(a, 'skills'), launchListsPath(a, 'crew')]).toEqual(['/launch-orders/dirs', '/launch-orders/skills', '/launch-orders/crew']);
    }
  });

  it("launches another station's campaign child through its campaign route, not fleet-launch", () => {
    expect(campaignLaunchPath({ station: OTHER, id: 'c/1' })).toBe(`/stations/${OTHER}/campaigns/c%2F1/launch`);
  });

  it("launches a local campaign's child through its own campaign route", () => {
    expect(campaignLaunchPath({ id: 'c/1' })).toBe('/campaigns/c%2F1/launch');
    expect(campaignLaunchPath({ station: SELF, id: 'c/1' })).toBe('/campaigns/c%2F1/launch');
  });

  it("asks for a source's icon from the source's station", () => {
    expect(iconSrc('/api/plugins/gh/icon', OTHER)).toBe(`/api/v1/stations/${OTHER}/plugins/gh/icon`);
    expect(iconSrc('', OTHER)).toBe('');
  });

  it.each([
    '/api/plugins/../icon',
    '/api/plugins/%2e%2e/icon',
    '/api/plugins/gh.x/icon',
    '/api/plugins/a/b/icon',
    '/api/plugins/a\\b/icon',
    '/api/plugins/a?/icon',
    '/api/plugins/gh/icon?x=1',
    '/api/../x',
    '/api/ships',
    '//evil/x',
    'javascript:alert(1)',
    'https://evil.example/api/plugins/gh/icon',
  ])("asks another station for nothing but a plugin icon: %s", (url) => {
    expect(iconSrc(url, OTHER)).toBe('');
  });

  it("holds a source stamped with this station's id to a plugin icon too", () => {
    expect(iconSrc('/api/ships', SELF)).toBe('');
  });

  it('leaves a local icon where it is', () => {
    expect(iconSrc('/api/plugins/gh/icon')).toBe('/api/v1/plugins/gh/icon');
    expect(iconSrc('/api/plugins/gh/icon', SELF)).toBe('/api/v1/plugins/gh/icon');
  });
});

describe('sourceAddress', () => {
  const rows = [{ key: 'orders', station: OTHER }];
  beforeEach(() => {
    thisStation.value = SELF;
  });
  afterEach(() => {
    thisStation.value = '';
  });

  it.each([
    ['another station\x27s listed source', 'orders', { station: OTHER, key: 'zulu' }, rows, { station: OTHER, key: 'orders' }],
    ['another station\x27s unlisted source, never this station\x27s', 'gone', { station: OTHER, key: 'zulu' }, rows, null],
    ['this station\x27s listed source', 'orders', { key: 'zulu' }, [{ key: 'orders' }], { key: 'orders' }],
    ['this station\x27s unlisted source', 'gone', { key: 'zulu' }, [], { key: 'gone' }],
    ['a source stamped with this station\x27s id', 'orders', { key: 'zulu' }, [{ key: 'orders', station: SELF }], { key: 'orders' }],
  ])('addresses %s', (_, key, fleet, list, want) => {
    expect(sourceAddress(list, key, fleet)).toEqual(want);
  });
});

describe('a risk_unaccepted refusal', () => {
  it('carries the fleet, harness and platform the server named, as it carries the cause', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ error: 'Nobody has accepted Copilot\'s risks on this Mac in this fleet.', cause: 'risk_unaccepted', fleet: 'work', harness: 'copilot', platform: 'darwin' }), { status: 409 }));
    const r = await launchShip('/api/v1/ships', { fleet: 'work', harness: 'copilot' });
    expect(r).toMatchObject({ ok: false, status: 409, cause: 'risk_unaccepted', fleet: 'work', harness: 'copilot', platform: 'darwin' });
  });
});

describe('setMergeMethod', () => {
  const REMOTE = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';
  function record() {
    const seen: { url: string; method?: string; token?: string; body?: unknown }[] = [];
    vi.stubGlobal('document', { querySelector: (q: string) => (q === 'meta[name="admiral-merge-token"]' ? { content: 'fake-merge-token' } : null) });
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, method: init.method, token: new Headers(init.headers).get('X-Admiral-Merge-Token') ?? undefined, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return new Response(JSON.stringify({ merge_method: 'rebase', merge_methods: ['merge', 'rebase'], merge_method_default: 'merge' }), { status: 200 });
    });
    return seen;
  }

  it('PUTs the method with the merge token to the ship, and answers the ship\'s merge fields', async () => {
    const seen = record();
    const r = await setMergeMethod({ session: 'mm-1' }, 'rebase');
    expect(seen).toEqual([{ url: '/api/v1/ships/mm-1/merge-method', method: 'PUT', token: 'fake-merge-token', body: { method: 'rebase' } }]);
    expect(r).toEqual({ ok: true, data: { merge_method: 'rebase', merge_methods: ['merge', 'rebase'], merge_method_default: 'merge' } });
  });

  it('sends an empty method to go back to the GitHub default', async () => {
    const seen = record();
    await setMergeMethod({ session: 'mm-2' }, '');
    expect(seen[0]?.body).toEqual({ method: '' });
  });

  it('goes through the home station for a ship on another station', async () => {
    const seen = record();
    await setMergeMethod({ session: 'mm-3', station: REMOTE }, 'squash');
    expect(seen).toEqual([{ url: `/api/v1/stations/${REMOTE}/ships/mm-3/merge-method`, method: 'PUT', token: 'fake-merge-token', body: { method: 'squash' } }]);
  });

  it('answers a refusal with its reason', async () => {
    vi.stubGlobal('document', { querySelector: () => null });
    answer(409, { error: 'the repository does not allow squash' });
    expect(await setMergeMethod({ session: 'mm-4' }, 'squash')).toMatchObject({ ok: false, status: 409, error: 'the repository does not allow squash' });
  });
});

describe('a merge action from a page served without the token', () => {
  it('asks the server for it once, and after a refused ask still sends the action', async () => {
    vi.stubGlobal('document', { querySelector: () => null });
    let give = false;
    const seen: [string, string | null][] = [];
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      const token = new Headers(init.headers).get('X-Admiral-Merge-Token');
      seen.push([url, token]);
      if (url === '/api/v1/merge-token') return give ? new Response('{"token":"fake-merge-token"}') : new Response('{"error":"no"}', { status: 403 });
      return token ? new Response('{}') : new Response('{"error":"merging needs the shell\'s merge token"}', { status: 403 });
    });

    expect(await mergeShip({ session: 'vane' })).toMatchObject({ ok: false, error: "merging needs the shell's merge token" });
    expect(seen.map(([url]) => url)).toEqual(['/api/v1/merge-token', '/api/v1/ships/vane/merge']);

    give = true;
    seen.length = 0;
    const both = await Promise.all([mergeShip({ session: 'vane' }), setAutoMerge({ session: 'vane' }, true)]);
    await restartStation('mini');
    expect(both.map((r) => r.ok)).toEqual([true, true]);
    expect(seen.filter(([url]) => url === '/api/v1/merge-token')).toHaveLength(1);
    expect(seen.filter(([url]) => url !== '/api/v1/merge-token').map(([, token]) => token)).toEqual(['fake-merge-token', 'fake-merge-token', 'fake-merge-token']);
  });
});
