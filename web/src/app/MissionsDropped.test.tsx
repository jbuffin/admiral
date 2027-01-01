// The Missions page's Dropped group: what it lists and shows, and what Restore sends.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { MissionsPage } from './MissionsPage';
import { stationsSettled } from './stations';
import { STUDIO } from './testStations';
import { fleets } from './fleets';
import { go, loc, missionOf } from './router';

const start = { value: loc.value, url: location.href };

afterEach(() => {
  vi.unstubAllGlobals();
  fleets.value = [];
  loc.value = start.value;
  history.replaceState({}, '', start.url);
});

const fleet = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: ['opus'], models_source: 'listed' }] } as unknown as Fleet;
const LIST = '/api/v1/fleets/zulu/missions';
const DROPPED = `${LIST}/dropped`;

const fields = {
  name: 'docs-sweep',
  'pick-me-when': 'Pick for stale docs.',
  'source-of-truth': 'The issue.',
  'task-force': ['implementer', 'reviewer'],
  builder: 'implementer',
  checker: 'reviewer',
  'stop-rule': 'CI is green.',
  delivery: 'A pull request.',
  procedure: 'Sweep the docs.',
};
const entry = (id: string, name: string, over: Record<string, unknown> = {}) => ({
  id,
  name,
  ship: 'Saltpaw',
  run_date: '2026-11-10',
  // Built from local time, so the day shown is the same in every zone.
  dropped: new Date(2026, 10, 12, 10).toISOString(),
  scope: 'fleet',
  repo: null,
  text: `---\nname: ${name}\n---\nSweep\u200B the docs.\n`,
  fields: { ...fields, name },
  problem: null,
  ...over,
});

// A fake missions API: a restore takes the entry off the dropped list and adds the mission.
function server(dropped: ReturnType<typeof entry>[], refusals: Response[] = []) {
  const calls: { path: string; body: Record<string, unknown> }[] = [];
  let listed = dropped;
  let failed = false;
  const missions: unknown[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const at = path.split('?')[0];
      if ((init.method ?? 'GET') === 'GET') {
        if (at === DROPPED && failed) return new Response('{}', { status: 500 });
        if (at === DROPPED) return new Response(JSON.stringify({ dropped: listed }));
        if (at === LIST) return new Response(JSON.stringify({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions, built_in: [], broken: [], warnings: [] }));
        return new Response('{}', { status: 404 });
      }
      const body = JSON.parse(String(init.body)) as Record<string, unknown>;
      calls.push({ path: at, body });
      const refused = refusals.shift();
      if (refused) return refused;
      listed = listed.filter((d) => !at.includes(d.id));
      missions.push({ ...body, revision: 'r1' });
      return new Response(JSON.stringify({ name: body.name, file_written: true }));
    }),
  );
  // Not enumerable, so that `calls` still compares as the array of requests.
  return Object.defineProperty(calls as typeof calls & { lists: (next: ReturnType<typeof entry>[] | undefined) => void }, 'lists', {
    // The list as a later load finds it; undefined fails that load.
    value: (next: ReturnType<typeof entry>[] | undefined) => {
      if (next) listed = next;
      failed = !next;
    },
  });
}

function Routed({ phone }: { phone: boolean }) {
  return <MissionsPage fleet={fleet} name={missionOf(loc.value.path)} title phone={phone} />;
}

const page = (search = '', phone = false) => {
  go('/app/missions', search);
  return render(<Routed phone={phone} />);
};
const toggle = () => screen.findByRole('button', { name: /^dropped/i });

