// A refused Keep of a proposed mission: when the Peek offers the editor, and what saving and canceling there send.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { pinnedPeek } from './riskPin';
import { go } from './router';
import { inboxItems, ships } from './shipsLink';
import { loadStations } from './stations';
import { SELF, STUDIO } from './testStations';

// A button's pending key outlives its test, so each test gets its own item id.
let seq = 0;
let id: string;
let posts: { path: string; body: Record<string, unknown> }[];
let replies: Response[];
let stations: { id: string; name: string; missing?: string[] }[];

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const TEXT = '---\nname: docs-sweep\n---\nSweep the docs.\n';
const fields = {
  name: 'docs-sweep',
  'pick-me-when': 'Pick for stale docs.',
  'source-of-truth': 'The issue.',
  'task-force': ['implementer', 'reviewer'],
  builder: 'implementer',
  checker: 'reviewer',
  'stop-rule': '',
  delivery: 'A pull request.',
  procedure: 'Sweep the docs.',
};
const refusal = (over: Record<string, unknown> = {}) =>
  json({ error: "this mission can't be kept: stop-rule is required; nothing was changed", code: 'editable', field: 'stop-rule', problems: [{ field: 'stop-rule', message: 'stop-rule is required' }], fields, ...over }, 409);

beforeEach(() => {
  id = `mission-peek-${++seq}`;
  posts = [];
  replies = [];
  stations = [];
  ships.value = [];
  inboxItems.value = [];
  pinnedPeek.value = '';
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] } as unknown as Fleet];
  go('/app/inbox', '?fleet=zulu');
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      if (path === '/api/v1/stations') return json({ self: { id: SELF, name: 'MacBook Pro' }, stations });
      if (init.method !== 'POST') return json({}, 404);
      posts.push({ path, body: (init.body ? JSON.parse(String(init.body)) : {}) as Record<string, unknown> });
      return replies.shift() ?? json({ answered: id, file_written: true, name: 'night-sweep' });
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const entry = (station?: string, text = TEXT) =>
  ({
    key: `item:_admiral/${id}`,
    type: 'item',
    station,
    session: '_admiral',
    id,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Westwind', color: '#336699' },
    item: { id, kind: 'mission', name: 'Admiral', title: 'A proposed mission', mission: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', name: 'docs-sweep', scope: 'fleet', repo: '', text } },
  }) as unknown as Entry;

const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }), { detail: 1 });
const keep = () => {
  press('Keep');
  press('Keep docs-sweep');
};
const openEditor = async () => {
  keep();
  fireEvent.click(await screen.findByRole('button', { name: 'Open in editor' }), { detail: 1 });
  const dialog = await screen.findByRole('dialog');
  return { dialog, form: within(dialog).getByRole('button', { name: 'Save' }).closest('form')! };
};
const input = (form: HTMLElement, label: RegExp) => within(form).getByLabelText(label) as HTMLInputElement;
const type = (el: HTMLElement, value: string) => fireEvent.input(el, { target: { value } });
const errorOf = (el: HTMLElement) => (el.getAttribute('aria-invalid') === 'true' ? document.getElementById(el.getAttribute('aria-describedby')!)!.textContent : null);
const save = (form: HTMLElement) => fireEvent.click(within(form).getByRole('button', { name: 'Save' }), { detail: 1 });
const answers = () => screen.queryAllByRole('button', { name: /^(Keep|Drop|Remove)/ });

test('a refused Keep offers the editor, filled from the proposal with each problem beside its field', async () => {
  replies = [refusal()];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  const { dialog, form } = await openEditor();

  expect(input(form, /^name/i).value).toBe('docs-sweep');
  expect(input(form, /pick me when/i).value).toBe('Pick for stale docs.');
  expect(input(form, /procedure/i).value).toBe('Sweep the docs.');
  expect(errorOf(input(form, /stop rule/i))).toBe('stop-rule is required');
  expect(document.activeElement).toBe(input(form, /stop rule/i));
  expect(within(dialog).getAllByText(/stop-rule is required/)).toHaveLength(1);
  expect(posts.map((p) => p.body)).toEqual([{ decision: 'keep' }]);
});

