// The Missions page: what it lists and shows, what each click sends, and what it says when a write is refused.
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

const fleet = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: ['opus'], models_source: 'listed' }] } as unknown as Fleet;

const ROLES = ['implementer', 'test-writer', 'reviewer', 'security-reviewer', 'brief-checker', 'triager', 'target-steward', 'scribe', 'fix-checker'];

const mission = (name: string, over: Record<string, unknown> = {}) => ({
  name,
  'pick-me-when': `Pick ${name}.`,
  'source-of-truth': 'The issue and its comments.',
  'task-force': ['implementer', 'reviewer'],
  builder: 'implementer',
  checker: 'reviewer',
  'stop-rule': 'Every box is ticked.',
  delivery: 'One pull request.',
  procedure: 'Do the **first** thing.',
  revision: `rev-${name}`,
  ...over,
});

const builtIn = (name: string) => {
  const { revision: _, ...m } = mission(name);
  return m;
};

const broken = (file: string, over: Record<string, unknown> = {}) => {
  const { revision: _, ...fields } = mission(file.replace(/\.md$/, ''), { 'stop-rule': '' });
  return { file, code: 'missing-field', field: 'stop-rule', message: 'stop-rule is required', ignored: false, revision: `rev-${file}`, text: '---\nname: x\n---\nbody\n', fields, ...over };
};

interface Call {
  method: string;
  path: string;
  body?: Record<string, unknown>;
}

interface State {
  missions?: unknown[];
  built_in?: unknown[];
  broken?: unknown[];
  warnings?: unknown[];
  commodore_reason?: string | null;
  built_in_reason?: string | null;
}

const LIST = '/api/v1/fleets/zulu/missions';

// A fake missions API: GET serves `state`, every other request is recorded and answered by `reply`.
function server(state: State, reply: (c: Call) => Response | undefined = () => undefined) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const c: Call = { method, path, body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined };
      if (method === 'GET') {
        if (path.split('?')[0] === `${LIST}/dropped`) return new Response('{"dropped":[]}');
        if (path.split('?')[0] !== LIST) return new Response('{}', { status: 404 });
        return new Response(JSON.stringify({ harness: 'claude', commodore_reason: null, built_in_reason: null, missions: [], built_in: [], broken: [], warnings: [], ...state }));
      }
      calls.push(c);
      return reply(c) ?? new Response(JSON.stringify({ name: 'x', revision: 'r2' }));
    }),
  );
  return calls;
}

const refusal = (status: number, body: Record<string, unknown>) => new Response(JSON.stringify(body), { status });
const stale = () => refusal(409, { error: 'the file changed on disk; nothing was changed', code: 'stale' });

// As the shell renders it: the name comes from the path, so the page's own navigation takes effect.
function Routed({ of, phone }: { of: Fleet; phone: boolean }) {
  return <MissionsPage fleet={of} name={missionOf(loc.value.path)} title phone={phone} />;
}

const page = (name: string | null = null, phone = false, of: Fleet = fleet) => {
  go(name ? missionPath(name) : '/app/missions', '');
  return render(<Routed of={of} phone={phone} />);
};

const input = (within_: HTMLElement, label: RegExp) => within(within_).getByLabelText(label) as HTMLInputElement;
const type = (el: HTMLElement, value: string) => fireEvent.input(el, { target: { value } });
const pick = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const errorOf = (el: HTMLElement) => (el.getAttribute('aria-invalid') === 'true' ? document.getElementById(el.getAttribute('aria-describedby')!)!.textContent : null);
const save = (form: HTMLElement) => fireEvent.click(within(form).getByRole('button', { name: 'Save' }), { detail: 1 });
const button = async (name: string) => {
  const b = await screen.findByRole('button', { name });
  await waitFor(() => expect(b.getAttribute('aria-busy')).not.toBe('true'));
  return b;
};
const click = async (name: string) => fireEvent.click(await button(name), { detail: 1 });
const editForm = async (name: string) => {
  await click('Edit');
  return screen.findByRole('form', { name: new RegExp(`edit ${name}`, 'i') });
};
const write = /add mission|write it yourself/i;
const taskForce = (form: HTMLElement, role: string) => within(form).getByRole('checkbox', { name: role }) as HTMLInputElement;
const options = (select: HTMLElement) => [...(select as HTMLSelectElement).options].map((o) => o.value).filter(Boolean);

