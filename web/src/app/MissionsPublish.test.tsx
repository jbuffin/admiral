// Share, Unpublish and Make mine for a fleet mission, with the server stubbed.
import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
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
const REPO = 'octocat/admiral-crew';

interface World {
  missions: unknown[];
  warnings?: unknown[];
  enabled?: boolean;
  view?: Record<string, unknown>;
  sharing?: () => Response;
  reply?: (c: Call) => Response | undefined;
}

const preview = (over: Record<string, unknown> = {}) => ({ name: 'sweep', path: 'missions/sweep.md', repo: REPO, private: false, bytes: '---\nname: "sweep"\n---\n', sha256: 'abc', replaces_blob: null, scan: { state: 'clean', findings: [] }, mentions: [], ...over });

function page(world: World) {
  const calls: Call[] = [];
  const enabled = world.enabled ?? true;
  const view = { crew_sharing: { enabled, share_repo: REPO, sources: [] }, connected: true, login: 'octocat', login_error: '', published: [], published_error: '', ...world.view };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const path = url.split('?')[0]!;
      const c: Call = { method, path: path.replace(LIST, ''), body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined };
      calls.push(c);
      const own = world.reply?.(c);
      if (own) return own;
      if (method === 'GET' && path === LIST) return json({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: world.missions, built_in: [], broken: [], warnings: world.warnings ?? [] });
      if (method === 'GET' && path === `${LIST}/dropped`) return json({ dropped: [] });
      if (method === 'GET' && path === `${LIST}/sharing`) return world.sharing?.() ?? json(view);
      return json({}, method === 'GET' ? 404 : 200);
    }),
  );
  const fleet = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: ['opus'], models_source: 'listed' }], crew_sharing: { enabled, share_repo: REPO } } as unknown as Fleet;
  go(missionPath('sweep'), '');
  const Routed = () => <MissionsPage fleet={fleet} name={missionOf(loc.value.path)} title phone={false} />;
  render(<Routed />);
  return calls;
}

const click = async (name: string) => fireEvent.click(await screen.findByRole('button', { name }), { detail: 1 });
const sent = (calls: Call[], method: string, path: string) => calls.filter((c) => c.method === method && c.path === path);

test('Share previews the exact file and Publish sends the preview back', async () => {
  const calls = page({
    missions: [mission('sweep')],
    reply: (c) => {
      if (c.path === '/sweep/share/preview') return json(preview());
      if (c.path === '/sweep/share') return json({ name: 'sweep', repo: REPO, path: 'missions/sweep.md', commit_url: 'https://github.com/octocat/admiral-crew/commit/1' });
      return undefined;
    },
  });
  await click('Share');
  expect((await screen.findByLabelText('File to publish')).textContent).toBe(preview().bytes);
  expect(screen.queryByText(/This mission names/)).toBeNull();
  expect(screen.queryByText(/leaves out the fields/)).toBeNull();
  await click('Publish');
  expect(await screen.findByRole('link', { name: /commit/i })).toBeTruthy();
  expect(sent(calls, 'POST', '/sweep/share')[0]!.body).toEqual({ sha256: 'abc', repo: REPO, replaces_blob: null, private: false });
});

