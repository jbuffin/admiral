// Updates of imported missions on the Missions page, with the server stubbed.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { DROPS_UNKNOWN } from './MissionEditor';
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

const sharedFrom = (detached = false) => ({ owner: 'hubot', repo: 'plans', commit: 'a'.repeat(40), tag: 'v1', detached });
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
  published: false,
  ...over,
});
const imported = (name: string, over: Record<string, unknown> = {}) => mission(name, { shared: sharedFrom(), update: 'none', ...over });

const preview = (over: Record<string, unknown> = {}) => ({
  name: 'sweep', repo: 'hubot/plans', path: 'missions/sweep.md', current_bytes: 'Read the task.\n', current_sha256: 'c'.repeat(64), bytes: 'Read the task twice.\n', sha256: 'd'.repeat(64),
  commit: 'b'.repeat(40), tag: 'v2', blob: 'e'.repeat(40), card: mission('sweep'), warnings: ['unknown field cadence, ignored'], scan: { state: 'clean', findings: [] }, up_to_date: false, ...over,
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

interface Call {
  method: string;
  path: string;
  body?: Record<string, unknown>;
}

interface World {
  missions: unknown[];
  warnings?: unknown[];
  updates?: () => Response | Promise<Response>;
  reply?: (c: Call, world: World) => Response | undefined;
}

const LIST = '/api/v1/fleets/zulu/missions';

// Records every update call and every write; `name` is the open mission, or null for the list.
function page(world: World, name: string | null = null, phone = false) {
  const calls: Call[] = [];
  const crew_sharing = { enabled: true, share_repo: 'octocat/admiral-crew', sources: [] };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const path = url.split('?')[0]!;
      const c: Call = { method, path: path.replace('/api/v1/fleets/zulu', ''), body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined };
      if (method !== 'GET' || c.path.endsWith('/updates')) calls.push(c);
      if (method === 'GET' && path.endsWith('/missions/updates')) return world.updates ? world.updates() : json({ updates: {} });
      const own = world.reply?.(c, world);
      if (own) return own;
      if (method === 'GET' && path === LIST) return json({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: world.missions, built_in: [], broken: [], warnings: world.warnings ?? [] });
      if (method === 'GET' && path === `${LIST}/dropped`) return json({ dropped: [] });
      if (method === 'GET' && path === `${LIST}/sharing`) return json({ crew_sharing, connected: true, login: 'octocat', login_error: '', published: [], published_error: '' });
      return json({}, method === 'GET' ? 404 : 200);
    }),
  );
  const fleet = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: ['opus'], models_source: 'listed' }], crew_sharing } as unknown as Fleet;
  go(name ? missionPath(name) : '/app/missions', '');
  const Routed = () => <MissionsPage fleet={fleet} name={missionOf(loc.value.path)} title phone={phone} />;
  render(<Routed />);
  return calls;
}

const row = async (name: string) => (await screen.findByRole('link', { name: new RegExp(name) })).closest('li')!;
const header = async (name: string) => (await screen.findByRole('heading', { name, level: 2 })).closest('header')!;
const updateButton = () => screen.findByRole('button', { name: 'Update', exact: true } as never);
const pills = (el: Element) => [...el.querySelectorAll('.pill')].map((p) => p.textContent);

test('each list row shows one pill: its update words, or else where it came from', async () => {
  const calls = page({
    missions: [
      imported('alpha', { update: 'available' }),
      imported('bravo', { update: 'removed' }),
      imported('charlie', { shared: sharedFrom(true) }),
      imported('delta', { update: 'no_access' }),
      imported('echo'),
      mission('foxtrot', { published: true }),
      mission('golf'),
    ],
    updates: () => json({ updates: { alpha: 'available', bravo: 'removed', delta: 'no_access', echo: 'none' } }),
  });
  await waitFor(async () => expect(pills(await row('alpha'))).toEqual(['Update available']));
  expect(pills(await row('bravo'))).toEqual(['Removed upstream']);
  expect(pills(await row('charlie'))).toEqual(['Edited here']);
  expect(pills(await row('delta'))).toEqual(['You need access to hubot/plans. Ask its owner to add you.']);
  expect(pills(await row('echo'))).toEqual(['Shared by hubot']);
  expect(pills(await row('foxtrot'))).toEqual(['Published']);
  expect(pills(await row('golf'))).toEqual([]);
  expect(calls.map((c) => c.path)).toEqual(['/missions/updates']);
});

