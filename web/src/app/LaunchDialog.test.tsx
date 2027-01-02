import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { options } from 'preact';
import { afterEach, beforeEach, describe, expect, onTestFinished, test, vi } from 'vitest';
import type { Fleet } from './api';
import { setFleetsView } from './fleets';
import type { CrewAnswer, SkillsAnswer } from './launchForm';
import { LaunchForm, type CampaignChildRef, type OrderRef } from './LaunchDialog';
import { setPlatform } from './platform';
import { thisStation } from './shipAddress';
import { offline, resources, ships, shipsFresh, shipsLoaded, watchShips } from './shipsLink';
import { FakeSocket, SELF, STUDIO } from './testStations';
import { jsonOf, putMergeToken, refused, riskEntry, ALL_IDS } from './riskFixtures';
import { loadStations } from './stations';
import { ToastRegion } from './ToastRegion';

const home = (id: string) => setFleetsView({ fleets: [], default_fleet: '', default_fleet_fallback: true, home_station: id });
const proj = '/home/jb/proj';
const listedDock = (harness: string, models: string[], models_source: 'listed' | 'built_in' = 'listed') => ({ harness, models, models_source });
const fleetOf = (docks: object[]) => ({ key: 'zulu', docks }) as Fleet;
const fleet = fleetOf([listedDock('claude', ['sonnet', 'opus', 'haiku', 'fable']), listedDock('codex', ['gpt-5.4', 'gpt-5.4-mini'])]);
const order: OrderRef = { source: 'orders', id: 'ord-api', title: 'Tighten the api limits', text: 'Tighten them.' };

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const entry = { path: proj, name: 'proj', kind: 'checkout', ships_here: 0 };
const dirsOf = (over: object = {}) => json({ entries: [entry], selected: proj, clone: null, ...over });
const installed = (name: string, description = '') => ({ name, description }) as SkillsAnswer['skills'][number];
// A skill use as the home station answers it.
const used = (name: string, count = 1) => ({ name, count, last_used: '2026-12-01T12:00:00Z' });
const answers: Record<string, SkillsAnswer> = {
  claude: { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [installed('review', 'Review the diff before it merges.'), installed('tdd', 'Test first, then the code.'), installed('fable-claude'), installed('fable-both')] },
  codex: { mark: '$', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [installed('review'), installed('tdd'), installed('fable-codex'), installed('fable-both')] },
  copilot: { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [installed('review'), installed('wayfinder')] },
};
const noCrew: CrewAnswer = { members: [], warnings: [], errors: [] };

// The body of every install or update posted since the last serve().
let commodorePosts: Record<string, unknown>[] = [];
// Every install or update relayed to another station since the last serve().
let relayedCommodorePosts: { station: string; body: Record<string, unknown> }[] = [];

// The path of every launch posted, and every call relayed to another station, since the last serve().
let launchPaths: string[] = [];
// Every risk acceptance recorded since the last serve(), and every GET of the list.
let accepted: { path: string; token: string | null; body: unknown }[] = [];
let riskReads = 0;
let relayed: { station: string; route: string; query: URLSearchParams; body?: Record<string, unknown> }[] = [];
// Every skill use recorded on this station since the last serve().
let recorded: { path: string; body: unknown }[] = [];

interface Remote {
  station?: () => Response | Promise<Response>;
  dirs?: () => Response | Promise<Response>;
  skills?: (harness: string) => Response | Promise<Response>;
  crew?: () => Response;
  ships?: () => Response;
  commodore?: (body: Record<string, unknown>) => Response | Promise<Response>;
  load?: () => Response;
  hang?: boolean;
}

interface Routes {
  /** This station's own launch view. */
  station?: () => Response | Promise<Response>;
  load?: () => Response;
  stations?: () => Response;
  remote?: Record<string, Remote>;
  dirs?: () => Response | Promise<Response>;
  skills?: (harness: string) => Response | Promise<Response>;
  crew?: () => Response;
  ships?: () => Response;
  commodore?: (body: Record<string, unknown>) => Response | Promise<Response>;
  risks?: () => Response;
  accept?: () => Response;
  uses?: ReturnType<typeof used>[];
  record?: () => Response | Promise<Response>;
}

const idle = () => json({ cpuPercent: 1, ramPercent: 2, memoryPressure: 1, ssdPercent: 3 });

// The server's answers, stubbed; the returned array holds the body of every launch posted.
function serve(routes: Routes = {}) {
  const posts: Record<string, unknown>[] = [];
  commodorePosts = [];
  relayedCommodorePosts = [];
  launchPaths = [];
  accepted = [];
  riskReads = 0;
  relayed = [];
  recorded = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const url = new URL(path, 'http://admiral.test');
      const route = url.pathname.replace('/api/v1', '');
      if (route === '/version') return json({ station: { id: SELF, name: 'MacBook Pro' } });
      if (route === '/stations') return (routes.stations ?? (() => json(stationsView())))();
      if (route === '/station/load') return (routes.load ?? idle)();
      const loadOf = route.match(/^\/stations\/([0-9a-f]{32})\/load$/)?.[1];
      if (loadOf) return ((loadOf === SELF ? routes.load : routes.remote?.[loadOf]?.load) ?? idle)();
      const installAt = route.match(/^\/stations\/([0-9a-f]{32})\/launch-orders\/commodore$/)?.[1];
      if (installAt && init.method === 'POST') {
        const body = JSON.parse(init.body as string) as Record<string, unknown>;
        relayedCommodorePosts.push({ station: installAt, body });
        return (routes.remote?.[installAt]?.commodore ?? (() => json({ state: 'ok' })))(body);
      }
      const across = route.match(/^\/stations\/([0-9a-f]{32})\/(?:(?:launch-orders|fleet-launch(?=\/dirs))\/(station|dirs|skills|crew)|(ships|fleet-launch|campaigns\/[^/]+\/launch))$/);
      if (across) {
        const [, station, list, ships] = across as unknown as [string, string, keyof Remote | undefined, string | undefined];
        const body = init.body ? (JSON.parse(init.body as string) as Record<string, unknown>) : undefined;
        relayed.push({ station, route: list ?? ships!, query: url.searchParams, body });
        const remote = routes.remote?.[station];
        if (ships && init.method === 'POST') {
          // A relayed launch that is told to hang answers only by being given up on.
          if (remote?.hang) return new Promise<Response>((_, reject) => init.signal!.addEventListener('abort', () => reject(new Error('aborted'))));
          posts.push(body!);
          launchPaths.push(route);
          if (station === SELF) return (routes.ships ?? (() => json({ ship: { session: 'zulu-1' } }, 201)))();
          return (remote?.ships ?? (() => json({ ship: { session: 'work-1' } }, 201)))();
        }
        const answer = list === 'skills' ? remote?.skills && (() => remote.skills!(url.searchParams.get('harness')!)) : list && (remote?.[list] as (() => Response) | undefined);
        if (answer) return answer();
        // A station given no answers of its own lists what this one does.
        if ((!remote || remote.hang) && list === 'dirs') return dirsOf();
        if ((!remote || remote.hang) && list === 'skills') return json(answers[url.searchParams.get('harness')!]);
        if ((!remote || remote.hang) && list === 'crew') return json(noCrew);
      }
      if (route === '/skill-uses' && init.method === 'POST') {
        recorded.push({ path: url.pathname, body: JSON.parse(init.body as string) });
        return (routes.record ?? (() => json({})))();
      }
      if (route === '/skill-uses') return json({ uses: routes.uses ?? [] });
      if (route === '/launch-orders/station' && (init.method ?? 'GET') === 'GET') return (routes.station ?? view([farFleet('zulu')]))();
      if (route === '/launch-orders/dirs') return (routes.dirs ?? dirsOf)();
      if (route === '/launch-orders/skills') return (routes.skills ?? ((h) => json(answers[h])))(url.searchParams.get('harness')!);
      if (route === '/launch-orders/crew') return (routes.crew ?? (() => json(noCrew)))();
      if (route === '/launch-orders/commodore' && init.method === 'POST') {
        const body = JSON.parse(init.body as string);
        commodorePosts.push(body);
        return (routes.commodore ?? (() => json({ state: 'ok' })))(body);
      }
      if (/^\/campaigns\/[^/]+\/launch$/.test(route) && init.method === 'POST') {
        posts.push(JSON.parse(init.body as string));
        launchPaths.push(route);
        return (routes.ships ?? (() => json({ ship: { session: 'zulu-1' } }, 201)))();
      }
      if (route === '/ships' && init.method === 'POST') {
        posts.push(JSON.parse(init.body as string));
        launchPaths.push(route);
        return (routes.ships ?? (() => json({ ship: { session: 'zulu-1' } }, 201)))();
      }
      if (/\/risk-acceptance(\?|$)/.test(route) && init.method === 'GET') {
        riskReads++;
        return (routes.risks ?? (() => json({ platform: 'darwin', entries: [riskEntry()] })))();
      }
      if (/\/fleets\/zulu\/risk-acceptance\/copilot\/[a-z]+$/.test(route) && init.method === 'POST') {
        accepted.push({ path: route, token: new Headers(init.headers).get('X-Admiral-Merge-Token'), body: JSON.parse(init.body as string) });
        return (routes.accept ?? (() => json(riskEntry({ record: { ids: ALL_IDS, version: '1.0.126', date: '2026-12-15T10:00:00Z' }, counts: true }))))();
      }
      throw new Error(`unstubbed ${init.method ?? 'GET'} ${path}`);
    }),
  );
  return posts;
}

function open(given?: OrderRef, of: Fleet = fleet) {
  const props = { onClose: vi.fn(), onLaunched: vi.fn() };
  const view = render(<LaunchForm fleet={of} order={given} {...props} />);
  return { ...props, view };
}

const child: CampaignChildRef = { campaignId: 'camp-1', url: 'https://github.com/acme/widgets/issues/24', title: 'Map the parser', mode: 'with-you', skill: { kind: 'skill', name: 'wayfinder', args: '' }, startAnyway: false };

function openChild() {
  render(<LaunchForm fleet={fleet} campaign={child} onClose={vi.fn()} onLaunched={vi.fn()} />);
}

const box = () => screen.getByRole('combobox', { name: 'Skill' }) as HTMLInputElement;
const checkout = () => screen.getByLabelText('Checkout') as HTMLSelectElement;
const launch = () => screen.getByRole('button', { name: 'Launch' }) as HTMLButtonElement;
const dock = (name: RegExp) => within(screen.getByRole('group', { name: 'Dock' })).getByRole('radio', { name }) as HTMLInputElement;
const type = (text: string) => fireEvent.input(box(), { target: { value: text } });
const option = (name: RegExp) => screen.getByRole('option', { name });
const listed = () => within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.textContent);
const choose = (name: RegExp) => fireEvent.click(dock(name));

// The skills of the dock answered and the checkout chosen, so a typed name can be checked.
async function ready(harness = 'claude') {
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([p]) => String(p).includes(`harness=${harness}`) && String(p).includes('/skills'))).toBe(true));
  await waitFor(() => expect(box().placeholder).toBe(''));
}

beforeEach(() => {
  resources.value = [];
  thisStation.value = SELF;
  home('');
});
afterEach(() => {
  thisStation.value = '';
  cleanup();
  vi.unstubAllGlobals();
});

test('an order opens with its text and checkout, offers the skills as the dock has them, and a picked skill is what it launches', async () => {
  const posts = serve();
  const { onClose, onLaunched } = open(order);
  await ready();

  expect((screen.getByLabelText('Text') as HTMLTextAreaElement).value).toBe('Tighten them.');
  expect(checkout().value).toBe(proj);
  expect(box().value).toBe('Just launch');
  expect(screen.getByRole('dialog').textContent).not.toContain('Clone ');

  fireEvent.click(box());
  expect(option(/^Commodore/).textContent).toContain('not installed');
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBe('true');
  expect(option(/^Just launch/)).toBeTruthy();

  type('rev');
  expect(option(/^\/review/).textContent).toContain('Review the diff before it merges.');
  expect(screen.queryByRole('option', { name: /tdd/ })).toBeNull();
  fireEvent.click(option(/^\/review/));
  expect(screen.queryByRole('listbox')).toBeNull();
  expect(screen.getByRole('dialog')).toBeTruthy();
  expect(box().value).toBe('/review');

  fireEvent.click(launch());
  await waitFor(() => expect(onLaunched).toHaveBeenCalledWith('zulu-1'));
  expect(onClose).toHaveBeenCalled();
  expect(posts).toHaveLength(1);
  expect(posts[0]).toMatchObject({ fleet: 'zulu', harness: 'claude', source: 'orders', order_id: 'ord-api', dir: proj, skill: { kind: 'skill', name: 'review' } });
});

test('the keys pick too: Arrow moves, Enter takes a row without sending, a leading slash is no part of the name, and Escape closes the list only', async () => {
  const posts = serve();
  const { onClose } = open();
  await ready();

  type('/fable-cl');
  expect(option(/^\/fable-claude/)).toBeTruthy();
  fireEvent.keyDown(box(), { key: 'ArrowDown' });
  fireEvent.keyDown(box(), { key: 'Enter' });
  expect(screen.queryByRole('listbox')).toBeNull();
  expect(box().value).toBe('/fable-claude');

  type('re');
  expect(screen.getByRole('listbox')).toBeTruthy();
  fireEvent.keyDown(box(), { key: 'Escape' });
  expect(screen.queryByRole('listbox')).toBeNull();
  expect(onClose).not.toHaveBeenCalled();
  expect(posts).toEqual([]);
});

test('a name that is not whole warns that the dock lacks it, and the warning goes when the name completes', async () => {
  serve();
  open();
  await ready();

  type('fable-claud');
  expect(screen.getByRole('dialog').textContent).toContain('not installed on claude');
  type('fable-claude');
  expect(screen.getByRole('dialog').textContent).not.toContain('not installed on');
  expect(option(/^\/fable-claude/)).toBeTruthy();
});

test('a name no dock has is refused in the form: the warning shows, Launch is off, and Enter sends nothing until a listed skill is picked', async () => {
  const posts = serve();
  open();
  await ready();

  type('not-a-skill');
  expect(screen.queryByRole('listbox')).toBeNull();
  expect(screen.getByRole('dialog').textContent).toContain('not installed on claude');
  expect(launch().disabled).toBe(true);
  fireEvent.keyDown(box(), { key: 'Enter' });
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);

  choose(/codex/i);
  await waitFor(() => expect(screen.getByRole('dialog').textContent).toContain('not installed on codex'));
  expect(launch().disabled).toBe(true);
  choose(/claude/i);
  await waitFor(() => expect(screen.getByRole('dialog').textContent).toContain('not installed on claude'));

  type('review');
  fireEvent.click(option(/^\/review/));
  expect(screen.getByRole('dialog').textContent).not.toContain('not installed on');
  expect(launch().disabled).toBe(false);
});

test('changing the dock re-reads the skills: a skill only the old dock has falls back to the default, each dock lists its own, and a skill both have stays picked with that dock\'s mark', async () => {
  serve();
  open();
  await ready();

  type('fable-claude');
  fireEvent.click(option(/^\/fable-claude/));
  expect(box().value).toBe('/fable-claude');
  const efforts = () => within(screen.getByLabelText('Effort')).getAllByRole('option').map((o) => o.textContent);
  expect(efforts()).toEqual(['Default', 'Low', 'Medium', 'High', 'Max']);

  choose(/codex/i);
  await waitFor(() => expect(box().value).toMatch(/^(Commodore|Just launch)$/));
  type('fable-');
  expect(listed()).toEqual(expect.arrayContaining([expect.stringContaining('fable-codex'), expect.stringContaining('fable-both')]));
  expect(screen.queryByRole('option', { name: /fable-claude/ })).toBeNull();
  fireEvent.keyDown(box(), { key: 'Escape' });
  expect(efforts()).not.toContain('Max');

  choose(/claude/i);
  type('fable-');
  expect(await screen.findByRole('option', { name: /^\/fable-claude/ })).toBeTruthy();
  expect(screen.queryByRole('option', { name: /fable-codex/ })).toBeNull();
  fireEvent.keyDown(box(), { key: 'Escape' });

  type('fable-both');
  fireEvent.click(option(/^\/fable-both/));
  choose(/codex/i);
  await waitFor(() => expect(box().value).toBe('$fable-both'));
  choose(/claude/i);
  await waitFor(() => expect(box().value).toBe('/fable-both'));
});

test('a dock whose skills have not answered cannot launch the last dock\'s pick: Launch stays off and nothing is sent until they answer', async () => {
  let answer!: () => void;
  const held = new Promise<void>((r) => (answer = r));
  const posts = serve({ skills: (h) => (h === 'codex' ? held.then(() => json(answers.codex)) : json(answers[h])) });
  open();
  await ready();
  type('fable-claude');
  fireEvent.click(option(/^\/fable-claude/));

  choose(/codex/i);
  await waitFor(() => expect(launch().disabled).toBe(true));
  fireEvent.keyDown(box(), { key: 'Enter' });
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);

  answer();
  await waitFor(() => expect(launch().disabled).toBe(false));
  expect(box().value).toMatch(/^(Commodore|Just launch)$/);
});

test('a dock whose skills fail to load says why and cannot launch, and the next good read clears it', async () => {
  serve({ skills: (h) => (h === 'codex' ? json({ error: 'skills are down' }, 500) : json(answers[h])) });
  open();
  await ready();
  type('fable-claude');
  fireEvent.click(option(/^\/fable-claude/));

  choose(/codex/i);
  await waitFor(() => expect(screen.getByRole('dialog').textContent).toContain("Couldn't load skills: skills are down"));
  expect(launch().disabled).toBe(true);

  choose(/claude/i);
  await waitFor(() => expect(screen.getByRole('dialog').textContent).not.toContain("Couldn't load skills"));
  expect(launch().disabled).toBe(false);
});

test('a freeform launch sends the text, model, effort and resources the form holds, and no order', async () => {
  resources.value = [{ name: 'db', capacity: 1, in_use: 0 }];
  const posts = serve();
  open();
  await ready();

  fireEvent.input(screen.getByLabelText('Text'), { target: { value: '  look at the parser  ' } });
  fireEvent.change(screen.getByLabelText('Model'), { target: { value: 'opus' } });
  fireEvent.change(screen.getByLabelText('Effort'), { target: { value: 'high' } });
  fireEvent.click(screen.getByRole('checkbox', { name: /^db/ }));
  type('review');
  fireEvent.click(option(/^\/review/));
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ fleet: 'zulu', harness: 'claude', dir: proj, skill: { kind: 'skill', name: 'review' }, model: 'opus', effort: 'high', resources: ['db'], autopilot: false });
  expect(posts[0]).not.toHaveProperty('order_id');
  expect(String(posts[0]!.text).trim()).toBe('look at the parser');
});