test('missions are listed by group, the fleet first, each row with its name and pick-me-when', async () => {
  server({ missions: [mission('sweep')], built_in: [builtIn('build')] });
  page();
  const ours = await screen.findByRole('region', { name: /^(this )?fleet\b/i });
  const theirs = screen.getByRole('region', { name: /^built-in\b/i });
  expect(ours.compareDocumentPosition(theirs) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(ours).getByRole('link', { name: /sweep/ }).getAttribute('href')).toBe('/app/missions/sweep');
  expect(within(ours).getByText('Pick sweep.')).toBeTruthy();
  expect(within(theirs).getByRole('link', { name: /build/ }).getAttribute('href')).toBe('/app/missions/build');
  expect(document.body.textContent).toContain('.commodore/missions/');
});

test('without built-in missions the group says why, and one can still be written', async () => {
  const why = "Commodore isn't installed for this dock";
  server({ commodore_reason: why, built_in_reason: why });
  page();
  const theirs = await screen.findByRole('region', { name: /^built-in\b/i });
  expect(within(theirs).getByText(why, { exact: false })).toBeTruthy();
  fireEvent.click(await screen.findByRole('button', { name: write }), { detail: 1 });
  expect(await screen.findByRole('form', { name: /new mission/i })).toBeTruthy();
});

test('the detail shows every field and the procedure as markdown, and says an edit affects later runs only', async () => {
  server({ missions: [mission('sweep')] });
  page('sweep');
  const strong = await screen.findByText('first', { selector: 'strong' });
  const detail = strong.closest('main')!;
  for (const said of ['The issue and its comments.', 'implementer', 'reviewer', 'Every box is ticked.', 'One pull request.']) expect(detail.textContent).toContain(said);
  expect(detail.textContent).toMatch(/later runs/i);
  for (const name of ['Edit', 'Rename', 'Duplicate', 'Delete']) expect(screen.getByRole('button', { name })).toBeTruthy();
});

test('a built-in mission can only be duplicated', async () => {
  server({ built_in: [builtIn('build')] });
  page('build');
  expect(await screen.findByRole('button', { name: 'Duplicate' })).toBeTruthy();
  for (const name of ['Edit', 'Rename', 'Delete']) expect(screen.queryByRole('button', { name })).toBeNull();
});

test('on the phone the detail replaces the list, and an unknown name says so with a way back', async () => {
  server({ missions: [mission('sweep'), mission('tidy')] });
  const { unmount } = page('sweep', true);
  expect(await screen.findByText('first', { selector: 'strong' })).toBeTruthy();
  expect(screen.queryByText('Pick tidy.')).toBeNull();
  expect(screen.getByRole('link', { name: /back to missions/i }).getAttribute('href')).toBe('/app/missions');
  unmount();

  page('nobody', true);
  expect(await screen.findByText(/mission not found/i)).toBeTruthy();
  expect(screen.getByRole('link', { name: /back to missions/i })).toBeTruthy();
});

test('Duplicate opens the editor with the text and an empty name, and saving creates a new mission', async () => {
  const calls = server({ built_in: [builtIn('build')] });
  page('build');
  await click('Duplicate');
  const form = await screen.findByRole('form', { name: /new mission/i });
  expect(input(form, /^name/i).value).toBe('');
  expect(input(form, /pick me when/i).value).toBe('Pick build.');
  expect(input(form, /procedure/i).value).toBe('Do the **first** thing.');
  expect(calls).toEqual([]);

  type(input(form, /^name/i), 'our-build');
  save(form);
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0]).toMatchObject({ method: 'POST', path: LIST, body: { name: 'our-build', 'pick-me-when': 'Pick build.', 'task-force': ['implementer', 'reviewer'], checker: 'reviewer' } });
});

