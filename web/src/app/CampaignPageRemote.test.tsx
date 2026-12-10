// The Campaign page of another station's campaign: what it reads, acts on and links to.
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, describe, expect, onTestFinished, test, vi } from 'vitest';
import type { Campaign, CampaignNode } from './campaign';
import { act } from 'preact/test-utils';
import { askedStudio, AWAY, boot, dock, fleet, GONE, OFFLINE_LINE, reachedStudio, settled, socket, STUDIO, stopAll, stubServer } from './testRemoteFleets';
import { ship } from './testStations';

const timers = vi.spyOn(globalThis, 'setInterval');
afterEach(() => {
  cleanup();
  for (const r of timers.mock.results) clearInterval(r.value as ReturnType<typeof setInterval>);
  timers.mockClear();
  stopAll();
});

const HERE = '/api/v1/campaigns/camp-1';
const THERE = `/api/v1/stations/${STUDIO}/campaigns/camp-1`;
const ref = encodeURIComponent(AWAY);
const rootUrl = 'https://github.com/acme/widgets/issues/20';
const childUrl = 'https://github.com/acme/widgets/issues/21';
const none = { kind: 'none', name: '', args: '' } as const;
const child: CampaignNode = { number: 21, title: 'Map the parser', url: childUrl, repo: 'acme/widgets', status: 'ready', mode: 'with-you', skill: none, default_mode: 'without-you', default_skill: none, overridden: true, labels: ['ready-for-agent'] };
const campaign = (title: string, extra: Partial<Campaign> = {}, node: Partial<CampaignNode> = {}): Campaign => ({
  id: 'camp-1',
  url: rootUrl,
  fleet: 'zulu',
  work_repo: '',
  ended: false,
  last_read: '',
  read_error: '',
  progress: { closed: 0, total: 1 },
  counts: { ready: 1 },
  title,
  number: 20,
  repo: 'https://github.com/acme/widgets',
  followed_at: '',
  ready_with_you: 1,
  ready_without_you: 0,
  reading: false,
  root: { ...child, number: 20, title, url: rootUrl, parent: true, labels: ['wayfinder:map'], children: [{ ...child, ...node }] },
  ...extra,
});

async function show({ url = `/app/campaigns/camp-1?fleet=${AWAY}`, far = {} as Partial<Campaign>, node = {} as Partial<CampaignNode> } = {}) {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  server.answers[HERE] = campaign('Local parser');
  server.answers[THERE] = campaign('Far parser', far, node);
  const bodies: Record<string, unknown> = {};
  const answer = fetch;
  vi.stubGlobal('fetch', (input: string, init: RequestInit = {}) => {
    if (init.body) bodies[`${init.method} ${new URL(input, 'http://admiral.test').pathname}`] = JSON.parse(String(init.body));
    return answer(input, init);
  });
  const page = await boot(url);
  const campaigns = await import('./campaignsLink');
  const { stationName } = await import('./stations');
  await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
  await vi.waitFor(() => expect(stationName(STUDIO)).toBe('Studio'));
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  const { CampaignPage, CampaignsNav } = await import('./CampaignPage');
  render(
    <>
      <nav>
        <CampaignsNav />
      </nav>
      <CampaignPage id="camp-1" title />
    </>,
  );
  return { server, bodies, campaigns, ...page };
}

const main = () => within(screen.getByRole('main'));
const shown = (title: string) => vi.waitFor(() => expect(main().getByRole('heading', { level: 1 }).textContent).toBe(title));
const openChild = async () => {
  fireEvent.click(main().getByRole('button', { name: /Map the parser/ }));
  return within(await screen.findByRole('dialog', { name: 'Map the parser' }));
};
const writes = (server: ReturnType<typeof stubServer>) => server.sent.filter((r) => !r.startsWith('GET '));

test("reads another station's campaign from that station and lists it for that fleet", async () => {
  const page = await show();
  await shown('Far parser');
  expect(page.server.count(`GET ${HERE}`)).toBe(0);
  const row = await vi.waitFor(() => within(screen.getByRole('navigation')).getByRole('link', { name: /Far parser/ }));
  expect(row.getAttribute('href')).toBe(`/app/campaigns/camp-1?fleet=${ref}`);
});

test('names the fleet of that station, and the crumb goes back to its campaigns', async () => {
  const page = await show();
  await shown('Far parser');
  await vi.waitFor(() => expect(main().getByText('Far harbor')).toBeTruthy());
  const crumb = main().getByRole('link', { name: 'Campaigns' });
  expect(crumb.getAttribute('href')).toBe(`/app/campaigns?fleet=${ref}`);
  fireEvent.click(crumb);
  expect(page.router.loc.value).toEqual({ path: '/app/campaigns', search: `?fleet=${ref}` });
});