const modelSelect = () => screen.getByLabelText('Model') as HTMLSelectElement;
const modelOptions = () => within(modelSelect()).getAllByRole('option').map((o) => o.textContent);
const chosenModel = () => modelSelect().selectedOptions[0]!.textContent;

test("the Model select offers the chosen dock's list, and a listed model Claude never had launches as sent", async () => {
  const posts = serve();
  open(undefined, fleetOf([listedDock('claude', ['opus', 'sonnet', 'fable', 'haiku', 'claude-opus-4-8']), listedDock('codex', ['gpt-5.4'])]));
  await ready();

  expect(modelOptions()).toEqual(['Default', 'opus', 'sonnet', 'fable', 'haiku', 'claude-opus-4-8', 'Other…']);
  fireEvent.change(modelSelect(), { target: { value: 'fable' } });
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ harness: 'claude', model: 'fable' });
});

test('a Copilot dock offers every model it lists, and Other… launches with the typed model', async () => {
  const six = ['gpt-5.4', 'claude-sonnet-5.5', 'claude-opus-4.8', 'gemini-4-argon', 'gpt-5.4-mini', 'o5'];
  const posts = serve({ skills: () => json({ mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [] }) });
  open(undefined, fleetOf([listedDock('copilot', six)]));
  await ready('copilot');

  expect(modelOptions()).toEqual(['Default', ...six, 'Other…']);
  fireEvent.change(modelSelect(), { target: { value: screen.getByRole('option', { name: 'Other…' }).getAttribute('value')! } });
  fireEvent.input(screen.getByLabelText('Other model'), { target: { value: ' my-model ' } });
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ harness: 'copilot', model: 'my-model' });
});

test('Launch keeps a model per dock: fable stays picked on Claude after a look at Codex', async () => {
  serve();
  open();
  await ready();

  fireEvent.change(modelSelect(), { target: { value: 'fable' } });
  choose(/codex/i);
  await waitFor(() => expect(modelOptions()).toContain('gpt-5.4'));
  expect(chosenModel()).toBe('Default');
  choose(/claude/i);
  await waitFor(() => expect(modelOptions()).toContain('fable'));
  expect(chosenModel()).toBe('fable');
});

test('the built-in note shows for a dock that has not listed its models', async () => {
  serve();
  const { view } = open(undefined, fleetOf([listedDock('claude', ['sonnet', 'opus'], 'built_in')]));
  await ready();
  expect(screen.getByRole('dialog').textContent).toMatch(/built-in/i);

  view.rerender(<LaunchForm fleet={fleetOf([listedDock('claude', ['sonnet', 'opus'])])} onClose={vi.fn()} onLaunched={vi.fn()} />);
  expect(screen.getByRole('dialog').textContent).not.toMatch(/built-in/i);
});

test('a new list for the open form updates the options and keeps the typed text and the chosen model', async () => {
  const posts = serve();
  const { view } = open(undefined, fleetOf([listedDock('claude', ['sonnet', 'opus', 'haiku'])]));
  await ready();
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'look at the parser' } });
  fireEvent.change(modelSelect(), { target: { value: 'opus' } });

  view.rerender(<LaunchForm fleet={fleetOf([listedDock('claude', ['sonnet', 'opus', 'haiku', 'fable'])])} onClose={vi.fn()} onLaunched={vi.fn()} />);

  expect(modelOptions()).toEqual(['Default', 'sonnet', 'opus', 'haiku', 'fable', 'Other…']);
  expect(chosenModel()).toBe('opus');
  expect((screen.getByLabelText('Text') as HTMLTextAreaElement).value).toBe('look at the parser');
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ model: 'opus', text: 'look at the parser' });
});

test('a launch the server refuses shows its message and keeps the form open, for a held resource, an autopilot guard and a clone folder', async () => {
  resources.value = [{ name: 'db', capacity: 1, in_use: 1 }];
  const refusals = [
    [409, 'resource db is held by ship zulu-1'],
    [400, 'autopilot on codex: no guard probe has passed for it'],
    [409, '/home/jb/gadget already exists, so github.com/acme/gadget was not cloned there'],
  ] as const;
  let n = 0;
  serve({ ships: () => json({ error: refusals[n++]![1] }, refusals[n - 1]![0]) });
  const { onClose, onLaunched } = open();
  await ready();

  for (const [, message] of refusals) {
    fireEvent.click(launch());
    expect((await screen.findByText(message)).getAttribute('role')).toBe('alert');
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(launch().disabled).toBe(false);
  }
  expect(onClose).not.toHaveBeenCalled();
  expect(onLaunched).not.toHaveBeenCalled();
});

test('the autopilot box is sent with the launch', async () => {
  const posts = serve();
  open();
  await ready();

  fireEvent.click(screen.getByRole('checkbox', { name: /^autopilot/i }));
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ harness: 'claude', autopilot: true });
});

const commodore: SkillsAnswer = { ...answers.claude!, commodore: { found: true, name: 'commodore', state: 'ok' } };
const scout = { name: 'scout', role: 'scribe', layer: 'built-in', harness: null, 'pick-me-when': 'Pick scout.' };

test('Commodore is the default when found, listed first, then the used skills with the most used first, then Just launch', async () => {
  serve({ skills: () => json({ ...commodore, skills: [installed('review'), installed('tdd'), installed('other')] }), uses: [used('review', 2), used('tdd', 5)] });
  open();
  await ready();

  expect(box().value).toMatch(/commodore/i);
  fireEvent.click(box());
  await waitFor(() => expect(listed()).toEqual([expect.stringMatching(/^Commodore/), expect.stringMatching(/^\/tdd/), expect.stringMatching(/^\/review/), expect.stringMatching(/^Just launch/)]));
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBeNull();
});

test('without Commodore the dialog starts on the most used skill', async () => {
  const posts = serve({ uses: [used('review', 2), used('tdd', 5)] });
  open();
  await ready();

  await waitFor(() => expect(box().value).toBe('/tdd'));
  await send(posts);
  expect(posts[0]).toMatchObject({ skill: { kind: 'skill', name: 'tdd' } });
});

const pickReview = () => {
  type('review');
  fireEvent.click(option(/^.review/));
};

test.each(['claude', 'codex'])('a skill launched on the %s dock is recorded as used, by its name alone', async (harness) => {
  serve();
  const { onClose } = open();
  await ready();
  if (harness !== 'claude') {
    choose(new RegExp(harness, 'i'));
    await ready(harness);
  }

  pickReview();
  fireEvent.click(launch());

  await waitFor(() => expect(onClose).toHaveBeenCalled());
  await waitFor(() => expect(recorded).toEqual([{ path: '/api/v1/skill-uses', body: { name: 'review' } }]));
});

test('a campaign child launched with its skill is recorded as used', async () => {
  const posts = serve({ skills: () => json(withSkills('wayfinder')) });
  openChild();
  await ready();

  await send(posts);

  await waitFor(() => expect(recorded).toEqual([{ path: '/api/v1/skill-uses', body: { name: 'wayfinder' } }]));
});

test('neither a Commodore launch, typed or picked, nor a Just launch is recorded as a skill use', async () => {
  const posts = serve({ skills: () => json({ ...commodore, skills: [installed('commodore'), installed('review')] }) });
  // The last launch is a skill one: its record shows the channel is live and the earlier ones sent nothing.
  const launches: [() => void, string][] = [
    [() => fireEvent.click(launch()), 'commodore'],
    [() => fireEvent.click(screen.getByRole('button', { name: 'Just launch' })), 'none'],
    [() => (type('commodore'), fireEvent.click(option(/^.commodore/)), fireEvent.click(launch())), 'skill'],
    [() => (pickReview(), fireEvent.click(launch())), 'skill'],
  ];
  for (const [start] of launches) {
    const { onClose } = open();
    await ready();
    await waitFor(() => expect(box().value).toMatch(/commodore/i));
    await waitFor(() => expect(launch().disabled).toBe(false));
    start();
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    cleanup();
  }

  expect(posts.map((p) => (p.skill as { kind: string }).kind)).toEqual(launches.map(([, kind]) => kind));
  await waitFor(() => expect(recorded).toEqual([{ path: '/api/v1/skill-uses', body: { name: 'review' } }]));
});

test('a launch that was refused is not recorded as a skill use', async () => {
  serve({ ships: () => json({ error: 'no room for another ship' }, 409) });
  open();
  await ready();

  pickReview();
  fireEvent.click(launch());

  expect(await screen.findByText(/no room for another ship/)).toBeTruthy();
  expect(recorded).toEqual([]);
});

test.each([
  ['fails', () => json({ error: 'disk full' }, 500)],
  ['is never answered', () => new Promise<Response>(() => undefined)],
])('a record of the skill use that %s does not hold up or fail the launch', async (_, record) => {
  serve({ record });
  const { onClose, onLaunched } = open();
  await ready();

  pickReview();
  fireEvent.click(launch());

  await waitFor(() => expect(recorded).toHaveLength(1));
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(onLaunched).toHaveBeenCalled();
  expect(screen.queryByRole('alert')).toBeNull();
});

test('a pinned crew member goes with a Commodore launch, the control goes with Just launch, and the Just launch button sends no skill and no pins', async () => {
  const posts = serve({ skills: () => json(commodore), crew: () => json({ ...noCrew, members: [scout] }) });
  open();
  await ready();

  const group = await screen.findByRole('group', { name: /crew/i });
  const pin = (g: HTMLElement) => {
    const scoutBox = within(g).getByRole('checkbox', { name: /scout/ }) as HTMLInputElement;
    if (!scoutBox.checked) fireEvent.click(scoutBox);
    expect(scoutBox.checked).toBe(true);
  };
  pin(group);

  fireEvent.click(box());
  fireEvent.click(option(/^Just launch/));
  await waitFor(() => expect(screen.queryByRole('group', { name: /crew/i })).toBeNull());
  expect(screen.queryByRole('button', { name: 'Just launch' })).toBeNull();

  fireEvent.click(box());
  fireEvent.click(option(/^Commodore/));
  pin(await screen.findByRole('group', { name: /crew/i }));
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'with a pinned scout' } });
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ skill: { kind: 'commodore' }, crew: ['scout'], text: 'with a pinned scout' });

  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'just launched' } });
  fireEvent.click(screen.getByRole('button', { name: 'Just launch' }));
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1]).toMatchObject({ skill: { kind: 'none' }, text: 'just launched' });
  expect(posts[1]).not.toHaveProperty('crew');
});

test('Launch as offers the fleet\'s members on Just launch, says where a locked one runs, and sends it with that harness and no pins', async () => {
  const ada = { name: 'ada', role: 'implementer', layer: 'fleet', harness: 'codex', 'pick-me-when': 'Pick ada.' };
  const posts = serve({ crew: () => json({ ...noCrew, members: [ada] }) });
  open();
  await ready();

  const as = (await screen.findByLabelText('Launch as')) as HTMLSelectElement;
  expect(as.value).toBe('');
  fireEvent.change(as, { target: { value: 'ada' } });
  await waitFor(() => expect(screen.getByRole('dialog').textContent).toContain('runs on codex'));
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'as ada' } });
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ skill: { kind: 'none' }, member: 'ada', harness: 'codex' });
  expect(posts[0]).not.toHaveProperty('crew');
});

test('an uncloned repo says where it will clone, is preselected, and launches as a clone with the repo shown and no dir', async () => {
  const posts = serve({ dirs: () => dirsOf({ selected: null, clone: { repo: 'github.com/acme/widget', path: '/home/jb/widget' } }) });
  open(order);
  await ready();

  await waitFor(() => expect(checkout().value).toBe('clone'));
  expect(screen.getByRole('dialog').textContent).toMatch(/Clone github\.com\/acme\/widget into \/home\/jb\/widget before launch/);
  fireEvent.click(launch());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ fleet: 'zulu', source: 'orders', order_id: 'ord-api', clone: true, clone_repo: 'github.com/acme/widget' });
  expect(posts[0]).not.toHaveProperty('dir');
});

test('a folder already where the clone would land is warned about and not preselected, and choosing the clone anyway shows the server\'s refusal', async () => {
  const gadget = '/home/jb/gadget';
  const posts = serve({
    dirs: () => dirsOf({ clone: { repo: 'github.com/acme/gadget', path: gadget, exists: true } }),
    ships: () => json({ error: `${gadget} already exists, so github.com/acme/gadget was not cloned there` }, 409),
  });
  open(order);
  await ready();

  await waitFor(() => expect(screen.getByRole('dialog').textContent).toMatch(/already exists.*refused/));
  expect(screen.getByRole('dialog').textContent).toContain(gadget);
  expect(checkout().value).not.toBe('clone');

  fireEvent.change(checkout(), { target: { value: 'clone' } });
  fireEvent.click(launch());
  const alert = await screen.findByRole('alert');
  expect(alert.textContent).toContain('gadget');
  expect(posts[0]).toMatchObject({ clone: true, clone_repo: 'github.com/acme/gadget' });
  expect(screen.getByRole('dialog')).toBeTruthy();
});

// Install and Update for Commodore: the answer's `state` decides what the line beside the skill box offers.
const withState = (harness: string, commodoreAnswer: SkillsAnswer['commodore']): SkillsAnswer => ({ ...answers[harness]!, commodore: commodoreAnswer });
const missing = withState('claude', { found: false, name: 'commodore', state: 'missing' });
const outdated = withState('claude', { found: true, name: 'commodore', state: 'outdated', installed: '3.1.0', minimum: '3.5.0' });
const installButton = () => screen.queryByRole('button', { name: /^Install Commodore/ });
const updateButton = () => screen.queryByRole('button', { name: /^Update/ });
const dialogText = () => screen.getByRole('dialog').textContent ?? '';
const reads = () => vi.mocked(fetch).mock.calls.filter(([p]) => String(p).includes('/launch-orders/skills')).length;
const failedInstall = { error: 'claude plugin install failed', output: 'line one\nboom: no network', commands: ['claude plugin marketplace add jbuffin/skills', 'claude plugin install jasonbuffin@jbuffinskills'], state: { state: 'missing' } };

test('a dock with no Commodore offers Install Commodore beside the box, with the list shut, and the form never says "not installed on" for it', async () => {
  serve({ skills: () => json(missing) });
  open();
  await ready();

  expect(await screen.findByRole('button', { name: 'Install Commodore' })).toBeTruthy();
  expect(screen.queryByRole('listbox')).toBeNull();
  expect(dialogText()).not.toContain('not installed on');
  expect(updateButton()).toBeNull();
  fireEvent.click(box());
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBe('true');
  expect(option(/^Commodore/).querySelector('button')).toBeNull();
});

test('a project copy of Commodore launches as before and still gets the Install offer, because only the dock\'s own identity decides it', async () => {
  const posts = serve({ skills: () => json(withState('claude', { found: true, name: 'commodore', state: 'missing' })) });
  open();
  await ready();

  expect(await screen.findByRole('button', { name: 'Install Commodore' })).toBeTruthy();
  expect(box().value).toBe('Commodore');
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ skill: { kind: 'commodore' } });
});

test('with Commodore ok nothing new shows: no Install, no Update, no version line', async () => {
  serve({ skills: () => json(commodore) });
  open();
  await ready();

  expect(box().value).toBe('Commodore');
  expect(installButton()).toBeNull();
  expect(updateButton()).toBeNull();
  expect(dialogText()).not.toMatch(/older than|version unknown|Installing|Updating/);
});

test('pressing Install posts the fleet, dock and action once, shows it running, ignores a second press, waits the launch limit, and sends no launch', async () => {
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  const timers = vi.spyOn(globalThis, 'setTimeout');
  const posts = serve({ skills: () => json(missing), commodore: () => held.then(() => json(failedInstall, 502)) });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  const running = await screen.findByRole('button', { name: /Installing/ });
  expect(running.getAttribute('aria-busy')).toBe('true');
  fireEvent.click(running);
  fireEvent.click(running);
  expect(commodorePosts).toEqual([{ fleet: 'zulu', harness: 'claude', action: 'install' }]);
  expect(timers.mock.calls.some(([, ms]) => ms === 10 * 60_000)).toBe(true);
  expect(posts).toEqual([]);

  finish();
  await waitFor(() => expect(installButton()).toBeTruthy());
  timers.mockRestore();
});

test('after Install succeeds the skills are read again and Commodore is there with no reload: the button goes, the untouched pick becomes Commodore and its row is pickable', async () => {
  let now: SkillsAnswer = missing;
  serve({
    skills: () => json(now),
    commodore: () => {
      now = commodore;
      return json({ state: 'ok' });
    },
  });
  open();
  await ready();
  const before = reads();

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await waitFor(() => expect(box().value).toBe('Commodore'));
  expect(reads()).toBeGreaterThan(before);
  expect(installButton()).toBeNull();
  fireEvent.click(box());
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBeNull();
});

test('a skill the engineer picked before Install stays picked after it', async () => {
  let now: SkillsAnswer = missing;
  serve({
    skills: () => json(now),
    commodore: () => {
      now = commodore;
      return json({ state: 'ok' });
    },
  });
  open();
  await ready();
  type('review');
  fireEvent.click(option(/^\/review/));

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await waitFor(() => expect(installButton()).toBeNull());
  expect(box().value).toBe('/review');
});

test('an install that worked but could not turn on auto-update shows the warning as one note and still makes Commodore available', async () => {
  let now: SkillsAnswer = missing;
  serve({
    skills: () => json(now),
    commodore: () => {
      now = commodore;
      return json({ state: 'ok', warning: 'could not turn on auto-update: settings.json is not JSON' });
    },
  });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  expect(await screen.findByText('could not turn on auto-update: settings.json is not JSON')).toBeTruthy();
  expect(box().value).toBe('Commodore');
  expect(screen.queryByRole('alert')).toBeNull();
});