test('a new mission is written from the nine roles, and clearing a role clears the builder or checker that used it', async () => {
  const calls = server({});
  page();
  fireEvent.click(await screen.findByRole('button', { name: write }), { detail: 1 });
  const form = await screen.findByRole('form', { name: /new mission/i });
  for (const role of ROLES) expect(taskForce(form, role).checked).toBe(false);

  for (const role of ['implementer', 'reviewer', 'scribe']) fireEvent.click(taskForce(form, role));
  await waitFor(() => expect(options(input(form, /^builder/i))).toEqual(['implementer', 'reviewer', 'scribe']));
  pick(input(form, /^builder/i), 'implementer');
  await waitFor(() => expect(options(input(form, /^checker/i))).toContain('engineer'));
  expect(options(input(form, /^checker/i)).sort()).toEqual(['engineer', 'reviewer', 'scribe']);
  pick(input(form, /^checker/i), 'reviewer');

  fireEvent.click(taskForce(form, 'reviewer'));
  await waitFor(() => expect(input(form, /^checker/i).value).toBe(''));
  fireEvent.click(taskForce(form, 'implementer'));
  await waitFor(() => expect(input(form, /^builder/i).value).toBe(''));

  fireEvent.click(taskForce(form, 'implementer'));
  await waitFor(() => expect(options(input(form, /^builder/i))).toContain('implementer'));
  pick(input(form, /^builder/i), 'implementer');
  pick(input(form, /^checker/i), 'engineer');
  type(input(form, /^name/i), 'sweep');
  type(input(form, /pick me when/i), 'Pick sweep.');
  type(input(form, /source of truth/i), 'The issue.');
  type(input(form, /stop rule/i), 'Done.');
  type(input(form, /delivery/i), 'A pull request.');
  type(input(form, /procedure/i), 'Do it.');
  save(form);
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0].body).toMatchObject({ name: 'sweep', 'source-of-truth': 'The issue.', builder: 'implementer', checker: 'engineer', 'stop-rule': 'Done.', delivery: 'A pull request.', procedure: 'Do it.' });
  expect([...(calls[0].body!['task-force'] as string[])].sort()).toEqual(['implementer', 'scribe']);
});

test('each problem shows beside its field until that field changes, and what was typed stays', async () => {
  server({ missions: [mission('sweep')] }, () =>
    refusal(400, {
      error: 'pick-me-when is required',
      field: 'pick-me-when',
      problems: [
        { field: 'pick-me-when', message: 'pick-me-when is required' },
        { field: 'stop-rule', message: 'stop-rule is required' },
      ],
    }),
  );
  page('sweep');
  const form = await editForm('sweep');
  type(input(form, /pick me when/i), '');
  type(input(form, /delivery/i), 'Typed and kept.');
  save(form);
  await waitFor(() => expect(errorOf(input(form, /pick me when/i))).toContain('pick-me-when is required'));
  expect(errorOf(input(form, /stop rule/i))).toContain('stop-rule is required');
  expect(errorOf(input(form, /delivery/i))).toBeNull();
  expect(input(form, /delivery/i).value).toBe('Typed and kept.');

  type(input(form, /pick me when/i), 'Pick it.');
  await waitFor(() => expect(errorOf(input(form, /pick me when/i))).toBeNull());
  expect(errorOf(input(form, /stop rule/i))).toContain('stop-rule is required');
});

test('a taken name shows beside the name and offers nothing to reload', async () => {
  server({}, () => refusal(409, { error: 'sweep already exists', field: 'name' }));
  page();
  fireEvent.click(await screen.findByRole('button', { name: write }), { detail: 1 });
  const form = await screen.findByRole('form', { name: /new mission/i });
  type(input(form, /^name/i), 'sweep');
  save(form);
  await waitFor(() => expect(errorOf(input(form, /^name/i))).toContain('sweep already exists'));
  expect(input(form, /^name/i).value).toBe('sweep');
  expect(screen.queryByRole('button', { name: /load|reload/i })).toBeNull();
});