test('the preview warns of each name and of dropped fields, and Publish stays enabled', async () => {
  page({
    missions: [mission('sweep')],
    warnings: [{ layer: 'fleet', file: 'sweep.md', code: 'unknown-field', field: 'owner', message: 'unknown field owner, ignored' }],
    reply: (c) => (c.path === '/sweep/share/preview' ? json(preview({ mentions: [{ name: 'bosun', kind: 'member' }, { name: 'triage', kind: 'skill' }] })) : undefined),
  });
  await click('Share');
  const publish = (await screen.findByRole('button', { name: 'Publish' })) as HTMLButtonElement;
  const above = async (line: string) => {
    const [found] = await screen.findAllByText((_, el) => el?.textContent === line);
    expect(found!.compareDocumentPosition(publish) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  };
  await above('This mission names bosun. People who import it may not have it.');
  await above('This mission names triage. People who import it may not have it.');
  await above("The published file leaves out the fields Commodore doesn't know.");
  expect(publish.disabled).toBe(false);
});

test('a published mission shows Published, and Unpublish confirms before it deletes', async () => {
  const calls = page({
    missions: [mission('sweep', { published: true })],
    reply: (c) => (c.method === 'GET' && c.path === '/published/sweep' ? json({ name: 'sweep', repo: REPO, bytes: 'published text', blob: 'blob1' }) : undefined),
  });
  const mark = await screen.findByRole('link', { name: 'Published' });
  expect(mark.getAttribute('href')).toBe('https://github.com/octocat/admiral-crew/blob/HEAD/missions/sweep.md');
  await click('Unpublish');
  expect((await screen.findByLabelText('Published file')).textContent).toBe('published text');
  expect(screen.getByText(/missions\/sweep\.md/)).toBeTruthy();
  expect(sent(calls, 'DELETE', '/published/sweep')).toEqual([]);
  await click('Confirm unpublish');
  await waitFor(() => expect(sent(calls, 'DELETE', '/published/sweep')[0]?.body).toEqual({ blob: 'blob1', repo: REPO }));
});

test.each([
  { status: 500, error: 'gh: HTTP 500' },
  { status: 409, error: 'the published file changed' },
])('a refused Unpublish ($status) is brought into view below the file', async ({ status, error }) => {
  // What was scrolled to, and whether the file above it was already drawn.
  const shown: [string | null, boolean][] = [];
  Element.prototype.scrollIntoView = function (this: Element) {
    shown.push([this.textContent, !!screen.queryByLabelText('Published file')]);
  };
  page({
    missions: [mission('sweep', { published: true })],
    reply: (c) => {
      if (c.path !== '/published/sweep') return undefined;
      return c.method === 'GET' ? json({ name: 'sweep', repo: REPO, bytes: 'published text', blob: 'blob1' }) : json({ error }, status);
    },
  });
  await click('Unpublish');
  await screen.findByLabelText('Published file');
  await click('Confirm unpublish');
  await waitFor(() => expect(shown).toContainEqual([error, true]));
  expect(shown).not.toContainEqual([error, false]);
  delete (Element.prototype as Partial<Element>).scrollIntoView;
});

test('an imported mission shows who shared it and offers Make mine instead of Share', async () => {
  const calls = page({ missions: [mission('sweep', { shared: { owner: 'hubot', repo: 'crew', commit: 'c', tag: null, detached: false } })], view: { published_error: 'GitHub rate limit reached' } });
  // The error shows the sharing view has loaded, so a missing Share is a decision.
  await screen.findByText(/GitHub rate limit/);
  await screen.findByRole('button', { name: 'Make mine' });
  expect(screen.getAllByText(/Shared by hubot/)).not.toEqual([]);
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
  await click('Make mine');
  expect(screen.getByText(/This mission will no longer get updates or show who shared it\./)).toBeTruthy();
  await click('Confirm');
  await waitFor(() => expect(sent(calls, 'POST', '/sweep/make-mine')).toHaveLength(1));
});

test('without a GitHub connection the mission links to Connect GitHub instead of Share', async () => {
  page({ missions: [mission('sweep')], view: { connected: false } });
  expect(await screen.findByRole('link', { name: 'Connect GitHub' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
});

test('a published mission of a fleet with sharing off can be unpublished but not shared', async () => {
  page({ missions: [mission('sweep', { published: true })], enabled: false });
  expect(await screen.findByRole('button', { name: 'Unpublish' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
});

test('a failed listing says the Published marks are missing', async () => {
  page({ missions: [mission('sweep')], view: { published_error: 'GitHub rate limit reached' } });
  expect((await screen.findByText(/GitHub rate limit/)).textContent).toContain('Published marks are missing');
});

test('a station too old to share missions shows the mission with no Share button', async () => {
  const calls = page({ missions: [mission('sweep')], sharing: () => new Response('404 page not found', { status: 404 }) });
  await waitFor(() => expect(sent(calls, 'GET', '/sharing')).not.toEqual([]));
  await act(async () => {});
  expect(screen.getByRole('button', { name: 'Edit' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
  expect(screen.queryByRole('link', { name: 'Connect GitHub' })).toBeNull();
  expect(screen.queryByText('Published')).toBeNull();
});

test('a mission whose sidecar cannot be read offers Make mine and no Share', async () => {
  page({ missions: [mission('sweep', { sidecar_unreadable: true })], view: { published_error: 'GitHub rate limit reached' } });
  await screen.findByText(/GitHub rate limit/);
  expect(await screen.findByRole('button', { name: 'Make mine' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
});

test('with no share repo yet, Share creates one through the fleet\'s mission routes', async () => {
  const calls = page({
    missions: [mission('sweep')],
    view: { crew_sharing: { enabled: true, share_repo: '', sources: [] } },
    reply: (c) => (c.path === '/sharing/repo' ? json(c.body?.preview ? { readme: '# r\n' } : { share_repo: REPO }) : undefined),
  });
  await click('Share');
  await click('Create public repo');
  await waitFor(() => expect(sent(calls, 'POST', '/sharing/repo').filter((c) => !c.body?.preview)).toHaveLength(1));
});

test('editing an attached imported mission asks first and names the repo', async () => {
  page({ missions: [mission('sweep', { shared: { owner: 'hubot', repo: 'crew', commit: 'c', tag: null, detached: false } })] });
  await click('Edit');
  expect(screen.getByText("Editing detaches this mission from hubot/crew. It won't get updates.")).toBeTruthy();
});

test('Make mine for an unreadable sidecar asks without naming a repo', async () => {
  page({ missions: [mission('sweep', { sidecar_unreadable: true })] });
  await click('Make mine');
  expect(screen.getByText('Stop tracking where this mission came from? This mission will no longer get updates or show who shared it.')).toBeTruthy();
});

test('Share waits while the mission editor is open', async () => {
  page({ missions: [mission('sweep')] });
  await screen.findByRole('button', { name: 'Share' });
  await click('Edit');
  expect((screen.getByRole('button', { name: 'Share' }) as HTMLButtonElement).disabled).toBe(true);
});

test('Share stays usable once its panel is open, so the keyboard focus stays on it', async () => {
  page({ missions: [mission('sweep')], reply: (c) => (c.path === '/sweep/share/preview' ? json(preview()) : undefined) });
  await click('Share');
  await screen.findByRole('button', { name: 'Publish' });
  expect((screen.getByRole('button', { name: 'Share' }) as HTMLButtonElement).disabled).toBe(false);
});
