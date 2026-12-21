// Add campaign on another station's fleet: the drafting ship and the confirm step go to that station.
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { dock, fleet, GONE, listed, STUDIO, stopAll, studio, stubServer, boot } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const there = `/api/v1/stations/${STUDIO}`;
const local = '/api/v1';
const checkout = (name: string, ...remotes: string[]) => ({ path: `/work/${name}`, name, kind: 'checkout', remotes });
const github = { key: 'github', plugin: 'github', fleet: 'zulu', name: 'github', icon_url: '', has_schema: true, state: 'ok', error: null };

interface Sent {
  method: string;
  path: string;
  query: string;
  body: unknown;
}

// A station Studio whose zulu fleet has a claude dock, with every route the modal reads stubbed on both stations.
async function start(opts: { station?: ReturnType<typeof listed>; configured?: boolean; offline?: Record<string, { reason?: string }> } = {}) {
  const server = stubServer();
  server.stations = [opts.station ?? studio()];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  const bodies: Sent[] = [];
  const base = globalThis.fetch;
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(String(input), 'http://admiral.test');
    bodies.push({ method: init.method ?? 'GET', path: url.pathname, query: url.search, body: init.body ? JSON.parse(String(init.body)) : undefined });
    return base(input, init);
  });
  const on = (path: string, answer: unknown) => (server.answers[`${there}${path}`] = answer);
  on('/fleets/zulu/campaigns/search', { results: [] });
  on('/fleet-launch/dirs', { entries: [{ path: '/work/widgets', name: 'widgets', kind: 'checkout', ships_here: 0, remotes: [] }], selected: '/work/widgets', clone: null });
  on('/launch-orders/skills', { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [{ name: 'wayfinder', description: '' }] });
  on('/fleets/zulu/drafting', { skill: 'wayfinder', harnesses: [{ harness: 'claude', names: ['wayfinder'] }] });
  on('/fleet-launch', { ship: { session: 'zulu-7' } });
  on('/fleets/zulu/campaigns/draft', { title: 'Pool: sensor work', body: 'Restates the idea.' });
  on('/fleets/zulu/repos', { repos: [checkout('widgets', 'github.com/acme/widgets')] });
  on('/sources', [github]);
  on('/sources/github/settings', { name: 'github', settings: { account: 'octo-far', host: 'github.com' } });
  on('/campaigns/create', { id: 'camp-9', fleet: 'zulu', title: 'Pool work', progress: { closed: 0, total: 0 }, counts: {}, ended: false });
  const page = await boot(`/app/campaigns?fleet=${STUDIO}:zulu`, { offline: opts.offline });
  // An offline or outdated station's config is never read, so only a working one is waited on.
  if (opts.configured !== false) await vi.waitFor(() => expect(page.fleets.remoteConfigs.value[STUDIO]).toBeTruthy());
  const { AddCampaign } = await import('./AddCampaign');
  const onClose = vi.fn();
  render(<AddCampaign fleet={{ station: STUDIO, key: 'zulu' }} onClose={onClose} />);
  const sentTo = (method: string, path: string) => bodies.filter((b) => b.method === method && b.path === path);
  return { server, page, onClose, bodies, sentTo };
}

const startRow = () => screen.findByRole('button', { name: /^Start a new campaign/ });
const toTextStep = async (typed = 'pool work') => {
  fireEvent.input(await screen.findByPlaceholderText('Search, #n, owner/repo#n or a URL'), { target: { value: typed } });
  fireEvent.click(await startRow());
  return screen.findByRole('textbox', { name: 'What is this campaign for?' });
};
const launchButton = () => screen.findByRole('button', { name: 'Launch drafting ship' }) as Promise<HTMLButtonElement>;