test('an open mission shows its update words and only an available one offers Update', async () => {
  page({ missions: [imported('sweep', { update: 'removed' })], updates: () => json({ updates: { sweep: 'removed' } }) }, 'sweep', true);
  const head = await header('sweep');
  await waitFor(() => expect(within(head).getByText('Removed upstream')).toBeTruthy());
  expect(screen.queryByRole('button', { name: 'Update', exact: true } as never)).toBeNull();
});

test('Update shows the diff without writing, and Apply sends what was previewed and clears the badge', async () => {
  const world: World = {
    missions: [imported('sweep', { update: 'available' })],
    updates: () => json({ updates: { sweep: 'available' } }),
    reply: (c, w) => {
      if (c.path === '/missions/sweep/update/preview') return json(preview());
      if (c.path !== '/missions/sweep/update') return undefined;
      w.missions = [imported('sweep', { procedure: 'Read the task twice.' })];
      w.updates = () => json({ updates: { sweep: 'none' } });
      return json({ name: 'sweep' });
    },
  };
  const calls = page(world, 'sweep', true);
  fireEvent.click(await updateButton());
  expect(await screen.findByText(/Read the task twice\./)).toBeTruthy();
  expect(screen.getByText(/hubot\/plans/)).toBeTruthy();
  expect(screen.getByText(/bbbbbbb/)).toBeTruthy();
  expect(screen.getByText('unknown field cadence, ignored')).toBeTruthy();
  const writes = () => calls.filter((c) => c.method !== 'GET').map((c) => c.path);
  expect(writes()).toEqual(['/missions/sweep/update/preview']);

  fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
  await waitFor(() => expect(screen.queryByText('Update available')).toBeNull());
  expect(writes()).toEqual(['/missions/sweep/update/preview', '/missions/sweep/update']);
  expect(calls.find((c) => c.path === '/missions/sweep/update')!.body).toEqual({
    commit: 'b'.repeat(40),
    sha256: 'd'.repeat(64),
    current_sha256: 'c'.repeat(64),
  });
});

test('the list says it is checking for updates while the check is out', async () => {
  page({ missions: [imported('sweep')], updates: () => new Promise<Response>(() => {}) });
  expect(await screen.findByText('Checking for updates')).toBeTruthy();
});

test('a list with nothing imported says nothing about checking', async () => {
  page({ missions: [mission('golf'), imported('charlie', { shared: sharedFrom(true) })], updates: () => new Promise<Response>(() => {}) });
  await row('golf');
  expect(screen.queryByText('Checking for updates')).toBeNull();
});

test('a station too old to check for updates shows no badge and no error', async () => {
  const calls = page({ missions: [mission('sweep', { shared: sharedFrom() })], updates: () => json({ error: 'not found' }, 404) });
  await waitFor(() => expect(calls.map((c) => c.path)).toContain('/missions/updates'));
  await waitFor(() => expect(screen.queryByText('Checking for updates')).toBeNull());
  expect(pills(await row('sweep'))).toEqual(['Shared by hubot']);
  expect(screen.queryByRole('alert')).toBeNull();
});

test('the editor of an attached import says unknown fields are dropped only by a change', async () => {
  page({ missions: [imported('sweep')], warnings: [{ layer: 'fleet', file: 'sweep.md', code: 'unknown-field', field: 'owner', message: 'unknown field owner, ignored' }] }, 'sweep', true);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Continue' }));
  expect(await screen.findByText(/change.*(drops? the fields|fields.*dropped)|(drops? the fields|fields.*dropped).*change/i)).toBeTruthy();
  expect(screen.queryByText(DROPS_UNKNOWN)).toBeNull();
});

