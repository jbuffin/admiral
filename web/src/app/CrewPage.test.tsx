import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { CrewPage } from './CrewPage';
import { fleets } from './fleets';
import { go, loc } from './router';
import { inboxItems } from './shipsLink';

const start = { value: loc.value, url: location.href };

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  fleets.value = [];
  inboxItems.value = [];
  loc.value = start.value;
  history.replaceState({}, '', start.url);
});

const listed = (harness: string, models: string[], models_source: 'listed' | 'built_in' = 'listed') => ({ harness, models, models_source });
const fleet = { key: 'zulu', name: 'Zulu', docks: [listed('claude', ['sonnet', 'opus'])] } as unknown as Fleet;
const twoDocks = { key: 'zulu', name: 'Zulu', docks: [listed('claude', ['opus', 'sonnet', 'fable']), listed('codex', ['gpt-5.4', 'gpt-5.4-mini'])] } as unknown as Fleet;

const member = (name: string, pick: string, over: Record<string, unknown> = {}) => ({ name, role: 'scribe', 'based-on': null, skills: [], model: null, harness: null, 'pick-me-when': pick, instructions: '', layer: 'fleet', customized: false, notes: { fleet: [], repos: {} }, ...over });

interface Call {
  method: string;
  path: string;
  body?: Record<string, unknown>;
}

// A fake crew API: GET serves `state`, every other request is recorded and answered by `reply`.
function server(state: { members: unknown[]; unclaimed?: unknown[]; commodore_reason?: string; tidy?: () => unknown }, reply: (c: Call) => Response | Promise<Response> | undefined = () => undefined) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const c: Call = { method, path, body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined };
      if (method === 'GET' && state.tidy && path.endsWith('/notes/change')) return new Response(JSON.stringify({ change: null, tidy: state.tidy() }));
      if (method === 'GET' && path.startsWith('/api/v1/fleets/zulu/crew')) return new Response(JSON.stringify({ harness: 'claude', members: state.members, unclaimed: state.unclaimed ?? [], commodore_reason: state.commodore_reason }));
      if (method === 'GET') return new Response(JSON.stringify({ skills: [] }));
      calls.push(c);
      return reply(c) ?? new Response('{}');
    }),
  );
  return calls;
}

// A button keeps its spinner for a moment after its request settles, and ids repeat between tests, so a click right after another test's Draft would be ignored.
const whenIdle = (b: HTMLElement) => waitFor(() => expect(b.getAttribute('aria-busy')).not.toBe('true'));

const page = (name: string | null = null, phone = false, of: Fleet = fleet) => render(<CrewPage fleet={of} name={name} title phone={phone} />);