test('saving a mission that changed on disk keeps what was typed, and loads the current one only when asked', async () => {
  const state = { missions: [mission('sweep')] };
  const calls = server(state, (c) => (c.body?.revision === 'rev-sweep' ? stale() : undefined));
  page('sweep');
  const form = await editForm('sweep');
  type(input(form, /pick me when/i), 'My wording.');
  state.missions = [mission('sweep', { 'pick-me-when': 'Their wording.', revision: 'rev-theirs' })];
  save(form);
  expect((await screen.findByRole('alert')).textContent).toMatch(/changed/i);
  expect(input(form, /pick me when/i).value).toBe('My wording.');
  expect(calls[0]).toMatchObject({ method: 'PUT', path: `${LIST}/sweep`, body: { revision: 'rev-sweep', 'pick-me-when': 'My wording.' } });

  fireEvent.click(screen.getByRole('button', { name: /load|reload/i }), { detail: 1 });
  await waitFor(() => expect(input(screen.getByRole('form'), /pick me when/i).value).toBe('Their wording.'));
  save(screen.getByRole('form'));
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1].body).toMatchObject({ revision: 'rev-theirs' });
});

test('editing a mission with a field Commodore does not know says saving drops it', async () => {
  server({ missions: [mission('sweep'), mission('tidy')], warnings: [{ layer: 'fleet', file: 'sweep.md', code: 'unknown-field', field: 'owner', message: 'unknown field owner, ignored' }] });
  const { unmount } = page('sweep');
  expect((await editForm('sweep')).textContent).toMatch(/drop/i);
  unmount();

  page('tidy');
  expect((await editForm('tidy')).textContent).not.toMatch(/drop/i);
});

test('Rename sends the new name with the revision, and shows a refusal without closing', async () => {
  const calls = server({ missions: [mission('sweep')] }, (c) => (c.body?.to === 'build' ? refusal(409, { error: 'build is a built-in mission', field: 'name' }) : undefined));
  page('sweep');
  await click('Rename');
  const sheet = await screen.findByRole('dialog', { name: /rename sweep/i });
  type(within(sheet).getByLabelText(/new name/i), 'build');
  fireEvent.click(within(sheet).getByRole('button', { name: 'Rename' }), { detail: 1 });
  await waitFor(() => expect(sheet.textContent).toContain('build is a built-in mission'));
  expect(screen.getByRole('dialog', { name: /rename sweep/i })).toBeTruthy();
  type(within(sheet).getByLabelText(/new name/i), 'mop');
  const again = within(sheet).getByRole('button', { name: 'Rename' });
  await waitFor(() => expect(again.getAttribute('aria-busy')).not.toBe('true'));
  fireEvent.click(again, { detail: 1 });
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1]).toMatchObject({ method: 'POST', path: `${LIST}/sweep/rename`, body: { to: 'mop', revision: 'rev-sweep' } });
});