test('a failed install shows the error, the last output as preformatted text and each manual command on its own selectable line, keeps Commodore unavailable, and can be pressed again', async () => {
  serve({ skills: () => json(missing), commodore: () => json(failedInstall, 502) });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  expect(await screen.findByText('claude plugin install failed')).toBeTruthy();
  const out = screen.getByRole('dialog').querySelector('pre');
  expect(out?.textContent).toBe('line one\nboom: no network');
  for (const c of failedInstall.commands) {
    const line = screen.getByText(c);
    expect(line.children).toHaveLength(0);
    expect(line.closest('button')).toBeNull();
  }
  expect(box().value).not.toBe('Commodore');
  fireEvent.click(box());
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBe('true');
  fireEvent.keyDown(box(), { key: 'Escape' });

  const again = await screen.findByRole('button', { name: 'Install Commodore' });
  expect((again as HTMLButtonElement).disabled).toBe(false);
  expect(again.getAttribute('aria-busy')).toBeNull();
  fireEvent.click(again);
  await waitFor(() => expect(commodorePosts).toHaveLength(2));
});

test('a refused install (409) and a failure with no output show the server\'s message and leave Commodore as it was', async () => {
  const answered = [json({ error: 'another install for claude is still running' }, 409), json({ error: 'Admiral is shutting down' }, 500)];
  serve({ skills: () => json(missing), commodore: () => answered.shift()! });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  expect(await screen.findByText('another install for claude is still running')).toBeTruthy();
  expect(screen.getByRole('dialog').querySelector('pre')).toBeNull();
  expect(box().value).not.toBe('Commodore');

  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  expect(await screen.findByText('Admiral is shutting down')).toBeTruthy();
  expect(screen.queryByText('another install for claude is still running')).toBeNull();
});

test('an outdated Commodore says which versions, offers Update and no Install, stays pickable, and a Commodore launch still sends Commodore', async () => {
  const posts = serve({ skills: () => json(outdated) });
  open();
  await ready();

  expect(await screen.findByText('Commodore 3.1.0 is older than this Admiral needs (3.5.0)')).toBeTruthy();
  expect(updateButton()).toBeTruthy();
  expect(installButton()).toBeNull();
  expect(box().value).toBe('Commodore');
  fireEvent.click(box());
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBeNull();
  fireEvent.keyDown(box(), { key: 'Escape' });
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ skill: { kind: 'commodore' } });
  expect(commodorePosts).toEqual([]);
});

test('Update posts action update, runs, and on success the read shows Commodore ok with the line gone', async () => {
  let now: SkillsAnswer = outdated;
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  serve({
    skills: () => json(now),
    commodore: async () => {
      await held;
      now = commodore;
      return json({ state: 'ok' });
    },
  });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: /^Update/ }));
  const running = await screen.findByRole('button', { name: /Updating/ });
  expect(running.getAttribute('aria-busy')).toBe('true');
  fireEvent.click(running);
  finish();
  // Commodore reads ok only after the skills are read again, so wait on the line going and the button returning to idle.
  await waitFor(() => expect(dialogText()).not.toContain('older than this Admiral needs'));
  expect(screen.queryByRole('button', { name: /Updat/ })).toBeNull();
  expect(commodorePosts).toEqual([{ fleet: 'zulu', harness: 'claude', action: 'update' }]);
  expect(dialogText()).not.toContain('older than this Admiral needs');
});

test('a failed Update shows the output and the manual command, keeps the outdated line, and Commodore stays pickable', async () => {
  serve({ skills: () => json(outdated), commodore: () => json({ error: 'claude plugin update failed', output: 'update boom', commands: ['claude plugin update jasonbuffin@jbuffinskills'], state: { state: 'outdated', installed: '3.1.0', minimum: '3.5.0' } }, 502) });
  open();
  await ready();

  fireEvent.click(await screen.findByRole('button', { name: /^Update/ }));
  expect(await screen.findByText('claude plugin update failed')).toBeTruthy();
  expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe('update boom');
  expect(screen.getByText('claude plugin update jasonbuffin@jbuffinskills')).toBeTruthy();
  expect(dialogText()).toContain('Commodore 3.1.0 is older than this Admiral needs (3.5.0)');
  expect(box().value).toBe('Commodore');
  expect(updateButton()).toBeTruthy();
});

test('a manifest\'s version strings show as text, never as HTML', async () => {
  serve({ skills: () => json(withState('claude', { found: true, name: 'commodore', state: 'outdated', installed: '<b id="v">3.1.0</b>', minimum: '<i>3.5.0</i>' })) });
  open();
  await ready();

  expect(await screen.findByText('Commodore <b id="v">3.1.0</b> is older than this Admiral needs (<i>3.5.0</i>)')).toBeTruthy();
  expect(screen.getByRole('dialog').querySelector('#v, b, i')).toBeNull();
});

test('loose Commodore skills say the version is unknown and how to switch, offer no Update or Install and no warning, and stay pickable', async () => {
  serve({ skills: () => json(withState('claude', { found: true, name: 'commodore', state: 'unknown-version', loose: true })) });
  open();
  await ready();

  expect(await screen.findByText('Commodore version unknown (installed as loose skills)')).toBeTruthy();
  expect(dialogText()).toMatch(/Switch to plugin/);
  expect(dialogText()).not.toMatch(/remove the loose/i);
  expect(updateButton()).toBeNull();
  expect(installButton()).toBeNull();
  expect(dialogText()).not.toMatch(/older than/);
  expect(box().value).toBe('Commodore');
  expect(launch().disabled).toBe(false);
});

test("a Commodore whose version nothing can read names its folder and offers no switch", async () => {
  serve({ skills: () => json(withState('claude', { found: true, name: 'pkg:commodore', state: 'unknown-version', path: '/home/fake-engineer/pkg' })) });
  open();
  await ready();

  expect(await screen.findByText("Commodore loads from /home/fake-engineer/pkg, but its version can't be read, so Admiral can't tell what to fix.")).toBeTruthy();
  expect(dialogText()).toContain('move that folder out of the way and press Install.');
  expect(dialogText()).not.toMatch(/Switch to plugin|loose/);
  expect(updateButton()).toBeNull();
  expect(installButton()).toBeNull();
});

test('an install still running when the engineer changes dock never paints its failure onto the other dock, and the other dock\'s own Install stays pressable', async () => {
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  serve({ skills: (h) => json(h === 'claude' ? missing : answers.codex), commodore: () => held.then(() => json(failedInstall, 502)) });
  open();
  await ready();
  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await screen.findByRole('button', { name: /Installing/ });

  choose(/codex/i);
  await waitFor(() => expect(box().value).toMatch(/^(Commodore|Just launch)$/));
  finish();
  // The failure shows once the dock it was for is back, which proves the held response has been handled.
  choose(/claude/i);
  expect(await screen.findByText('claude plugin install failed')).toBeTruthy();
  choose(/codex/i);
  await waitFor(() => expect(box().value).toMatch(/^Just launch$/));
  expect(screen.queryByText('claude plugin install failed')).toBeNull();
  expect(screen.getByRole('dialog').querySelector('pre')).toBeNull();
  const here = await screen.findByRole('button', { name: 'Install Commodore' });
  expect(here.getAttribute('aria-busy')).toBeNull();
});

test('an install that succeeds after the engineer changed dock leaves the other dock\'s Commodore as that dock\'s read says', async () => {
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  let claude: SkillsAnswer = missing;
  serve({
    skills: (h) => json(h === 'claude' ? claude : answers.codex),
    commodore: async () => {
      await held;
      claude = commodore;
      return json({ state: 'ok', warning: 'could not turn on auto-update' });
    },
  });
  open();
  await ready();
  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await screen.findByRole('button', { name: /Installing/ });

  choose(/codex/i);
  await waitFor(() => expect(box().value).toMatch(/^Just launch$/));
  finish();
  // The warning shows once the dock it was for is back, which proves the held response has been handled.
  choose(/claude/i);
  expect(await screen.findByText('could not turn on auto-update')).toBeTruthy();
  choose(/codex/i);
  await waitFor(() => expect(box().value).toBe('Just launch'));
  expect(dialogText()).not.toContain('could not turn on auto-update');
  expect(await screen.findByRole('button', { name: 'Install Commodore' })).toBeTruthy();
});

test('a run on one dock keeps its busy state and its failure when the engineer goes to another dock, runs there, and comes back', async () => {
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  serve({
    skills: (h) => json(h === 'claude' ? missing : answers.codex),
    commodore: (body) => (body.harness === 'claude' ? held.then(() => json(failedInstall, 502)) : json({ error: 'another install is running' }, 409)),
  });
  open();
  await ready();
  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await screen.findByRole('button', { name: /Installing/ });

  choose(/codex/i);
  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  expect(await screen.findByText('another install is running')).toBeTruthy();
  choose(/claude/i);
  expect((await screen.findByRole('button', { name: /Installing/ })).getAttribute('aria-busy')).toBe('true');
  finish();
  expect(await screen.findByText('claude plugin install failed')).toBeTruthy();
  expect(screen.getByRole('dialog').querySelector('pre')).toBeTruthy();
  expect(screen.queryByText('another install is running')).toBeNull();
});

const withSkills = (...names: string[]): SkillsAnswer => ({ ...answers.claude!, skills: names.map((n) => installed(n)) });

test('a campaign child on the bare wayfinder skill fills the dock\'s plugin skill, and the launch carries that qualified name', async () => {
  const posts = serve({ skills: () => json(withSkills('review', 'mattpocock-skills:wayfinder')) });
  openChild();
  await ready();

  await waitFor(() => expect(box().value).toBe('/mattpocock-skills:wayfinder'));
  expect(dialogText()).not.toContain('not installed on');
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ child_url: child.url, skill: { kind: 'skill', name: 'mattpocock-skills:wayfinder' } });
});

test('a campaign child on wayfinder keeps the bare name when the dock lists it with no prefix', async () => {
  const posts = serve({ skills: () => json(withSkills('review', 'wayfinder')) });
  openChild();
  await ready();

  await waitFor(() => expect(box().value).toBe('/wayfinder'));
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ skill: { kind: 'skill', name: 'wayfinder' } });
});

test('a campaign child on wayfinder keeps the bare name, and the warning, when two plugins list a wayfinder', async () => {
  serve({ skills: () => json(withSkills('mattpocock-skills:wayfinder', 'other-plugin:wayfinder')) });
  openChild();
  await ready();

  await waitFor(() => expect(dialogText()).toContain('not installed on claude'));
  expect(box().value).toBe('/wayfinder');
});

const ISSUE = 'https://github.com/acme/widgets/issues/7';
const named = { ...fleet, name: 'Westwind' } as Fleet;

test('a dialog opened for an issue launches with issues, no order and its fleet, and names the fleet it launches in', async () => {
  const posts = serve();
  render(<LaunchForm fleet={named} issues={[ISSUE]} onClose={vi.fn()} onLaunched={vi.fn()} />);
  expect(screen.getByText('Launches in Westwind.')).toBeTruthy();
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await waitFor(() => expect(launch().disabled).toBe(false));
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ fleet: 'zulu', issues: [ISSUE] });
  expect(posts[0]).not.toHaveProperty('source');
  expect(posts[0]).not.toHaveProperty('order_id');
});

test('a dialog opened for an issue shows the issue and prefills the text with it, so a launch with nothing typed still names it', async () => {
  const posts = serve();
  render(<LaunchForm fleet={named} issues={[ISSUE]} onClose={vi.fn()} onLaunched={vi.fn()} />);
  expect(screen.getByText(ISSUE, { selector: '.launch-order' })).toBeTruthy();
  expect((screen.getByLabelText('Text') as HTMLTextAreaElement).value).toContain(ISSUE);
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await waitFor(() => expect(launch().disabled).toBe(false));
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect((posts[0] as { text: string }).text).toContain(ISSUE);
});

test('a dialog opened with no issue shows no fleet line and sends no issues', async () => {
  const posts = serve();
  render(<LaunchForm fleet={named} onClose={vi.fn()} onLaunched={vi.fn()} />);
  expect(screen.queryByText(/^Launches in /)).toBeNull();
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await waitFor(() => expect(launch().disabled).toBe(false));
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).not.toHaveProperty('issues');
});

const TOKEN = 'fake-token-work-2';
const autopilotBox = () => screen.getByRole('checkbox', { name: /^Autopilot/ }) as HTMLInputElement;
const autoMergeBox = () => screen.getByRole('checkbox', { name: /^Auto-merge/ }) as HTMLInputElement;
const launchToken = () => {
  const [, init] = vi.mocked(fetch).mock.calls.find(([p, i]) => new URL(String(p), 'http://admiral.test').pathname === '/api/v1/ships' && i?.method === 'POST')!;
  return new Headers(init!.headers).get('X-Admiral-Merge-Token');
};
function withToken() {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = TOKEN;
  document.head.append(meta);
  onTestFinished(() => meta.remove());
}

test('Auto-merge can be ticked only under Autopilot, and unticking Autopilot clears it', async () => {
  serve();
  open();
  await ready();
  expect(autoMergeBox().disabled).toBe(true);

  fireEvent.click(autopilotBox());
  expect(autoMergeBox().disabled).toBe(false);
  fireEvent.click(autoMergeBox());
  expect(autoMergeBox().checked).toBe(true);

  fireEvent.click(autopilotBox());
  expect(autoMergeBox().disabled).toBe(true);
  expect(autoMergeBox().checked).toBe(false);
  fireEvent.click(autopilotBox());
  expect(autoMergeBox().checked).toBe(false);
});

test.each([['Launch'], ['Just launch']])('%s with Auto-merge ticked sends auto_merge with autopilot and the merge token', async (name) => {
  withToken();
  const posts = serve({ skills: () => json(commodore) });
  open();
  await ready();
  await screen.findByRole('button', { name });
  fireEvent.click(autopilotBox());
  fireEvent.click(autoMergeBox());
  fireEvent.click(screen.getByRole('button', { name }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ autopilot: true, auto_merge: true });
  expect(launchToken()).toBe(TOKEN);
});

test('an Auto-merge cleared with Autopilot is not launched and sends no merge token', async () => {
  withToken();
  const posts = serve();
  open();
  await ready();
  fireEvent.click(autopilotBox());
  fireEvent.click(autoMergeBox());
  fireEvent.click(autopilotBox());
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].autopilot).toBe(false);
  expect(posts[0].auto_merge ?? false).toBe(false);
  expect(launchToken()).toBeNull();
});

const ANVIL = 'd4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4';
const BARNACLE = 'e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5';

type Key = { key: string; name: string; can_launch?: boolean };
const paired = (id: string, name: string, over: { online?: boolean; reason?: string; fleets?: Key[]; ships?: number; missing?: string[] } = {}) => ({ id, name, online: true, version: '1.0.0', ships: 0, fleets: [{ key: 'work', name: 'Work' }], missing: [], login: 'jb', node: name, pairedAt: '2026-11-01T10:00:00Z', lastSeen: '2026-12-01T10:00:00Z', ...over });
const linkOf = (...pairs: [string, string][]) => ({ id: pairs.join('-'), fleets: pairs.map(([station, fleet]) => ({ station, fleet })) });
const linked = linkOf([SELF, 'zulu'], [STUDIO, 'work']);
// The launching fleet's link reaches Anvil and has no fleet on Studio.
const linkedPast = linkOf([SELF, 'zulu'], [ANVIL, 'work']);
function stationsView(stations: ReturnType<typeof paired>[] = [], links: ReturnType<typeof linkOf>[] = [], recent: string[] = [], ships = 0) {
  return { self: { id: SELF, name: 'MacBook Pro', online: true, version: '1.0.0', ships, fleets: [{ key: 'zulu', name: 'Zulu' }], missing: [] }, stations, links, recent };
}

const farDock = (harness: string, over: object = {}) => ({ harness, executable_found: true, models: [`studio-${harness}`], models_source: 'listed', autopilot_ready: true, ...over });
const farFleet = (key: string, over: object = {}) => ({ key, name: key === 'work' ? 'Work' : key[0]!.toUpperCase() + key.slice(1), color: '#123456', ink: '#ffffff', owners: [] as string[], can_launch: true, docks: [farDock('claude'), farDock('codex')], ...over });
const view = (fleets = [farFleet('work')]) => () => json({ fleets, resources: [{ name: 'gpu', capacity: 2, in_use: 0 }] });

const farProj = '/Users/me/widget';
const farDirs = () => json({ entries: [{ path: farProj, name: 'widget', kind: 'checkout', ships_here: 1 }], selected: farProj, clone: null });
const farSkills: SkillsAnswer = { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [installed('studio-only')] };
const studio = (over: Remote = {}): Remote => ({ station: view(), dirs: farDirs, skills: () => json(farSkills), crew: () => json(noCrew), ...over });

const acme = { ...fleet, name: 'Zulu', owners: ['acme'] } as Fleet;

// This station and Studio, with the two launching fleets linked unless `links` says otherwise.
function across(remote: Remote = {}, routes: Routes = {}, links = [linked]) {
  return serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio')], links)), remote: { [STUDIO]: studio(remote) }, uses: [used('studio-only')], ...routes });
}

const stationGroup = () => screen.findByRole('group', { name: 'Station' });
const stationRadio = async (name: RegExp) => within(await stationGroup()).getByRole('radio', { name }) as HTMLInputElement;
const card = async (name: RegExp) => (await stationRadio(name)).closest('label')!.textContent ?? '';
const pick = async (name: RegExp) => fireEvent.click(await stationRadio(name));
const onStudio = async () => {
  await pick(/^Studio/);
  await waitFor(() => expect(checkout().value).toBe(farProj));
  await waitFor(() => expect(launch().disabled).toBe(false));
};
const fleetSelect = () => screen.findByRole('combobox', { name: /fleet/i }) as Promise<HTMLSelectElement>;
const dockCard = (name: RegExp) => dock(name).closest('label')!.textContent ?? '';
const send = async (posts: unknown[]) => {
  await waitFor(() => expect(launch().disabled).toBe(false));
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(1));
};

const COVE = 'f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6';
const DORY = 'a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7';