const renameTo = async (to: string) => {
  fireEvent.click(await screen.findByRole('button', { name: 'Rename' }));
  const sheet = await screen.findByRole('dialog', { name: /rename/i });
  fireEvent.input(within(sheet).getByLabelText(/new name/i), { target: { value: to } });
  fireEvent.click(within(sheet).getByRole('button', { name: 'Rename' }), { detail: 1 });
};

test('a renamed import is checked again under its new name', async () => {
  page(
    {
      missions: [imported('sweep')],
      updates: () => json({ updates: { sweep: 'available' } }),
      reply: (c, w) => {
        if (c.path !== '/missions/sweep/rename') return undefined;
        w.missions = [imported('broom', { update: 'unknown' })];
        w.updates = () => json({ updates: { broom: 'available' } });
        return json({ name: 'broom' });
      },
    },
    'sweep',
  );
  await waitFor(async () => expect(within(await header('sweep')).getByText('Update available')).toBeTruthy());
  await renameTo('broom');
  await waitFor(async () => expect(within(await header('broom')).getByText('Update available')).toBeTruthy());
});

test('a rename drops the states held under both names before the next check answers', async () => {
  page(
    {
      missions: [imported('sweep')],
      updates: () => json({ updates: { sweep: 'available', broom: 'removed' } }),
      reply: (c, w) => {
        if (c.path !== '/missions/sweep/rename') return undefined;
        w.missions = [imported('broom', { update: 'unknown' }), imported('sweep', { update: 'unknown' })];
        w.updates = () => new Promise<Response>(() => {});
        return json({ name: 'broom' });
      },
    },
    'sweep',
  );
  await waitFor(async () => expect(within(await header('sweep')).getByText('Update available')).toBeTruthy());
  await renameTo('broom');
  await header('broom');
  await waitFor(async () => expect(pills(await row('sweep'))).toEqual(['Shared by hubot']));
  expect(pills(await row('broom'))).toEqual(['Shared by hubot']);
});

test('a Fix drops the states held under the file name and the name it saves', async () => {
  const { revision: _, ...fields } = mission('sweep', { 'stop-rule': '' });
  const file = { file: 'sweep.md', code: 'missing-field', field: 'stop-rule', message: 'stop-rule is required', ignored: false, revision: 'rev-sweep.md', text: 'body\n', fields };
  let broken = [file];
  page({
    missions: [],
    updates: () => json({ updates: { sweep: 'available', broom: 'removed' } }),
    reply: (c, w) => {
      if (c.method === 'GET' && c.path === '/missions') return json({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: w.missions, built_in: [], broken, warnings: [] });
      if (c.path !== '/missions/broken/sweep.md') return undefined;
      broken = [];
      w.missions = [imported('broom', { update: 'unknown' }), imported('sweep', { update: 'unknown' })];
      return json({ name: 'broom' });
    },
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
  const form = await screen.findByRole('form', { name: /edit sweep/i });
  fireEvent.input(within(form).getByLabelText(/stop rule/i), { target: { value: 'Done.' } });
  fireEvent.submit(form);
  await header('broom');
  await waitFor(async () => expect(pills(await row('sweep'))).toEqual(['Shared by hubot']));
  expect(pills(await row('broom'))).toEqual(['Shared by hubot']);
});

test('a refused Apply is brought into view and focused', async () => {
  const shown: (string | null)[] = [];
  Element.prototype.scrollIntoView = function (this: Element) {
    shown.push(this.textContent);
  };
  try {
    page(
      {
        missions: [imported('sweep', { update: 'available' })],
        updates: () => json({ updates: { sweep: 'available' } }),
        reply: (c) => {
          if (c.path === '/missions/sweep/update/preview') return json(preview());
          return c.path === '/missions/sweep/update' ? json({ error: 'GitHub answered 500.' }, 502) : undefined;
        },
      },
      'sweep',
      true,
    );
    fireEvent.click(await updateButton());
    fireEvent.click(await screen.findByRole('button', { name: 'Apply' }));
    const alert = await screen.findByRole('alert');
    await waitFor(() => expect(document.activeElement).toBe(alert));
    expect(shown).toContain('GitHub answered 500.');
  } finally {
    delete (Element.prototype as Partial<Element>).scrollIntoView;
  }
});