test('Delete asks in the page, says it cannot be undone, and sends the revision only on Confirm delete', async () => {
  const calls = server({ missions: [mission('sweep')] });
  const confirm = vi.fn();
  vi.stubGlobal('confirm', confirm);
  page('sweep');
  await click('Delete');
  expect(screen.getByText(/delete sweep\?.*can't be undone/i)).toBeTruthy();
  expect(calls).toEqual([]);
  await click('Confirm delete');
  await waitFor(() => expect(calls).toEqual([{ method: 'DELETE', path: `${LIST}/sweep`, body: { revision: 'rev-sweep' } }]));
  expect(confirm).not.toHaveBeenCalled();
});

const notice = async () => (await screen.findByText(/can't find any mission/i)).closest('[role="alert"]') as HTMLElement;
const row = (box: HTMLElement, file: string) => within(box).getByText(file).closest('li')!;

test('broken files are named with their rule above the missions that still list', async () => {
  server({ missions: [mission('sweep')], broken: [broken('half.md'), broken('build.md', { code: 'builtin-name', field: 'name', message: 'build is a built-in mission', ignored: true })] });
  page();
  const box = await notice();
  expect(row(box, 'half.md').textContent).toContain('stop-rule is required');
  expect(row(box, 'half.md').textContent).not.toMatch(/ignore/i);
  expect(row(box, 'build.md').textContent).toMatch(/commodore ignores it/i);
  expect(screen.getByRole('link', { name: /sweep/ })).toBeTruthy();
});

test('a folder with only ignored files does not claim Commodore finds nothing', async () => {
  server({ broken: [broken('build.md', { code: 'builtin-name', field: 'name', message: 'build is a built-in mission', ignored: true })] });
  page();
  expect(await screen.findByText(/commodore ignores it/i)).toBeTruthy();
  expect(screen.queryByText(/can't find any mission/i)).toBeNull();
});

test('a broken file whose fields can be read is fixed in the form', async () => {
  const calls = server({ broken: [broken('half.md')] });
  page();
  fireEvent.click(within(row(await notice(), 'half.md')).getByRole('button', { name: 'Edit' }), { detail: 1 });
  const form = await screen.findByRole('form', { name: /edit half/i });
  expect(input(form, /pick me when/i).value).toBe('Pick half.');
  type(input(form, /stop rule/i), 'Done.');
  save(form);
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0]).toMatchObject({ method: 'PUT', path: `${LIST}/broken/half.md`, body: { revision: 'rev-half.md', name: 'half', 'stop-rule': 'Done.' } });
});

test('a broken file whose fields cannot be read is fixed as raw text, and keeps the text when the save is refused', async () => {
  const text = '# just prose\n\nno frontmatter\n';
  const calls = server({ broken: [broken('Prose.md', { code: 'bad-frontmatter', field: null, message: 'no frontmatter', fields: null, text })] }, () => refusal(400, { error: 'name is required', field: 'name' }));
  page();
  fireEvent.click(within(row(await notice(), 'Prose.md')).getByRole('button', { name: 'Edit' }), { detail: 1 });
  const form = await screen.findByRole('form', { name: /edit prose/i });
  const raw = within(form).getByRole('textbox') as HTMLTextAreaElement;
  expect(raw.value).toBe(text);
  expect(within(form).queryByRole('checkbox')).toBeNull();
  type(raw, `${text}more\n`);
  save(form);
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0]).toEqual({ method: 'PUT', path: `${LIST}/broken/Prose.md`, body: { text: `${text}more\n`, revision: 'rev-Prose.md' } });
  await waitFor(() => expect(form.textContent).toContain('name is required'));
  expect(raw.value).toBe(`${text}more\n`);
});

test('a file that cannot be read offers Delete only, with its null revision', async () => {
  const calls = server({ broken: [broken('locked.md', { code: 'unreadable', field: null, message: 'cannot be read', fields: null, text: null, revision: null })] });
  page();
  const locked = row(await notice(), 'locked.md');
  expect(within(locked).queryByRole('button', { name: 'Edit' })).toBeNull();
  fireEvent.click(within(locked).getByRole('button', { name: 'Delete' }), { detail: 1 });
  expect(screen.getByText(/can't be undone/i)).toBeTruthy();
  expect(calls).toEqual([]);
  await click('Confirm delete');
  await waitFor(() => expect(calls).toEqual([{ method: 'DELETE', path: `${LIST}/broken/locked.md`, body: { revision: null } }]));
});

test('a refused delete of a changed file says so and removes nothing from the page', async () => {
  server({ missions: [mission('sweep')] }, stale);
  page('sweep');
  await click('Delete');
  await click('Confirm delete');
  expect((await screen.findByRole('alert')).textContent).toMatch(/changed/i);
  expect(screen.getByText('first', { selector: 'strong' })).toBeTruthy();
});

test('after a new mission is saved the page opens it', async () => {
  const state = { missions: [] as unknown[] };
  server(state, () => {
    state.missions = [mission('mop')];
    return refusal(201, { name: 'mop', revision: 'rev-mop' });
  });
  page();
  fireEvent.click(await screen.findByRole('button', { name: write }), { detail: 1 });
  save(await screen.findByRole('form', { name: /new mission/i }));
  await waitFor(() => expect(loc.value.path).toBe('/app/missions/mop'));
});

test('a fleet with two docks reads and writes against the dock picked', async () => {
  const calls = server({ missions: [mission('sweep')] });
  const docks = [...fleet.docks, { harness: 'codex', models: [], models_source: 'built_in' }];
  page('sweep', false, { ...fleet, docks } as Fleet);
  await screen.findByText('first', { selector: 'strong' });
  pick(screen.getByLabelText('Dock'), 'codex');
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.map((c) => c[0])).toContain(`${LIST}?harness=codex`));
  await click('Delete');
  await click('Confirm delete');
  await waitFor(() => expect(calls.map((c) => c.path)).toEqual([`${LIST}/sweep?harness=codex`]));
});

const twoDocks = { ...fleet, docks: [...fleet.docks, { harness: 'codex', models: [], models_source: 'built_in' }] } as unknown as Fleet;
const staleThenLoad = async (form: HTMLElement) => {
  save(form);
  fireEvent.click(await within(form).findByRole('button', { name: /load the current/i }), { detail: 1 });
};
const editBroken = async (file: string) => {
  fireEvent.click(within(row(await notice(), file)).getByRole('button', { name: 'Edit' }), { detail: 1 });
  return screen.findByRole('form', { name: new RegExp(`edit ${file.replace(/\.md$/, '')}`, 'i') });
};

test('loading the current one after the file is gone keeps the typed text and says so', async () => {
  const state = { missions: [mission('sweep')] };
  server(state, stale);
  page('sweep');
  const form = await editForm('sweep');
  type(input(form, /pick me when/i), 'My wording.');
  state.missions = [];
  await staleThenLoad(form);
  await waitFor(() => expect(form.textContent).toContain('The file is gone.'));
  expect(screen.getByRole('form', { name: /edit sweep/i })).toBe(form);
  expect(input(form, /pick me when/i).value).toBe('My wording.');
});

test('loading the current one of a file that now breaks a rule keeps the typed text and shows the rule', async () => {
  const state = { missions: [mission('sweep')], broken: [] as unknown[] };
  server(state, stale);
  page('sweep');
  const form = await editForm('sweep');
  type(input(form, /pick me when/i), 'My wording.');
  state.missions = [];
  state.broken = [broken('sweep.md')];
  await staleThenLoad(form);
  await waitFor(() => expect(form.textContent).toContain('stop-rule is required'));
  expect(input(form, /pick me when/i).value).toBe('My wording.');
});

test('a broken file that was fixed on disk is loaded, and saved over it', async () => {
  const state = { missions: [] as unknown[], broken: [broken('half.md')] as unknown[] };
  const calls = server(state, (c) => (c.body?.revision === 'rev-half.md' ? stale() : undefined));
  page();
  const form = await editBroken('half.md');
  state.broken = [];
  state.missions = [mission('half', { 'pick-me-when': 'Their wording.', revision: 'rev-theirs' })];
  await staleThenLoad(form);
  await waitFor(() => expect(input(form, /pick me when/i).value).toBe('Their wording.'));
  save(form);
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1]).toMatchObject({ path: `${LIST}/broken/half.md`, body: { revision: 'rev-theirs' } });
});

