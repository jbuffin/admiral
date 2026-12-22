// Another station's fleet in Preferences: its pages show that station's saved values and save them there.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { AWAY, boot, fleet, listed, STUDIO, stopAll, stubServer, studio } from './testRemoteFleets';

afterEach(stopAll);

const claude = { harness: 'claude', offered: true, reason: '', capability: '', models: ['sonnet', 'opus'], efforts: ['', 'low', 'high'] };
const chat = { harness: 'claude', model: 'sonnet', effort: '', context_threshold: 150000, on: true, off_reason: '', harnesses: ['claude'], harness_options: [claude], models: claude.models, efforts: claude.efforts };
const limits = {
  sender_allowlist: [],
  quiet_hours: [],
  repo_allowlist: [],
  wall_clock_minutes: 60,
  quota_hold_percent: 90,
  skip: { labels: [], senders: [], dedupe_keys: [] },
  rates: { launches_per_hour: 2, launches_per_sender_per_day: 1, concurrent: 7 },
  ceilings: { t1: { level: 'A5', asks_first: true }, t2: { level: 'A1' }, t3: { level: 'A0' }, fleet: { level: 'A5' } },
};
const there = (extra: Record<string, unknown> = {}) => fleet('zulu', 'Far harbor', { search_roots: ['~/far'], owners: ['far-owner'], chat, limits, ...extra });
const peer = (route: string) => `/api/v1/stations/${STUDIO}/${route}`;
const trigger = () => document.querySelector('.switcher > button[aria-haspopup]') as HTMLElement;
const isDisabled = (el: HTMLElement) => el.hasAttribute('disabled') || el.getAttribute('aria-disabled') === 'true';

type Server = ReturnType<typeof stubServer>;

function seed(setup: (server: Server) => void = () => {}) {
  const server = stubServer();
  // This station has its own zulu, so a lookup by key alone lands on the wrong fleet.
  server.local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind', { search_roots: ['~/west'], owners: ['west-owner'] })];
  server.configs[STUDIO] = [there(), fleet('yankee', 'Far reef')];
  server.defaults[STUDIO] = 'yankee';
  server.answers[peer('chat/zulu/instructions')] = { text: 'Far rules' };
  server.answers[peer('chat/zulu/notes')] = { notes: [] };
  server.answers[peer('chat/zulu/commitments')] = { commitments: [] };
  server.answers[peer('chat/zulu/restart')] = { running: true };
  server.answers[peer('fleets/zulu/routines')] = { routines: [] };
  setup(server);
  return server;
}