test('with another station the sheet opens with a Station picker above Dock, this station first and checked, then two recent ones, the rest by name and offline ones last', async () => {
  const stations = [paired(BARNACLE, 'Barnacle', { online: false }), paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil'), paired(DORY, 'Dory'), paired(COVE, 'Cove')];
  serve({ stations: () => json(stationsView(stations, [], [SELF, BARNACLE, STUDIO, DORY, COVE])), remote: { [STUDIO]: studio(), [ANVIL]: studio(), [COVE]: studio(), [DORY]: studio() } });
  open();

  const group = await stationGroup();
  const names = within(group).getAllByRole('radio').map((r) => r.closest('label')!.textContent!.match(/^(This Mac|Anvil|Barnacle|Cove|Dory|Studio)/)?.[0]);
  expect(names).toEqual(['This Mac', 'Studio', 'Dory', 'Anvil', 'Cove', 'Barnacle']);
  expect((await stationRadio(/^This Mac/)).checked).toBe(true);
  expect(group.compareDocumentPosition(screen.getByRole('group', { name: 'Dock' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

const figureIn = async (name: RegExp, figure: 'CPU' | 'RAM' | 'SSD') =>
  within((await stationRadio(name)).closest('label')!).getByRole('group', { name: figure }).textContent!.replace(/\s/g, '');

test("each card shows its own station's load figures, and no ship count", async () => {
  const load = (cpuPercent: number) => () => json({ cpuPercent, ramPercent: 40, memoryPressure: 1, ssdPercent: 50 });
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { ships: 7 })], [linked], [], 4)), load: load(11), remote: { [STUDIO]: studio({ load: load(22) }) } });
  open();

  await waitFor(async () => expect(await figureIn(/^This Mac/, 'CPU')).toBe('CPU11%'));
  await waitFor(async () => expect(await figureIn(/^Studio/, 'CPU')).toBe('CPU22%'));
  for (const name of [/^This Mac/, /^Studio/]) expect(await card(name)).not.toMatch(/ships?\b/i);
});

test('a station without the fleet relay keeps its load figures on its card while it cannot be picked', async () => {
  const load = (cpuPercent: number) => () => json({ cpuPercent, ramPercent: 40, memoryPressure: 1, ssdPercent: 50 });
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { missing: ['fleet-relay'] })], [linked])), load: load(11), remote: { [STUDIO]: studio({ load: load(22) }) } });
  open();
  await ready();

  await waitFor(async () => expect(await figureIn(/^Studio/, 'CPU')).toBe('CPU22%'));
  expect(await card(/^Studio/)).toContain('Update Admiral to launch here');
  expect((await stationRadio(/^Studio/)).disabled).toBe(true);
});

test("the cards' figures are read again about every five seconds while the sheet is open", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  onTestFinished(() => void vi.useRealTimers());
  let reads = 0;
  across({}, { load: () => json({ cpuPercent: ++reads === 1 ? 11 : 22, ramPercent: 40, memoryPressure: 1, ssdPercent: 50 }) });
  const { view: shown } = open();
  await waitFor(async () => expect(await figureIn(/^This Mac/, 'CPU')).toBe('CPU11%'));

  await act(async () => void (await vi.advanceTimersByTimeAsync(5_000)));
  await waitFor(async () => expect(await figureIn(/^This Mac/, 'CPU')).toBe('CPU22%'));

  shown.unmount();
  const atClose = reads;
  await act(async () => void (await vi.advanceTimersByTimeAsync(15_000)));
  expect(reads).toBe(atClose);
});

test("a station too old to report load says so on its card and can still be picked", async () => {
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { missing: ['station-load'] })], [linked])), remote: { [STUDIO]: studio() } });
  open();
  await ready();

  await waitFor(async () => expect(await card(/^Studio/)).toContain('update to show load'));
  expect((await stationRadio(/^Studio/)).disabled).toBe(false);
  await pick(/^Studio/);
  expect((await stationRadio(/^Studio/)).checked).toBe(true);
});

// The line under the list, found by its text: the station's name first, its ship count last.
const loadLine = (name: string) =>
  [...screen.getByRole('dialog').querySelectorAll('*')].find((el) => {
    const text = (el.textContent ?? '').replace(/\s+/g, ' ').trim();
    return text.startsWith(`${name} · `) && / ships?$/.test(text);
  });
const lineText = (name: string) => loadLine(name)?.textContent?.replace(/\s+/g, ' ').trim();
const lineTone = (name: string) => {
  const line = loadLine(name)!;
  return (line.matches('[data-tone]') ? line : line.querySelector('[data-tone]'))?.getAttribute('data-tone') ?? null;
};
const averages = [6.2, 5.8, 5.1];

function ownLine(load: () => Response, ships = 4) {
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio')], [linked], [], ships)), load, remote: { [STUDIO]: studio() } });
  open();
}

test.each([
  ['load averages and cores', { load: averages, cores: 24 }, 'MacBook Pro · load 6.20 5.80 5.10 · 24 cores · 4 ships'],
  ['no load averages, as on Windows', { cores: 24 }, 'MacBook Pro · 24 cores · 4 ships'],
  ['no core count', { load: averages }, 'MacBook Pro · load 6.20 5.80 5.10 · 4 ships'],
])("the line under the list names the chosen station with %s", async (_, load, want) => {
  ownLine(() => json({ cpuPercent: 10, ...load }));

  await waitFor(() => expect(lineText('MacBook Pro')).toBe(want));
  const group = await stationGroup();
  expect(group.compareDocumentPosition(loadLine('MacBook Pro')!) & (Node.DOCUMENT_POSITION_FOLLOWING | Node.DOCUMENT_POSITION_CONTAINED_BY)).toBeTruthy();
  if (!('load' in load && 'cores' in load)) expect(lineTone('MacBook Pro')).toBeNull();
});

test('one core and one ship read in the singular on the line', async () => {
  ownLine(() => json({ cpuPercent: 10, load: averages, cores: 1 }), 1);

  await waitFor(() => expect(lineText('MacBook Pro')).toBe('MacBook Pro · load 6.20 5.80 5.10 · 1 core · 1 ship'));
});

test('a station whose load could not be read has only its name and ships on the line', async () => {
  ownLine(() => json({ error: 'no load' }, 500));

  await waitFor(async () => expect(await figureIn(/^This Mac/, 'CPU')).toBe('CPU—'));
  expect(lineText('MacBook Pro')).toBe('MacBook Pro · 4 ships');
  expect(lineTone('MacBook Pro')).toBeNull();
});

test('the line follows the picked station, and one too old to report load has only its name and ships', async () => {
  serve({
    stations: () => json(stationsView([paired(STUDIO, 'Studio', { ships: 3 }), paired(ANVIL, 'Anvil', { ships: 2, missing: ['station-load'] })], [linkOf([SELF, 'zulu'], [STUDIO, 'work'], [ANVIL, 'work'])])),
    remote: { [STUDIO]: studio({ load: () => json({ load: [1, 2, 3], cores: 8 }) }), [ANVIL]: studio() },
  });
  open();
  await ready();

  await pick(/^Studio/);
  await waitFor(() => expect(lineText('Studio')).toBe('Studio · load 1.00 2.00 3.00 · 8 cores · 3 ships'));
  expect(lineText('MacBook Pro')).toBeUndefined();

  await pick(/^Anvil/);
  await waitFor(() => expect(lineText('Anvil')).toBe('Anvil · 2 ships'));
});

test.each([
  [4, null],
  [4.01, 'warn'],
  [6, 'warn'],
  [6.01, 'err'],
])('with four cores a one-minute load of %d gives the line the tone %s', async (oneMinute, want) => {
  // Only the one-minute average decides, so the later two are far past both limits.
  ownLine(() => json({ cpuPercent: 10, load: [oneMinute, 99, 99], cores: 4 }));

  await waitFor(() => expect(lineText('MacBook Pro') ?? '').toContain(`load ${oneMinute.toFixed(2)} 99.00 99.00`));
  expect(lineTone('MacBook Pro')).toBe(want);
});

test('a campaign child launch has no Station picker and launches here although another station is home, where a hand launch opens', async () => {
  home(STUDIO);
  const posts = across({}, { skills: () => json(withSkills('wayfinder')) });
  render(<LaunchForm fleet={fleet} campaign={child} onClose={vi.fn()} onLaunched={vi.fn()} />);
  await ready();
  expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
  await send(posts);
  expect(relayed).toEqual([]);

  cleanup();
  open();
  await waitFor(async () => expect((await stationRadio(/^Studio/)).checked).toBe(true));
});

const onIssue = () => render(<LaunchForm fleet={named} issues={[ISSUE]} onClose={vi.fn()} onLaunched={vi.fn()} />);

test('an issues launch has the Station picker, opens on the home station, names its fleet there and posts the issues to it', async () => {
  home(STUDIO);
  const posts = across();
  onIssue();

  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  await waitFor(() => expect(checkout().value).toBe(farProj));
  expect(screen.getByText('Launches in Work.')).toBeTruthy();
  expect(screen.queryByText('Launches in Westwind.')).toBeNull();
  expect(screen.getByText(ISSUE, { selector: '.launch-order' })).toBeTruthy();
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
  expect(posts[0]).toMatchObject({ issues: [ISSUE], station_fleet: 'work' });
  expect(posts[0]).not.toHaveProperty('source');
  expect(posts[0]).not.toHaveProperty('link');
});

test("an issues launch names no fleet until the other station's fleet is chosen", async () => {
  const fleets = [farFleet('work'), farFleet('lab')];
  across({ station: view(fleets) }, {}, []);
  onIssue();
  await ready();
  expect(screen.getByText('Launches in Westwind.')).toBeTruthy();

  await pick(/^Studio/);
  const select = await fleetSelect();
  expect(select.value).toBe('');
  expect(screen.queryByText(/^Launches in /)).toBeNull();

  fireEvent.change(select, { target: { value: 'lab' } });
  expect(await screen.findByText('Launches in Lab.')).toBeTruthy();
});

test('an issues launch another station refuses as held goes back to it with anyway', async () => {
  home(STUDIO);
  const posts = across({ ships: answering(() => heldElsewhere()) });
  onIssue();
  await waitFor(() => expect(checkout().value).toBe(farProj));
  await settled();

  fireEvent.click(launch());
  await tapAnyway();
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1]).toEqual({ ...posts[0], anyway: true });
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`, `/stations/${STUDIO}/ships`]);
});

test("another station's picker lists the skills used from this one that it offers, and its launch is recorded here", async () => {
  const posts = across({}, { uses: [used('review', 9), used('studio-only')] });
  const { onClose } = open(undefined, acme);
  await ready();
  await onStudio();
  await waitFor(() => expect(box().placeholder).toBe(''));

  await waitFor(() => expect(box().value).toBe('/studio-only'));
  fireEvent.click(box());
  expect(listed()).toEqual([expect.stringMatching(/^Commodore/), '/studio-only', 'Just launch']);
  fireEvent.keyDown(box(), { key: 'Escape' });
  await send(posts);

  await waitFor(() => expect(onClose).toHaveBeenCalled());
  await waitFor(() => expect(recorded).toEqual([{ path: '/api/v1/skill-uses', body: { name: 'studio-only' } }]));
});

test('a second station shows the picker, and one station does not', async () => {
  across();
  open();
  expect(await stationGroup()).toBeTruthy();

  cleanup();
  // The directories answer after the stations list has, so the list is applied by the time the sheet is ready.
  let asked!: () => void;
  const stationsAsked = new Promise<void>((r) => (asked = r));
  serve({ stations: () => (asked(), json(stationsView())), dirs: () => stationsAsked.then(() => dirsOf()) });
  open();
  await ready();
  expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
});

test("another station's card reloads docks, directories, the ships-here warning, skills, models and resources from it with its fleet key, and this station restores its own", async () => {
  resources.value = [{ name: 'db', capacity: 1, in_use: 0 }];
  across({ station: view([farFleet('work', { docks: [farDock('claude')] })]) });
  open(undefined, acme);
  await ready();

  await onStudio();
  expect(within(screen.getByRole('group', { name: 'Dock' })).getAllByRole('radio')).toHaveLength(1);
  expect(dialogText()).toContain('Another ship already runs here.');
  expect(modelOptions()).toEqual(['Default', 'studio-claude', 'Other…']);
  expect(screen.getByRole('checkbox', { name: /^gpu/ })).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: /^db/ })).toBeNull();
  await waitFor(() => expect(box().placeholder).toBe(''));
  fireEvent.click(box());
  expect(await screen.findByRole('option', { name: /studio-only/ })).toBeTruthy();
  fireEvent.keyDown(box(), { key: 'Escape' });
  expect(relayed.find((r) => r.route === 'dirs')?.body).toMatchObject({ fleet: 'work', harness: 'claude' });
  expect(relayed.find((r) => r.route === 'skills')?.query.get('fleet')).toBe('work');
  await waitFor(() => expect(relayed.some((r) => r.route === 'skills' && r.query.get('dir') === farProj)).toBe(true));
  await waitFor(() => expect(relayed.find((r) => r.route === 'crew')?.query.get('fleet')).toBe('work'));

  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(within(screen.getByRole('group', { name: 'Dock' })).getAllByRole('radio')).toHaveLength(2);
  expect(modelOptions()).toContain('sonnet');
  expect(screen.getByRole('checkbox', { name: /^db/ })).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: /^gpu/ })).toBeNull();
  expect(dialogText()).not.toContain('Another ship already runs here.');
});

const mate = (name: string, role: string) => ({ name, role, layer: 'fleet', harness: null, 'pick-me-when': '' });
const crewOf = (...members: ReturnType<typeof mate>[]) => () => json({ members, warnings: [], errors: [] });
const lines = (name: string) => within(screen.getByRole('dialog')).queryAllByText(new RegExp(`\\b${name}\\b`)).filter((el) => !el.closest('label'));

test('a pinned crew member the chosen station lacks is dropped with one line naming it, and is not sent', async () => {
  const withCommodore: SkillsAnswer = { ...farSkills, commodore: { found: true, name: 'commodore', state: 'ok' } };
  const posts = across({ skills: () => json(withCommodore), crew: crewOf(mate('bo', 'reviewer')) }, { skills: () => json(commodore), crew: crewOf(mate('ann', 'scribe'), mate('bo', 'reviewer')) });
  open();
  await ready();
  fireEvent.click(await screen.findByRole('checkbox', { name: /^ann/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: /^bo/ }));

  await onStudio();
  await waitFor(() => expect(lines('ann')).toHaveLength(1));
  expect(screen.queryByRole('checkbox', { name: /^ann/ })).toBeNull();
  expect((screen.getByRole('checkbox', { name: /^bo/ }) as HTMLInputElement).checked).toBe(true);
  expect(lines('bo')).toHaveLength(0);
  await send(posts);
  expect(posts[0]).toMatchObject({ crew: ['bo'] });
});

test('a Launch as member the chosen station lacks is dropped with one line naming it, and is not sent', async () => {
  const noSkills: SkillsAnswer = { ...farSkills, skills: [] };
  const posts = across({ skills: () => json(noSkills), crew: crewOf(mate('bo', 'reviewer')) }, { crew: crewOf(mate('ann', 'scribe')) });
  open();
  await ready();
  fireEvent.change(await screen.findByLabelText('Launch as'), { target: { value: 'ann' } });

  await onStudio();
  await waitFor(() => expect(lines('ann')).toHaveLength(1));
  expect((screen.getByLabelText('Launch as') as HTMLSelectElement).value).toBe('');
  await send(posts);
  expect(posts[0]).not.toHaveProperty('member');
});

test('a crew check that fails after a switch says so once, naming the station, and the next switch reads it again', async () => {
  const withCommodore: SkillsAnswer = { ...farSkills, commodore: { found: false, name: 'commodore', state: 'missing' } };
  let down = true;
  across({ skills: () => json(withCommodore), crew: () => (down ? json({ error: 'database is down' }, 500) : crewOf()()) },{ skills: () => json(commodore), crew: crewOf(mate('ann', 'scribe')) });
  open();
  await ready();
  fireEvent.click(await screen.findByRole('checkbox', { name: /^ann/ }));

  await onStudio();
  await waitFor(() => expect(screen.queryAllByText(/crew list[^.]*Studio[^.]*database is down/)).toHaveLength(1));
  const asked = (route: string) => relayed.filter((r) => r.route === route).length;
  const [crewReads, dirReads] = [asked('crew'), asked('dirs')];
  // The next directory read is a later turn of the form, by which a retry would have been sent.
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'ahoy' } });
  await waitFor(() => expect(asked('dirs')).toBeGreaterThan(dirReads));
  expect(asked('crew')).toBe(crewReads);

  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(screen.queryByText(/database is down/)).toBeNull();
  down = false;
  await onStudio();
  await waitFor(() => expect(lines('ann')).toHaveLength(1));
  expect(screen.queryByText(/database is down/)).toBeNull();
});

test('each dock of another station says whether its executable was found there, and one without it cannot launch', async () => {
  const posts = across({ station: view([farFleet('work', { docks: [farDock('claude'), farDock('codex', { executable_found: false })] })]) });
  open();
  await ready();
  await onStudio();
  expect(dockCard(/claude/i)).toMatch(/executable found/i);
  expect(dockCard(/codex/i)).toMatch(/executable not found/i);

  choose(/codex/i);
  await waitFor(() => expect(launch().disabled).toBe(true));
  const just = screen.queryByRole('button', { name: 'Just launch' }) as HTMLButtonElement | null;
  expect(just?.disabled ?? true).toBe(true);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);
});

test("another station gates Autopilot and Auto-merge on its dock's readiness and says why, offers no Commodore install, and sends no auto_merge or merge token while it is not ready", async () => {
  withToken();
  const why = 'autopilot is not proven on claude in fleet work';
  const posts = across({ station: view([farFleet('work', { docks: [farDock('claude', { autopilot_ready: false, autopilot_reason: why }), farDock('codex')] })]) });
  open();
  await ready();
  fireEvent.click(autopilotBox());

  await onStudio();
  // Studio's default pick shows once its skills answered.
  await waitFor(() => expect(box().value).toContain('studio-only'));
  expect(autopilotBox().disabled).toBe(true);
  expect(autoMergeBox().disabled).toBe(true);
  expect(dialogText()).toContain(why);
  expect(installButton()).toBeNull();

  choose(/codex/i);
  await waitFor(() => expect(autopilotBox().disabled).toBe(false));
  expect(autoMergeBox().disabled).toBe(false);
  expect(dialogText()).not.toContain(why);
  fireEvent.click(autoMergeBox());
  expect(autoMergeBox().checked).toBe(true);
  choose(/claude/i);
  await waitFor(() => expect(autopilotBox().disabled).toBe(true));
  expect(autoMergeBox().disabled).toBe(true);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
  expect(posts[0]!.autopilot).toBe(false);
  expect(posts[0]!.auto_merge ?? false).toBe(false);
  const [, init] = vi.mocked(fetch).mock.calls.find(([p]) => String(p).endsWith(`/stations/${STUDIO}/ships`))!;
  expect(new Headers(init!.headers).get('X-Admiral-Merge-Token')).toBeNull();
});

test.each([
  ['has no dock', { can_launch: false, reason: 'No dock in this fleet has its executable', docks: [] }, /No dock in this fleet has its executable/],
  ['has no dock and no reason', { docks: [] }, /fleet can't launch/],
  ['cannot launch', { can_launch: false, reason: 'This fleet has no search roots' }, /This fleet has no search roots/],
  ['cannot launch beside one that says nothing', { can_launch: false, reason: 'This fleet has no search roots', other: { can_launch: undefined } }, /This fleet has no search roots/],
])('a linked fleet that %s says why, blocks both launches and is never asked about a dock it lacks', async (_, over, why) => {
  const other = farFleet('lab', 'other' in over ? over.other : {});
  const posts = across({ station: view([farFleet('work', over), other]) });
  open();
  await ready();
  choose(/codex/i);
  await ready('codex');

  await pick(/^Studio/);
  expect(await screen.findByText(why)).toBeTruthy();
  expect(await checkedCards()).toEqual(['Studio']);
  expect(await fleetSelect()).toBeTruthy();
  expect(launch().disabled).toBe(true);
  const just = screen.queryByRole('button', { name: 'Just launch' }) as HTMLButtonElement | null;
  expect(just?.disabled ?? true).toBe(true);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);

  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  if ('docks' in over) expect(relayed.filter((r) => r.route !== 'station')).toEqual([]);
});

test.each([
  ['an offline station', { online: false }, [linked], {}, /Offline/],
  ['a station online without the fleet relay', { missing: ['fleet-relay'] }, [linked], {}, /Update Admiral to launch here/],
  ['a station whose every fleet is in another link', {}, [linkOf([STUDIO, 'work'], [ANVIL, 'work'])], {}, /All fleets linked/],
  ["a station the launching fleet's link could grow to, with every fleet there in another link", {}, [linkedPast, linkOf([STUDIO, 'work'], [DORY, 'work'])], {}, /All fleets linked/],
])('%s is grayed with its reason and cannot be chosen', async (_, over, links, remote, reason) => {
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', over)], links)), remote: { [STUDIO]: studio(remote) } });
  open();
  await ready();

  await pick(/^Studio/);
  await waitFor(async () => expect((await stationRadio(/^Studio/)).disabled).toBe(true));
  expect(await card(/^Studio/)).toMatch(reason);
  expect(await card(/^Studio/)).not.toMatch(/Unreachable/i);
  expect((await stationRadio(/^This (Mac|PC)/)).checked).toBe(true);
  await waitFor(() => expect(checkout().value).toBe(proj));
});

// Layout is invisible to jsdom: `said` is what lets the reason wrap in full under the name at any width.
test('a station without the fleet relay shows its whole reason, wrapped under the name', async () => {
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { missing: ['fleet-relay'] })], [linked])), remote: { [STUDIO]: studio({}) } });
  open();
  await ready();

  const label = (await stationRadio(/^Studio/)).closest('label')!;
  await waitFor(() => expect(label.textContent).toContain('Update Admiral to launch here'));
  expect(label.classList.contains('said')).toBe(true);
  expect(label.querySelector('.meta')!.getAttribute('title')).toBe('Update Admiral to launch here');
});

test.each([
  ['an older station without the route', 404, 'not found'],
  ['a station that does not answer in time', 504, 'Studio did not answer in time'],
])('a failed launch-view read from %s grays the card with a reason naming it, and leaves nothing picked', async (_, status, error) => {
  const posts = across({ station: () => json({ error }, status) });
  open();
  await ready();

  await pick(/^Studio/);
  await waitFor(async () => expect((await stationRadio(/^Studio/)).disabled).toBe(true));
  // The name once is the card's title; the reason names it again.
  expect((await card(/^Studio/)).match(/Studio/g)).toHaveLength(2);
  expect(await checkedCards()).toEqual([]);
  // The server's own words may or may not open with the station's name.
  expect(homeLines()).toEqual([expect.stringMatching(new RegExp(`^Studio can't launch: .*${error}\\. Pick a station to launch\\.$`))]);
  expect(launch().disabled).toBe(true);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);

  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(homeLines()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
});