test('loading the current one of a broken file that is gone keeps the typed text and says so', async () => {
  const state = { broken: [broken('half.md')] as unknown[] };
  server(state, stale);
  page();
  const form = await editBroken('half.md');
  type(input(form, /delivery/i), 'Typed and kept.');
  state.broken = [];
  await staleThenLoad(form);
  await waitFor(() => expect(form.textContent).toContain('The file is gone.'));
  expect(input(form, /delivery/i).value).toBe('Typed and kept.');
});

test('deleting the broken file being edited closes its editor', async () => {
  const state = { broken: [broken('half.md')] as unknown[] };
  server(state, () => {
    state.broken = [];
    return undefined;
  });
  page();
  await editBroken('half.md');
  const box = await notice();
  fireEvent.click(within(row(box, 'half.md')).getByRole('button', { name: 'Delete' }), { detail: 1 });
  await click('Confirm delete');
  await waitFor(() => expect(screen.queryByRole('form')).toBeNull());
});

const switchDock = async () => {
  pick(screen.getByLabelText('Dock'), 'codex');
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.map((c) => c[0])).toContain(`${LIST}?harness=codex`));
};

test.each([
  ['a new mission', async () => {
    fireEvent.click(await screen.findByRole('button', { name: write }), { detail: 1 });
    return screen.findByRole('form', { name: /new mission/i });
  }, null, `${LIST}?harness=codex`],
  ['an edit', () => editForm('sweep'), 'sweep', `${LIST}/sweep?harness=codex`],
  ['a broken file', () => editBroken('half.md'), null, `${LIST}/broken/half.md?harness=codex`],
] as const)('picking another dock keeps what was typed in %s, and saves through it', async (_, open, name, path) => {
  const calls = server({ missions: [mission('sweep')], broken: path.includes('/broken/') ? [broken('half.md')] : [] });
  page(name, false, twoDocks);
  const form = await open();
  type(input(form, /delivery/i), 'Typed and kept.');
  await switchDock();
  expect(input(screen.getByRole('form'), /delivery/i).value).toBe('Typed and kept.');
  save(screen.getByRole('form'));
  await waitFor(() => expect(calls.map((c) => c.path)).toEqual([path]));
});