test('the Dropped group is last, closed and counted, and each row names the mission, its ship and the date it was dropped', async () => {
  server([entry('mission-1', 'docs-sweep'), entry('mission-2', 'tidy')]);
  page();
  const head = await toggle();
  expect(head.textContent).toContain('2');
  expect(head.getAttribute('aria-expanded')).toBe('false');
  expect(screen.getByRole('region', { name: /^built-in\b/i }).compareDocumentPosition(head) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(screen.queryByRole('link', { name: /docs-sweep/ })).toBeNull();

  fireEvent.click(head);
  const row = await screen.findByRole('link', { name: /docs-sweep/ });
  expect(row.textContent).toContain('Saltpaw');
  expect(row.textContent).toContain('2026-11-12');
  expect(row.textContent).not.toContain('2026-11-10');
  // A query, so that a saved mission named dropped keeps its own page.
  expect(row.getAttribute('href')).toBe('/app/missions?dropped=mission-1');
});

test('with nothing dropped there is no Dropped group', async () => {
  // The first render is the control: the group shows when something is dropped.
  server([entry('mission-1', 'docs-sweep')]);
  const first = page();
  expect(await toggle()).toBeTruthy();
  first.unmount();

  server([]);
  // An unknown id is called missing only once the answer is applied.
  page('?dropped=mission-9');
  expect(await screen.findByText('Dropped mission not found.')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^dropped/i })).toBeNull();
});

const NOTE = 'Saving keeps only the fields shown here. Anything else in the frontmatter is removed.';

test('the restore editor says what saving keeps, and that the proposal holds hidden characters', async () => {
  server([entry('mission-1', 'docs-sweep')]);
  page('?dropped=mission-1');
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }), { detail: 1 });
  const form = within((await screen.findByRole('button', { name: 'Save' })).closest('form')!);
  expect(form.getByText(NOTE)).toBeTruthy();
  expect(form.getByText('This mission has 1 hidden characters.')).toBeTruthy();
});

test('a dropped list that cannot be loaded says so, and Try again loads it', async () => {
  const calls = server([entry('mission-1', 'docs-sweep')]);
  calls.lists(undefined);
  page();
  expect((await screen.findByRole('alert')).textContent).toContain("Couldn't load dropped missions");
  expect(screen.queryByRole('button', { name: /^dropped/i })).toBeNull();

  calls.lists([entry('mission-1', 'docs-sweep')]);
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }), { detail: 1 });
  expect(await toggle()).toBeTruthy();
  expect(screen.queryByRole('alert')).toBeNull();
});

test.each([
  ['beside the list', false],
  ['on the phone', true],
])('a dropped mission is not called missing when its list cannot be loaded, %s', async (_, phone) => {
  const calls = server([entry('mission-1', 'docs-sweep')]);
  calls.lists(undefined);
  page('?dropped=mission-1', phone);
  expect((await screen.findByRole('alert')).textContent).toContain("Couldn't load dropped missions");
  expect(screen.queryByText(/not found|Loading/)).toBeNull();

  calls.lists([entry('mission-1', 'docs-sweep')]);
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }), { detail: 1 });
  expect(await screen.findByRole('button', { name: 'Restore' })).toBeTruthy();
});

test('a station too old to list dropped missions shows no group and no error', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) => {
      if (path.split('?')[0].endsWith('/missions'))
        return new Response(JSON.stringify({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: [], built_in: [], broken: [], warnings: [] }));
      return new Response('{}', { status: 404 });
    }),
  );
  stationsSettled.value = true;
  go('/app/missions', '?dropped=mission-1');
  render(<MissionsPage fleet={{ ...fleet, station: STUDIO }} name={null} title phone={false} />);
  expect(await screen.findByText('Dropped mission not found.')).toBeTruthy();
  expect(screen.queryByRole('alert')).toBeNull();
});

test('a dropped mission shows its text with hidden characters marked, in place of the list on the phone', async () => {
  server([entry('mission-1', 'docs-sweep')]);
  page('?dropped=mission-1', true);
  const detail = (await screen.findByText(/Sweep⟨U\+200B⟩ the docs\./)).closest('main')!;
  expect(detail.textContent).toContain('Saltpaw');
  expect(detail.textContent).toContain('2026-11-12');
  expect(detail.textContent).not.toContain('2026-11-10');
  expect(screen.getByRole('button', { name: 'Restore' })).toBeTruthy();
  expect(screen.getByRole('link', { name: /back to missions/i }).getAttribute('href')).toBe('/app/missions');
  expect(screen.queryByRole('region', { name: /^built-in\b/i })).toBeNull();
});

