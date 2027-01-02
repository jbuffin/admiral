// Importing a fleet mission from a source repo, and the source list, with the server stubbed.
import { signal } from '@preact/signals';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { MissionsPage } from './MissionsPage';
import { fleets } from './fleets';
import { go, loc, missionOf, missionPath } from './router';

const start = { value: loc.value, url: location.href };

afterEach(() => {
  vi.unstubAllGlobals();
  fleets.value = [];
  loc.value = start.value;
  history.replaceState({}, '', start.url);
});

const mission = (name: string, over: Record<string, unknown> = {}) => ({
  name,
  'pick-me-when': `Pick ${name}.`,
  'source-of-truth': 'The issue.',
  'task-force': ['implementer', 'reviewer'],
  builder: 'implementer',
  checker: 'reviewer',
  'stop-rule': 'CI is green.',
  delivery: 'A pull request.',
  procedure: 'Read the task.',
  revision: `rev-${name}`,
  ...over,
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

interface Call {
  method: string;
  path: string;
  body?: Record<string, unknown>;
}

const LIST = '/api/v1/fleets/zulu/missions';
const CREW_SOURCES = '/api/v1/fleets/zulu/crew/sources';
const commit = '0123456789abcdef0123456789abcdef01234567';
const raw = '---\nname: sweep\npick-me-when: Pick **sweep** <b>now</b>.\n---\n\nRead the <b>task</b> **twice**.\n';

const pv = {
  bytes: raw,
  card: { ...mission('sweep', { 'pick-me-when': 'Pick **sweep** <b>now</b>.', delivery: 'A draft pull request.', procedure: 'Read the task **twice**.' }), revision: undefined },
  warnings: ['unknown field cadence, ignored'],
  owner: 'hubot',
  repo: 'plans',
  path: 'missions/sweep.md',
  commit,
  tag: 'v1',
  blob: 'b'.repeat(40),
  sha256: 'abc',
  clash: null,
  scan: { state: 'clean', findings: [] },
};

interface World {
  missions?: unknown[];
  sources?: string[];
  reply?: (c: Call, world: World) => Response | Promise<Response> | undefined;
}

// The fleet on screen, which a test switches.
const shown = signal<Fleet | null>(null);

function page(world: World = {}) {
  const calls: Call[] = [];
  world.missions ??= [mission('audit')];
  const crew_sharing = { enabled: true, share_repo: 'octocat/admiral-crew', sources: world.sources ?? [] };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const path = url.split('?')[0]!;
      const c: Call = { method, path: path.replace(LIST, ''), body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined };
      calls.push(c);
      const own = world.reply?.(c, world);
      if (own) return own;
      if (method === 'GET' && path === LIST) return json({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: world.missions, built_in: [], broken: [], warnings: [] });
      if (method === 'GET' && path === `${LIST}/dropped`) return json({ dropped: [] });
      if (method === 'GET' && path === `${LIST}/sharing`) return json({ crew_sharing: { ...crew_sharing, sources: world.sources ?? [] }, connected: true, login: 'octocat', login_error: '', published: [], published_error: '' });
      return json({}, method === 'GET' ? 404 : 200);
    }),
  );
  const fleet = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: ['opus'], models_source: 'listed' }], crew_sharing } as unknown as Fleet;
  go(missionPath('audit'), '');
  shown.value = fleet;
  const Routed = () => <MissionsPage fleet={shown.value!} name={missionOf(loc.value.path)} title phone={false} />;
  render(<Routed />);
  return calls;
}

const click = async (name: string | RegExp) => fireEvent.click(await screen.findByRole('button', { name }), { detail: 1 });
const sent = (calls: Call[], method: string, path: string) => calls.filter((c) => c.method === method && c.path === path);

async function openImport() {
  await click('Add mission');
  await click('Import');
  return screen.findByRole('region', { name: 'Import' });
}