test('saving keeps the edited mission under its new name, and a refused save keeps what was typed', async () => {
  replies = [refusal(), json({ error: 'this fleet already has a file night-sweep.md', field: 'name' }, 409)];
  const fold = vi.fn();
  render(<Peek entry={entry()} fold={fold} />);
  const { form } = await openEditor();

  type(input(form, /^name/i), 'night-sweep');
  type(input(form, /stop rule/i), 'CI is green.');
  save(form);
  await waitFor(() => expect(errorOf(input(form, /^name/i))).toBe('this fleet already has a file night-sweep.md'));
  expect(input(form, /stop rule/i).value).toBe('CI is green.');
  expect(document.activeElement).toBe(input(form, /^name/i));
  expect(fold).not.toHaveBeenCalled();

  save(form);
  await waitFor(() => expect(fold).toHaveBeenCalledWith('Kept mission night-sweep'));
  expect(pinnedPeek.value).toBe('');
  expect(posts.at(-1)).toEqual({ path: `/api/v1/inbox/_admiral/${id}/mission`, body: { decision: 'edit', ...fields, name: 'night-sweep', 'stop-rule': 'CI is green.' } });
});

test('every problem of a refused Keep is marked beside its field', async () => {
  replies = [refusal({ problems: [{ field: 'stop-rule', message: 'stop-rule is required' }, { field: 'delivery', message: 'delivery is too long' }] })];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  const { form } = await openEditor();
  expect(errorOf(input(form, /stop rule/i))).toBe('stop-rule is required');
  expect(errorOf(input(form, /delivery/i))).toBe('delivery is too long');
});

test('a refused name is marked beside Name', async () => {
  const said = 'this fleet already has a mission docs-sweep with other text';
  replies = [refusal({ error: said, field: 'name', problems: undefined, fields: { ...fields, 'stop-rule': 'CI is green.' } })];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  const { form } = await openEditor();
  expect(errorOf(input(form, /^name/i))).toBe(said);
});

test('a proposal whose frontmatter cannot be read is edited as text', async () => {
  replies = [refusal({ fields: null, field: undefined, problems: [{ field: '', message: 'line 1 is not ---' }] })];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  const { dialog, form } = await openEditor();

  expect(input(form, /file text/i).value).toBe(TEXT);
  expect(document.activeElement).toBe(within(dialog).getByText('line 1 is not ---').closest('[role="alert"]'));
  type(input(form, /file text/i), 'fixed\n');
  save(form);
  await waitFor(() => expect(posts.at(-1)!.body).toEqual({ decision: 'edit', text: 'fixed\n' }));
});

test('while the editor is open the Peek stays and its answers are hidden, and Cancel returns to the open item', async () => {
  replies = [refusal()];
  const fold = vi.fn();
  render(<Peek entry={entry()} fold={fold} />);
  const { form } = await openEditor();
  expect(pinnedPeek.value).toBe(`item:_admiral/${id}`);
  expect(answers()).toEqual([]);

  fireEvent.click(within(form).getByRole('button', { name: 'Cancel' }), { detail: 1 });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(pinnedPeek.value).toBe('');
  expect(answers().length).toBeGreaterThan(0);
  expect(posts.map((p) => p.body)).toEqual([{ decision: 'keep' }]);
  expect(fold).not.toHaveBeenCalled();
});

test("another station's refused Keep is edited and saved there", async () => {
  stations = [{ id: STUDIO, name: 'Studio' }];
  await loadStations();
  replies = [refusal()];
  render(<Peek entry={entry(STUDIO)} fold={vi.fn()} />);
  const { form } = await openEditor();
  save(form);
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1].path).toBe(`/api/v1/stations/${STUDIO}/inbox/_admiral/${id}/mission`);
});