test.each([
  ['when it was seen', { seen: '2026-12-05T11:46:00Z' }, 'Offline · seen 14 min ago'],
  ['the reason in place of that', { seen: '2026-12-05T11:46:00Z', reason: 'on a different API version · update **Studio**' }, 'Offline · on a different API version · update **Studio**'],
])('an offline station’s card gains %s once the ships list says so', async (_, entry, said) => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-05T12:00:00Z'));
  FakeSocket.all = [];
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { online: false })], [linked])) });
  vi.stubGlobal('WebSocket', FakeSocket);
  const stop = watchShips();
  onTestFinished(() => {
    stop();
    offline.value = {};
    ships.value = [];
    shipsLoaded.value = false;
    shipsFresh.value = false;
    vi.useRealTimers();
  });
  open();
  await ready();
  expect(await card(/^Studio/)).toContain('Offline');
  expect(await card(/^Studio/)).not.toContain('·');

  await act(() => FakeSocket.ships()[0].receive({ type: 'ships', ships: [], offline: { [STUDIO]: entry } }));
  await waitFor(async () => expect(await card(/^Studio/)).toContain(said));
  expect((await stationRadio(/^Studio/)).disabled).toBe(true);
  if ('reason' in entry) expect(await card(/^Studio/)).not.toContain('ago');
});

test('before the ships list says anything, an offline station’s card gives the reason the stations list carries', async () => {
  const reason = 'on a different API version · update Studio';
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { online: false, reason })], [linked])) });
  open();
  await ready();
  expect(await card(/^Studio/)).toContain(`Offline · ${reason}`);
});

test('a station that went offline since the sheet opened is grayed as Offline, naming it only as the card title', async () => {
  across({ station: () => json({ error: 'Studio is offline' }, 502) });
  open();
  await ready();

  await pick(/^Studio/);
  await waitFor(async () => expect((await stationRadio(/^Studio/)).disabled).toBe(true));
  expect(await card(/^Studio/)).toMatch(/Offline/);
  expect((await card(/^Studio/)).match(/Studio/g)).toHaveLength(1);
  expect(await checkedCards()).toEqual([]);
  expect(homeLines()).toEqual(['Studio is offline. Pick a station to launch.']);
  expect(launch().disabled).toBe(true);
});

test("a failed list read whose error already names the station doesn't name it again", async () => {
  across({ dirs: () => json({ error: 'Studio is offline' }, 502) });
  open();
  await ready();

  await pick(/^Studio/);
  expect((await screen.findByText(/Studio is offline/)).textContent).not.toMatch(/Studio.*Studio/);
});

test.each([
  ['directory', { dirs: () => json({ error: 'database is down' }, 500) }],
  ['skill', { skills: () => json({ error: 'database is down' }, 500) }],
])("a failed %s read of another station shows the server's error after the station's name", async (_, remote) => {
  across(remote);
  open();
  await ready();

  await pick(/^Studio/);
  // One element holds both, so the card's title can't stand in for the name.
  expect(await screen.findByText(/Studio[^.]*database is down/)).toBeTruthy();
});

const ownersFleets = [farFleet('lab', { owners: ['jb'] }), farFleet('work', { owners: ['acme'] })];
const onlyUsable = [farFleet('lab', { can_launch: false, reason: 'This fleet has no search roots' }), farFleet('work', { owners: ['other'] })];
const noneFits = [farFleet('lab', { owners: ['jb'] }), farFleet('work', { owners: ['other'] })];

describe.each([
  ['with no link', []],
  ["where the launching fleet's link has no fleet", [linkedPast]],
])('%s on the station', (_, links) => {
  test.each([
    ['the fleet sharing an owner with the launching fleet', ownersFleets, 'work'],
    ['the only fleet with a usable dock', onlyUsable, 'work'],
    ['nothing when neither singles one out', noneFits, ''],
  ])('the sheet asks which fleet to use, preselecting %s, and says launching links them', async (_, fleets, want) => {
    across({ station: view(fleets) }, {}, links);
    open(undefined, acme);
    await ready();

    await pick(/^Studio/);
    const select = await fleetSelect();
    await waitFor(() => expect(select.value).toBe(want));
    expect(dialogText()).toMatch(/launching links/i);
  });

  test('the first launch across sends the asked-for fleet with link, and reads its lists with that key', async () => {
    const posts = across({ station: view(noneFits) }, {}, links);
    const { onLaunched, onClose } = open(undefined, acme);
    await ready();
    await pick(/^Studio/);
    fireEvent.change(await fleetSelect(), { target: { value: 'lab' } });
    await waitFor(() => expect(checkout().value).toBe(farProj));
    expect(relayed.some((r) => r.route === 'dirs' && r.body?.fleet === 'lab')).toBe(true);

    await send(posts);
    expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
    expect(posts[0]).toMatchObject({ fleet: 'zulu', station_fleet: 'lab', link: true, harness: 'claude', dir: farProj });
    await waitFor(() => expect(onLaunched).toHaveBeenCalledWith('work-1', STUDIO));
    expect(onClose).toHaveBeenCalled();
  });

  test('a fleet there that is in another link is not offered', async () => {
    across({ station: view(noneFits) }, {}, [...links, linkOf([STUDIO, 'lab'], [DORY, 'work'])]);
    open(undefined, acme);
    await ready();

    await pick(/^Studio/);
    const offered = [...(await fleetSelect()).options].map((o) => o.value).filter(Boolean);
    expect(offered).toEqual(['work']);
  });
});

test('a linked station shows its linked fleet and launches there without a new link', async () => {
  const posts = across({ station: view(noneFits) });
  open(undefined, acme);
  await ready();
  await onStudio();

  expect((await fleetSelect()).value).toBe('work');
  expect((await fleetSelect()).selectedOptions[0]!.textContent).toContain('Work');
  expect(dialogText()).not.toMatch(/launching links/i);
  await send(posts);
  expect(posts[0]).toMatchObject({ fleet: 'zulu' });
  // The relay takes the linked fleet when none is named.
  expect(posts[0]!.station_fleet ?? 'work').toBe('work');
  expect(posts[0]).not.toHaveProperty('link');
});

test('a one-off pick of another fleet on a linked station reads its lists and sends it without link', async () => {
  const posts = across({ station: view(noneFits) });
  open(undefined, acme);
  await ready();
  await onStudio();

  fireEvent.change(await fleetSelect(), { target: { value: 'lab' } });
  await waitFor(() => expect(relayed.some((r) => r.route === 'dirs' && r.body?.fleet === 'lab')).toBe(true));
  await send(posts);
  expect(posts[0]).toMatchObject({ fleet: 'zulu', station_fleet: 'lab' });
  expect(posts[0]).not.toHaveProperty('link');
});

test("with the picker showing, this station launches through its own station route with no station fields", async () => {
  const posts = across();
  const { onLaunched } = open();
  await ready();
  await onStudio();
  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));

  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
  expect(posts[0]).toMatchObject({ fleet: 'zulu', dir: proj });
  expect(posts[0]).not.toHaveProperty('station_fleet');
  expect(posts[0]).not.toHaveProperty('link');
  // Only the session: this station's ship opens as a local one.
  await waitFor(() => expect(onLaunched).toHaveBeenCalled());
  expect(onLaunched.mock.calls).toEqual([['zulu-1']]);
});

test.each([
  ['a refusal from the station', 400, { error: 'Studio: this order is at the cap' }, [linked]],
  ['link_needed', 409, { code: 'link_needed', error: 'no link joins fleet zulu with a fleet on Studio' }, []],
  ['link_conflict', 409, { code: 'link_conflict', error: 'fleet zulu is already linked with fleet lab on Studio; change the link in Settings' }, []],
  ['a station that did not answer in time', 504, { error: 'Studio did not answer in time' }, [linked]],
])('%s shows its error, keeps the sheet filled on the chosen station and is not sent again', async (_, status, body, links) => {
  const posts = across({ ships: () => json(body, status) }, {}, links);
  const { onClose, onLaunched } = open(undefined, acme);
  await ready();
  await onStudio();
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'ahoy' } });
  fireEvent.change(modelSelect(), { target: { value: 'studio-claude' } });

  await send(posts);
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain(body.error));
  expect((await stationRadio(/^Studio/)).checked).toBe(true);
  expect((screen.getByLabelText('Text') as HTMLTextAreaElement).value).toBe('ahoy');
  expect(checkout().value).toBe(farProj);
  expect(modelSelect().value).toBe('studio-claude');
  if (!links.length) expect(dialogText()).toMatch(/launching links/i);
  expect(onClose).not.toHaveBeenCalled();
  expect(onLaunched).not.toHaveBeenCalled();
  expect(posts).toHaveLength(1);
});

test('a launch across that could not save its link closes the sheet as launched and says the fleets were not linked', async () => {
  render(<ToastRegion />);
  const posts = across({ ships: () => json({ ship: { session: 'work-1' }, link_error: 'the link could not be saved' }, 201) }, {}, []);
  const { onClose, onLaunched } = open(undefined, acme);
  await ready();
  await onStudio();

  await send(posts);
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(onLaunched).toHaveBeenCalled();
  expect(await screen.findByText(/weren't linked with Studio: the link could not be saved/)).toBeTruthy();
});

test('a stale answer from a station that is no longer chosen is dropped', async () => {
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  const answered = held.then(farDirs);
  across({ dirs: () => answered });
  open();
  await ready();
  await pick(/^Studio/);
  await waitFor(() => expect(relayed.some((r) => r.route === 'dirs')).toBe(true));
  await pick(/^This (Mac|PC)/);
  await waitFor(() => expect(checkout().value).toBe(proj));

  release();
  // A read started after the release answers after the late one has been read.
  choose(/codex/i);
  type('fable');
  await screen.findByRole('option', { name: /fable-codex/ });
  expect(checkout().value).toBe(proj);
  expect(within(checkout()).queryByRole('option', { name: /widget/ })).toBeNull();
});

const cardNames = async () => within(await stationGroup()).getAllByRole('radio').map((r) => r.closest('label')!.querySelector('.station-card-name')!.textContent);
const checkedCards = async () => (await cardNames()).filter((_, i) => (within(screen.getByRole('group', { name: 'Station' })).getAllByRole('radio')[i] as HTMLInputElement).checked);
const homeLines = () => within(screen.getByRole('dialog')).queryAllByText(/the home station|home station isn't|Pick a station to launch\./).map((el) => el.textContent);
const justLaunch = () => screen.queryByRole('button', { name: 'Just launch' }) as HTMLButtonElement | null;
const localReads = () => vi.mocked(fetch).mock.calls.filter(([p]) => String(p).includes('/launch-orders/') && !String(p).includes('/stations/')).length;

const fakeClock = () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  onTestFinished(() => void vi.useRealTimers());
};
// Typed text reads the lists again a moment later, when a station is picked.
async function typeAndWait(text: string) {
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: text } });
  await act(async () => void (await vi.advanceTimersByTimeAsync(1_000)));
}

// The sheet with a station it can't use: the one line, nothing picked, nothing read here and nothing to send.
async function unusable(line: string, posts: unknown[]) {
  await waitFor(() => expect(homeLines()).toEqual([line]));
  expect(await checkedCards()).toEqual([]);
  expect(launch().disabled).toBe(true);
  // Just launch is not drawn while the box itself reads Just launch.
  expect(justLaunch()?.disabled ?? true).toBe(true);
  expect(loadLine('MacBook Pro')).toBeUndefined();
  expect(within(checkout()).queryByRole('option', { name: /proj/ })).toBeNull();
  const reads = localReads();
  await typeAndWait('ahoy');
  expect(localReads()).toBe(reads);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  await act(async () => {});
  expect(posts).toEqual([]);
}

test('the sheet opens on the home station with no tap: first, checked, its fleet and lists read, and the launch goes there', async () => {
  home(STUDIO);
  const posts = serve({ stations: () => json(stationsView([paired(ANVIL, 'Anvil'), paired(STUDIO, 'Studio')], [linked], [ANVIL])), remote: { [STUDIO]: studio(), [ANVIL]: studio() } });
  open();

  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  expect((await cardNames())[0]).toBe('Studio');
  expect(((await screen.findByRole('combobox', { name: 'Fleet on Studio' })) as HTMLSelectElement).value).toBe('work');
  await waitFor(() => expect(checkout().value).toBe(farProj));
  expect(relayed.some((r) => r.station === STUDIO && r.route === 'station')).toBe(true);
  expect(homeLines()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
});

const askedStudioAboutProj = () => relayed.filter((r) => r.station === STUDIO && r.query.get('dir') === proj);
// An answer the test gives when it chooses.
function gate() {
  let give!: (r: Response) => void;
  return { answer: new Promise<Response>((resolve) => (give = resolve)), give: (r: Response) => give(r) };
}

test('a sheet whose home is another station reads nothing from this one, and never asks Studio about its checkout', async () => {
  home(STUDIO);
  const here = gate();
  across({}, { dirs: () => here.answer });
  open();
  await waitFor(() => expect(relayed.some((r) => r.station === STUDIO && r.route === 'station')).toBe(true));
  await act(async () => here.give(dirsOf()));

  await waitFor(() => expect(checkout().value).toBe(farProj));
  expect(localReads()).toBe(0);
  expect(askedStudioAboutProj()).toEqual([]);
});

test('a checkout list that answers after the station has changed is dropped, before the old read is cleaned up', async () => {
  const here = gate();
  across({}, { dirs: () => here.answer });
  open();
  const studioCard = await stationRadio(/^Studio/);
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([p]) => String(p).endsWith('/launch-orders/dirs'))).toBe(true));

  // Preact cleans an effect up a frame after the render, so the frame is held while the old answer lands.
  const frames: (() => void)[] = [];
  const scheduled = options.requestAnimationFrame;
  options.requestAnimationFrame = (run) => void frames.push(run);
  onTestFinished(() => void (options.requestAnimationFrame = scheduled));
  const answer = dirsOf();
  const parsed = vi.spyOn(answer, 'text');
  studioCard.click();
  await new Promise((r) => setTimeout(r));
  here.give(answer);
  await waitFor(() => expect(parsed).toHaveBeenCalled());
  await parsed.mock.results[0]!.value;
  options.requestAnimationFrame = scheduled;
  await act(async () => frames.forEach((run) => run()));

  await waitFor(() => expect(checkout().value).toBe(farProj));
  expect(askedStudioAboutProj()).toEqual([]);
});