async function previewOf(ref = 'hubot/plans/missions/sweep') {
  const panel = await openImport();
  fireEvent.input(await within(panel).findByLabelText(/ref or url/i), { target: { value: ref } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Preview' }), { detail: 1 });
  return panel;
}

const previews = (c: Call, over: Record<string, unknown> = {}) => (c.path === '/imports/preview' ? json({ ...pv, ...over }) : undefined);
const importButton = (panel: HTMLElement) => within(panel).findByRole('button', { name: 'Import' });

test('the preview shows who shared it, the mission card, the warnings and the whole file before Import', async () => {
  const calls = page({ reply: (c) => previews(c, { scan: { state: 'hit', findings: [{ line: 3, rule: 'generic-api-key' }] } }) });
  const panel = await previewOf();

  const card = await within(panel).findByRole('group', { name: 'Mission card' });
  expect(sent(calls, 'POST', '/imports/preview')[0]!.body).toEqual({ ref: 'hubot/plans/missions/sweep' });
  expect(within(panel).getByText(/shared by hubot\/plans/i)).toBeTruthy();
  expect(panel.textContent).toContain('0123456');
  expect(panel.textContent).not.toContain(commit);
  expect(panel.textContent).toContain('v1');
  for (const value of ['Pick **sweep** <b>now</b>.', 'The issue.', 'implementer', 'reviewer', 'CI is green.', 'A draft pull request.']) expect(card.textContent).toContain(value);
  expect(card.querySelector('b')).toBeNull();
  expect([...card.querySelectorAll('strong')].map((s) => s.textContent)).toEqual(['twice']);
  expect(within(panel).getByText('unknown field cadence, ignored')).toBeTruthy();
  expect(within(panel).getByText(/Possible secret on line 3/)).toBeTruthy();
  const file = within(panel).getByLabelText('File to import');
  expect(file.textContent).toBe(raw);
  expect(file.querySelector('b')).toBeNull();
  expect(await importButton(panel)).toBeTruthy();
  expect(sent(calls, 'POST', '/imports')).toEqual([]);
});

test('Import sends the preview back, reloads the list and opens the mission with who shared it', async () => {
  const blob = `https://github.com/hubot/plans/blob/${commit}/missions/sweep.md`;
  const calls = page({
    reply: (c, world) => {
      if (c.path === '/imports') {
        world.missions = [mission('audit'), mission('sweep', { shared: { owner: 'hubot', repo: 'plans', commit, tag: 'v1', detached: false }, shared_url: blob })];
        return json({ name: 'sweep' });
      }
      return previews(c);
    },
  });
  const panel = await previewOf();
  fireEvent.click(await importButton(panel), { detail: 1 });

  const link = await screen.findByRole('link', { name: /shared by hubot$/i });
  expect(link.getAttribute('href')).toBe(blob);
  expect(missionOf(loc.value.path)).toBe('sweep');
  expect(sent(calls, 'POST', '/imports')[0]!.body).toMatchObject({ repo: 'hubot/plans', path: 'missions/sweep.md', commit, sha256: 'abc' });
});

test('a taken name offers the suggestion and Import sends the chosen name', async () => {
  const calls = page({ reply: (c) => previews(c, { clash: { name: 'sweep', suggested: 'sweep-hubot' } }) });
  const panel = await previewOf();

  const box = (await within(panel).findByLabelText('Name in this fleet')) as HTMLInputElement;
  expect(box.value).toBe('sweep-hubot');
  fireEvent.input(box, { target: { value: 'tidy' } });
  fireEvent.click(await importButton(panel), { detail: 1 });

  await waitFor(() => expect(sent(calls, 'POST', '/imports')[0]?.body).toMatchObject({ name: 'tidy' }));
});

test('a refused preview says why, takes focus and offers no Import', async () => {
  const error = '"hubot/crew/scout" is a crew member. Import it from the Crew page.';
  page({ reply: (c) => (c.path === '/imports/preview' ? json({ error }, 400) : undefined) });
  const panel = await previewOf('hubot/crew/scout');

  const alert = await within(panel).findByRole('alert');
  expect(alert.textContent).toContain(error);
  await waitFor(() => expect(document.activeElement).toBe(alert));
  expect(within(panel).queryByRole('button', { name: 'Import' })).toBeNull();
});

test('a refused import says why and takes focus', async () => {
  const error = 'The file changed since the preview. Preview it again.';
  page({ reply: (c) => (c.path === '/imports' ? json({ error, kind: 'changed' }, 409) : previews(c)) });
  const panel = await previewOf();
  fireEvent.click(await importButton(panel), { detail: 1 });

  const alert = await within(panel).findByRole('alert');
  expect(alert.textContent).toContain(error);
  await waitFor(() => expect(document.activeElement).toBe(alert));
});

test('an import whose sidecar could not be saved says so, reloads the list and stops offering Import', async () => {
  const error = "Imported sweep, but Admiral couldn't save who shared it: the disk is full. It is a plain fleet mission now.";
  let release: (() => void) | undefined;
  let imported = false;
  const calls = page({
    reply: (c, world) => {
      if (c.path === '/imports') {
        imported = true;
        world.missions = [mission('audit'), mission('sweep')];
        return json({ error, kind: 'sidecar' }, 500);
      }
      if (imported && c.path === '') {
        return new Promise<Response>((done) => {
          release = () => done(json({ harness: 'claude', missions: world.missions, built_in: [], broken: [], warnings: [] }));
        });
      }
      return previews(c);
    },
  });
  const panel = await previewOf();
  const button = await importButton(panel);
  const lists = sent(calls, 'GET', '').length;
  fireEvent.click(button, { detail: 1 });

  await waitFor(() => expect(sent(calls, 'GET', '').length).toBeGreaterThan(lists));
  await waitFor(() => expect(within(panel).queryByRole('button', { name: 'Import' })).toBeNull());
  expect(within(panel).getByRole('alert').textContent).toContain(error);
  release!();
  await screen.findByRole('link', { name: /sweep/ });
});

test('an import that could not be written keeps Import to try again', async () => {
  const error = 'write sweep.md: the disk is full';
  page({ reply: (c) => (c.path === '/imports' ? json({ error }, 500) : previews(c)) });
  const panel = await previewOf();
  fireEvent.click(await importButton(panel), { detail: 1 });

  expect(await within(panel).findByText(error)).toBeTruthy();
  expect(await importButton(panel)).toBeTruthy();
});

test('the box asks for a ref the Missions page accepts', async () => {
  page();
  const panel = await openImport();

  const box = (await within(panel).findByLabelText(/ref or url/i)) as HTMLInputElement;
  expect(box.placeholder).toBe('owner/repo/missions/name or a github.com URL');
});

const rows = [{ name: 'sweep', path: 'missions/sweep.md', blob: 'c'.repeat(40), imported: null, update: null, published: false }];

test('Browse lists a source and a row previews it as a mission without importing', async () => {
  const calls = page({ sources: ['hubot/plans'], reply: (c) => (c.path === '/sources/hubot/plans' ? json({ missions: rows }) : previews(c)) });
  const panel = await openImport();
  fireEvent.click((await within(panel).findAllByRole('button', { name: 'Browse' }))[1]!, { detail: 1 });
  const list = await within(panel).findByRole('list', { name: 'hubot/plans' });
  fireEvent.click(within(list).getByRole('button', { name: 'Import' }), { detail: 1 });

  await within(panel).findByRole('group', { name: 'Mission card' });
  expect(sent(calls, 'POST', '/imports/preview')[0]!.body).toEqual({ ref: 'hubot/plans/missions/sweep' });
  expect(sent(calls, 'POST', '/imports')).toEqual([]);
});

test('browsing a source with no missions says so', async () => {
  page({ sources: ['hubot/plans'], reply: (c) => (c.path === '/sources/hubot/plans' ? json({ missions: [] }) : undefined) });
  const panel = await openImport();
  fireEvent.click((await within(panel).findAllByRole('button', { name: 'Browse' }))[1]!, { detail: 1 });

  expect(await within(panel).findByText('hubot/plans has no missions.')).toBeTruthy();
});

test('adding and removing a source save the one list both pages share', async () => {
  const calls = page({ sources: ['hubot/plans'], reply: (c, world) => {
    if (c.path !== CREW_SOURCES) return undefined;
    world.sources = c.body!.sources as string[];
    return json({ sources: world.sources });
  } });
  const panel = await openImport();
  fireEvent.input(await within(panel).findByLabelText('Source repo'), { target: { value: 'acme/more' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Add source' }), { detail: 1 });
  await waitFor(() => expect(sent(calls, 'PUT', CREW_SOURCES)[0]?.body).toEqual({ sources: ['hubot/plans', 'acme/more'] }));

  await waitFor(() => expect(within(panel).getAllByRole('button', { name: 'Remove' })).toHaveLength(2));
  fireEvent.click(within(panel).getAllByRole('button', { name: 'Remove' })[0]!, { detail: 1 });
  await waitFor(() => expect(sent(calls, 'PUT', CREW_SOURCES)[1]?.body).toEqual({ sources: ['acme/more'] }));
});

test('a taken name with no suggestion keeps Import off until a name is typed', async () => {
  page({ reply: (c) => previews(c, { clash: { name: 'sweep', suggested: null } }) });
  const panel = await previewOf();

  const button = (await importButton(panel)) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  fireEvent.input(within(panel).getByLabelText('Name in this fleet'), { target: { value: 'tidy' } });
  await waitFor(() => expect(button.disabled).toBe(false));
});

test('a repo URL offers to add the repo as a source and lists its missions', async () => {
  const calls = page({
    reply: (c, world) => {
      if (c.path === CREW_SOURCES) {
        world.sources = c.body!.sources as string[];
        return json({ sources: world.sources });
      }
      if (c.path === '/sources/hubot/plans') return json({ missions: rows });
      return c.path === '/imports/preview' ? json({ source: 'hubot/plans' }) : undefined;
    },
  });
  const panel = await previewOf('https://github.com/hubot/plans');
  fireEvent.click(await within(panel).findByRole('button', { name: 'Add as a source' }), { detail: 1 });

  await within(panel).findByRole('list', { name: 'hubot/plans' });
  expect(sent(calls, 'PUT', CREW_SOURCES)[0]?.body).toEqual({ sources: ['hubot/plans'] });
});

test.each([
  [{ state: 'clean', findings: [] }, 'Secret scan: nothing found'],
  [{ state: 'failed', findings: [], error: 'gitleaks timed out' }, 'Secret scan did not run: gitleaks timed out.'],
])('the preview says how the secret scan went: %j', async (scan, note) => {
  page({ reply: (c) => previews(c, { scan }) });
  const panel = await previewOf();

  expect(await within(panel).findByText(note, { exact: false })).toBeTruthy();
});

// An import whose answer the test holds back.
function heldImport(first?: (c: Call) => Response | undefined, sweep = mission('sweep')) {
  let answer = () => {};
  const calls = page({
    reply: (c, world) => {
      const own = first?.(c);
      if (own) return own;
      if (c.path === '/api/v1/fleets/yankee/missions') return json({ harness: 'claude', missions: [mission('patrol')], built_in: [], broken: [], warnings: [] });
      if (c.path !== '/imports') return previews(c);
      return new Promise<Response>((done) => {
        answer = () => {
          world.missions = [mission('audit'), sweep];
          done(json({ name: 'sweep' }));
        };
      });
    },
  });
  return { calls, answer: () => answer() };
}

async function sendImport(held = heldImport()) {
  const panel = await previewOf();
  fireEvent.click(await importButton(panel), { detail: 1 });
  await waitFor(() => expect(sent(held.calls, 'POST', '/imports')).toHaveLength(1));
  return held;
}

const route = () => loc.value.path + loc.value.search;

test('an import answered after a fleet switch leaves the other fleet on screen', async () => {
  const { calls, answer } = await sendImport();
  shown.value = { ...shown.value!, key: 'yankee', name: 'Yankee' };
  await screen.findByRole('link', { name: /patrol/ });
  const before = route();
  const asked = sent(calls, 'GET', '').length;
  const askedThere = sent(calls, 'GET', '/api/v1/fleets/yankee/missions').length;

  answer();

  await waitFor(() => expect(sent(calls, 'GET', '/api/v1/fleets/yankee/missions').length).toBeGreaterThan(askedThere));
  expect(sent(calls, 'GET', '')).toHaveLength(asked);
  expect(screen.queryByRole('link', { name: /sweep/ })).toBeNull();
  expect(screen.getByRole('link', { name: /patrol/ })).toBeTruthy();
  expect(route()).toBe(before);
});

test('an import answered after another mission was opened leaves its editor alone', async () => {
  const { answer } = await sendImport();
  go(missionPath('audit'), '');
  await click('Edit');
  const box = (await screen.findByLabelText(/pick me when/i)) as HTMLTextAreaElement;
  fireEvent.input(box, { target: { value: 'half typed' } });

  answer();

  await screen.findByRole('link', { name: /sweep/ });
  expect(route()).toBe(missionPath('audit'));
  expect(box.isConnected).toBe(true);
  expect(box.value).toBe('half typed');
});

test('an import answered after the panel was closed lists the mission and stays put', async () => {
  const { answer } = await sendImport();
  await click('Close');
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Import' })).toBeNull());
  const before = route();

  answer();

  await screen.findByRole('link', { name: /sweep/ });
  expect(route()).toBe(before);
});

// A state the page check found for another file that stood at this name.
const followed = mission('sweep', { shared: { owner: 'hubot', repo: 'plans', commit, tag: 'v1', detached: false }, update: 'none' });
const stale = () => json({ updates: { sweep: 'available' } });
const rowOf = async (name: string) => (await screen.findByRole('link', { name: new RegExp(name) })).closest('li')!;

test('an imported mission shows no update state found before it, even with the panel closed', async () => {
  const held = heldImport((c) => (c.path === '/updates' ? stale() : undefined), followed);
  const { answer } = await sendImport(held);
  await click('Close');

  answer();

  const row = await rowOf('sweep');
  expect(within(row).getByText('Shared by hubot')).toBeTruthy();
  expect(within(row).queryByText('Update available')).toBeNull();
});

test('an import answered after a fleet switch keeps the other fleet’s update states', async () => {
  const held = heldImport((c) => {
    if (c.path === '/api/v1/fleets/yankee/missions') return json({ harness: 'claude', missions: [followed], built_in: [], broken: [], warnings: [] });
    return c.path === '/api/v1/fleets/yankee/missions/updates' ? stale() : undefined;
  });
  const { calls, answer } = await sendImport(held);
  shown.value = { ...shown.value!, key: 'yankee', name: 'Yankee' };
  await waitFor(async () => expect(within(await rowOf('sweep')).getByText('Update available')).toBeTruthy());
  const askedThere = sent(calls, 'GET', '/api/v1/fleets/yankee/missions').length;

  answer();

  await waitFor(() => expect(sent(calls, 'GET', '/api/v1/fleets/yankee/missions').length).toBeGreaterThan(askedThere));
  expect(within(await rowOf('sweep')).getByText('Update available')).toBeTruthy();
});