test('no editor is offered for a refusal it cannot fix, or for a station without missions', async () => {
  // The first render is the control: the same refusal does offer it here.
  replies = [refusal()];
  const here = render(<Peek entry={entry()} fold={vi.fn()} />);
  keep();
  expect(await screen.findByRole('button', { name: 'Open in editor' })).toBeTruthy();
  here.unmount();

  id = `${id}-gone`;
  replies = [json({ error: 'the fleet is gone' }, 409)];
  const gone = render(<Peek entry={entry()} fold={vi.fn()} />);
  keep();
  expect((await screen.findByRole('alert')).textContent).toContain('the fleet is gone');
  expect(screen.queryByRole('button', { name: 'Open in editor' })).toBeNull();
  gone.unmount();

  id = `${id}-old`;
  stations = [{ id: STUDIO, name: 'Studio', missing: ['missions'] }];
  await loadStations();
  replies = [refusal()];
  render(<Peek entry={entry(STUDIO)} fold={vi.fn()} />);
  keep();
  expect((await screen.findByRole('alert')).textContent).toContain('stop-rule is required');
  expect(screen.queryByRole('button', { name: 'Open in editor' })).toBeNull();
});

const NOTE = 'Saving keeps only the fields shown here. Anything else in the frontmatter is removed.';

test.each([
  ['fields', {}, true],
  ['text', { fields: null, field: undefined, problems: [{ field: '', message: 'line 1 is not ---' }] }, false],
])('the editor of a proposal with hidden characters says so, as %s', async (_, over, keepsFields) => {
  replies = [refusal(over)];
  render(<Peek entry={entry(undefined, `${TEXT}\u200B`)} fold={vi.fn()} />);
  const { form } = await openEditor();
  expect(within(form).getByText('This mission has 1 hidden characters.')).toBeTruthy();
  expect(!!within(form).queryByText(NOTE)).toBe(keepsFields);
});

test('leaving the Peek with the editor open releases it', async () => {
  replies = [refusal()];
  const peek = render(<Peek entry={entry()} fold={vi.fn()} />);
  await openEditor();
  expect(pinnedPeek.value).toBe(`item:_admiral/${id}`);
  peek.unmount();
  // An unmounted effect is cleaned up after the next paint.
  await waitFor(() => expect(pinnedPeek.value).toBe(''));
});

test('a refused Keep takes the focus to its reason, right before the editor it offers, each time', async () => {
  replies = [refusal(), refusal()];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  keep();
  const open = await screen.findByRole('button', { name: 'Open in editor' });
  const reason = screen.getByRole('alert');
  expect(reason.textContent).toContain('stop-rule is required');
  expect(document.activeElement).toBe(reason);
  expect(reason.nextElementSibling!.contains(open)).toBe(true);

  (document.activeElement as HTMLElement).blur();
  // A button ignores taps until its spinner has gone.
  await waitFor(() => expect(screen.getByRole('button', { name: 'Keep docs-sweep' }).getAttribute('aria-busy')).toBeNull());
  press('Keep docs-sweep');
  await waitFor(() => expect(posts).toHaveLength(2));
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('alert')));
});

test('a refused Drop takes the focus to its reason, under its confirmation', async () => {
  replies = [json({ error: 'the inbox cannot be written' }, 500)];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  press('Drop');
  const confirm = screen.getByRole('button', { name: 'Drop docs-sweep' });
  expect(confirm.closest('.confirm')!.textContent).toContain('You can restore it from Dropped on Missions.');
  fireEvent.click(confirm, { detail: 1 });
  const reason = await screen.findByRole('alert');
  expect(document.activeElement).toBe(reason);
  expect(reason.previousElementSibling!.contains(screen.getByRole('button', { name: 'Drop docs-sweep' }))).toBe(true);
});

test('a refused Remove of a mission says why once', async () => {
  replies = [json({ error: 'the inbox cannot be written' }, 500)];
  render(<Peek entry={entry()} fold={vi.fn()} />);
  press('Remove from inbox');
  press('Remove');
  expect(await screen.findAllByText('the inbox cannot be written')).toHaveLength(1);
});