describe("another station's fleet", () => {
  test('Start a new campaign is offered, with no line that it is only on that station', async () => {
    await start();
    const row = (await startRow()) as HTMLButtonElement;
    expect(row.disabled).toBe(false);
    expect(screen.queryByText(/Only on/)).toBeNull();
  });

  test("a drafting ship launches on that station, never here, and the shell opens it at that station's path", async () => {
    const { page, onClose, sentTo, bodies } = await start();
    await toTextStep('pool work');
    const launch = await launchButton();
    await waitFor(() => expect(launch.disabled).toBe(false));
    fireEvent.click(launch);
    await waitFor(() => expect(sentTo('POST', `${there}/fleet-launch`)).toHaveLength(1));
    expect(sentTo('POST', `${there}/fleet-launch`)[0]!.body).toEqual({
      drafting: true,
      fleet: 'zulu',
      harness: 'claude',
      dir: '/work/widgets',
      text: 'pool work',
      skill: { kind: 'skill', name: 'wayfinder' },
    });
    expect(sentTo('POST', `${local}/ships`)).toEqual([]);
    await waitFor(() => expect(location.pathname).toBe(page.address.shipPath({ station: STUDIO, session: 'zulu-7' })));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(bodies.filter((b) => b.path.startsWith(`${local}/launch-orders`) || b.path === `${local}/fleets/zulu/drafting`)).toEqual([]);
  });

  test("the drafting skill is read from that station's dock and saved there after the launch", async () => {
    const { sentTo } = await start();
    await toTextStep();
    await waitFor(() => expect(sentTo('GET', `${there}/fleets/zulu/drafting`)).toHaveLength(1));
    expect(sentTo('GET', `${there}/fleets/zulu/drafting`)[0]!.query).toBe('?dir=%2Fwork%2Fwidgets');
    expect(sentTo('POST', `${there}/fleet-launch/dirs`)[0]!.body).toEqual({ fleet: 'zulu', harness: 'claude' });
    await waitFor(() => expect(sentTo('GET', `${there}/launch-orders/skills`)).toHaveLength(1));
    const launch = await launchButton();
    await waitFor(() => expect(launch.disabled).toBe(false));
    fireEvent.click(launch);
    await waitFor(() => expect(sentTo('PUT', `${there}/fleets/zulu/drafting`)).toEqual([expect.objectContaining({ body: { skill: 'wayfinder' } })]));
    expect(sentTo('PUT', `${local}/fleets/zulu/drafting`)).toEqual([]);
  });

  test("Next reads that station's repos, sources and settings and creates the campaign there", async () => {
    const { sentTo, bodies } = await start();
    await toTextStep('pool work');
    // A saved drafting skill makes the step launch a ship; Next and Draft are the no-skill path.
    const skill = await screen.findByRole('combobox', { name: 'Drafting skill' });
    await waitFor(() => expect((skill as HTMLSelectElement).value).toBe('wayfinder'));
    fireEvent.change(skill, { target: { value: '' } });
    fireEvent.click(await screen.findByRole('button', { name: /^(Draft|Next)$/ }));
    const title = (await screen.findByRole('textbox', { name: 'Title' })) as HTMLInputElement;
    await waitFor(() => expect(title.disabled).toBe(false));
    fireEvent.input(title, { target: { value: 'Pool work' } });
    fireEvent.click(await screen.findByRole('button', { name: 'Create campaign' }));
    await waitFor(() => expect(sentTo('POST', `${there}/campaigns/create`)).toHaveLength(1));
    expect(sentTo('POST', `${there}/campaigns/create`)[0]!.body).toMatchObject({ repo: 'acme/widgets', fleet: 'zulu', title: 'Pool work' });
    expect(sentTo('GET', `${there}/fleets/zulu/repos`)).toHaveLength(1);
    expect(sentTo('GET', `${there}/sources`)).toHaveLength(1);
    expect(sentTo('GET', `${there}/sources/github/settings`)).toHaveLength(1);
    expect(bodies.filter((b) => b.path === `${local}/fleets/zulu/repos` || b.path === `${local}/sources` || b.path === `${local}/campaigns/create`)).toEqual([]);
  });

  test.each([
    ['is offline', { station: studio({ online: false, reason: 'no answer for 2 minutes' }), offline: GONE }, 'Studio is offline'],
    ['needs an update', { station: studio({ missing: ['fleet-relay'] }) }, 'Studio needs an update for this'],
  ])('a station that %s keeps Start a new campaign off and a tap says why', async (_, opts, reason) => {
    const { sentTo, bodies } = await start({ ...opts, configured: false });
    expect(screen.queryByText(reason)).toBeNull();
    fireEvent.click(await startRow());
    expect(await screen.findByText(reason)).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'What is this campaign for?' })).toBeNull();
    expect(screen.queryByText(/Only on/)).toBeNull();
    expect(sentTo('POST', `${there}/fleet-launch`)).toEqual([]);
    expect(bodies.filter((b) => b.path.endsWith('/drafting') || b.path.includes('fleet-launch'))).toEqual([]);
  });
});

describe("another station's AdmiralBot draft", () => {
  test("Create reads that station's repos, sources and settings", async () => {
    const server = stubServer();
    server.stations = [studio()];
    const calls: string[] = [];
    const base = globalThis.fetch;
    vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
      calls.push(`${init.method ?? 'GET'} ${new URL(String(input), 'http://admiral.test').pathname}`);
      return base(input, init);
    });
    server.answers[`${there}/fleets/zulu/repos`] = { repos: [checkout('widgets', 'github.com/acme/widgets')] };
    server.answers[`${there}/sources`] = [github];
    server.answers[`${there}/sources/github/settings`] = { name: 'github', settings: { account: 'octo-far', host: 'github.com' } };
    await boot('/app/inbox?fleet=zulu');
    const { Peek } = await import('./Peek');
    const entry = {
      station: STUDIO,
      key: `item:${STUDIO}/_admiral/d1`,
      type: 'item',
      session: '_admiral',
      id: 'd1',
      folded: null,
      since: 0,
      fleet: { key: 'zulu', name: 'Far harbor', color: '#2a9d8f' },
      item: {
        id: 'd1',
        kind: 'campaign_draft',
        name: 'AdmiralBot',
        title: 'AdmiralBot drafted a campaign',
        fleet: 'zulu',
        campaign_draft: { fleet: 'zulu', repo: 'acme/widgets', title: 'Speed up the map', body: 'Faster.', via: 'admiralbot' },
      },
    } as unknown as Entry;
    render(<Peek entry={entry} fold={() => {}} />);
    await waitFor(() => expect(calls).toContain(`GET ${there}/fleets/zulu/repos`));
    await waitFor(() => expect(calls).toContain(`GET ${there}/sources/github/settings`));
    expect(calls).toContain(`GET ${there}/sources`);
    expect(calls.filter((c) => c === `GET ${local}/fleets/zulu/repos` || c === `GET ${local}/sources`)).toEqual([]);
  });
});