/** Opens Far harbor's fleet settings from the switcher, the way a person gets there. */
async function openSettings(setup?: (server: Server) => void) {
  const server = seed(setup);
  const page = await boot(`/app/ships?fleet=${AWAY}`);
  const { FleetSwitcher } = await import('./FleetSwitcher');
  const { Preferences } = await import('./Preferences');
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  render(<FleetSwitcher sheet={false} />);
  fireEvent.click(trigger());
  const settings = await screen.findByRole('menuitem', { name: /Far harbor fleet settings/ });
  await vi.waitFor(() => expect(isDisabled(settings)).toBe(false));
  fireEvent.click(settings);
  expect(page.router.loc.value.path).toMatch(/^\/app\/preferences\//);
  render(<Preferences phone={false} />);
  return { server, ...page };
}

const nav = (name: string) => within(screen.getByRole('group', { name: 'Far harbor fleet' })).getByRole('link', { name });
const field = (name: string) => screen.findByRole('textbox', { name }) as Promise<HTMLInputElement>;
const save = () => screen.getByRole('button', { name: 'Save' });
const localNames = (page: { fleets: { fleets: { value: { name: string }[] } } }) => page.fleets.fleets.value.map((f) => f.name);

describe('the Fleet page', () => {
  test("shows the station's own fleet when both stations have the key, and saves to that station alone", async () => {
    const page = await openSettings();
    expect((await field('Search root 1')).value).toBe('~/far');
    expect((await field('Owner 1')).value).toBe('far-owner');
    expect(screen.queryByDisplayValue('~/west')).toBeNull();

    fireEvent.click(within(screen.getByRole('group', { name: 'Owners' })).getByRole('button', { name: 'Add owner' }));
    fireEvent.input(screen.getByRole('textbox', { name: 'Owner 2' }), { target: { value: 'acme' } });
    fireEvent.click(save());
    await waitFor(() => expect(page.server.puts[`PUT ${peer('fleets/zulu')}`]).toEqual([{ owners: ['far-owner', 'acme'] }]));
    expect(page.server.sent.filter((r) => r.startsWith('PUT') && !r.includes(STUDIO))).toEqual([]);

    await waitFor(() => expect((screen.getByRole('textbox', { name: 'Owner 2' }) as HTMLInputElement).value).toBe('acme'));
    await waitFor(() => expect(save().hasAttribute('disabled')).toBe(true));
    expect(localNames(page)).toEqual(['Homeport', 'Westwind']);
    expect(page.fleets.fleets.value.find((f) => f.key === 'zulu')?.owners).toEqual(['west-owner']);
    expect(page.fleets.remoteConfigs.value[STUDIO]?.find((f) => f.key === 'zulu')?.owners).toEqual(['far-owner', 'acme']);
  });

  test('shows loading, not editable blanks, until the station sends its config, and then its values', async () => {
    let release = () => {};
    const page = await openSettings((server) => (release = server.hold(peer('config'))));
    await vi.waitFor(() => expect(screen.getByText(/loading/i)).toBeTruthy());
    expect(screen.queryByRole('textbox', { name: 'Clone root' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    expect(page.server.sent.filter((r) => r.startsWith('PUT'))).toEqual([]);
    release();
    expect((await field('Search root 1')).value).toBe('~/far');
  });

  test('loads the station for an address opened while another fleet is the active one', async () => {
    const first = await openSettings();
    await field('Search root 1');
    const address = first.router.loc.value.path;
    cleanup();
    stopAll();

    seed();
    const page = await boot(`${address}?fleet=alpha`);
    const { Preferences } = await import('./Preferences');
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    render(<Preferences phone={false} />);
    expect((await field('Search root 1')).value).toBe('~/far');
    expect(screen.getByText('Far harbor fleet', { selector: '.fleet-label' })).toBeTruthy();
  });

  test("places the station's refusal on its field", async () => {
    const page = await openSettings((server) => (server.refuse[peer('fleets/zulu')] = { status: 400, error: 'fleets.zulu.clone_root: must be absolute or start with ~/' }));
    fireEvent.input(await field('Clone root'), { target: { value: 'relative/dir' } });
    fireEvent.click(save());
    await vi.waitFor(() => expect(screen.getByRole('textbox', { name: 'Clone root' }).getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByRole('alert').textContent).toContain('must be absolute');
    expect(page.server.sent.filter((r) => r.startsWith('PUT') && !r.includes(STUDIO))).toEqual([]);
  });

  test("rereads the station's config when Reload follows a conflict", async () => {
    const page = await openSettings((server) => (server.refuse[peer('fleets/zulu')] = { status: 409, error: 'conflict: the config file changed' }));
    fireEvent.input(await field('Clone root'), { target: { value: '/srv/clones' } });
    fireEvent.click(save());
    const reload = await screen.findByRole('button', { name: 'Reload' });
    page.server.configs[STUDIO] = [there({ search_roots: ['~/moved'] })];
    const local = page.server.count('GET /api/v1/config');
    const before = page.server.count(`GET ${peer('config')}`);
    fireEvent.click(reload);
    await vi.waitFor(() => expect(page.server.count(`GET ${peer('config')}`)).toBeGreaterThan(before));
    await waitFor(() => expect((screen.getByRole('textbox', { name: 'Search root 1' }) as HTMLInputElement).value).toBe('~/moved'));
    expect(page.server.count('GET /api/v1/config')).toBe(local);
    expect(localNames(page)).toEqual(['Homeport', 'Westwind']);
  });

  test('keeps a default-colored fleet from sending an empty color it was not asked to', async () => {
    const page = await openSettings((server) => (server.configs[STUDIO] = [there({ color: '', ink: '', color_index: 2 })]));
    fireEvent.input(await field('Clone root'), { target: { value: '/srv/clones' } });
    fireEvent.click(save());
    await waitFor(() => expect(page.server.puts[`PUT ${peer('fleets/zulu')}`]).toEqual([{ clone_root: '/srv/clones' }]));
  });

  test("shows the station's default fleet, and makes this fleet its default there", async () => {
    const page = await openSettings();
    await field('Search root 1');
    expect(screen.getByText('Default fleet on Studio')).toBeTruthy();
    expect(screen.getByText('The default fleet is Far reef.')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Make default' }));
    await waitFor(() => expect(page.server.puts[`PUT ${peer('default-fleet')}`]).toEqual([{ fleet: 'zulu' }]));
    await screen.findByText('Far harbor is the default fleet.');
    expect(page.server.sent.filter((r) => r.startsWith('PUT') && !r.includes(STUDIO))).toEqual([]);
    expect(page.fleets.defaultFleet.value.key).toBe('alpha');
  });

  test('says the docks are changed on the station', async () => {
    await openSettings();
    await field('Search root 1');
    expect(screen.getByText(/admiral setup/).closest('p')?.textContent).toMatch(/on Studio/);
  });
});

describe("another station's config that is not the active fleet's", () => {
  const address = `/app/preferences/${encodeURIComponent(AWAY)}/fleet?fleet=alpha`;
  async function deepLink() {
    const page = await boot(address);
    const { Preferences } = await import('./Preferences');
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    render(<Preferences phone={false} />);
    return page;
  }

  test('shows the station\'s error with Retry when its config cannot be read, and the values once Retry reads it', async () => {
    const server = seed((s) => delete s.configs[STUDIO]);
    await deepLink();
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Studio');
    expect(screen.queryByText(/Loading Far harbor/)).toBeNull();
    expect(screen.queryByRole('textbox', { name: 'Search root 1' })).toBeNull();

    server.configs[STUDIO] = [there()];
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect((await field('Search root 1')).value).toBe('~/far');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test("reads that station's GitHub source for its page and nav dot while a local fleet is the active one", async () => {
    const far = { key: 'github-zulu', name: 'GitHub', plugin: 'github', fleet: 'zulu', icon_url: '', has_schema: true, views: [], state: 'ok', error: null, warnings: [], connection: { state: 'signed_out', host: 'github.com', checked_at: '2026-12-17T10:00:00Z', fix: ['gh auth login'] } };
    const server = seed((s) => {
      s.answers[peer('sources')] = [far];
      s.answers[peer('sources/github-zulu/settings')] = { name: 'GitHub', settings: { views: [] } };
      s.answers[peer('sources/github-zulu/repos')] = { repos: [], owners: [], default: false, warnings: [] };
    });
    const page = await boot(address.replace('/fleet?', '/github?'));
    const { Preferences } = await import('./Preferences');
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    render(<Preferences phone={false} />);
    expect(await screen.findByText(/Not signed in to github.com/)).toBeTruthy();
    expect(screen.queryByText(/has no GitHub source/)).toBeNull();
    await vi.waitFor(() => expect(within(screen.getByRole('group', { name: 'Far harbor fleet' })).getByRole('img', { name: 'not signed in' })).toBeTruthy());
    expect(server.sent.filter((r) => /\/api\/v1\/sources/.test(r) && !r.includes(STUDIO))).toEqual([]);
  });

  test('loads both configs when the active fleet is on a third station', async () => {
    const attic = 'c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4';
    const server = seed((s) => {
      s.stations = [studio(), listed(attic, 'Attic', [{ key: 'bravo', name: 'Attic bay', color: '#119911', ink: '#ffffff' }])];
      s.configs[attic] = [fleet('bravo', 'Attic bay')];
    });
    const release = server.hold(`/api/v1/stations/${attic}/config`);
    const page = await boot(`${address.replace('?fleet=alpha', '')}?fleet=${attic}:bravo`);
    const { Preferences } = await import('./Preferences');
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    await vi.waitFor(() => expect(server.count(`GET /api/v1/stations/${attic}/config`)).toBe(1));
    render(<Preferences phone={false} />);
    await vi.waitFor(() => expect(server.count(`GET ${peer('config')}`)).toBe(1));
    release();
    expect((await field('Search root 1')).value).toBe('~/far');
    await vi.waitFor(() => expect(page.fleets.remoteConfigs.value[attic]?.map((f) => f.key)).toEqual(['bravo']));
  });

  test('keeps the config it holds when a later reload fails, and says so', async () => {
    const page = await openSettings((server) => (server.refuse[peer('fleets/zulu')] = { status: 409, error: 'conflict: the config file changed' }));
    fireEvent.input(await field('Clone root'), { target: { value: '/srv/clones' } });
    fireEvent.click(save());
    const reload = await screen.findByRole('button', { name: 'Reload' });
    delete page.server.configs[STUDIO];
    fireEvent.click(reload);
    await vi.waitFor(() => expect(page.server.count(`GET ${peer('config')}`)).toBeGreaterThan(1));
    expect(page.fleets.remoteConfigs.value[STUDIO]?.map((f) => f.key)).toEqual(['zulu', 'yankee']);
    expect(screen.getByRole('textbox', { name: 'Search root 1' })).toBeTruthy();
  });
});

describe('the AdmiralBot page', () => {
  test("reads the station's chat, saves the change there and restarts its chat", async () => {
    const page = await openSettings();
    await field('Search root 1');
    fireEvent.click(nav('AdmiralBot'));
    await screen.findByRole('heading', { name: 'What AdmiralBot knows' });
    await waitFor(() => expect(page.server.sent).toContain(`GET ${peer('chat/zulu/instructions')}`));
    expect(page.server.sent.filter((r) => /\/chat\//.test(r) && !r.includes(STUDIO))).toEqual([]);

    fireEvent.click(within(screen.getByRole('radiogroup', { name: 'Effort' })).getByRole('radio', { name: 'High' }));
    fireEvent.click(save());
    await waitFor(() => expect(page.server.puts[`PUT ${peer('fleets/zulu')}`]).toEqual([{ chat: { effort: 'high' } }]));
    expect(localNames(page)).toEqual(['Homeport', 'Westwind']);

    fireEvent.click(screen.getByRole('button', { name: 'Restart AdmiralBot' }));
    await waitFor(() => expect(page.server.sent).toContain(`POST ${peer('chat/zulu/restart')}`));
    expect(page.server.sent.filter((r) => r.startsWith('PUT') && !r.includes(STUDIO))).toEqual([]);
  });
});

describe('the Limits page', () => {
  test("shows the station's Limits and saves a change there", async () => {
    const page = await openSettings();
    await field('Search root 1');
    fireEvent.click(nav('Limits and quiet hours'));
    expect(((await field('Event ships at once')) as HTMLInputElement).value).toBe('7');
    fireEvent.input(screen.getByRole('textbox', { name: 'Event ships at once' }), { target: { value: '3' } });
    fireEvent.click(save());
    await waitFor(() => expect(page.server.puts[`PUT ${peer('fleets/zulu')}`]).toEqual([{ limits: { rates: { concurrent: 3 } } }]));
    await waitFor(() => expect(save().hasAttribute('disabled')).toBe(true));
    expect(localNames(page)).toEqual(['Homeport', 'Westwind']);
    expect(page.server.sent.filter((r) => r.startsWith('PUT') && !r.includes(STUDIO))).toEqual([]);
  });

  test("rereads the station's config when Reload follows a conflict", async () => {
    const page = await openSettings((server) => (server.refuse[peer('fleets/zulu')] = { status: 409, error: 'conflict: the config file changed' }));
    await field('Search root 1');
    fireEvent.click(nav('Limits and quiet hours'));
    fireEvent.input(await field('Event ships at once'), { target: { value: '3' } });
    fireEvent.click(save());
    const reload = await screen.findByRole('button', { name: 'Reload' });
    page.server.configs[STUDIO] = [there({ limits: { ...limits, rates: { ...limits.rates, concurrent: 9 } } })];
    fireEvent.click(reload);
    await waitFor(() => expect((screen.getByRole('textbox', { name: 'Event ships at once' }) as HTMLInputElement).value).toBe('9'));
    expect(localNames(page)).toEqual(['Homeport', 'Westwind']);
  });
});

describe('the Plugin sources page', () => {
  test("lists the station's plugin sources of the fleet, not this station's of the same key", async () => {
    const source = { key: 'farplug', name: 'Far plug', plugin: 'farplug', fleet: 'zulu', icon_url: '', has_schema: false, views: [], state: 'ok', error: null, warnings: [] };
    const page = await openSettings((server) => {
      server.answers[peer('sources')] = [source, { ...source, key: 'reefplug', name: 'Reef plug', fleet: 'yankee' }];
      server.answers[peer('sources/farplug/settings')] = { name: 'Far plug', settings: {} };
      server.answers['/api/v1/sources'] = [{ ...source, key: 'westplug', name: 'West plug' }];
    });
    await field('Search root 1');
    fireEvent.click(nav('Plugin sources'));
    await screen.findByRole('region', { name: 'Far plug' });
    expect(screen.queryByRole('region', { name: 'Reef plug' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'West plug' })).toBeNull();
    expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
    expect(page.server.sent.filter((r) => /\/api\/v1\/(sources|plugins)/.test(r))).toEqual([]);
  });
});

describe('the GitHub page', () => {
  const connection = (state: string, over: Record<string, unknown> = {}) => ({ state, host: 'github.com', checked_at: '2026-12-17T10:00:00Z', fix: ['gh auth login'], ...over });
  const source = (c: Record<string, unknown>) => ({ key: 'github-zulu', name: 'GitHub', plugin: 'github', fleet: 'zulu', icon_url: '', has_schema: true, views: [], state: 'ok', error: null, warnings: [], connection: c });

  test("opens from the nav for the station's fleet, reads that station's source and shows its sign-in dot there alone", async () => {
    const far = source(connection('signed_out'));
    const page = await openSettings((server) => {
      server.answers[peer('sources')] = [far];
      server.answers[peer('sources/github-zulu/settings')] = { name: 'GitHub', settings: { views: [] } };
      server.answers[peer('sources/github-zulu/repos')] = { repos: [], owners: [], default: false, warnings: [] };
    });
    await field('Search root 1');
    page.link.sources.value = [source(connection('connected', { login: 'westhand' })) as never];
    page.link.remoteSources.value = { [STUDIO]: [far as never] };
    const far_ = within(screen.getByRole('group', { name: 'Far harbor fleet' }));
    const west = within(screen.getByRole('group', { name: 'Westwind fleet' }));
    await vi.waitFor(() => expect(far_.getByRole('img', { name: 'not signed in' })).toBeTruthy());
    expect(west.queryByRole('img', { name: 'not signed in' })).toBeNull();

    fireEvent.click(far_.getByRole('link', { name: /GitHub/ }));
    expect(await screen.findByText(/Not signed in to github.com/)).toBeTruthy();
    expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
    await vi.waitFor(() => expect(page.server.count(`GET ${peer('sources/github-zulu/settings')}`)).toBeGreaterThan(0));
    expect(page.server.sent.filter((r) => /\/api\/v1\/sources/.test(r) && !r.includes(STUDIO))).toEqual([]);
  });
});

describe('the navigation on its fleet', () => {
  test('opens the pages a station can serve and keeps the ones that still need the station itself off', async () => {
    await openSettings();
    await field('Search root 1');
    for (const open of ['Fleet', 'AdmiralBot', 'Limits and quiet hours', 'Allow rules', 'Usage', 'Plugin sources', 'GitHub']) expect(isDisabled(nav(open)), open).toBe(false);
    for (const off of ['Harness capabilities']) {
      const link = nav(off);
      expect(isDisabled(link), off).toBe(true);
      fireEvent.click(link);
      await vi.waitFor(() => expect(screen.getAllByText(/Only on Studio itself/).length).toBeGreaterThan(0));
    }
    expect(screen.getByRole('textbox', { name: 'Search root 1' })).toBeTruthy();
  });

  test("marks only the remote group's Fleet link current when a local fleet shares its key", async () => {
    await openSettings();
    await field('Search root 1');
    expect(nav('Fleet').getAttribute('aria-current')).toBe('page');
    const local = screen.getByRole('group', { name: 'Westwind fleet' });
    expect(within(local).getByRole('link', { name: 'Fleet' }).hasAttribute('aria-current')).toBe(false);
  });
});