test('the crew is listed by layer, Fleet first, a customized built-in once and marked, a harness lock with its flag', async () => {
  server({
    members: [
      member('ada', 'Pick for parser work.', { harness: 'codex' }),
      member('mate', 'Pick for a sharper review.', { customized: true }),
      member('scout', 'Pick for the log.', { layer: 'built-in' }),
    ],
  });
  page();
  const fleetGroup = await screen.findByRole('region', { name: /^Fleet\b/ });
  const builtIn = screen.getByRole('region', { name: /^Built-in\b/ });
  expect(fleetGroup.compareDocumentPosition(builtIn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  const rowOf = (g: HTMLElement, pick: string) => within(g).getByText(pick).closest('li')!;
  expect(within(rowOf(fleetGroup, 'Pick for a sharper review.')).getByText('customized')).toBeTruthy();
  expect(within(rowOf(fleetGroup, 'Pick for parser work.')).queryByText('customized')).toBeNull();
  expect(within(builtIn).queryByText('Pick for a sharper review.')).toBeNull();
  expect(within(rowOf(fleetGroup, 'Pick for parser work.')).getByRole('img', { name: 'runs on codex' })).toBeTruthy();
  expect(within(rowOf(builtIn, 'Pick for the log.')).queryByRole('img')).toBeNull();
  expect(screen.queryByRole('region', { name: /^Unclaimed notes/ })).toBeNull();
  expect(within(fleetGroup).getByRole('link', { name: /ada/ }).getAttribute('href')).toBe('/app/crew/ada');
});

test("a crew member's instructions field renders as markdown", async () => {
  server({ members: [member('ada', 'Pick for parser work.', { instructions: 'Use **pnpm** and `make check`.' })] });
  page('ada', true);
  const strong = await screen.findByText('pnpm', { selector: 'strong' });
  expect(strong.closest('dd')!.querySelector('code')!.textContent).toBe('make check');
  expect(strong.closest('dd')!.textContent).not.toContain('**');
});

test('on the phone the detail replaces the list, and an unknown name says so with a way back', async () => {
  server({ members: [member('ada', 'Pick for parser work.', { instructions: 'Work as ada.' }), member('bosun', 'Pick for rigging.')] });
  const { unmount } = page('ada', true);
  expect(await screen.findByText('Work as ada.')).toBeTruthy();
  expect(screen.queryByText('Pick for rigging.')).toBeNull();
  expect(screen.getByRole('link', { name: /back to crew/i }).getAttribute('href')).toBe('/app/crew');
  unmount();

  page('nobody', true);
  expect(await screen.findByText('Member not found.')).toBeTruthy();
  expect(screen.getByRole('link', { name: /back to crew/i })).toBeTruthy();
});

test('Customize for this fleet posts once and the built-in moves under Fleet with its notes', async () => {
  const state = { members: [member('scout', 'Pick for the log.', { layer: 'built-in', notes: { fleet: ['scout keeps the log short'], repos: {} } })] };
  const calls = server(state, (c) => {
    if (c.path.endsWith('/members/scout/customize')) state.members = [member('scout', 'Pick for the log.', { customized: true, notes: { fleet: ['scout keeps the log short'], repos: {} } })];
    return undefined;
  });
  page('scout');
  expect(await screen.findByText('scout keeps the log short')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Customize for this fleet' }));
  await waitFor(() => expect(within(screen.getByRole('region', { name: /^Fleet\b/ })).getByText('customized')).toBeTruthy());
  expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['POST /api/v1/fleets/zulu/crew/members/scout/customize']);
  expect(screen.getByText('scout keeps the log short')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Customize for this fleet' })).toBeNull();
});

test('an edit saves the changed pick-me-when, and a refused save shows the server message beside the field and keeps what was typed', async () => {
  const state = { members: [member('ada', 'Pick for parser work.', { skills: ['tdd'] })] };
  const calls = server(state, (c) => {
    if (c.method === 'PUT' && c.body?.['pick-me-when'] === '') return new Response(JSON.stringify({ error: 'pick-me-when is required', field: 'pick-me-when' }), { status: 400 });
    if (c.method === 'PUT') state.members = [member('ada', String(c.body?.['pick-me-when']), { skills: c.body?.skills })];
    return undefined;
  });
  page('ada');
  fireEvent.click(await screen.findByRole('button', { name: 'Edit', exact: true } as never));
  const pick = (await screen.findByLabelText(/pick me when/i)) as HTMLInputElement;

  fireEvent.input(pick, { target: { value: '' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(pick.getAttribute('aria-invalid')).toBe('true'));
  expect(pick.getAttribute('aria-describedby')).toBeTruthy();
  expect(document.getElementById(pick.getAttribute('aria-describedby')!)!.textContent).toContain('pick-me-when is required');
  expect(pick.value).toBe('');
  expect(screen.getByRole('form', { name: /edit ada/i })).toBeTruthy();

  fireEvent.input(pick, { target: { value: 'Pick for grammar work.' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(screen.queryByRole('form', { name: /edit ada/i })).toBeNull());
  expect(screen.getAllByText('Pick for grammar work.').length).toBeGreaterThan(0);
  const put = calls.filter((c) => c.method === 'PUT').pop()!;
  expect(put.path).toBe('/api/v1/fleets/zulu/crew/members/ada');
  expect(put.body).toMatchObject({ role: 'scribe', 'pick-me-when': 'Pick for grammar work.', skills: ['tdd'] });
});

test('Rename shows the server refusal in the sheet and keeps it open; Carry notes is off until checked and is what is sent', async () => {
  const state = { members: [member('dory', 'Pick for small jobs.'), member('ada', 'Pick for parser work.')] };
  const calls = server(state, (c) => (c.body?.to === 'ada' ? new Response(JSON.stringify({ error: 'ada already exists' }), { status: 409 }) : undefined));
  page('dory');
  const open = await screen.findByRole('button', { name: 'Rename', exact: true } as never);
  await whenIdle(open);
  fireEvent.click(open);
  const sheet = await screen.findByRole('dialog', { name: /rename dory/i });
  const carry = within(sheet).getByRole('checkbox', { name: 'Carry notes' }) as HTMLInputElement;
  expect(carry.checked).toBe(false);
  expect(sheet.textContent).toMatch(/unchecked leaves the notes under Unclaimed/i);

  fireEvent.input(within(sheet).getByLabelText(/new name/i), { target: { value: 'ada' } });
  fireEvent.click(within(sheet).getByRole('button', { name: 'Rename', exact: true } as never));
  expect((await within(sheet).findByRole('alert')).textContent).toBe('ada already exists');
  expect(screen.getByRole('dialog', { name: /rename dory/i })).toBeTruthy();

  fireEvent.input(within(sheet).getByLabelText(/new name/i), { target: { value: 'steward' } });
  fireEvent.click(carry);
  fireEvent.click(within(sheet).getByRole('button', { name: 'Rename', exact: true } as never));
  await waitFor(() => expect(screen.queryByRole('dialog', { name: /rename dory/i })).toBeNull());
  expect(calls.map((c) => c.body)).toEqual([
    { to: 'ada', carry_notes: false },
    { to: 'steward', carry_notes: true },
  ]);
});

test('Delete asks in the page first and removes the member only on Confirm delete', async () => {
  const calls = server({ members: [member('dory', 'Pick for small jobs.')] });
  const confirm = vi.fn();
  vi.stubGlobal('confirm', confirm);
  page('dory');
  fireEvent.click(await screen.findByRole('button', { name: 'Delete', exact: true } as never));
  expect(screen.getByText(/Delete dory\? Its notes stay under Unclaimed\./)).toBeTruthy();
  expect(calls).toEqual([]);
  fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }));
  await waitFor(() => expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['DELETE /api/v1/fleets/zulu/crew/members/dory']));
  expect(confirm).not.toHaveBeenCalled();
});

test('a note edits inline keeping its stamp out of the text, moves to another scope, and deletes', async () => {
  const stamped = '2026-11-10 (run-b): ada keeps handlers thin';
  const state = { members: [member('ada', 'Pick for parser work.', { notes: { fleet: ['ada reads the grammar first'], repos: { 'acme/api': [stamped, 'ada runs make check'] } } })] };
  const calls = server(state);
  page('ada');
  const scope = async (name: RegExp) => await screen.findByRole('region', { name });
  const note = async (text: string) => (await screen.findByText(text, { exact: false })).closest('li.crew-note')! as HTMLElement;

  fireEvent.click(within(await note('ada keeps handlers thin')).getByRole('button', { name: 'Edit note' }));
  const text = screen.getByRole('textbox', { name: 'Note text' }) as HTMLTextAreaElement;
  expect(text.value).toBe('ada keeps handlers thin');
  fireEvent.input(text, { target: { value: 'ada keeps handlers thin and typed' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save', exact: true } as never));
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0]).toMatchObject({ method: 'POST', path: '/api/v1/fleets/zulu/crew/notes', body: { member: 'ada', op: 'edit', scope: 'repo', repo: 'acme/api', note: stamped, text: 'ada keeps handlers thin and typed' } });

  fireEvent.click(within(await note('ada reads the grammar first')).getByRole('button', { name: 'Move note' }));
  fireEvent.change(screen.getByRole('combobox', { name: 'Move to' }), { target: { value: 'repo:acme/api' } });
  fireEvent.click(screen.getByRole('button', { name: 'Move', exact: true } as never));
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1].body).toMatchObject({ op: 'move', scope: 'fleet', note: 'ada reads the grammar first', to: { scope: 'repo', repo: 'acme/api' } });

  fireEvent.click(within(await note('ada runs make check')).getByRole('button', { name: 'Delete note' }));
  await waitFor(() => expect(calls).toHaveLength(3));
  expect(calls[2].body).toMatchObject({ op: 'delete', scope: 'repo', repo: 'acme/api', note: 'ada runs make check' });
  expect(await scope(/^This fleet\b/)).toBeTruthy();
});

test('notes left by a renamed member wait under Unclaimed, and deleting the last one removes the section', async () => {
  const state = { members: [member('boatswain', 'Pick for rigging.')], unclaimed: [{ member: 'bosun', notes: { fleet: ['bosun ties a bowline'], repos: {} } }] as unknown[] };
  server(state, (c) => {
    if (c.body?.op === 'delete') state.unclaimed = [];
    return undefined;
  });
  page();
  const unclaimed = await screen.findByRole('region', { name: /^Unclaimed notes\b/ });
  expect(unclaimed.textContent).toContain('bosun');
  fireEvent.click(within(unclaimed).getByRole('button', { name: 'Delete note' }));
  await waitFor(() => expect(screen.queryByRole('region', { name: /^Unclaimed notes\b/ })).toBeNull());
});

const modelSelect = () => screen.getByLabelText('Model') as HTMLSelectElement;
const modelOptions = () => within(modelSelect()).getAllByRole('option').map((o) => o.textContent);
const editing = async (name: string, of: Fleet = twoDocks) => {
  page(name, false, of);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit', exact: true } as never));
  await screen.findByLabelText(/pick me when/i);
};

test("the editor's Model list follows the member's Harness field, and the page's dock when Harness is none", async () => {
  server({ members: [member('ada', 'Pick for parser work.', { harness: 'codex' })] });
  await editing('ada');
  expect(modelOptions()).toEqual(['Default', 'gpt-5.4', 'gpt-5.4-mini', 'Other…']);

  fireEvent.change(screen.getByLabelText('Harness'), { target: { value: 'claude' } });
  expect(modelOptions()).toEqual(['Default', 'opus', 'sonnet', 'fable', 'Other…']);
  fireEvent.change(screen.getByLabelText('Harness'), { target: { value: '' } });
  expect(modelOptions()).toEqual(['Default', 'opus', 'sonnet', 'fable', 'Other…']);
  fireEvent.change(screen.getByLabelText('Harness'), { target: { value: 'codex' } });
  expect(modelOptions()).toEqual(['Default', 'gpt-5.4', 'gpt-5.4-mini', 'Other…']);
});

test('a harness the fleet has no dock for gets Default and Other… only', async () => {
  server({ members: [member('ada', 'Pick for parser work.', { harness: 'copilot' })] });
  await editing('ada');

  expect(modelOptions()).toEqual(['Default', 'Other…']);
});

test('an edit saves the picked model, keeps one the list lacks as Other…, and omits the model when Default is picked', async () => {
  const state = { members: [member('ada', 'Pick for parser work.', { harness: 'claude', model: 'old-model' })] };
  const calls = server(state);
  await editing('ada');
  expect(modelSelect().selectedOptions[0]!.textContent).toBe('Other…');
  expect((screen.getByLabelText('Other model') as HTMLInputElement).value).toBe('old-model');

  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(1));
  expect(calls.filter((c) => c.method === 'PUT')[0]!.body).toMatchObject({ model: 'old-model', harness: 'claude' });
  await waitFor(() => expect(screen.queryByRole('form', { name: /edit ada/i })).toBeNull());

  fireEvent.click(await screen.findByRole('button', { name: 'Edit', exact: true } as never));
  await screen.findByLabelText(/pick me when/i);
  fireEvent.change(modelSelect(), { target: { value: 'fable' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(2));
  expect(calls.filter((c) => c.method === 'PUT')[1]!.body).toMatchObject({ model: 'fable' });
  await waitFor(() => expect(screen.queryByRole('form', { name: /edit ada/i })).toBeNull());

  fireEvent.click(await screen.findByRole('button', { name: 'Edit', exact: true } as never));
  await screen.findByLabelText(/pick me when/i);
  fireEvent.change(modelSelect(), { target: { value: '' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(3));
  expect(calls.filter((c) => c.method === 'PUT')[2]!.body).not.toHaveProperty('model');
});

test('the Add crew form offers the list of the harness the draft names', async () => {
  const draft = { name: 'quartermaster', role: 'scribe', skills: [], harness: 'codex', 'pick-me-when': 'Pick for stocking the galley.', instructions: 'Keep the ship stocked.' };
  server({ members: [member('ada', 'Pick for parser work.')] }, (c) => (c.path.endsWith('/draft') ? new Response(JSON.stringify({ draft, problems: [] })) : undefined));
  loc.value = { ...loc.value, path: '/app/crew', search: '?add=1' };
  page(null, false, twoDocks);
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  fireEvent.input(within(panel).getByRole('textbox', { name: 'Describe the member' }), { target: { value: 'A quartermaster who keeps the ship stocked.' } });
  await whenIdle(within(panel).getByRole('button', { name: 'Draft' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  await screen.findByRole('form', { name: 'New crew member' });

  expect(modelOptions()).toEqual(['Default', 'gpt-5.4', 'gpt-5.4-mini', 'Other…']);
});

test('a new list for the open editor updates the options and keeps what was typed', async () => {
  server({ members: [member('ada', 'Pick for parser work.', { harness: 'claude' })] });
  const view = page('ada', false, twoDocks);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit', exact: true } as never));
  const pick = (await screen.findByLabelText(/pick me when/i)) as HTMLInputElement;
  fireEvent.input(pick, { target: { value: 'Pick for grammar work.' } });
  fireEvent.change(modelSelect(), { target: { value: 'opus' } });

  const grown = { ...twoDocks, docks: [listed('claude', ['opus', 'sonnet', 'fable', 'claude-opus-4-8']), listed('codex', ['gpt-5.4'])] } as unknown as Fleet;
  view.rerender(<CrewPage fleet={grown} name="ada" title phone={false} />);

  expect(modelOptions()).toEqual(['Default', 'opus', 'sonnet', 'fable', 'claude-opus-4-8', 'Other…']);
  expect(modelSelect().selectedOptions[0]!.textContent).toBe('opus');
  expect((screen.getByLabelText(/pick me when/i) as HTMLInputElement).value).toBe('Pick for grammar work.');
});

test('Add crew drafts with the harness the page shows', async () => {
  const calls = server({ members: [member('ada', 'Pick for parser work.')] });
  history.pushState({}, '', '/app/crew');
  loc.value = { ...loc.value, path: '/app/crew', search: '' };
  page(null, false, twoDocks);
  fireEvent.change(await screen.findByDisplayValue('claude'), { target: { value: 'codex' } });
  fireEvent.click(await screen.findByRole('button', { name: 'Add crew' }));
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  fireEvent.input(within(panel).getByRole('textbox', { name: 'Describe the member' }), { target: { value: 'A quartermaster.' } });
  await whenIdle(within(panel).getByRole('button', { name: 'Draft' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  await waitFor(() => expect(calls.map((c) => c.path)).toContain('/api/v1/fleets/zulu/crew/draft?harness=codex'));
});

test('Add crew drafts from a description into a form and writes nothing until Save; Discard returns to the description, still filled', async () => {
  const draft = { name: 'quartermaster', role: 'scribe', skills: ['tdd'], 'pick-me-when': 'Pick for stocking the galley.', instructions: 'Keep the ship stocked.' };
  const calls = server({ members: [member('ada', 'Pick for parser work.')] }, (c) => (c.path.endsWith('/draft') ? new Response(JSON.stringify({ draft, problems: [] })) : undefined));
  history.pushState({}, '', '/app/crew?add=1');
  loc.value = { ...loc.value, path: '/app/crew', search: '?add=1' };
  page();
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  const describe = within(panel).getByRole('textbox', { name: 'Describe the member' }) as HTMLTextAreaElement;
  fireEvent.input(describe, { target: { value: 'A quartermaster who keeps the ship stocked.' } });
  await whenIdle(within(panel).getByRole('button', { name: 'Draft' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  const form = await screen.findByRole('form', { name: 'New crew member' });
  expect((within(form).getByLabelText('Name') as HTMLInputElement).value).toBe('quartermaster');
  expect(panel.textContent).toContain('Drafted from your description. Check every field before you save; nothing is written until you do.');
  expect(calls.map((c) => c.path)).toEqual(['/api/v1/fleets/zulu/crew/draft']);

  fireEvent.click(within(form).getByRole('button', { name: 'Discard' }));
  await waitFor(() => expect(screen.queryByRole('form', { name: 'New crew member' })).toBeNull());
  expect((within(panel).getByRole('textbox', { name: 'Describe the member' }) as HTMLTextAreaElement).value).toBe('A quartermaster who keeps the ship stocked.');
  expect(calls.some((c) => c.path.endsWith('/members'))).toBe(false);
});

test('a draft the resolver refuses shows its problem beside the field, and fixing the field there saves it', async () => {
  const draft = { name: 'purser', role: 'accountant', 'based-on': 'nobody', skills: ['tdd'], 'pick-me-when': 'Pick for the accounts.', instructions: 'Keep the books.' };
  const problems = [{ field: 'based-on', message: 'based-on names no built-in role' }];
  const calls = server({ members: [member('ada', 'Pick for parser work.')] }, (c) => (c.path.endsWith('/draft') ? new Response(JSON.stringify({ draft, problems })) : c.path.endsWith('/members') ? new Response(JSON.stringify({ name: 'purser' })) : undefined));
  loc.value = { ...loc.value, path: '/app/crew', search: '?add=1' };
  page();
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  fireEvent.input(within(panel).getByRole('textbox', { name: 'Describe the member' }), { target: { value: 'A purser who keeps the accounts.' } });
  await whenIdle(within(panel).getByRole('button', { name: 'Draft' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  const form = await screen.findByRole('form', { name: 'New crew member' });
  const basedOn = within(form).getByLabelText('Based on') as HTMLSelectElement;
  expect(document.getElementById(basedOn.getAttribute('aria-describedby')!)!.textContent).toContain('based-on names no built-in role');

  fireEvent.change(basedOn, { target: { value: 'scribe' } });
  fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(calls.some((c) => c.path.endsWith('/members'))).toBe(true));
  expect(calls.find((c) => c.path.endsWith('/members'))!.body).toMatchObject({ name: 'purser', 'based-on': 'scribe', 'pick-me-when': 'Pick for the accounts.' });
});

test("a draft's model problem sits beside the model field, linked to it, and clears when the model changes", async () => {
  const draft = { name: 'purser', role: 'accountant', model: 'gone-model', skills: ['tdd'], 'pick-me-when': 'Pick for the accounts.', instructions: 'Keep the books.' };
  server({ members: [member('ada', 'Pick for parser work.')] }, (c) => (c.path.endsWith('/draft') ? new Response(JSON.stringify({ draft, problems: [{ field: 'model', message: 'model is not offered here' }] })) : undefined));
  loc.value = { ...loc.value, path: '/app/crew', search: '?add=1' };
  page();
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  fireEvent.input(within(panel).getByRole('textbox', { name: 'Describe the member' }), { target: { value: 'A purser who keeps the accounts.' } });
  await whenIdle(within(panel).getByRole('button', { name: 'Draft' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  await screen.findByRole('form', { name: 'New crew member' });
  expect(document.getElementById(modelSelect().getAttribute('aria-describedby')!)!.textContent).toContain('model is not offered here');

  fireEvent.change(modelSelect(), { target: { value: '' } });
  expect(screen.queryByText('model is not offered here')).toBeNull();
});

const withNotes = (fleetNotes: string[]) => ({ members: [member('ada', 'Pick for parser work.', { notes: { fleet: fleetNotes, repos: {} } })] });
const rowOf = async (text: string) => (await screen.findByText(text, { exact: false })).closest('li.crew-note') as HTMLElement;

test('a stamped note shows its stamp as muted text outside the markdown, and an unstamped note renders whole with no stamp', async () => {
  server(withNotes(['2026-11-10 (run-b): ```go\nfunc answer() int { return 42 }\n```', 'plain **fact** with no stamp']));
  page('ada');
  const stamped = (await screen.findByText('2026-11-10 (run-b):')).closest('li.crew-note') as HTMLElement;
  const stamp = stamped.querySelector('.crew-note-stamp')!;
  expect(stamp.textContent).toBe('2026-11-10 (run-b):');
  expect(stamp.closest('.md')).toBeNull();
  expect(stamped.querySelector('.md pre > code')!.textContent).toContain('func answer() int');

  const bare = await rowOf('plain');
  expect(bare.querySelector('.crew-note-stamp')).toBeNull();
  expect(bare.querySelector('.md strong')!.textContent).toBe('fact');
});

test('a note with markdown shows bold, a safe external link and a list as chat renders them', async () => {
  server(withNotes(['read **the log** at [the docs](https://example.com/docs) first\n\n- tidy\n- push']));
  page('ada');
  const row = await rowOf('the log');
  const md = row.querySelector('.md')!;
  expect(md.querySelector('strong')!.textContent).toBe('the log');
  const a = md.querySelector('a')!;
  expect(a.getAttribute('href')).toBe('https://example.com/docs');
  expect(a.getAttribute('target')).toBe('_blank');
  expect(a.getAttribute('rel')).toBe('noopener noreferrer');
  expect([...md.querySelectorAll('ul > li')].map((li) => li.textContent)).toEqual(['tidy', 'push']);
  expect(md.textContent).not.toContain('**');
});

test('a note shows inline code and a highlighted fenced block, and raw HTML stays text', async () => {
  server(withNotes(['run `make check` then\n\n```go\npackage main\n```\n\n<img src=x onerror="alert(1)">']));
  page('ada');
  const row = await rowOf('make check');
  const md = row.querySelector('.md')!;
  expect(md.querySelector('p code')!.textContent).toBe('make check');
  expect(md.querySelector('pre > code.hljs')!.textContent).toContain('package main');
  expect(md.querySelector('img')).toBeNull();
  expect(md.textContent).toContain('<img src=x onerror=');
});

test('the Move view renders the note as markdown too', async () => {
  server(withNotes(['2026-11-10 (run-b): keep **handlers** thin']));
  page('ada');
  fireEvent.click(within(await rowOf('handlers')).getByRole('button', { name: 'Move note' }));
  const row = (await screen.findByRole('combobox', { name: 'Move to' })).closest('li.crew-note') as HTMLElement;
  expect(row.querySelector('.md strong')!.textContent).toBe('handlers');
});

test('editing a markdown note shows the raw fact without its stamp and sends the raw strings; delete sends the raw note', async () => {
  const raw = '2026-11-10 (run-b): keep **handlers** thin, see `x.go`';
  const other = 'run `make check` before **pushing**';
  const calls = server(withNotes([raw, other]));
  page('ada');
  expect((await rowOf('handlers')).querySelector('.md strong')!.textContent).toBe('handlers');
  fireEvent.click(within(await rowOf('handlers')).getByRole('button', { name: 'Edit note' }));
  const text = screen.getByRole('textbox', { name: 'Note text' }) as HTMLTextAreaElement;
  expect(text.value).toBe('keep **handlers** thin, see `x.go`');
  fireEvent.input(text, { target: { value: 'keep **handlers** thin, see `y.go`' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save', exact: true } as never));
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0].body).toMatchObject({ op: 'edit', scope: 'fleet', note: raw, text: 'keep **handlers** thin, see `y.go`' });

  fireEvent.click(within(await rowOf('pushing')).getByRole('button', { name: 'Delete note' }));
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1].body).toMatchObject({ op: 'delete', scope: 'fleet', note: other });
});

test('an Unclaimed note renders its markdown the same way', async () => {
  server({ members: [member('boatswain', 'Pick for rigging.')], unclaimed: [{ member: 'bosun', notes: { fleet: ['2026-11-09 (run-a): tie a **bowline**'], repos: {} } }] });
  page();
  const unclaimed = await screen.findByRole('region', { name: /^Unclaimed notes\b/ });
  const row = unclaimed.querySelector('li.crew-note')!;
  expect(row.querySelector('.crew-note-stamp')!.textContent).toBe('2026-11-09 (run-a):');
  expect(row.querySelector('.md strong')!.textContent).toBe('bowline');
});

const sharedFrom = (detached = false) => ({ owner: 'octocat', repo: 'admiral-crew', commit: 'a'.repeat(40), tag: 'v1.0', detached });
const makeMine = () => screen.queryByRole('button', { name: 'Make mine' });

test('Make mine shows for an attached, a detached and an unreadable member, and not for one that was never shared', async () => {
  for (const [over, shown] of [
    [{ shared: sharedFrom() }, true],
    [{ shared: sharedFrom(true) }, true],
    [{ shared: null, sidecar_unreadable: true }, true],
    [{ shared: null, sidecar_unreadable: false }, false],
  ] as const) {
    server({ members: [member('bosun', 'Pick for rigging.', over)] });
    const { unmount } = page('bosun', true);
    await screen.findByRole('heading', { name: 'bosun', level: 2 });
    expect(!!makeMine()).toBe(shown);
    unmount();
  }
});

test('Make mine names the repo it stops tracking, or says it does not know when the sidecar is unreadable', async () => {
  server({ members: [member('bosun', 'Pick for rigging.', { shared: sharedFrom() })] });
  const first = page('bosun', true);
  fireEvent.click(await screen.findByRole('button', { name: 'Make mine' }));
  expect(screen.getByText('Stop tracking octocat/admiral-crew? This member will no longer get updates or show who shared it.')).toBeTruthy();
  first.unmount();

  server({ members: [member('bosun', 'Pick for rigging.', { shared: null, sidecar_unreadable: true })] });
  page('bosun', true);
  fireEvent.click(await screen.findByRole('button', { name: 'Make mine' }));
  expect(screen.getByText('Stop tracking where this member came from? This member will no longer get updates or show who shared it.')).toBeTruthy();
});

test('confirming Make mine posts once and the button is gone once the member reloads untracked', async () => {
  const state = { members: [member('bosun', 'Pick for rigging.', { shared: sharedFrom() })] as unknown[] };
  const calls = server(state, (c) => {
    if (c.path.endsWith('/members/bosun/make-mine')) state.members = [member('bosun', 'Pick for rigging.', { shared: null })];
    return undefined;
  });
  page('bosun', true);
  fireEvent.click(await screen.findByRole('button', { name: 'Make mine' }));
  expect(calls).toEqual([]);
  fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
  await waitFor(() => expect(makeMine()).toBeNull());
  expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['POST /api/v1/fleets/zulu/crew/members/bosun/make-mine']);
  expect(screen.getByRole('heading', { name: 'bosun', level: 2 })).toBeTruthy();
});

const TIDY = 'Tidy up all notes';
const consolidation = (id: string, changes: number) => new Response(JSON.stringify({ id, changes }));

// Opens the Crew page with a fleet in the address and presses the button.
async function consolidate(reply: () => Response | Promise<Response>, tidy?: () => unknown) {
  fleets.value = [fleet];
  go('/app/crew', '?fleet=zulu');
  const calls = server({ members: [member('ada', 'Pick for parser work.')], tidy }, reply);
  page();
  const press = await screen.findByRole('button', { name: TIDY });
  await whenIdle(press);
  fireEvent.click(press);
  return { calls, press };
}

test('Tidy up all notes posts once, is busy while it runs and then says where a proposal shows', async () => {
  let release!: (r: Response) => void;
  const { calls, press } = await consolidate(() => new Promise<Response>((done) => (release = done)));
  await waitFor(() => expect(press.getAttribute('aria-busy')).toBe('true'));
  fireEvent.click(press);
  release(consolidation('crew-notes-abc', 2));
  expect(await screen.findByText('Checking the notes. A proposal shows in the Inbox if there is something to combine.')).toBeTruthy();
  expect(loc.value.path).toBe('/app/crew');
  expect(calls).toEqual([{ method: 'POST', path: '/api/v1/fleets/zulu/crew/notes/consolidate', body: {} }]);
});

test('Tidy up all notes stays on the page and says so when there is nothing to tidy', async () => {
  await consolidate(() => consolidation('', 0));
  expect(await screen.findByText(/nothing to tidy/i)).toBeTruthy();
  expect(loc.value.path).toBe('/app/crew');
});

test.each([
  [null, 'Checked the notes. Nothing from this tidy is waiting.', false],
  [{ state: 'ready', item: 'crew-notes-abc' }, 'Checked the notes. A tidy proposal is in the Inbox.', true],
  [{ state: 'failed', item: 'crew-notes-abc' }, "The tidy didn't finish.", true],
  [{ state: 'waiting', item: '' }, 'The tidy is waiting for room among the open proposals.', false],
])('a tidy that has stopped being checked ends with its outcome: %o', async (tidy, said, linked) => {
  await consolidate(() => consolidation('crew-notes-abc', 2), () => tidy);
  expect((await screen.findByText(said, { exact: false })).textContent).not.toContain('Checking the notes');
  const link = screen.queryByRole('link', { name: 'Open it' });
  expect(link?.getAttribute('href')?.includes('crew-notes-abc') ?? false).toBe(linked);
  if (!link) return;
  expect(fireEvent.click(link)).toBe(false);
  expect(loc.value.path).toBe('/app/inbox/_admiral/item/crew-notes-abc');
});

test('a tidy still being checked is read again until it ends', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let tidy: unknown = { state: 'checking', item: 'crew-notes-abc' };
  await consolidate(() => consolidation('crew-notes-abc', 2), () => tidy);
  expect(await screen.findByText(/^Checking the notes\./)).toBeTruthy();
  tidy = null;
  await vi.advanceTimersByTimeAsync(1000);
  expect(await screen.findByText(/Nothing from this tidy is waiting/)).toBeTruthy();
});

test("Tidy up all notes shows the server's refusal and stays on the page", async () => {
  await consolidate(() => new Response(JSON.stringify({ error: 'no such fleet' }), { status: 404 }));
  expect((await screen.findByRole('alert')).textContent).toBe('no such fleet');
  expect(loc.value.path).toBe('/app/crew');
});

const NO_WINDOWS = "This Commodore doesn't run on Windows yet";

test("Add crew is disabled with the reason where Commodore can't run, and a link to it opens no form", async () => {
  server({ members: [member('ada', 'Pick for parser work.')], commodore_reason: NO_WINDOWS });
  loc.value = { ...loc.value, path: '/app/crew', search: '?add=1' };
  page();
  await screen.findByRole('region', { name: /^Fleet\b/ });

  const button = screen.getByRole('button', { name: 'Add crew' });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(button);
  expect(screen.getByRole('tooltip').textContent).toBe(NO_WINDOWS);
  expect(screen.queryByRole('region', { name: 'Add crew' })).toBeNull();
});

// The crew page over a fleet whose read of the latest note change answers with `read`.
function crewPageReading(read: () => Response) {
  fleets.value = [fleet];
  go('/app/crew', '?fleet=zulu');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) =>
      path === '/api/v1/fleets/zulu/crew/notes/change' ? read() : new Response(JSON.stringify({ harness: 'claude', members: [member('ada', 'Pick for parser work.')], unclaimed: [], skills: [] })),
    ),
  );
  page();
}

// The crew page over a fleet whose latest accepted note change is 3 changes, answering Undo with `undo`.
async function changedNotes(undo: () => Response, change: object = { changes: 3 }) {
  fleets.value = [fleet];
  go('/app/crew', '?fleet=zulu');
  let latest: unknown = { id: 'crew-notes-1', at: '2026-11-12T10:00:00Z', ...change };
  const posts: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        posts.push(path);
        const reply = undo();
        if (reply.ok) latest = null;
        return reply;
      }
      if (path === '/api/v1/fleets/zulu/crew/notes/change') return new Response(JSON.stringify({ change: latest }));
      return new Response(JSON.stringify({ harness: 'claude', members: [member('ada', 'Pick for parser work.')], unclaimed: [], skills: [] }));
    }),
  );
  page();
  const button = await screen.findByRole('button', { name: 'Undo' });
  return { posts, button };
}

test('the latest crew note change is shown with an Undo that goes away once it is undone', async () => {
  const { posts, button } = await changedNotes(() => new Response('{"undone":"crew-notes-1"}'));
  expect(screen.getByText(/Crew notes changed .+: 3 changes/)).toBeTruthy();
  fireEvent.click(button);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull());
  expect(posts).toEqual(['/api/v1/inbox/_admiral/crew-notes-1/crew-notes/undo']);
});

test('an Undo that brings proposals back says so and links the item holding them', async () => {
  const { button } = await changedNotes(() => new Response('{"undone":"crew-notes-1"}'), { changes: 1, proposals: 2 });
  inboxItems.value = [{ id: 'crew-notes-2', session: '_admiral', kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: '', run_date: '', notes: [] } } as never];
  fireEvent.click(button);
  expect(await screen.findByText(/The notes are as they were, and the proposals are back\./)).toBeTruthy();
  const link = screen.getByRole('link', { name: 'Open them' });
  expect(link.getAttribute('href')).toBe('/app/inbox/_admiral/item/crew-notes-2?fleet=zulu');
  expect(fireEvent.click(link)).toBe(false);
  expect(loc.value.path + loc.value.search).toBe('/app/inbox/_admiral/item/crew-notes-2?fleet=zulu');
});

test('an Undo of the latest change that is refused says why and keeps the button', async () => {
  const why = "ada's notes for the fleet changed since they were accepted; nothing was undone";
  const { button } = await changedNotes(() => new Response(JSON.stringify({ error: why }), { status: 409 }));
  fireEvent.click(button);
  expect(await screen.findByText(why)).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Undo' })).toBeTruthy();
});

test('the latest change that only left notes out is said by their number, and its Undo gives way to a focused line', async () => {
  const { button } = await changedNotes(() => new Response('{"undone":"crew-notes-1"}'), { changes: 0, left_out: 2 });
  expect(screen.getByText(/^Crew notes left out .+: 2 notes$/)).toBeTruthy();
  button.focus();
  fireEvent.click(button);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull());
  await waitFor(() => expect(document.activeElement?.textContent).toBe('Undone. The notes are as they were.'));
});

test('a failed read of the latest crew note change says so, and Retry reads it again', async () => {
  let status = 500;
  crewPageReading(() => (status === 200 ? new Response(JSON.stringify({ change: { id: 'crew-notes-1', at: '2026-11-12T10:00:00Z', changes: 1 } })) : new Response('{}', { status })));
  expect(await screen.findByText("Couldn't read the latest crew note change.")).toBeTruthy();
  status = 200;
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(await screen.findByText(/Crew notes changed .+: 1 change$/)).toBeTruthy();
});

test('a station too old to read the latest crew note change shows nothing', async () => {
  let asked = 0;
  crewPageReading(() => (asked++, new Response('404 page not found', { status: 404 })));
  await screen.findByText('Pick for parser work.');
  await waitFor(() => expect(asked).toBe(1));
  expect(screen.queryByText(/latest crew note change/)).toBeNull();
});

test('a note change the server refuses as out of date says so in words the page uses', async () => {
  server(withNotes(['ada runs make check']), () => new Response(JSON.stringify({ error: 'stale' }), { status: 409 }));
  page('ada');
  fireEvent.click(within(await rowOf('make check')).getByRole('button', { name: 'Delete note' }));
  const said = await screen.findByText(/reloaded/);
  expect(said.textContent).not.toMatch(/scope/i);
});