test('a home station that arrives or changes while the sheet is open moves the pick, this Mac and unset included', async () => {
  const posts = across();
  open();
  await ready();
  expect(await checkedCards()).toEqual(['This Mac']);

  act(() => home(STUDIO));
  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  await waitFor(() => expect(checkout().value).toBe(farProj));
  act(() => home(SELF));
  await waitFor(async () => expect(await checkedCards()).toEqual(['This Mac']));
  await waitFor(() => expect(checkout().value).toBe(proj));
  act(() => home(STUDIO));
  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  act(() => home(''));
  await waitFor(async () => expect(await checkedCards()).toEqual(['This Mac']));
  await waitFor(() => expect(checkout().value).toBe(proj));

  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
});

test("after a tap the engineer's pick stays through a later change of home station", async () => {
  home(STUDIO);
  serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil')], [linkOf([SELF, 'zulu'], [STUDIO, 'work'], [ANVIL, 'work'])])), remote: { [STUDIO]: studio(), [ANVIL]: studio() } });
  open();
  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));

  await pick(/^This Mac/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  act(() => home(ANVIL));
  // The next directory read is a later turn of the form, by which a move would have shown.
  const reads = localReads();
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'ahoy' } });
  await waitFor(() => expect(localReads()).toBeGreaterThan(reads));
  expect(await checkedCards()).toEqual(['This Mac']);
  expect(relayed.filter((r) => r.station === ANVIL && r.route !== 'load')).toEqual([]);
});

test('each opening starts from the home station again, whatever was picked the last time', async () => {
  home(STUDIO);
  across();
  open();
  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  await pick(/^This Mac/);
  await waitFor(async () => expect(await checkedCards()).toEqual(['This Mac']));

  cleanup();
  across();
  open();
  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
});

const OFFLINE_HOME = 'Studio, the home station, is offline. Pick a station to launch.';

test.each([
  ['This Mac', /^This Mac/, proj, `/stations/${SELF}/ships`],
  ['another station', /^Anvil/, farProj, `/stations/${ANVIL}/ships`],
])('an offline home station leaves nothing picked, says why and reads nothing here, until %s is tapped', async (_, name, dir, path) => {
  fakeClock();
  home(STUDIO);
  const posts = serve({ stations: () => json(stationsView([paired(ANVIL, 'Anvil'), paired(STUDIO, 'Studio', { online: false })], [linkOf([SELF, 'zulu'], [STUDIO, 'work'], [ANVIL, 'work'])])), remote: { [ANVIL]: studio() } });
  open();

  await unusable(OFFLINE_HOME, posts);
  expect((await cardNames())[0]).toBe('Studio');

  await pick(name);
  await waitFor(() => expect(checkout().value).toBe(dir));
  expect(homeLines()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([path]);
});

test('a home station that goes unusable while the sheet is open unpicks this Mac and disables Launch and Just launch', async () => {
  fakeClock();
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { online: false })], [linked])), skills: () => json(commodore) });
  open();
  await ready();
  await waitFor(() => expect(justLaunch()?.disabled).toBe(false));

  act(() => home(STUDIO));
  await unusable(OFFLINE_HOME, posts);
  expect(justLaunch()!.disabled).toBe(true);
});

test.each([
  ['with every fleet in another link', 'all fleets linked', [linkOf([STUDIO, 'work'], [ANVIL, 'work'])], {}],
  ['too old to answer its launch view', 'not found', [linked], { station: () => json({ error: 'not found' }, 404) }],
  ['where no fleet can launch', 'no dock in this fleet has its executable', [], { station: view([farFleet('work', { can_launch: false, reason: 'No dock in this fleet has its executable' })]) }],
])('a home station %s leaves nothing picked and says it can\'t launch, and why', async (_, why, links, remote) => {
  fakeClock();
  home(STUDIO);
  const posts = across(remote, {}, links);
  open();

  await unusable(`Studio, the home station, can't launch: ${why}. Pick a station to launch.`, posts);
  expect((await cardNames())[0]).toBe('Studio');
  // Nothing falls back: the answer stays as it is once the page has settled.
  await act(async () => {});
  expect(await checkedCards()).toEqual([]);

  await pick(/^This Mac/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(homeLines()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
});

test("a home station the launching fleet's link has no fleet on is picked, and asks which fleet to use", async () => {
  fakeClock();
  home(STUDIO);
  across({ station: view(noneFits) }, {}, [linkedPast]);
  open(undefined, acme);

  await waitFor(async () => expect((await stationRadio(/^Studio/)).checked).toBe(true));
  expect((await fleetSelect()).value).toBe('');
  expect(dialogText()).toMatch(/launching links/i);
});

test.each([
  ['refused as offline', { station: () => json({ error: 'Studio is offline' }, 502) }, OFFLINE_HOME],
  ['with no fleet that can launch and no reason', { station: view([farFleet('work', { can_launch: false })]) }, "Studio, the home station, can't launch: no fleet there can launch. Pick a station to launch."],
])('a home station %s on its launch view read says so in the line', async (_, remote, line) => {
  fakeClock();
  home(STUDIO);
  const posts = across(remote, {}, []);
  open();

  await unusable(line, posts);
});

test('Launch waits for the stations list when another station is home, and reads nothing here', async () => {
  fakeClock();
  home(STUDIO);
  const stations = vi.fn(() => new Promise<Response>(() => {}) as unknown as Response);
  serve({ stations });
  open();

  await waitFor(() => expect(stations).toHaveBeenCalled());
  await typeAndWait('ahoy');
  expect(localReads()).toBe(0);
  expect(checkout().value).toBe('');
  expect(within(checkout()).queryByRole('option', { name: /proj/ })).toBeNull();
  expect(launch().disabled).toBe(true);
});

test('a home station id this Mac does not know leaves nothing picked and says so, with this Mac first', async () => {
  fakeClock();
  home(COVE);
  const posts = across();
  open();

  await unusable("The home station isn't one this Mac knows. Pick a station to launch.", posts);
  expect((await cardNames())[0]).toBe('This Mac');
});

test.each([
  ['the home station', /^Anvil/, farProj, `/stations/${ANVIL}/ships`],
  ['this Mac', /^This Mac/, proj, `/stations/${SELF}/ships`],
])('a refused read of a station the engineer tapped picks nothing and keeps the text, until %s is tapped', async (_, name, dir, path) => {
  fakeClock();
  home(ANVIL);
  const posts = serve({
    stations: () => json(stationsView([paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil')], [linkOf([SELF, 'zulu'], [STUDIO, 'work'], [ANVIL, 'work'])])),
    remote: { [STUDIO]: studio({ station: () => json({ error: 'not found' }, 404) }), [ANVIL]: studio() },
  });
  open();
  await waitFor(async () => expect(await checkedCards()).toEqual(['Anvil']));
  await waitFor(() => expect(checkout().value).toBe(farProj));
  const text = () => screen.getByLabelText('Text') as HTMLTextAreaElement;
  fireEvent.input(text(), { target: { value: 'look at the parser' } });

  await pick(/^Studio/);
  await waitFor(() => expect(homeLines()).toEqual(["Studio can't launch: not found. Pick a station to launch."]));
  expect(text().value).toBe('look at the parser');
  await unusable("Studio can't launch: not found. Pick a station to launch.", posts);
  act(() => home(SELF));
  await act(async () => {});
  expect(await checkedCards()).toEqual([]);

  await pick(name);
  await waitFor(() => expect(checkout().value).toBe(dir));
  expect(homeLines()).toEqual([]);
  expect(text().value).toBe('ahoy');
  await send(posts);
  expect(launchPaths).toEqual([path]);
  expect(posts[0]).toMatchObject({ text: 'ahoy' });
});

const NO_DOCK = 'No dock in this fleet has its executable';
const cantThere = (why: string) => `Studio can't launch: ${why}. Pick a station to launch.`;

test.each([
  ['unlinked, with a reason', [], [farFleet('work', { can_launch: false, reason: NO_DOCK })], 'no dock in this fleet has its executable'],
  ['unlinked, with no reason', [], [farFleet('work', { can_launch: false })], 'no fleet there can launch'],
  ['unlinked, its only free fleet saying nothing', [linkOf([STUDIO, 'lab'], [ANVIL, 'work'])], [farFleet('lab'), farFleet('work', { can_launch: false })], 'no fleet there can launch'],
  ['linked, with a reason', [linked], [farFleet('work', { can_launch: false, reason: NO_DOCK })], 'no dock in this fleet has its executable'],
  ['linked, no fleet of several able to', [linked], [farFleet('work', { can_launch: false }), farFleet('lab', { can_launch: false })], 'no fleet there can launch'],
  ['linked, with no fleet at all', [linked], [], 'no fleet there can launch'],
])('a tapped station that cannot launch (%s) is left unpicked with a line saying why', async (_, links, fleets, why) => {
  fakeClock();
  const posts = across({ station: view(fleets) }, {}, links);
  open();
  await ready();
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'look at the parser' } });

  await pick(/^Studio/);
  await unusable(cantThere(why), posts);
  expect((await stationRadio(/^Studio/)).disabled).toBe(true);

  await pick(/^This Mac/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(homeLines()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
});

const disabledCards = async () => (await cardNames()).filter((_, i) => (within(screen.getByRole('group', { name: 'Station' })).getAllByRole('radio')[i] as HTMLInputElement).disabled).sort();
const fleetSaying = (key: string, can?: boolean) => ({ key, name: key, ...(can !== undefined && { can_launch: can }) });

test('before any tap, a linked station is grayed only when every one of its fleets says it cannot launch', async () => {
  const stations = [
    paired(STUDIO, 'Studio', { fleets: [fleetSaying('work', false), fleetSaying('lab', false)] }),
    paired(ANVIL, 'Anvil', { fleets: [fleetSaying('work', false), fleetSaying('lab', true)] }),
    paired(DORY, 'Dory', { fleets: [fleetSaying('work', false), fleetSaying('lab')] }),
  ];
  serve({ stations: () => json(stationsView(stations, [linkOf([SELF, 'zulu'], [STUDIO, 'work'], [ANVIL, 'work'], [DORY, 'work'])])) });
  open();
  await ready();

  await waitFor(async () => expect(await disabledCards()).toEqual(['Studio']));
  expect(await card(/^Studio/)).toContain('No fleet there can launch');
  expect(relayed.filter((r) => r.route === 'station')).toEqual([]);
});

test('before any tap, a station this fleet is not linked with is grayed when none of its free fleets can launch', async () => {
  const stations = [
    paired(COVE, 'Cove', { fleets: [fleetSaying('work', false)] }),
    paired(DORY, 'Dory', { fleets: [fleetSaying('work', false), fleetSaying('lab')] }),
    // The one fleet there that could launch is in someone else's link.
    paired(BARNACLE, 'Barnacle', { fleets: [fleetSaying('work', false), fleetSaying('lab', true)] }),
  ];
  serve({ stations: () => json(stationsView(stations, [linkOf([BARNACLE, 'lab'], [ANVIL, 'lab'])])) });
  open();
  await ready();

  await waitFor(async () => expect(await disabledCards()).toEqual(['Barnacle', 'Cove']));
  expect(await card(/^Cove/)).toContain('No fleet there can launch');
  expect(await card(/^Barnacle/)).toContain('No fleet there can launch');
});

test('a home station whose listing says no fleet there can launch leaves nothing picked, without reading its launch view', async () => {
  fakeClock();
  home(STUDIO);
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { fleets: [fleetSaying('work', false)] })], [linked])), remote: { [STUDIO]: studio() } });
  open();

  await unusable("Studio, the home station, can't launch: no fleet there can launch. Pick a station to launch.", posts);
  expect(relayed.filter((r) => r.route === 'station')).toEqual([]);
});

const taggedHome = async () => {
  const group = await stationGroup();
  return (await cardNames()).filter((n) => within(group).queryByRole('radio', { name: new RegExp(`^${n} home\\b`) }));
};
const homeable = () => serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio'), paired(BARNACLE, 'Barnacle', { online: false })], [linkOf([SELF, 'zulu'], [STUDIO, 'work'])])), remote: { [STUDIO]: studio() } });

test.each([
  ['this Mac', SELF, 'This Mac'],
  ['another station', STUDIO, 'Studio'],
  ['an offline station', BARNACLE, 'Barnacle'],
])("the home station's card, and no other, is tagged home when it is %s", async (_, id, name) => {
  home(id);
  homeable();
  open();

  await waitFor(async () => expect(await taggedHome()).toEqual([name]));
});

test('the home tag follows a change made while the sheet is open, and shows on no card with no home station', async () => {
  homeable();
  open();
  await ready();
  expect(await taggedHome()).toEqual([]);

  act(() => home(STUDIO));
  await waitFor(async () => expect(await taggedHome()).toEqual(['Studio']));
  act(() => home(SELF));
  await waitFor(async () => expect(await taggedHome()).toEqual(['This Mac']));
  act(() => home(''));
  await waitFor(async () => expect(await taggedHome()).toEqual([]));
});

// The three sheets a dock's readiness shows on, each with the station it reads it from.
type Place = 'this Mac' | 'a picked station' | "another station's fleet";
// Resolves after Preact's own frame callback, so effects already queued have run.
const framed = () => act(() => new Promise<void>((done) => requestAnimationFrame(() => setTimeout(done))));
async function sheetOn(place: Place, docks: ReturnType<typeof farDock>[], crew: () => Response = () => json(noCrew), ships?: () => Response) {
  if (place === 'this Mac') {
    const posts = serve({ station: view([farFleet('zulu', { docks })]), crew, ships });
    open();
    await ready();
    return { posts, on: 'this Mac' };
  }
  const key = place === 'a picked station' ? 'work' : 'zulu';
  const noSkills: SkillsAnswer = { ...farSkills, skills: [] };
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio')], [linked])), remote: { [STUDIO]: studio({ station: view([farFleet(key, { docks })]), skills: () => json(noSkills), crew, ships }) } });
  // Shell has read the station list before any sheet opens.
  if (place === "another station's fleet") await loadStations();
  open(undefined, place === 'a picked station' ? fleet : studioFleet);
  await ready();
  if (place === 'a picked station') await pick(/^Studio/);
  await waitFor(() => expect(checkout().value).toBe(farProj));
  // The pending crew check would otherwise run at the test's next change and answer over it.
  await framed();
  return { posts, on: 'Studio' };
}
const notFound = (harness: string, on: string) => `${harness} can't launch: its executable was not found on ${on}.`;
const blockedBy = (harness: string, on: string) =>
  waitFor(() => {
    expect(screen.getByText(notFound(harness, on))).toBeTruthy();
    expect(launch().disabled).toBe(true);
  });
const unblocked = () =>
  waitFor(() => {
    expect(screen.queryByText(/its executable was not found/)).toBeNull();
    expect(launch().disabled).toBe(false);
  });
const refusesToSend = (posts: unknown[]) => {
  expect(justLaunch()?.disabled ?? true).toBe(true);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  expect(posts).toEqual([]);
};

test.each(['this Mac', "another station's fleet"] as const)("the sheet for %s says which docks have their executable, and one without it cannot launch", async (place) => {
  const { posts, on } = await sheetOn(place, [farDock('claude'), farDock('codex', { executable_found: false })]);

  await waitFor(() => expect(dockCard(/codex/i)).toMatch(/executable not found/i));
  expect(dockCard(/claude/i)).toMatch(/executable found/i);
  await unblocked();
  choose(/codex/i);
  await blockedBy('Codex', on);
  refusesToSend(posts);
  choose(/claude/i);
  await unblocked();
});

test.each(['this Mac', "another station's fleet"] as const)('the sheet for %s disables Autopilot on a dock that is not ready for it, and says why', async (place) => {
  const why = 'autopilot is not proven on claude in this fleet';
  await sheetOn(place, [farDock('claude', { autopilot_ready: false, autopilot_reason: why }), farDock('codex')]);

  await waitFor(() => expect(autopilotBox().disabled).toBe(true));
  expect(autoMergeBox().disabled).toBe(true);
  expect(dialogText()).toContain(why);
  expect(launch().disabled).toBe(false);
  choose(/codex/i);
  await waitFor(() => expect(autopilotBox().disabled).toBe(false));
  expect(dialogText()).not.toContain(why);
});

test.each([
  ['a campaign', { campaign: child }],
  ['an issues', { issues: [ISSUE] }],
])('%s sheet cannot launch on a dock without its executable', async (_name, opened) => {
  const posts = serve({ skills: () => json(withSkills('wayfinder')), station: view([farFleet('zulu', { docks: [farDock('claude', { executable_found: false }), farDock('codex')] })]) });
  render(<LaunchForm fleet={fleet} {...opened} onClose={vi.fn()} onLaunched={vi.fn()} />);
  await ready();

  await waitFor(() => expect(dockCard(/claude/i)).toMatch(/executable not found/i));
  await blockedBy('Claude', 'this Mac');
  refusesToSend(posts);
});

const unsaid = { executable_found: undefined, autopilot_ready: undefined };

test.each([
  ['this Mac', 'the fields', [farDock('codex', unsaid)]],
  ['this Mac', 'the dock', []],
  ['a picked station', 'the fields', [farDock('codex', unsaid)]],
  ["another station's fleet", 'the fields', [farDock('codex', unsaid)]],
] as const)('on the sheet for %s, a dock that the view leaves %s out for is not held back', async (place, _, rest) => {
  const { on } = await sheetOn(place, [farDock('claude', { executable_found: false }), ...rest]);
  // The dock that does say shows that the view has been read.
  await blockedBy('Claude', on);

  if (place === 'a picked station' && !rest.length) return;
  choose(/codex/i);
  await unblocked();
  expect(autopilotBox().disabled).toBe(false);
  expect(dockCard(/codex/i)).not.toMatch(/executable/i);
});

test.each(['this Mac', 'a picked station', "another station's fleet"] as const)('on the sheet for %s, Autopilot stays offered where only the risks are unaccepted, with the reason, and Launch asks to accept them', async (place) => {
  const why = 'autopilot is not allowed on claude in this fleet: nobody has accepted its risks';
  const { posts } = await sheetOn(place, [farDock('claude', { autopilot_ready: false, autopilot_reason: why, autopilot_needs_acceptance: true }), farDock('codex')], undefined, () => refused());

  await waitFor(() => expect(dialogText()).toContain(why));
  expect(autopilotBox().disabled).toBe(false);
  fireEvent.click(autopilotBox());
  await send(posts);
  expect(posts[0]).toMatchObject({ autopilot: true });
  expect(await sheet()).toBeTruthy();
});