test('Add mission after Duplicate opens a blank form', async () => {
  server({ built_in: [builtIn('build')] });
  page('build');
  await click('Duplicate');
  await screen.findByRole('form', { name: /new mission/i });
  await click('Add mission');
  await waitFor(() => expect(input(screen.getByRole('form', { name: /new mission/i }), /pick me when/i).value).toBe(''));
});

const KEEPS = 'Saving keeps only the fields shown here. Anything else in the frontmatter is removed.';

test('a broken file edited as fields names the file, shows its problem and says what saving removes', async () => {
  server({ broken: [broken('half.md')] });
  page(null, true);
  const form = await editBroken('half.md');
  expect(form.textContent).toContain(KEEPS);
  expect(form.textContent).toContain('half.md');
  expect(errorOf(input(form, /stop rule/i))).toContain('stop-rule is required');
});

test('a broken file edited as text names the file and says nothing about fields', async () => {
  server({ broken: [broken('Prose.md', { code: 'bad-frontmatter', field: null, message: 'no frontmatter', fields: null })] });
  page();
  const form = await editBroken('Prose.md');
  expect(form.textContent).toContain('Prose.md');
  expect(form.textContent).toContain('no frontmatter');
  expect(form.textContent).not.toContain(KEEPS);
});

const refusedOn = (field: string) => () => refusal(400, { error: 'refused', field, problems: [{ field, message: `${field} is wrong` }] });

test('a refused save moves focus to the first field with a problem, again each time', async () => {
  server({ missions: [mission('sweep')] }, refusedOn('stop-rule'));
  page('sweep');
  const form = await editForm('sweep');
  save(form);
  await waitFor(() => expect(document.activeElement).toBe(input(form, /stop rule/i)));
  input(form, /delivery/i).focus();
  await waitFor(() => expect(within(form).getByRole('button', { name: 'Save' }).getAttribute('aria-busy')).not.toBe('true'));
  save(form);
  await waitFor(() => expect(document.activeElement).toBe(input(form, /stop rule/i)));
});

test('a task force problem moves focus to the first role', async () => {
  server({ missions: [mission('sweep')] }, refusedOn('task-force'));
  page('sweep');
  const form = await editForm('sweep');
  save(form);
  await waitFor(() => expect(document.activeElement).toBe(taskForce(form, 'implementer')));
});

test('a refusal with no field to show it moves focus to the alert', async () => {
  server({ broken: [broken('Prose.md', { code: 'bad-frontmatter', field: null, message: 'no frontmatter', fields: null })] }, refusedOn('name'));
  page();
  const form = await editBroken('Prose.md');
  save(form);
  await waitFor(() => expect(document.activeElement?.textContent).toContain('name is wrong'));
  expect(document.activeElement?.getAttribute('role')).toBe('alert');
});

test('a stale save moves focus to the alert', async () => {
  server({ missions: [mission('sweep')] }, stale);
  page('sweep');
  const form = await editForm('sweep');
  save(form);
  await waitFor(() => expect(document.activeElement?.getAttribute('role')).toBe('alert'));
  expect(document.activeElement?.textContent).toMatch(/changed on disk/i);
});

test('a stale delete whose reload fails does not claim to show the current one', async () => {
  server({ missions: [mission('sweep')] }, () => {
    vi.stubGlobal('fetch', vi.fn(async () => refusal(500, { error: 'no disk' })));
    return stale();
  });
  page('sweep');
  await click('Delete');
  await click('Confirm delete');
  expect(await screen.findByText(/changed on disk/i)).toBeTruthy();
  expect(screen.queryByText(/now shows the current one/i)).toBeNull();
});