test("saves a child's mode at that station", async () => {
  const page = await show();
  await shown('Far parser');
  const sheet = await openChild();
  fireEvent.click(sheet.getByRole('radio', { name: 'Without you' }));
  await vi.waitFor(() => expect(writes(page.server)).toEqual([`PUT ${THERE}/override`]));
});

test('saves the work repo at that station', async () => {
  const page = await show();
  await shown('Far parser');
  fireEvent.click(main().getByRole('button', { name: 'Set work repo' }));
  fireEvent.input(main().getByRole('textbox', { name: 'Work repo' }), { target: { value: 'github.com/acme/gears' } });
  fireEvent.click(main().getByRole('button', { name: 'Save work repo' }));
  await vi.waitFor(() => expect(writes(page.server)).toEqual([`PUT ${THERE}/work-repo`]));
});

test('saves ships per campaign at that station', async () => {
  const page = await show();
  await shown('Far parser');
  fireEvent.input(main().getByRole('spinbutton', { name: 'Ships per campaign' }), { target: { value: '3' } });
  fireEvent.click(main().getByRole('button', { name: 'Save ships per campaign' }));
  await vi.waitFor(() => expect(writes(page.server)).toEqual([`PUT ${THERE}/max-ships`]));
});

test('unfollows at that station', async () => {
  const page = await show();
  await shown('Far parser');
  fireEvent.click(main().getByRole('button', { name: 'Unfollow' }));
  await vi.waitFor(() => expect(writes(page.server)).toEqual([`POST ${THERE}/unfollow`]));
});

test('follows again at that station, into the same fleet', async () => {
  const page = await show({ far: { ended: true, end_reason: 'unfollowed' } });
  await shown('Far parser');
  fireEvent.click(main().getByRole('button', { name: 'Follow again' }));
  const post = `POST /api/v1/stations/${STUDIO}/campaigns`;
  await vi.waitFor(() => expect(writes(page.server)).toEqual([post]));
  expect(page.bodies[post]).toEqual({ reference: rootUrl, fleet: 'zulu' });
});

const SWITCH = `/api/v1/stations/${STUDIO}/chat/zulu/commitments/k1/auto-merge`;
const TOKEN = 'fake-token-merge';

async function showSwitch(refusal?: { status: number; error: string }) {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = TOKEN;
  document.head.append(meta);
  onTestFinished(() => meta.remove());
  const page = await show({ far: { commitment: { id: 'k1', ts: '', auto_merge: false } } });
  page.server.answers[SWITCH] = { auto_merge: true };
  const tokens: (string | null)[] = [];
  const answer = fetch;
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const res = await answer(input, init);
    if (init.method !== 'PUT') return res;
    tokens.push(new Headers(init.headers).get('X-Admiral-Merge-Token'));
    return refusal ? new Response(JSON.stringify({ error: refusal.error }), { status: refusal.status }) : res;
  });
  await shown('Far parser');
  const toggle = () => main().getByRole('switch', { name: 'Auto-merge' });
  expect(toggle().getAttribute('aria-disabled')).not.toBe('true');
  fireEvent.click(toggle());
  return { ...page, tokens, toggle };
}

test("turns on commitment auto-merge at the campaign's station, with the merge token", async () => {
  const page = await showSwitch();
  await vi.waitFor(() => expect(page.toggle().getAttribute('aria-checked')).toBe('true'));
  expect(writes(page.server)).toEqual([`PUT ${SWITCH}`]);
  expect(page.bodies[`PUT ${SWITCH}`]).toEqual({ on: true });
  expect(page.tokens).toEqual([TOKEN]);
  expect(screen.queryByText(/Only on .+ itself/)).toBeNull();
});

test.each([
  ["its station's refusal as sent", 502, 'Studio refused this merge; it may need an update', 'Studio refused this merge; it may need an update', false],
  ['a stale merge token as a reload', 403, "merging needs the shell's merge token", 'Admiral restarted, reload to change auto-merge', true],
])("another station's commitment switch shows %s", async (_, status, error, said, reload) => {
  const page = await showSwitch({ status, error });
  await vi.waitFor(() => expect(screen.getByRole('alert').textContent).toContain(said));
  expect(screen.queryByRole('button', { name: 'Reload' }) !== null).toBe(reload);
  expect(screen.queryByText(/Admiral restarted/) !== null).toBe(reload);
  expect(page.toggle().getAttribute('aria-checked')).toBe('false');
});