test.each([
  ['linked', [linked]],
  ['unlinked', []],
])('a picked station, %s, whose launch view leaves out whether its fleet can launch is not turned back', async (_, links) => {
  const posts = across({ station: view([farFleet('work', { can_launch: undefined })]) }, {}, links);
  open();
  await ready();

  await onStudio();
  await send(posts);
  expect(posts[0]).toMatchObject({ station_fleet: 'work' });
});

test('readiness that has not answered holds nothing back', async () => {
  let give!: () => void;
  const held = new Promise<void>((r) => (give = r));
  serve({ station: () => held.then(view([farFleet('zulu', { docks: [farDock('claude', { executable_found: false }), farDock('codex')] })])) });
  open();
  await ready();

  await unblocked();
  expect(dockCard(/claude/i)).not.toMatch(/executable/i);
  give();
  await blockedBy('Claude', 'this Mac');
});

test('readiness is read again on each opening, and a read that fails holds nothing back', async () => {
  const lacking = view([farFleet('zulu', { docks: [farDock('claude', { executable_found: false }), farDock('codex')] })]);
  let answer: () => Response = () => json({ error: 'database is down' }, 500);
  const reads = () => vi.mocked(fetch).mock.calls.filter(([p]) => String(p).includes('/launch-orders/station')).length;
  const reopen = async () => {
    cleanup();
    serve({ station: () => answer() });
    open();
    await ready();
    await waitFor(() => expect(reads()).toBe(1));
    await framed();
  };

  await reopen();
  await unblocked();
  answer = lacking;
  await reopen();
  await blockedBy('Claude', 'this Mac');
  answer = view([farFleet('zulu')]);
  await reopen();
  await waitFor(() => expect(dockCard(/claude/i)).toMatch(/executable found/i));
  await unblocked();
});

const locked = () => json({ members: [{ ...mate('ada', 'implementer'), harness: 'codex' }], warnings: [], errors: [] });
const launchAs = async (name: string) => fireEvent.change(await screen.findByLabelText('Launch as'), { target: { value: name } });

test.each(['this Mac', 'a picked station', "another station's fleet"] as const)("on the sheet for %s, a member's harness missing its executable stops the launch that the picked dock would allow", async (place) => {
  const { posts, on } = await sheetOn(place, [farDock('claude'), farDock('codex', { executable_found: false })], locked);
  await unblocked();

  await launchAs('ada');
  await blockedBy('Codex', on);
  refusesToSend(posts);
  await launchAs('');
  await unblocked();
});

test.each(['this Mac', 'a picked station', "another station's fleet"] as const)("on the sheet for %s, a member whose harness is ready launches although the picked dock is not", async (place) => {
  const { posts, on } = await sheetOn(place, [farDock('claude', { executable_found: false }), farDock('codex')], locked);
  await blockedBy('Claude', on);

  await launchAs('ada');
  await unblocked();
  await send(posts);
  expect(posts[0]).toMatchObject({ member: 'ada' });
});

test.each(['this Mac', 'a picked station', "another station's fleet"] as const)("on the sheet for %s, Autopilot follows the readiness of the member's harness", async (place) => {
  const why = 'autopilot is not proven on codex in this fleet';
  await sheetOn(place, [farDock('claude'), farDock('codex', { autopilot_ready: false, autopilot_reason: why })], locked);
  await waitFor(() => expect(autopilotBox().disabled).toBe(false));

  await launchAs('ada');
  await waitFor(() => expect(autopilotBox().disabled).toBe(true));
  expect(dialogText()).toContain(why);
  await launchAs('');
  await waitFor(() => expect(autopilotBox().disabled).toBe(false));
});

test('on Linux an unknown home station says this computer, and the card for this station reads This computer', async () => {
  setPlatform('linux');
  fakeClock();
  home(COVE);
  const posts = across();
  open();

  await unusable("The home station isn't one this computer knows. Pick a station to launch.", posts);
  expect((await cardNames())[0]).toBe('This computer');
});

test('on Linux an unreadable stations list says to pick This computer', async () => {
  setPlatform('linux');
  fakeClock();
  home(STUDIO);
  const posts = serve({ stations: () => json({ error: 'database is down' }, 500) });
  open();

  await unusable("The stations couldn't be read, so the home station can't be checked. Pick This computer to launch here.", posts);
  expect(await cardNames()).toEqual(['This computer']);
});

test.each([
  ['fails to load', () => json({ error: 'database is down' }, 500)],
  ['comes back empty', () => json(stationsView())],
])('a stations list that %s offers this Mac alone, unpicked, when another station is home', async (_, stations) => {
  fakeClock();
  home(STUDIO);
  const posts = serve({ stations });
  open();

  await unusable("The stations couldn't be read, so the home station can't be checked. Pick This Mac to launch here.", posts);
  expect(await cardNames()).toEqual(['This Mac']);

  await pick(/^This Mac/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  expect(homeLines()).toEqual([]);
  await send(posts);
  // With no list read there may be no id to name this station's own route by.
  expect(launchPaths).toHaveLength(1);
  expect(['/ships', `/stations/${SELF}/ships`]).toContain(launchPaths[0]);

  // With the home station unset, or this Mac's own, there is nothing to check, so there is no picker.
  for (const id of ['', SELF]) {
    cleanup();
    home(id);
    serve({ stations });
    open();
    await ready();
    expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
    await waitFor(() => expect(launch().disabled).toBe(false));
  }
});

test("an empty stations list still names this Mac, so it as home launches here before the version answers", async () => {
  thisStation.value = '';
  home(SELF);
  const posts = serve({ stations: () => json(stationsView()) });
  open();

  await ready();
  expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
  await send(posts);
  expect(launchPaths).toEqual(['/ships']);
});

test("an unusable home station's name holding markup shows as text in the line", async () => {
  const name = '<img src=x onerror=alert(1)>';
  home(STUDIO);
  serve({ stations: () => json(stationsView([paired(STUDIO, name, { online: false })], [linked])) });
  open();

  await waitFor(() => expect(homeLines()).toEqual([`${name}, the home station, is offline. Pick a station to launch.`]));
  expect(screen.getByRole('dialog').querySelector('img[src="x"]')).toBeNull();
});

test("an order launched on another station reads that station's checkouts for the order and is posted there", async () => {
  const posts = across();
  const { onLaunched } = open(order, acme);
  await ready();
  await onStudio();
  expect(relayed.find((r) => r.route === 'dirs')?.body).toMatchObject({ fleet: 'work', source: 'orders', order_id: 'ord-api' });

  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
  expect(posts[0]).toMatchObject({ source: 'orders', order_id: 'ord-api', station_fleet: 'work' });
  await waitFor(() => expect(onLaunched.mock.calls).toEqual([['work-1', STUDIO]]));
});

test.each([
  ['Launch anyway', { anyway: true }],
  ['a stack layer', { stack: true }],
])('%s sent to another station stays what it was', async (_, flag) => {
  const posts = across();
  open({ ...order, ...flag }, acme);
  await ready();
  await onStudio();

  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
  expect(posts[0]).toMatchObject({ source: 'orders', order_id: 'ord-api', ...flag });
});

test('an order launch opens on the home station and goes there', async () => {
  home(STUDIO);
  const posts = across();
  open(order, acme);

  await waitFor(async () => expect(await checkedCards()).toEqual(['Studio']));
  await waitFor(() => expect(checkout().value).toBe(farProj));
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
});

test('an order launch with an offline home station waits for a pick', async () => {
  home(STUDIO);
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio', { online: false })], [linked])) });
  open(order, acme);

  await waitFor(() => expect(homeLines()).toEqual([OFFLINE_HOME]));
  expect(await checkedCards()).toEqual([]);
  expect(launch().disabled).toBe(true);
  fireEvent.submit(screen.getByRole('dialog').querySelector('form')!);
  await act(async () => {});
  expect(posts).toEqual([]);

  await pick(/^This Mac/);
  await waitFor(() => expect(checkout().value).toBe(proj));
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${SELF}/ships`]);
});

test.each([
  ["the picked station's", 'Studio: this order already has a ship (s-1)'],
  ["this station's own", 'this order already has a ship (s-1 on Studio)'],
])('%s refusal of a held order shows as sent, naming the station once', async (_, error) => {
  const posts = across({ ships: () => json({ error }, 409) });
  open(order, acme);
  await ready();
  await onStudio();

  await send(posts);
  await waitFor(() => expect(screen.getByRole('alert').textContent).toBe(error));
});

const studioFleet = { ...fleet, station: STUDIO } as Fleet;

test("a hand launch in another station's fleet goes to that station's fleet-launch, and one in a local fleet to /ships", async () => {
  serve();
  open();
  await ready();
  fireEvent.click(launch());
  await waitFor(() => expect(launchPaths).toEqual(['/ships']));
  cleanup();

  serve();
  const { onLaunched } = open(undefined, studioFleet);
  await ready();
  fireEvent.click(launch());
  await waitFor(() => expect(launchPaths).toEqual([`/stations/${STUDIO}/fleet-launch`]));
  // The new ship is that station's, so the caller must open it there.
  await waitFor(() => expect(onLaunched.mock.calls).toEqual([['work-1', STUDIO]]));
});

const twoStations = () => json(stationsView([paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil')], [linkOf([SELF, 'zulu'], [ANVIL, 'work'])]));
const onlyThere = () => within(screen.getByRole('dialog')).queryAllByText(/^Only on .+ itself$/);

test("another station's fleet has no Station picker, and a local fleet keeps it", async () => {
  serve({ stations: twoStations });
  open();
  await screen.findByRole('group', { name: 'Station' });
  cleanup();

  serve({ stations: twoStations });
  open(undefined, studioFleet);
  await ready();
  await waitFor(() => expect(launch().disabled).toBe(false));
  expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
});

const relayedToken = () => {
  const [, init] = vi.mocked(fetch).mock.calls.find(([p, i]) => String(p).endsWith(`/stations/${STUDIO}/fleet-launch`) && i?.method === 'POST')!;
  return new Headers(init!.headers).get('X-Admiral-Merge-Token');
};

function tickAutoMerge() {
  fireEvent.click(autopilotBox());
  expect(autoMergeBox().disabled).toBe(false);
  fireEvent.click(autoMergeBox());
  expect(autoMergeBox().checked).toBe(true);
}

test("Auto-merge ticked in another station's fleet launches there with auto_merge and the merge token", async () => {
  withToken();
  const posts = serve({ stations: twoStations });
  open(undefined, studioFleet);
  await ready();
  tickAutoMerge();
  expect(onlyThere()).toEqual([]);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/fleet-launch`]);
  expect(posts[0]).toMatchObject({ autopilot: true, auto_merge: true });
  expect(relayedToken()).toBe(TOKEN);
});

test.each([
  [502, 'Studio refused this merge; it may need an update'],
  [403, "merging needs the shell's merge token"],
])("an Auto-merge launch in another station's fleet answered %i shows the error and no Reload", async (status, error) => {
  const posts = serve({ stations: twoStations, remote: { [STUDIO]: studio({ ships: () => json({ error }, status) }) } });
  const { onLaunched } = open(undefined, studioFleet);
  await ready();
  tickAutoMerge();
  await send(posts);
  await waitFor(() => expect(screen.getByRole('alert').textContent).toBe(error));
  expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull();
  expect(screen.queryByText(/Admiral restarted/)).toBeNull();
  expect(onLaunched).not.toHaveBeenCalled();
});

test("a local fleet's Auto-merge can be turned on under Autopilot", async () => {
  serve();
  open();
  await ready();
  fireEvent.click(autopilotBox());
  expect(autoMergeBox().disabled).toBe(false);
  expect(onlyThere()).toEqual([]);
});