test('Restore opens the editor filled from the dropped mission, and saving shows the mission and removes its row', async () => {
  const calls = server([entry('mission-1', 'docs-sweep')]);
  page('?dropped=mission-1');
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }), { detail: 1 });
  const form = (await screen.findByRole('button', { name: 'Save' })).closest('form')!;
  const name = within(form).getByLabelText(/^name/i) as HTMLInputElement;
  expect(name.value).toBe('docs-sweep');
  expect(calls).toEqual([]);

  fireEvent.input(name, { target: { value: 'night-sweep' } });
  fireEvent.click(within(form).getByRole('button', { name: 'Save' }), { detail: 1 });
  expect(await screen.findByRole('heading', { name: 'night-sweep' })).toBeTruthy();
  expect(loc.value.path).toBe('/app/missions/night-sweep');
  expect(calls).toEqual([{ path: `${DROPPED}/mission-1/restore`, body: { ...fields, name: 'night-sweep' } }]);
  await waitFor(() => expect(screen.queryByRole('button', { name: /^dropped/i })).toBeNull());
});

test('a dropped mission whose fields cannot be read is restored from its text', async () => {
  const text = 'just prose\n';
  const calls = server([entry('mission-1', 'docs-sweep', { text, fields: null, problem: { code: 'frontmatter', field: '', message: 'line 1 is not ---' } })]);
  page('?dropped=mission-1');
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }), { detail: 1 });
  const box = (await screen.findByLabelText(/file text/i)) as HTMLTextAreaElement;
  expect(box.value).toBe(text);
  fireEvent.input(box, { target: { value: 'fixed\n' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }), { detail: 1 });
  await waitFor(() => expect(calls).toEqual([{ path: `${DROPPED}/mission-1/restore`, body: { text: 'fixed\n' } }]));
});

test('a problem with a dropped mission is focused, as is each refused save', async () => {
  const problem = { code: 'editable', field: 'stop-rule', message: 'stop-rule is required' };
  server([entry('mission-1', 'docs-sweep', { problem })], [new Response(JSON.stringify({ error: 'this fleet already has a file docs-sweep.md', field: 'name' }), { status: 409 })]);
  page('?dropped=mission-1');
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }), { detail: 1 });
  expect(document.activeElement).toBe(await screen.findByLabelText(/stop rule/i));
  fireEvent.click(screen.getByRole('button', { name: 'Save' }), { detail: 1 });
  await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText(/^name/i)));
});

const twoDocks = { ...fleet, docks: [...fleet.docks, { harness: 'codex', models: [], models_source: 'built_in' }] } as unknown as Fleet;

test.each([
  ['no longer holds it', [] as ReturnType<typeof entry>[]],
  ['cannot be loaded', undefined],
])('the restore editor keeps what was typed when the dropped list %s', async (_, next) => {
  const calls = server([entry('mission-1', 'docs-sweep')]);
  go('/app/missions', '?dropped=mission-1');
  render(<MissionsPage fleet={twoDocks} name={null} title phone={false} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }), { detail: 1 });
  fireEvent.input(await screen.findByLabelText(/^name/i), { target: { value: 'night-sweep' } });

  calls.lists(next);
  const dock = screen.getByLabelText('Dock') as HTMLSelectElement;
  fireEvent.change(dock, { target: { value: 'codex' } });
  // The group leaving shows that the new list has arrived.
  await waitFor(() => expect(screen.queryByRole('button', { name: /^dropped/i })).toBeNull());

  expect((screen.getByLabelText(/^name/i) as HTMLInputElement).value).toBe('night-sweep');
  fireEvent.click(screen.getByRole('button', { name: 'Save' }), { detail: 1 });
  await waitFor(() => expect(calls.map((c) => c.path)).toEqual([`${DROPPED}/mission-1/restore`]));
});