test("Open bridge goes to the child's ship on that station, in that fleet", async () => {
  const page = await show({ node: { status: 'underway', ship: 'saltpaw' } });
  await shown('Far parser');
  const at = { source: 'campaign', url: childUrl };
  page.link.ships.value = [ship(undefined, 's-here', 'saltpaw', at), ship(STUDIO, 's-far', 'saltpaw', at)];
  const sheet = await openChild();
  const bridge = await vi.waitFor(() => sheet.getByRole('link', { name: 'Open bridge' }));
  expect(bridge.getAttribute('href')).toBe(`/app/stations/${STUDIO}/ships/s-far?fleet=${ref}`);
  fireEvent.click(bridge);
  expect(page.router.loc.value).toEqual({ path: `/app/stations/${STUDIO}/ships/s-far`, search: `?fleet=${ref}` });
});

test("showing another station's fleet on the same campaign path reads that station's campaign", async () => {
  const page = await show({ url: '/app/campaigns/camp-1?fleet=zulu' });
  await shown('Local parser');
  page.router.go('/app/campaigns/camp-1', `?fleet=${ref}`);
  await shown('Far parser');
  expect(page.server.count(`GET ${THERE}`)).toBe(1);
});

describe('the Campaigns list of an offline station', () => {
  async function list(offline?: Record<string, { seen?: string; reason?: string }>) {
    const server = stubServer();
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    server.answers['/api/v1/campaigns'] = { campaigns: [] };
    server.answers[`/api/v1/stations/${STUDIO}/campaigns`] = { campaigns: [campaign('Far parser')] };
    const page = await boot(`/app/campaigns?fleet=${AWAY}`, { offline });
    const link = await import('./campaignsLink');
    onTestFinished(link.watchCampaigns());
    await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
    await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
    const { CampaignsList } = await import('./CampaignPage');
    render(<CampaignsList phone={false} title />);
    return { server, campaigns: link, ...page };
  }

  test("reads that the station is offline instead of loading, and never reads campaigns from it", async () => {
    const { server, campaigns, ...page } = await list(GONE);
    await settled(page);
    await act(async () => void (await campaigns.refreshCampaigns()));
    expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Campaigns' })).toBeTruthy();
    expect(screen.queryByText(/Follow a campaign with Add campaign/)).toBeNull();
    expect(reachedStudio(server)).toEqual([]);
    expect(askedStudio()).toEqual([]);
  });

  test('lists the far campaigns once the station returns, with no reload', async () => {
    // The debounce after a ships change never fires, so only the station returning can read.
    const later = globalThis.setTimeout;
    vi.spyOn(globalThis, 'setTimeout').mockImplementation(((fn: () => void, ms?: number, ...rest: unknown[]) => (ms === 800 ? 0 : later(fn, ms, ...rest))) as typeof setTimeout);
    onTestFinished(() => void vi.restoreAllMocks());
    const { server, ...page } = await list(GONE);
    await settled(page);
    await screen.findByText(OFFLINE_LINE);
    await act(async () => {
      page.link.offline.value = {};
    });
    await vi.waitFor(() => expect(screen.getByRole('link', { name: /Far parser/ })).toBeTruthy());
    expect(screen.queryByText(OFFLINE_LINE)).toBeNull();
    expect(server.count(`GET /api/v1/stations/${STUDIO}/campaigns`)).toBeGreaterThan(0);
  });

  test('reads the far campaigns no more often when the ships change while the station is online', async () => {
    const { server, ...page } = await list();
    await settled(page);
    await vi.waitFor(() => expect(server.count(`GET /api/v1/stations/${STUDIO}/campaigns`)).toBeGreaterThan(0));
    const before = server.count(`GET /api/v1/stations/${STUDIO}/campaigns`);
    await act(async () => {
      for (let i = 0; i < 5; i++) socket().receive({ type: 'ships', ships: [] });
    });
    expect(server.count(`GET /api/v1/stations/${STUDIO}/campaigns`)).toBe(before);
  });

  test("keeps a fleet of this station reading as before while another station is offline", async () => {
    const server = stubServer();
    server.answers['/api/v1/campaigns'] = { campaigns: [] };
    const page = await boot('/app/campaigns?fleet=alpha', { offline: GONE });
    const link = await import('./campaignsLink');
    onTestFinished(link.watchCampaigns());
    await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
    const { CampaignsList } = await import('./CampaignPage');
    render(<CampaignsList phone={false} title />);
    await screen.findByText(/Follow a campaign with Add campaign/);
    expect(screen.queryByText(OFFLINE_LINE)).toBeNull();
  });
});