test('an Auto-merge ticked before another station is picked goes there with auto_merge and the merge token', async () => {
  withToken();
  const posts = across();
  open();
  await ready();
  fireEvent.click(autopilotBox());
  fireEvent.click(autoMergeBox());
  await onStudio();
  expect(autoMergeBox().checked).toBe(true);
  await send(posts);
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`]);
  expect(posts[0]).toMatchObject({ autopilot: true, auto_merge: true });
  const [, init] = vi.mocked(fetch).mock.calls.find(([p, i]) => String(p).endsWith(`/stations/${STUDIO}/ships`) && i?.method === 'POST')!;
  expect(new Headers(init!.headers).get('X-Admiral-Merge-Token')).toBe(TOKEN);
});

test("a launch in another station's fleet reports the ship with that station", async () => {
  const posts = serve();
  const { onLaunched } = open(undefined, studioFleet);
  await ready();
  await send(posts);
  await waitFor(() => expect(onLaunched).toHaveBeenCalledWith('work-1', STUDIO));
});

test("a hand launch in another station's fleet waits past the relay's limit before giving up", async () => {
  serve({ remote: { [STUDIO]: { hang: true } } });
  open(undefined, studioFleet);
  await ready();
  vi.useFakeTimers();
  onTestFinished(() => void vi.useRealTimers());

  fireEvent.click(launch());
  await vi.advanceTimersByTimeAsync(210_000 - 1);
  expect(screen.queryByRole('alert')).toBeNull();
  await vi.advanceTimersByTimeAsync(1);
  expect(dialogText()).toContain('210 s');
});

test.each([
  ['a local fleet', fleet, '/campaigns/camp-1/launch'],
  ["another station's fleet", studioFleet, `/stations/${STUDIO}/campaigns/camp-1/launch`],
])("a campaign child launched from %s goes to that fleet's station", async (_, of, path) => {
  serve();
  render(<LaunchForm fleet={of} campaign={{ ...child, skill: undefined }} onClose={vi.fn()} onLaunched={vi.fn()} />);
  await ready();
  fireEvent.click(launch());
  await waitFor(() => expect(launchPaths).toEqual([path]));
});

test("in another station's fleet an order launch offers no Station picker and posts to that station's fleet-launch", async () => {
  home(ANVIL);
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil')])) });
  open(order, studioFleet);
  await ready();
  await send(posts);

  expect(screen.queryByRole('group', { name: 'Station' })).toBeNull();
  expect(launchPaths).toEqual([`/stations/${STUDIO}/fleet-launch`]);
  expect(posts[0]).toMatchObject({ source: 'orders', order_id: 'ord-api' });
  expect(relayed.filter((r) => r.station !== STUDIO && r.route !== 'load')).toEqual([]);
  expect(localReads()).toBe(0);
});

test("another station as home does not redirect a hand launch in another station's fleet", async () => {
  home(ANVIL);
  const posts = serve({ stations: () => json(stationsView([paired(STUDIO, 'Studio'), paired(ANVIL, 'Anvil')], [linkOf([SELF, 'zulu'], [ANVIL, 'work'])])), remote: { [ANVIL]: studio() } });
  open(undefined, studioFleet);
  await ready();
  await send(posts);

  expect(launchPaths).toEqual([`/stations/${STUDIO}/fleet-launch`]);
  expect(relayed.filter((r) => r.station !== STUDIO && r.route !== 'load')).toEqual([]);
  expect(localReads()).toBe(0);
});

test.each([
  ['missing', 'Install Commodore', 'install'],
  ['outdated', 'Update', 'update'],
] as const)("in another station's fleet a %s Commodore is installed or updated on that station's dock", async (state, name, action) => {
  let now: SkillsAnswer = { ...farSkills, commodore: { found: false, name: 'commodore', state } };
  serve({
    remote: {
      [STUDIO]: studio({
        skills: () => json(now),
        commodore: () => {
          now = { ...farSkills, commodore: { found: true, name: 'commodore', state: 'ok' } };
          return json({ state: 'ok' });
        },
      }),
    },
  });
  open(undefined, studioFleet);
  const offer = await screen.findByRole('button', { name });
  expect(offer.getAttribute('aria-disabled')).not.toBe('true');
  fireEvent.click(offer);
  await waitFor(() => expect(relayedCommodorePosts).toEqual([{ station: STUDIO, body: { fleet: 'zulu', harness: 'claude', action } }]));
  await waitFor(() => expect(screen.queryByRole('button', { name })).toBeNull());
  expect(onlyThere()).toEqual([]);
  expect(commodorePosts).toEqual([]);
});

test("a local install in flight is not this station's dock's: the same fleet key and harness on another station starts its own install there", async () => {
  let finish!: () => void;
  const held = new Promise<void>((r) => (finish = r));
  serve({
    skills: () => json(missing),
    commodore: () => held.then(() => json(failedInstall, 502)),
    remote: { [STUDIO]: studio({ skills: () => json({ ...farSkills, commodore: { found: false, name: 'commodore', state: 'missing' } }) }) },
  });
  const { view } = open();
  fireEvent.click(await screen.findByRole('button', { name: 'Install Commodore' }));
  await screen.findByRole('button', { name: /Installing/ });
  expect(commodorePosts).toHaveLength(1);

  view.rerender(<LaunchForm fleet={studioFleet} onClose={vi.fn()} onLaunched={vi.fn()} />);
  const remote = await screen.findByRole('button', { name: 'Install Commodore' });
  expect(remote.getAttribute('aria-busy')).not.toBe('true');
  expect(screen.queryByRole('button', { name: /Installing/ })).toBeNull();
  expect(dialogText()).not.toContain('claude plugin install failed');
  fireEvent.click(remote);
  await waitFor(() => expect(relayedCommodorePosts).toEqual([{ station: STUDIO, body: { fleet: 'zulu', harness: 'claude', action: 'install' } }]));

  finish();
});

test("another station that drops after its skills were read is not asked to install", async () => {
  serve({ remote: { [STUDIO]: studio({ skills: () => json({ ...farSkills, commodore: { found: false, name: 'commodore', state: 'missing' } }) }) } });
  onTestFinished(() => {
    offline.value = {};
  });
  open(undefined, studioFleet);
  await screen.findByRole('button', { name: 'Install Commodore' });
  offline.value = { [STUDIO]: { reason: 'no answer for 2 minutes' } };
  await waitFor(() => expect(screen.getByRole('button', { name: 'Install Commodore' }).getAttribute('aria-disabled')).toBe('true'));
  fireEvent.click(screen.getByRole('button', { name: 'Install Commodore' }));
  expect(screen.getByRole('tooltip').textContent).toMatch(/ is offline$/);
  expect(relayedCommodorePosts).toEqual([]);
});

test("in another station's fleet an unknown Commodore version keeps its note", async () => {
  serve({ remote: { [STUDIO]: studio({ skills: () => json({ ...farSkills, commodore: { found: true, name: 'commodore', state: 'unknown-version', loose: true } }) }) } });
  open(undefined, studioFleet);
  expect(await screen.findByText('Commodore version unknown (installed as loose skills)')).toBeTruthy();
  expect(dialogText()).not.toMatch(/remove the loose/i);
});

test("an older station that names no resources never shows this station's in its fleet", async () => {
  resources.value = [{ name: 'this-mac-only', capacity: 1, in_use: 0 }];
  serve({ remote: { [STUDIO]: studio({ station: () => json({ fleets: [] }) }) } });
  open(undefined, studioFleet);
  await ready();
  await waitFor(() => expect(relayed.some((r) => r.route === 'station')).toBe(true));
  await act(() => new Promise((r) => setTimeout(r)));
  expect(screen.queryByText(/this-mac-only/)).toBeNull();
});

// A refusal as the server sends it when another station holds the issue; the error names no one, so the holder comes from the fields.
const heldElsewhere = (over: object = {}) => json({ error: 'this issue already has a ship', cause: 'issue_held', held_by: 'dory', held_station: 'Cove', held_station_id: COVE, ...over }, 409);
const answering = (...replies: (() => Response)[]) => {
  let n = 0;
  return () => (replies[n++] ?? (() => json({ ship: { session: 'zulu-1' } }, 201)))();
};
const anywayButton = () => screen.queryByRole('button', { name: 'Launch anyway' });
// A button ignores a tap while a launch is still spinning.
const settled = () =>
  waitFor(() => {
    expect(screen.getByRole('dialog').querySelector('[aria-busy="true"]')).toBeNull();
    expect(launch().disabled).toBe(false);
  });
const tapAnyway = async () => {
  await settled();
  const button = await screen.findByRole<HTMLButtonElement>('button', { name: 'Launch anyway' });
  await waitFor(() => expect(button.isConnected && !button.disabled).toBe(true));
  fireEvent.click(button);
};

test.each([
  ['an order', { order }, ['/ships', '/ships', '/ships'], ['zulu-1']],
  ['an issues launch', { issues: [ISSUE] }, ['/ships', '/ships', '/ships'], ['zulu-1']],
  ['a campaign child', { campaign: child }, ['/campaigns/camp-1/launch', '/campaigns/camp-1/launch', '/campaigns/camp-1/launch'], ['zulu-1']],
])('%s another station holds shows the ship and station, and only Launch anyway sends it past the claim', async (_, props, paths, launched) => {
  const held = () => heldElsewhere({ held_station: 'Cove <b>Mac</b>' });
  const posts = serve({ skills: () => json(withSkills('wayfinder')), ships: answering(held, held) });
  const onClose = vi.fn();
  const onLaunched = vi.fn();
  render(<LaunchForm fleet={fleet} {...props} onClose={onClose} onLaunched={onLaunched} />);
  await ready();
  await settled();

  fireEvent.click(launch());
  await screen.findByRole('button', { name: 'Launch anyway' });
  expect(dialogText()).toContain('dory');
  expect(dialogText()).toContain('Cove <b>Mac</b>');
  expect(onLaunched).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();

  await settled();
  fireEvent.click(launch());
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1]).toEqual(posts[0]);
  expect(posts[1]).not.toHaveProperty('anyway');

  await tapAnyway();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts).toHaveLength(3);
  expect(posts[2]).toEqual({ ...posts[0], anyway: true });
  expect(launchPaths).toEqual(paths);
  expect(onLaunched.mock.calls).toEqual([launched]);
});

const heldPR = () => heldElsewhere({ error: 'this PR already has a ship (dory on Cove)' });

test.each([
  ['here', fleet, '/ships'],
  ["in another station's fleet", studioFleet, `/stations/${STUDIO}/fleet-launch`],
])('a hand launch %s refused for a pull request says PR, and Launch anyway passes it', async (_, of, path) => {
  const ships = answering(heldPR);
  const posts = serve({ ships, remote: { [STUDIO]: studio({ ships }) } });
  open(undefined, of);
  await ready();
  await settled();

  fireEvent.click(launch());
  await screen.findByRole('button', { name: 'Launch anyway' });
  expect(dialogText()).toContain('dory on Cove already has this PR.');
  await tapAnyway();
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1]).toMatchObject({ anyway: true });
  expect(launchPaths).toEqual([path, path]);
});

test.each([
  ['a PR order', { ...order, pr: true }, heldPR, 'dory on Cove already has this PR.'],
  ['an order that is not a PR', order, () => heldElsewhere(), 'dory on Cove already has this issue.'],
])('%s refused for another station\'s claim says what the claim is on, and offers Launch anyway', async (_, given, refusal, text) => {
  serve({ ships: answering(refusal) });
  open(given);
  await ready();
  await settled();

  fireEvent.click(launch());
  await screen.findByRole('button', { name: 'Launch anyway' });
  expect(dialogText()).toContain(text);
});

test('an order launched on another station that a third station holds offers Launch anyway, which goes to the chosen station again', async () => {
  const posts = across({ ships: answering(() => heldElsewhere({ error: 'Studio: this issue already has a ship' })) });
  const { onClose, onLaunched } = open(order, acme);
  await ready();
  await onStudio();

  await send(posts);
  await screen.findByRole('button', { name: 'Launch anyway' });
  expect(dialogText()).toContain('dory');
  expect(dialogText()).toContain('Cove');
  expect(onLaunched).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();

  await tapAnyway();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts).toHaveLength(2);
  expect(posts[1]).toEqual({ ...posts[0], anyway: true });
  expect(launchPaths).toEqual([`/stations/${STUDIO}/ships`, `/stations/${STUDIO}/ships`]);
  expect(onLaunched.mock.calls).toEqual([['zulu-1', STUDIO]]);
});

test('Launch anyway after a refused Just launch sends Just launch again, not the picked skill', async () => {
  const posts = serve({ skills: () => json(commodore), ships: answering(() => heldElsewhere()) });
  const { onClose } = open(order);
  await ready();
  await settled();

  fireEvent.click(justLaunch()!);
  await screen.findByRole('button', { name: 'Launch anyway' });
  await tapAnyway();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts[1]).toEqual({ ...posts[0], anyway: true });
  expect(posts[1]).toMatchObject({ skill: { kind: 'none' } });
});

test("this station's own claim and any other refusal show their text with no Launch anyway, even after another station's claim offered it", async () => {
  const own = 'this issue already has a ship (Saltpaw)';
  const other = 'resource db is held by ship zulu-1';
  serve({ ships: answering(() => json({ error: own, cause: 'issue_held', held_by: 'zulu-9' }, 409), () => heldElsewhere(), () => json({ error: other }, 409)) });
  const { onLaunched } = open(order);
  await ready();
  await settled();

  fireEvent.click(launch());
  expect((await screen.findByRole('alert')).textContent).toBe(own);
  expect(anywayButton()).toBeNull();

  await settled();
  fireEvent.click(launch());
  await screen.findByRole('button', { name: 'Launch anyway' });

  await settled();
  fireEvent.click(launch());
  await screen.findByText(other);
  expect(anywayButton()).toBeNull();
  expect(dialogText()).not.toContain('Cove');
  expect(onLaunched).not.toHaveBeenCalled();
});

test("choosing another station drops the refused launch's holder and its Launch anyway", async () => {
  across({}, { ships: () => heldElsewhere() });
  open(order, acme);
  await ready();
  await settled();

  fireEvent.click(launch());
  await screen.findByRole('button', { name: 'Launch anyway' });
  await pick(/^Studio/);
  await waitFor(() => expect(checkout().value).toBe(farProj));
  expect(anywayButton()).toBeNull();
  expect(dialogText()).not.toContain('dory');
});

test('a campaign slice another station holds shows the refusal text and offers no Launch anyway', async () => {
  const error = 'that issue already has a ship (dory on Cove)';
  const posts = serve({ ships: () => json({ error }, 409) });
  const onLaunched = vi.fn();
  render(<LaunchForm fleet={fleet} campaign={{ ...child, issues: [child.url, ISSUE] }} onClose={vi.fn()} onLaunched={onLaunched} />);
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await settled();

  fireEvent.click(launch());
  expect((await screen.findByRole('alert')).textContent).toBe(error);
  expect(anywayButton()).toBeNull();
  expect(posts).toHaveLength(1);
  expect(onLaunched).not.toHaveBeenCalled();
});

// The risk acceptance gate on a hand launch.
const copilotFleet = { ...fleetOf([listedDock('copilot', ['gpt-5.4', 'gpt-5.4-mini'])]), name: 'Zulu' } as Fleet;
const refusedThenLaunched = () => {
  let n = 0;
  return () => (++n === 1 ? refused() : json({ ship: { session: 'zulu-1' } }, 201));
};
const sheet = () => screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });

test('a Copilot launch answered risk_unaccepted opens the Accept sheet over the form; Accept posts the ids with the merge token and launches again, closing the dialog', async () => {
  const off = putMergeToken();
  onTestFinished(off);
  const posts = serve({ ships: refusedThenLaunched() });
  const { onClose, onLaunched } = open(undefined, copilotFleet);
  await ready('copilot');
  fireEvent.click(launch());

  const dialog = await sheet();
  expect(within(dialog).getAllByRole('listitem')).toHaveLength(5);
  expect(screen.queryByText(/Nobody has accepted/)).toBeNull();
  expect(onClose).not.toHaveBeenCalled();
  expect(posts).toHaveLength(1);

  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept and launch' }));
  await waitFor(() => expect(onLaunched).toHaveBeenCalledWith('zulu-1'));
  expect(accepted).toEqual([{ path: '/fleets/zulu/risk-acceptance/copilot/darwin', token: 'fake-merge-token', body: { ids: ALL_IDS } }]);
  expect(posts).toHaveLength(2);
  expect(posts[1]).toEqual(posts[0]);
  expect(onClose).toHaveBeenCalled();
  expect(screen.queryByRole('dialog', { name: /Accept/ })).toBeNull();
});

test('a launch refused again after Accept shows that error and does not post a third time', async () => {
  const off = putMergeToken();
  onTestFinished(off);
  let n = 0;
  const posts = serve({ ships: () => (++n === 1 ? refused() : json({ error: 'Autopilot ships cannot launch Copilot yet.' }, 400)) });
  const { onClose, onLaunched } = open(undefined, copilotFleet);
  await ready('copilot');
  fireEvent.click(launch());
  fireEvent.click(within(await sheet()).getByRole('button', { name: 'Accept and launch' }));

  await waitFor(() => expect(screen.getByText('Autopilot ships cannot launch Copilot yet.')).toBeTruthy());
  expect(posts).toHaveLength(2);
  expect(accepted).toHaveLength(1);
  expect(onLaunched).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.queryByRole('dialog', { name: /Accept/ })).toBeNull();
});

test('an accept the server refuses with 403 shows the error in the sheet and posts no launch', async () => {
  const off = putMergeToken();
  onTestFinished(off);
  const posts = serve({ ships: () => refused(), accept: () => json({ error: "accepted and withdrawn only in this Admiral's own page" }, 403) });
  const { onLaunched } = open(undefined, copilotFleet);
  await ready('copilot');
  fireEvent.click(launch());
  fireEvent.click(within(await sheet()).getByRole('button', { name: 'Accept and launch' }));

  await waitFor(() => expect(within(screen.getByRole('dialog', { name: /Accept/ })).getByRole('alert').textContent).toBe("accepted and withdrawn only in this Admiral's own page"));
  expect(posts).toHaveLength(1);
  expect(onLaunched).not.toHaveBeenCalled();
});

test('Cancel on the sheet leaves the form as it was: the text kept, no error line, nothing recorded or relaunched', async () => {
  const posts = serve({ ships: () => refused() });
  const { onClose } = open(undefined, copilotFleet);
  await ready('copilot');
  fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'Map the parser' } });
  fireEvent.click(launch());
  fireEvent.click(within(await sheet()).getByRole('button', { name: 'Cancel' }));

  expect(screen.queryByRole('dialog', { name: /Accept/ })).toBeNull();
  expect((screen.getByLabelText('Text') as HTMLTextAreaElement).value).toBe('Map the parser');
  expect(screen.queryByText(/Nobody has accepted/)).toBeNull();
  expect(launch().disabled).toBe(false);
  expect(accepted).toEqual([]);
  expect(posts).toHaveLength(1);
  expect(onClose).not.toHaveBeenCalled();
});

test('a campaign child launch gets the same sheet and launches again after Accept', async () => {
  const off = putMergeToken();
  onTestFinished(off);
  const posts = serve({ ships: refusedThenLaunched() });
  render(<LaunchForm fleet={copilotFleet} campaign={child} onClose={vi.fn()} onLaunched={vi.fn()} />);
  await ready('copilot');
  fireEvent.click(launch());
  fireEvent.click(within(await sheet()).getByRole('button', { name: 'Accept and launch' }));
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(launchPaths).toEqual(['/campaigns/camp-1/launch', '/campaigns/camp-1/launch']);
});

test("a refused launch in another station's fleet accepts on that station, by its id", async () => {
  onTestFinished(putMergeToken());
  across({ ships: refusedThenLaunched() });
  const { onLaunched } = open(undefined, { ...copilotFleet, station: STUDIO } as Fleet);
  await ready('copilot');
  fireEvent.click(launch());
  fireEvent.click(within(await sheet()).getByRole('button', { name: 'Accept and launch' }));
  await waitFor(() => expect(onLaunched).toHaveBeenCalled());
  expect(accepted.map((a) => a.path)).toEqual([`/stations/${STUDIO}/fleets/zulu/risk-acceptance/copilot/darwin`]);
});

test('a refusal for another platform than this station\'s lists the risks with no Accept button', async () => {
  serve({ ships: () => refused({ platform: 'windows' }), risks: () => json({ platform: 'darwin', entries: [riskEntry({ platform: 'windows' })] }) });
  open(undefined, copilotFleet);
  await ready('copilot');
  fireEvent.click(launch());

  expect(await screen.findByRole('dialog', { name: "Accept Copilot's risks on Windows?" })).toBeTruthy();
  expect(screen.queryByRole('button', { name: /accept/i })).toBeNull();
  expect(screen.getByText(/Admiral page/)).toBeTruthy();
  expect(accepted).toEqual([]);
});

test('Claude launches never open the sheet or read the risk lists', async () => {
  const posts = serve();
  const { onLaunched } = open();
  await ready();
  fireEvent.click(launch());
  await waitFor(() => expect(onLaunched).toHaveBeenCalledWith('zulu-1'));
  expect(posts).toHaveLength(1);
  expect(riskReads).toBe(0);
  expect(screen.queryByRole('dialog', { name: /Accept/ })).toBeNull();
});

const NO_WINDOWS = "This Commodore doesn't run on Windows yet";
const cannotRun = withState('claude', { found: true, name: 'commodore', state: 'outdated', installed: '3.9.0', minimum: '3.10.0', reason: NO_WINDOWS });

test("a Commodore this station can't run is disabled with the reason: the dialog starts on no skill, and Update is still offered", async () => {
  serve({ skills: () => json(cannotRun), uses: [used('tdd', 5)] });
  open();
  await ready();

  await waitFor(() => expect(box().value).toBe('Just launch'));
  expect(updateButton()).toBeTruthy();
  expect(updateButton()!.getAttribute('aria-disabled')).not.toBe('true');
  fireEvent.click(box());
  expect(option(/^Commodore/).getAttribute('aria-disabled')).toBe('true');
  expect(option(/^Commodore/).textContent).toContain(NO_WINDOWS);
});

test("a campaign child that resolves to Commodore keeps the pick, says why it can't run and doesn't launch", async () => {
  serve({ skills: () => json(cannotRun) });
  render(<LaunchForm fleet={fleet} campaign={{ ...child, skill: { kind: 'commodore', name: 'commodore', args: '' } }} onClose={vi.fn()} onLaunched={vi.fn()} />);
  await ready();

  await waitFor(() => expect(dialogText()).toContain(NO_WINDOWS));
  expect(box().value).toBe('Commodore');
  expect(launch().disabled).toBe(true);
});

test("a campaign stack launch of a Commodore child says why it can't run and doesn't launch", async () => {
  serve({ skills: () => json(cannotRun) });
  const stack = (skill: string, kind: 'commodore' | 'skill') => render(<LaunchForm fleet={fleet} campaign={{ ...child, issues: [child.url, ISSUE], skill: { kind, name: skill, args: '' } }} onClose={vi.fn()} onLaunched={vi.fn()} />);
  const first = stack('commodore', 'commodore');
  await waitFor(() => expect(checkout().value).not.toBe(''));
  await waitFor(() => expect(dialogText()).toContain(NO_WINDOWS));
  expect(launch().disabled).toBe(true);
  first.unmount();

  vi.mocked(fetch).mockClear();
  stack('tdd', 'skill');
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([p]) => String(p).includes('/skills'))).toBe(true));
  await settled();
  expect(launch().disabled).toBe(false);
  expect(dialogText()).not.toContain(NO_WINDOWS);
});

test("typing Commodore's own skill name where it can't run says why and doesn't launch", async () => {
  serve({ skills: () => json({ ...cannotRun, skills: [...cannotRun.skills, { name: 'jasonbuffin:commodore', description: '' }] }) });
  open();
  await ready();
  await waitFor(() => expect(updateButton()).toBeTruthy());

  type('jasonbuffin:commodore');
  await waitFor(() => expect(dialogText()).toContain(NO_WINDOWS));
  expect(launch().disabled).toBe(true);
});

test.each([
  ['a plain refusal', () => json({ error: 'the dock has no checkout' }, 400), 'the dock has no checkout'],
  ['a held claim', () => heldElsewhere(), 'dory on Cove already has this issue.'],
])('%s shows beside the buttons, outside the part of the form that scrolls', async (_, refusal, text) => {
  serve({ ships: answering(refusal) });
  open(order);
  await ready();
  await settled();
  expect(screen.queryByRole('alert')).toBeNull();

  fireEvent.click(launch());
  const alert = await screen.findByRole('alert');
  expect(alert.textContent).toBe(text);
  expect(alert.closest('.launch-body')).toBeNull();
  expect(alert.nextElementSibling?.contains(launch())).toBe(true);
});
