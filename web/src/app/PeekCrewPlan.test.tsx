/** The Peek page of a crew notes item that carries a merge plan: summary, one-tap accept, details, undo and tidy. */
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { fleets } from './fleets';
import type { Entry, InboxItem } from './inbox';
import { InboxPanel } from './InboxPanel';
import { clockTime } from './chat';
import { Peek } from './Peek';
import { go, loc } from './router';
import { inboxItems, inboxLoaded, ships, shipsLoaded } from './shipsLink';
import type { Surface } from './surfaces';

type Action = 'add' | 'combine' | 'replace' | 'drop' | 'skip';
type Change = { id: string; action: Action; note: string; proposals: string[]; saved: string[]; ships: string[]; reason: string; covered_by: string };
type Scope = { id: string; member: string; role: string; scope: 'fleet'; state: 'working' | 'ready' | 'failed'; error?: string; cause?: unknown; tries?: unknown; retry_at?: unknown; basis?: 'judge' | 'text'; plan?: string; base?: string; before: number; after: number; limit: number; tidy?: boolean; changes: Change[] };
type Note = { id: string; member: string; role: string; scope: 'fleet'; note: string; replaces: null };
type Plan = { scopes: Scope[]; notes: Note[]; more_waiting?: number };

const note = (id: string, member = 'ada', text = `${member} proposal ${id}`): Note => ({ id, member, role: 'implementer', scope: 'fleet', note: text, replaces: null });
const line = (n: number) => `- 2026-11-01 (run-a): saved fact ${n}`;
const change = (id: string, action: Action, extra: Partial<Change> = {}): Change => ({ id, action, note: action === 'drop' || action === 'skip' ? '' : `result of ${id}`, proposals: [], saved: [], ships: ['Dory'], reason: `reason for ${id}`, covered_by: '', ...extra });
const add = (id: string, proposal: string) => change(id, 'add', { proposals: [proposal] });
const scope = (member: string, before: number, after: number, changes: Change[], extra: Partial<Scope> = {}): Scope => ({ id: `s-${member}`, member, role: 'implementer', scope: 'fleet', state: 'ready', basis: 'judge', plan: `p-${member}`, before, after, limit: 30, changes, ...extra });

const twoScopes = (): Plan => ({
  notes: [note('n1'), note('n2'), note('n3', 'bosun')],
  scopes: [scope('ada', 20, 22, [add('c1', 'n1'), add('c2', 'n2')]), scope('bosun', 5, 6, [add('c3', 'n3')])],
});

// A button's pending key outlives its test, so each test gets its own item id.
let seq = 0;
let id: string;
let posts: { route: string; body: any }[];
let replies: Record<string, (body: any) => Response | Promise<Response>>;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const route = (verb: string) => `/inbox/_admiral/${id}/crew-notes/${verb}`;
const TIDY = '/fleets/zulu/crew/notes/consolidate';

beforeEach(() => {
  id = `crew-plan-peek-${++seq}`;
  posts = [];
  ships.value = [];
  inboxItems.value = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] } as unknown as Fleet];
  go('/app/inbox', '?fleet=zulu');
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  replies = {
    [route('accept')]: () => json({ answered: id }),
    [route('undo')]: () => json({ undone: id }),
    [route('retry')]: () => json({ id, scopes: 1 }),
    [TIDY]: () => json({ id, changes: 2 }),
  };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const at = new URL(path, 'http://admiral.test').pathname.replace('/api/v1', '').replace(/^\/api/, '');
      if (at === '/fleets/zulu/crew') return json({ harness: 'claude', members: [], unclaimed: [], warnings: [], errors: [] });
      if (init.method === 'POST' && replies[at]) {
        const body = JSON.parse(String(init.body || '{}'));
        posts.push({ route: at, body });
        return replies[at](body);
      }
      throw new Error(`unstubbed ${init.method ?? 'GET'} ${at}`);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const entry = (plan: Plan): Entry =>
  ({
    key: `item:_admiral/${id}`,
    type: 'item',
    session: '_admiral',
    id,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Westwind', color: '#336699' },
    item: { id, kind: 'crew_notes', name: 'Admiral', title: 'Crew notes for Westwind', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', ...plan } },
  }) as unknown as Entry;

const show = (plan: Plan) => {
  const view = render(<Peek entry={entry(plan)} fold={vi.fn()} />);
  return { ...view, push: (next: Plan) => view.rerender(<Peek entry={entry(next)} fold={vi.fn()} />) };
};
const accept = () => screen.getByRole<HTMLButtonElement>('button', { name: /^Accept (all changes|what's ready)$/ });
const header = (member: string) => screen.getByRole('button', { name: new RegExp(`^${member} · Fleet`) });
const open = (member: string) => {
  fireEvent.click(header(member));
  return screen.getByRole('region', { name: `${member} · Fleet` });
};
const nth = (region: HTMLElement, n: number) => within(region).getByRole('group', { name: `Change ${n}` });
const press = (within_: HTMLElement, name: string) => fireEvent.click(within(within_).getByRole('button', { name }));
const edit = (group: HTMLElement, text: string) => {
  press(group, 'Edit');
  fireEvent.input(within(group).getByRole('textbox', { name: 'Note' }), { target: { value: text } });
};
const sent = (verb: string) => posts.filter((p) => p.route === route(verb)).map((p) => p.body);
const says = (el: HTMLElement, pattern: RegExp) => expect(el.textContent).toMatch(pattern);
const before = (a: Node, b: Node) => expect(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

test('the summary comes first and counts the proposals, then the one primary button, then the scopes, closed', () => {
  const five = [1, 2, 3, 4, 5];
  const notes = [...five.map((i) => note(`a${i}`)), ...[1, 2, 3, 4].map((i) => note(`m${i}`, 'bosun')), ...five.map((i) => note(`k${i}`, 'cook'))];
  const combine = (c: string, saved: number, a: string, b: string) => change(c, 'combine', { saved: [line(saved)], proposals: [a, b] });
  show({
    notes,
    scopes: [
      scope('ada', 20, 25, five.map((i) => add(`c${i}`, `a${i}`))),
      scope('bosun', 28, 28, [combine('c6', 1, 'm1', 'm2'), combine('c7', 2, 'm3', 'm4')]),
      scope('cook', 10, 10, five.map((i) => change(`s${i}`, 'skip', { proposals: [`k${i}`], covered_by: 'already said' }))),
    ],
  });

  const summary = screen.getByText(/14 notes proposed/);
  says(summary, /5 new, 4 combined, 5 already covered/);
  says(summary, /everyone stays within 30 notes/i);
  before(summary, accept());
  before(accept(), header('ada'));
  expect(accept().textContent).toBe('Accept all changes');
  expect(accept().disabled).toBe(false);
  says(header('ada'), /20 → 25 of 30/);
  says(header('ada'), /5 new/);
  says(header('bosun'), /28 → 28 of 30/);
  says(header('bosun'), /4 combined/);
  says(header('cook'), /5 already covered/);
  for (const member of ['ada', 'bosun', 'cook']) expect(header(member).getAttribute('aria-expanded')).toBe('false');
  expect(screen.queryByText('reason for c1')).toBeNull();
});

test('one tap accepts every ready scope at the revision shown, and nothing else', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].plans).toEqual({ 's-ada': 'p-ada', 's-bosun': 'p-bosun' });
  expect(sent('accept')[0].changes ?? {}).toEqual({});
});

test('with a scope still being worked out, only the ready ones are accepted and the page says how many are left', async () => {
  const plan = twoScopes();
  // A working scope still carries the plan made before the note that reopened it.
  plan.scopes[1] = { ...plan.scopes[1], state: 'working' };
  show(plan);
  expect(accept().textContent).toBe("Accept what's ready");
  expect(screen.getByText(/^1 more member is being worked out\./)).toBeTruthy();
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].plans).toEqual({ 's-ada': 'p-ada' });
});

test('a member with two parts still being worked out is counted once', () => {
  const plan = twoScopes();
  const bosun = { ...plan.scopes[1], state: 'working' as const };
  plan.scopes = [plan.scopes[0], bosun, Object.assign({ ...bosun, id: 's-bosun-repo' }, { scope: 'repo', repo: 'o/r' })];
  show(plan);
  expect(screen.getByText(/^1 more member is being worked out\./)).toBeTruthy();
});

test('with nothing ready the button is disabled and the reason is beside it', () => {
  show({ notes: [note('n1')], scopes: [scope('ada', 20, 20, [], { state: 'working', plan: undefined, basis: undefined })] });
  expect(accept().disabled).toBe(true);
  expect(screen.getByText(/^1 member is being worked out\./)).toBeTruthy();
});

test('while a check has not run, the summary counts every proposal and says nothing about the limit', () => {
  show({
    notes: [note('n1'), note('n2', 'bosun')],
    scopes: [scope('ada', 2, 3, [add('c1', 'n1')]), scope('bosun', 30, 30, [], { state: 'failed', error: 'The model did not answer.', plan: undefined, basis: undefined })],
  });
  expect(screen.getByText(/notes? proposed/).textContent).toBe('2 notes proposed: 1 new, 1 not checked.');
});

test('a note whose plan is still being made is counted as being worked out, not as unchecked', () => {
  show({
    notes: [note('n1'), note('n2', 'bosun')],
    scopes: [scope('ada', 2, 3, [add('c1', 'n1')]), scope('bosun', 30, 30, [], { state: 'working', plan: undefined, basis: undefined })],
  });
  expect(screen.getByText(/notes? proposed/).textContent).toBe('2 notes proposed: 1 new, 1 being worked out.');
});

test('a tidy that was accepted says how many saved notes changed, with one colon', async () => {
  show({ notes: [], scopes: [scope('ada', 2, 1, [change('c1', 'combine', { saved: ['- 2026-12-01 (s): a', '- 2026-12-02 (s): b'] })], { tidy: true })] });
  replies[route('accept')] = () => json({ answered: id });
  fireEvent.click(accept());
  await screen.findByText('Applied: 2 saved notes combined.');
});

const NOW = '2026-11-12T10:00:00.000Z';
const LATER = '2026-11-12T10:30:00.000Z';
const freeze = () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date(NOW));
};
const times = (text: string) => (document.body.textContent ?? '').split(text).length - 1;

const TOO_MANY = 'These notes are too many to plan together. Remove some saved notes on the Crew page, then Retry.';
const TOO_LARGE = 'This note is too large to plan. Remove this item from the inbox to clear it.';
const NO_ROOM = "There isn't room to add the new notes without combining some, so Admiral changed nothing. Your saved notes and the new ones are all kept.";
const BY_TEXT = 'Admiral matched the notes by their text instead: exact repeats are joined and the rest are added as written. You can accept that plan now.';
const CAUSES = [
  { cause: 'timeout', stored: "The fleet's model did not answer in time.", why: 'The model took too long to answer.', hint: 'Retry may help: how long the model takes varies.' },
  { cause: 'budget', stored: "The fleet's model ran out of budget before it answered.", why: 'The model used up its budget before it answered.', hint: 'Retry may help: how much the model uses varies.' },
  { cause: 'unusable', stored: "The fleet's model gave an answer that could not be used.", why: "The model answered, but its plan broke Admiral's rules, so Admiral didn't use it.", hint: 'Retry often helps: the model answers differently each time.' },
  { cause: 'not_run', stored: "The fleet's model couldn't run. Check that its harness is installed and signed in.", why: "The fleet's model couldn't run.", hint: 'Retry helps only once its harness is installed, signed in and within its usage limit.' },
  { cause: 'too_big', stored: TOO_MANY, why: TOO_MANY, hint: 'Retry helps only after that.' },
];

// Ada's check failed outright and bosun has a text plan in its place.
const troubled = (failed: Partial<Scope>, byText: Partial<Scope> = failed): Plan => ({
  notes: [note('n1'), note('n3', 'bosun')],
  scopes: [
    scope('ada', 30, 30, [], { state: 'failed', plan: undefined, basis: undefined, ...failed }),
    scope('bosun', 5, 6, [add('c3', 'n3')], { basis: 'text', ...byText }),
  ],
});

test.each(CAUSES)('a check that ended in $cause says why, what Admiral did instead and whether Retry helps', async ({ cause, stored, why, hint }) => {
  show(troubled({ cause, error: stored }));
  expect(times(why)).toBeGreaterThan(0);
  expect(times(hint)).toBeGreaterThan(0);
  expect(times(cause === 'too_big' ? 'Admiral changed nothing, and every note is kept.' : NO_ROOM)).toBe(1);
  expect(times(BY_TEXT)).toBe(1);
  expect(accept().disabled).toBe(false);
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  await waitFor(() => expect(sent('retry')).toHaveLength(1));
});

test('a single note too large to plan says so and nothing about Retry', () => {
  show({ notes: [note('n1')], scopes: [scope('ada', 30, 30, [], { state: 'failed', cause: 'too_big', error: TOO_LARGE, plan: undefined, basis: undefined })] });
  expect(times(TOO_LARGE)).toBe(1);
  expect(times('Admiral changed nothing, and every note is kept.')).toBe(1);
  expect(times('Retry helps')).toBe(0);
});

test.each([
  ['with no cause', {}],
  ['with a cause the page does not know', { cause: 'gremlins' }],
  ['with fields that make no sense', { cause: 5, tries: 'x', retry_at: 'soon' }],
])('a scope %s shows the sentence it was sent and what Admiral did, and nothing about trying', (_, extra) => {
  show(troubled({ error: 'The model did not answer.', ...extra }));
  expect(times('The model did not answer.')).toBeGreaterThan(0);
  expect(times(NO_ROOM)).toBe(1);
  expect(times(BY_TEXT)).toBe(1);
  expect(document.body.textContent).not.toMatch(/Retry (may|often|helps)|tries again|trying|tried|Invalid Date/);
});

test('scopes that failed the same way are explained once, and apart when they are tried again at different times', () => {
  freeze();
  const failed = { cause: 'timeout', error: CAUSES[0].stored, tries: 1, retry_at: LATER, state: 'failed' as const, plan: undefined, basis: undefined };
  const both = (retry_at: string): Plan => ({
    notes: [note('n1'), note('n3', 'bosun')],
    scopes: [scope('ada', 30, 30, [], failed), scope('bosun', 30, 30, [], { ...failed, retry_at })],
  });
  const page = show(both(LATER));
  expect(times(CAUSES[0].why)).toBe(1);
  expect(times(CAUSES[0].hint)).toBe(1);
  expect(times(`Admiral tries again by itself at ${clockTime(LATER)}.`)).toBe(1);
  page.push(both('2026-11-12T11:45:00.000Z'));
  expect(times(CAUSES[0].why)).toBe(2);
  expect(times('Admiral tries again by itself at ')).toBe(2);
});

test.each([
  ['a retry time still ahead', { tries: 1, retry_at: LATER }, `Admiral tries again by itself at ${clockTime(LATER)}.`],
  ['a retry time that has passed', { tries: 2, retry_at: '2026-11-12T09:59:00.000Z' }, 'Admiral is trying again by itself soon.'],
  ['no retry time after several tries', { tries: 4 }, 'Admiral tried 4 times and has stopped trying by itself.'],
])('a failed check with %s says what Admiral does next', (_, extra, line) => {
  freeze();
  show(troubled({ cause: 'timeout', error: CAUSES[0].stored, ...extra }));
  expect(times(line)).toBe(1);
  expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
});

test('a failure tried once with no retry time says nothing about trying by itself', () => {
  show(troubled({ cause: 'timeout', error: CAUSES[0].stored, tries: 1 }));
  expect(times(CAUSES[0].why)).toBeGreaterThan(0);
  expect(document.body.textContent).not.toMatch(/tries again|trying|tried/);
});

test('an automatic try that fails the same way is not announced again', () => {
  freeze();
  const failed = (tries: number, retry_at: string) => ({ notes: [note('n1')], scopes: [scope('ada', 30, 30, [], { state: 'failed', cause: 'timeout', error: CAUSES[0].stored, tries, retry_at, plan: undefined, basis: undefined })] });
  const page = show({ notes: [note('n1')], scopes: [workingScope()] });
  page.push(failed(1, '2026-11-12T10:05:00.000Z'));
  const said = status().textContent;
  expect(said).toBe("The check didn't run for ada · Fleet.");
  const changes: MutationRecord[] = [];
  const watch = new MutationObserver((records) => changes.push(...records));
  watch.observe(status(), { childList: true, characterData: true, subtree: true });
  page.push(failed(2, LATER));
  changes.push(...watch.takeRecords());
  watch.disconnect();
  expect(changes).toEqual([]);
  expect(times(`Admiral tries again by itself at ${clockTime(LATER)}.`)).toBe(1);
});

// A text plan stands in until an automatic try replaces it with the model's.
const fellBack = (): Plan => {
  const plan = twoScopes();
  plan.scopes[0] = { ...plan.scopes[0], basis: 'text', cause: 'timeout', error: CAUSES[0].stored };
  return plan;
};

test.each([
  ['a choice', () => press(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'Leave out')],
  ['an edit', () => edit(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'my own words')],
])('when a better plan replaces the text plan under %s, the page says the plan changed, not the notes', (_, choose) => {
  const page = show(fellBack());
  open('ada');
  choose();
  page.push(replanned([]));
  expect(document.body.textContent).toMatch(/\bplan\b[^.]*\bchanged\b/i);
  expect(document.body.textContent).not.toMatch(/\bnotes\b[^.]*\bchanged\b/i);
});

test.each([
  ['a choice', () => press(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'Leave out')],
  ['an edit', () => edit(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'my own words')],
])('when new notes replace the text plan under %s, the page says the notes changed', (_, choose) => {
  const page = show(fellBack());
  open('ada');
  choose();
  const next = replanned([]);
  next.notes.push(note('n4'));
  page.push(next);
  expect(document.body.textContent).toMatch(/\bnotes\b[^.]*\bchanged\b/i);
});

test('when a changed saved note replaces the text plan under a choice, the page says the notes changed', () => {
  const page = show(fellBack());
  open('ada');
  press(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'Leave out');
  const next = replanned([]);
  next.scopes[0] = { ...next.scopes[0], base: 'saved-note-reworded' };
  page.push(next);
  expect(document.body.textContent).toMatch(/\bnotes\b[^.]*\bchanged\b/i);
});

test('notes waiting for room are announced as coming after this accept', () => {
  show({ ...twoScopes(), more_waiting: 3 });
  expect(screen.getByText('3 more notes will come up after you accept these.')).toBeTruthy();
});

test('an open scope shows each change with what was there, who proposed it, the result and why', () => {
  show({
    notes: [note('n1', 'ada', 'the gate needs tmux'), note('n2', 'ada', 'run the gate under tmux'), note('n3', 'ada', 'lint runs first')],
    scopes: [
      scope('ada', 4, 3, [
        change('c1', 'combine', { saved: [line(1)], proposals: ['n1', 'n2'], note: 'the gate runs under tmux', ships: ['Dory', 'Plover'], reason: 'the same fact three times' }),
        change('c2', 'drop', { saved: [line(2)], reason: 'the file it names is gone' }),
        change('c3', 'skip', { proposals: ['n3'], covered_by: 'lint is the first gate step', reason: 'said already' }),
      ]),
    ],
  });
  const region = open('ada');
  expect(header('ada').getAttribute('aria-expanded')).toBe('true');
  const combined = nth(region, 1);
  for (const text of [/saved fact 1/, /the gate needs tmux/, /run the gate under tmux/, /Dory/, /Plover/, /the gate runs under tmux/, /the same fact three times/]) says(combined, text);
  says(nth(region, 2), /saved fact 2/);
  says(nth(region, 2), /the file it names is gone/);
  says(nth(region, 3), /lint runs first/);
  says(nth(region, 3), /lint is the first gate step/);
});

test('Leave out, Put back and Edit change the counts and send only the choices made', async () => {
  show(twoScopes());
  const region = open('ada');
  press(nth(region, 1), 'Leave out');
  says(header('ada'), /20 → 21 of 30/);
  says(screen.getByText(/notes? proposed/), /2 new/);
  press(nth(region, 1), 'Put back');
  says(header('ada'), /20 → 22 of 30/);
  says(screen.getByText(/notes? proposed/), /3 new/);
  press(nth(region, 1), 'Leave out');
  edit(nth(region, 2), 'my own words');
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0]).toEqual({ plans: { 's-ada': 'p-ada', 's-bosun': 'p-bosun' }, changes: { c1: { leave_out: true }, c2: { note: 'my own words' } } });
});

test('a full scope never blocks accept, and a choice that would pass 30 is explained at that change', () => {
  show({
    notes: [note('n1')],
    scopes: [scope('ada', 30, 30, [change('c1', 'combine', { saved: [line(1), line(2)], note: 'facts 1 and 2' }), add('c2', 'n1')])],
  });
  says(header('ada'), /30 → 30 of 30/);
  expect(accept().disabled).toBe(false);
  expect(screen.queryByText(/scope is full/i)).toBeNull();
  const region = open('ada');
  press(nth(region, 1), 'Leave out');
  says(header('ada'), /30 → 31 of 30/);
  says(nth(region, 1), /(over|past) 30/i);
});

test('a choice the server refuses is shown at its change, with nothing lost', async () => {
  show(twoScopes());
  const region = open('ada');
  edit(nth(region, 2), 'my own words');
  replies[route('accept')] = () => json({ error: 'change c2: the note is one line of visible text, at most 300 bytes', change: 'c2', reason: 'the note is one line of visible text, at most 300 bytes' }, 400);
  fireEvent.click(accept());
  await waitFor(() => says(nth(region, 2), /one line of visible text/));
  says(accept().parentElement!.parentElement!, /ada · Fleet, change 2: the note is one line of visible text/);
  expect(nth(region, 1).textContent).not.toMatch(/one line of visible text/);
  expect(within(nth(region, 2)).getByRole<HTMLInputElement>('textbox', { name: 'Note' }).value).toBe('my own words');
  expect(accept().disabled).toBe(false);
});

const box = (group: HTMLElement) => within(group).getByRole<HTMLTextAreaElement>('textbox', { name: 'Note' });

test.each([
  ['é'.repeat(251), 'This note is too long (502 bytes; the limit is 500).'],
  ['   ', 'Write the note, or leave it out.'],
  ['a\tb', 'This note has characters that can’t be saved, such as tabs or zero-width spaces.'],
])('an edit that would be refused says why at its field and by Accept, which is not sent (%#)', (text, why) => {
  show(twoScopes());
  const region = open('ada');
  edit(nth(region, 2), text);
  says(nth(region, 2), new RegExp(why.replace(/[().]/g, '\\$&')));
  expect(screen.getByText(`ada · Fleet, change 2: ${why}`)).toBeTruthy();
  expect(accept().disabled).toBe(true);
  fireEvent.input(box(nth(region, 2)), { target: { value: 'é'.repeat(250) } });
  expect(screen.queryByText(new RegExp(why.slice(0, 12)))).toBeNull();
  expect(accept().disabled).toBe(false);
});

test('a proposed note longer than an edit may be is not flagged until it is changed', () => {
  const long = 'x'.repeat(600);
  show({ notes: [note('n1')], scopes: [scope('ada', 2, 3, [change('c1', 'add', { proposals: ['n1'], note: long })])] });
  press(nth(open('ada'), 1), 'Edit');
  expect(accept().disabled).toBe(false);
});

test('the field grows to the whole note and Enter or a pasted break adds no line', () => {
  const height = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(132);
  show(twoScopes());
  const region = open('ada');
  press(nth(region, 1), 'Edit');
  const field = box(nth(region, 1));
  expect(field.style.height).toBe('132px');
  expect(fireEvent.keyDown(field, { key: 'Enter' })).toBe(false);
  expect(fireEvent.keyDown(field, { key: 'Enter', isComposing: true })).toBe(true);
  fireEvent.input(field, { target: { value: 'one\r\ntwo\nthree' } });
  expect(field.value).toBe('one two three');
  height.mockRestore();
});

test('a new item updates the plan in place: unchanged scopes keep their choices and a changed one says they went', async () => {
  const page = show(twoScopes());
  const ada = open('ada');
  const bosun = open('bosun');
  press(nth(ada, 1), 'Leave out');
  press(nth(bosun, 1), 'Leave out');

  const next = twoScopes();
  next.notes.push(note('n4', 'bosun'));
  next.scopes[1] = scope('bosun', 5, 6, [change('c4', 'add', { proposals: ['n3', 'n4'] })], { plan: 'p-bosun-2' });
  page.push(next);

  expect(screen.getByRole('region', { name: 'ada · Fleet' })).toBe(ada);
  expect(header('bosun').getAttribute('aria-expanded')).toBe('true');
  says(screen.getByRole('region', { name: 'bosun · Fleet' }), /changed.*choices?.*dropped/i);
  expect(ada.textContent).not.toMatch(/dropped/i);
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0]).toEqual({ plans: { 's-ada': 'p-ada', 's-bosun': 'p-bosun-2' }, changes: { c1: { leave_out: true } } });
});

test('a stale accept says new notes arrived when the scope has a proposal the plan did not', async () => {
  const page = show(twoScopes());
  replies[route('accept')] = () => json({ error: 'the plan changed since you read it', stale: ['s-bosun'] }, 409);
  fireEvent.click(accept());
  await screen.findByText('The plan changed, so nothing was accepted. Check it and accept again.');
  const next = twoScopes();
  next.notes.push(note('n4', 'bosun'));
  next.scopes[1] = { ...next.scopes[1], state: 'working' };
  page.push(next);
  await screen.findByText('New notes arrived. The proposal is being updated.');
});

test('a scope that goes back to working and returns at the same revision keeps its choices', async () => {
  const page = show(twoScopes());
  press(nth(open('ada'), 1), 'Leave out');
  const working = twoScopes();
  working.scopes[0] = { ...working.scopes[0], state: 'working' };
  page.push(working);
  page.push(twoScopes());
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({ c1: { leave_out: true } });
});

test('typed text whose change a later plan replaced does not hold Accept', () => {
  const page = show(twoScopes());
  edit(nth(open('ada'), 1), 'my own words');
  const combined = twoScopes();
  combined.scopes[0] = { ...combined.scopes[0], plan: 'p-ada-2', changes: [change('c4', 'combine', { proposals: ['n1', 'n2'] })] };
  page.push(combined);
  const working = { ...combined, scopes: [{ ...combined.scopes[0], state: 'working' as const }, combined.scopes[1]] };
  page.push(working);
  expect(accept().disabled).toBe(false);
  expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Your edit' }).value).toBe('my own words');
  expect(screen.queryByText(/Accept waits for your edit/)).toBeNull();
});

test('typed text on a change that is left out does not hold Accept', () => {
  const page = show(twoScopes());
  const first = nth(open('ada'), 1);
  edit(first, 'my own words');
  press(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'Leave out');
  const working = twoScopes();
  working.scopes[0] = { ...working.scopes[0], state: 'working' };
  page.push(working);
  expect(accept().disabled).toBe(false);
});

test('a stale accept says the proposal is being updated and keeps what was typed for the next one', async () => {
  const page = show(twoScopes());
  edit(nth(open('ada'), 2), 'my own words');
  replies[route('accept')] = () => json({ error: 'the plan changed since you read it', stale: ['s-bosun'] }, 409);
  fireEvent.click(accept());
  await screen.findByText('The plan changed, so nothing was accepted. Check it and accept again.');
  expect(screen.getAllByRole('status').filter((s) => /nothing was accepted/.test(s.textContent ?? ''))).toHaveLength(1);

  const next = twoScopes();
  next.scopes[1] = { ...next.scopes[1], plan: 'p-bosun-2' };
  page.push(next);
  expect(within(screen.getByRole('region', { name: 'ada · Fleet' })).getByRole<HTMLInputElement>('textbox', { name: 'Note' }).value).toBe('my own words');
  replies[route('accept')] = () => json({ answered: id });
  await waitFor(() => expect(accept().disabled).toBe(false));
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(2));
  expect(sent('accept')[1]).toEqual({ plans: { 's-ada': 'p-ada', 's-bosun': 'p-bosun-2' }, changes: { c2: { note: 'my own words' } } });
});

test('after accept the page says what was applied, announced once, and Undo puts it back', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  const undo = await screen.findByRole('button', { name: 'Undo' });
  expect(screen.getAllByRole('status').filter((s) => /applied/i.test(s.textContent ?? ''))).toHaveLength(1);
  expect(screen.queryByRole('button', { name: /^Accept/ })).toBeNull();
  fireEvent.click(undo);
  await waitFor(() => expect(sent('undo')).toHaveLength(1));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull());
});

test('an Undo the server refuses names the scope that changed', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  replies[route('undo')] = () => json({ error: "ada's notes for the fleet changed since they were accepted; nothing was undone" }, 409);
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  expect(await screen.findByText(/ada's notes for the fleet changed since they were accepted/)).toBeTruthy();
});

test('Tidy up all notes asks for a tidy of the fleet and stays on this item', async () => {
  show(twoScopes());
  fireEvent.click(screen.getByRole('button', { name: 'Tidy up all notes' }));
  await waitFor(() => expect(posts.filter((p) => p.route === TIDY)).toHaveLength(1));
  expect(await screen.findByText('Tidying up. The plan updates here.')).toBeTruthy();
  expect(screen.queryByText(/nothing to tidy/i)).toBeNull();
});

test('a tidy with nothing to tidy says so', async () => {
  replies[TIDY] = () => json({ id: '', changes: 0 });
  show(twoScopes());
  fireEvent.click(screen.getByRole('button', { name: 'Tidy up all notes' }));
  expect(await screen.findByText(/nothing to tidy/i)).toBeTruthy();
  expect(loc.value.path).toBe('/app/inbox');
});

test('a tidied scope that found nothing to change says so', () => {
  show({ notes: [], scopes: [scope('ada', 12, 12, [], { tidy: true })] });
  says(open('ada'), /nothing to tidy/i);
});

test('a scope with nothing to change is not listed beside one with changes', () => {
  show({ notes: [note('n1')], scopes: [scope('ada', 2, 3, [add('c1', 'n1')]), scope('bosun', 12, 12, [], { tidy: true })] });
  expect(header('ada')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^bosun · Fleet/ })).toBeNull();
});

test('note text and reasons render as restricted markdown, never as HTML', () => {
  const hostile = '**bold** <img src=x onerror="window.pwned=1"> [go](javascript:alert(1))';
  const view = show({
    notes: [note('n1', 'ada', `${hostile} proposed`)],
    scopes: [
      scope('ada', 2, 2, [
        change('c1', 'combine', { saved: [`- ${hostile} saved`], proposals: ['n1'], note: `${hostile} result`, reason: `${hostile} reason` }),
        change('c2', 'skip', { covered_by: `${hostile} covered`, reason: 'said' }),
      ]),
    ],
  });
  const region = open('ada');
  for (const word of ['proposed', 'saved', 'result', 'reason', 'covered']) says(region, new RegExp(word));
  expect(view.container.querySelectorAll('img')).toHaveLength(0);
  expect(view.container.querySelectorAll('a[href^="javascript"]')).toHaveLength(0);
  expect([...region.querySelectorAll('strong')].map((s) => s.textContent)).toContain('bold');
});

// A combine of saved fact 1 and a proposal, and a removal of a saved line that the combine's note makes redundant.
const coveredRemoval = (): Plan => ({
  notes: [note('n1')],
  scopes: [
    scope('ada', 2, 1, [
      change('c1', 'combine', { saved: [line(1)], proposals: ['n1'], note: 'the gate and the lint run together' }),
      change('c2', 'drop', { saved: [line(2)], covered_by: 'the gate and the lint run together' }),
    ]),
  ],
});
const coveredProposal = (): Plan => ({
  notes: [note('n1'), note('n2')],
  scopes: [scope('ada', 4, 5, [add('c1', 'n1'), change('c2', 'skip', { proposals: ['n2'], covered_by: 'result of c1' })])],
});

test('leaving a change out shows the saved line it covered as staying, and the counts follow', () => {
  show(coveredRemoval());
  const region = open('ada');
  says(screen.getByText(/notes? proposed/), /1 removed/);
  press(nth(region, 1), 'Leave out');
  says(nth(region, 2), /Stays, because the note that would replace it was left out/);
  says(header('ada'), /2 → 2 of 30/);
  expect(screen.getByText(/notes? proposed/).textContent).not.toMatch(/removed/);
  expect(within(nth(region, 2)).queryByRole('button', { name: 'Leave out' })).toBeNull();
  press(nth(region, 1), 'Put back');
  expect(nth(region, 2).textContent).not.toMatch(/Stays, because/);
  says(header('ada'), /2 → 1 of 30/);
});

test('editing a change shows the saved line it covered as staying because it was edited', () => {
  show(coveredRemoval());
  const region = open('ada');
  edit(nth(region, 1), 'my own words');
  says(nth(region, 2), /Stays, because the note that would replace it was edited/);
  says(header('ada'), /2 → 2 of 30/);
  fireEvent.input(within(nth(region, 1)).getByRole('textbox', { name: 'Note' }), { target: { value: '  the gate and the lint run together ' } });
  expect(nth(region, 2).textContent).not.toMatch(/Stays, because/);
});

test('the box an edit opens keeps the label of the text it replaces', () => {
  show(coveredRemoval());
  const region = open('ada');
  press(nth(region, 1), 'Edit');
  says(nth(region, 1), /Becomes: ?Why:/);
});

test('a skipped proposal whose cover is left out or edited says what becomes of it', () => {
  show(coveredProposal());
  const region = open('ada');
  press(nth(region, 1), 'Leave out');
  says(nth(region, 2), /Left out too/);
  says(screen.getByText(/notes? proposed/), /2 left out/);
  press(nth(region, 1), 'Put back');
  edit(nth(region, 1), 'my own words');
  says(nth(region, 2), /Comes up again after you accept/);
  says(screen.getByText(/notes? proposed/), /1 to come up again/);
  expect(screen.getByText(/notes? proposed/).textContent).not.toMatch(/already covered/);
});

test('a cover that a saved line still says keeps its rows as planned', () => {
  show({
    notes: [note('n1'), note('n2')],
    scopes: [
      scope('ada', 3, 2, [
        change('c1', 'combine', { saved: [line(1)], proposals: ['n1'], note: 'saved fact 1' }),
        change('c2', 'drop', { saved: [line(3)], covered_by: 'saved fact 1' }),
        change('c3', 'skip', { proposals: ['n2'], covered_by: 'a note no change touches' }),
      ]),
    ],
  });
  const region = open('ada');
  press(nth(region, 1), 'Leave out');
  expect(nth(region, 2).textContent).not.toMatch(/Stays, because/);
  expect(nth(region, 3).textContent).not.toMatch(/Left out too/);
});

test('notes past 30 are said by the button before accepting, with how many changes to put back', () => {
  show({
    notes: [note('n1')],
    scopes: [
      scope('ada', 30, 27, [
        change('c1', 'combine', { saved: [line(1), line(2), line(3), line(4)], note: 'facts 1 to 4' }),
        change('c2', 'drop', { saved: [line(5)], covered_by: 'facts 1 to 4' }),
        add('c3', 'n1'),
      ], { after: 30 }),
    ],
  });
  expect(screen.queryByText(/of 30 notes/)).toBeNull();
  press(nth(open('ada'), 1), 'Leave out');
  expect(screen.getByText('ada · Fleet would have 34 of 30 notes. Put back 1 more change.')).toBeTruthy();
  expect(screen.getByText(/notes? proposed/).textContent).not.toMatch(/stays within/);
  expect(accept().disabled).toBe(false);
});

test('a plan that is over 30 as it stands says what is left to do', () => {
  show({ notes: [], scopes: [scope('ada', 40, 32, [change('c1', 'drop', { saved: [line(1)] })])] });
  expect(screen.getByText('ada · Fleet would have 32 of 30 notes. Leave out new notes, or remove saved notes on the Crew page.')).toBeTruthy();
});

test('a refusal over 30 keeps every choice and names whose notes, never the id', async () => {
  show(twoScopes());
  const region = open('ada');
  edit(nth(region, 2), 'my own words');
  replies[route('accept')] = () => json({ error: 'scope s-bosun: these choices would leave 33 notes and 30 is the most: keep enough of the plan that 3 more come out', over_limit: { scope: 's-bosun', after: 33, limit: 30, excess: 3 } }, 400);
  fireEvent.click(accept());
  await screen.findByText('bosun · Fleet would have 33 of 30 notes. Keep enough of the changes that 3 more notes come out.');
  expect(document.body.textContent).not.toMatch(/s-bosun|scope/);
  expect(within(nth(region, 2)).getByRole<HTMLInputElement>('textbox', { name: 'Note' }).value).toBe('my own words');
  expect(header('bosun').getAttribute('aria-expanded')).toBe('true');
});

test('the applied line says what the server kept, whatever the page expected', async () => {
  replies[route('accept')] = () => json({ answered: id, kept: { 's-ada': { saved: 1, waiting: 1 } } });
  show({
    notes: [note('n1'), note('n2')],
    scopes: [scope('ada', 3, 3, [change('c1', 'drop', { saved: [line(1)] }), add('c2', 'n1'), change('c3', 'skip', { proposals: ['n2'], covered_by: 'already said' })])],
  });
  fireEvent.click(accept());
  await screen.findByRole('button', { name: 'Undo' });
  expect(screen.getAllByRole('status')[0].textContent?.trim()).toBe('Applied. 1 proposal: 1 new. 1 saved note stayed and 1 proposed note will come up again.');
});

test('once applied the title says the notes changed, and Undo or a new plan goes back to the proposal', async () => {
  const title = () => screen.getByRole('heading', { level: 2 }).textContent;
  show(twoScopes());
  expect(title()).toMatch(/proposes 3 changes to crew notes/);
  fireEvent.click(accept());
  await screen.findByRole('button', { name: 'Undo' });
  expect(title()).toBe('Crew notes changed');
  fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
  await waitFor(() => expect(title()).toBe('Crew notes restored'));
  cleanup();
  const again = show(twoScopes());
  fireEvent.click(accept());
  await screen.findByRole('button', { name: 'Undo' });
  const next = twoScopes();
  next.scopes[1] = { ...next.scopes[1], plan: 'p-bosun-2' };
  again.push(next);
  expect(title()).toMatch(/proposes 3 changes to crew notes/);
  expect(accept()).toBeTruthy();
});

// The fleet's next open item, as the server pushes it after an answer.
const pushNext = (plan: Plan, fleet = 'zulu') =>
  act(async () => {
    inboxItems.value = [{ id: `${id}-next`, session: '_admiral', kind: 'crew_notes', crew_notes: { fleet, ship: '', run_date: '', ...plan } } as never];
  });
const left = () => screen.queryByRole('link', { name: /^Open (it|them)$/ });

test('after accept the page counts the notes still waiting and links to them', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  await screen.findByRole('button', { name: 'Undo' });
  expect(left()).toBeNull();
  await pushNext({ notes: [note('w1'), note('w2')], scopes: [], more_waiting: 3 }, 'other');
  expect(left()).toBeNull();
  await pushNext({ notes: [note('w1'), note('w2')], scopes: [], more_waiting: 3 });
  expect(screen.getByText(/5 notes are still waiting\./)).toBeTruthy();
  expect(left()!.getAttribute('href')).toBe(`/app/inbox/_admiral/item/${id}-next?fleet=zulu`);
  // A modified click is the browser's: another tab or window.
  expect(fireEvent.click(left()!, { metaKey: true })).toBe(true);
  expect(loc.value.path).toBe('/app/inbox');
});

test('after accept a tidy still to be finished is linked without a count', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  await screen.findByRole('button', { name: 'Undo' });
  await pushNext({ notes: [], scopes: [scope('cook', 30, 30, [], { state: 'working', tidy: true })] });
  expect(screen.getByText(/The tidy isn't finished\./)).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Open it' })).toBeTruthy();
});

test('after Undo the page says the proposals are back and links to them', async () => {
  show(twoScopes());
  fireEvent.click(accept());
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  expect(await screen.findByText('Undone. The notes are as they were, and the proposals are back.')).toBeTruthy();
  await pushNext({ notes: [note('n1')], scopes: [] });
  expect(left()!.textContent).toBe('Open it');
});

test('an Undo with no proposals behind it does not say any are back', async () => {
  show({ notes: [], scopes: [scope('ada', 12, 11, [change('c1', 'drop', { saved: [line(1)] })], { tidy: true })] });
  fireEvent.click(accept());
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  expect(await screen.findByText('Undone. The notes are as they were.')).toBeTruthy();
});

const failedScope = (error: string) => scope('ada', 30, 30, [], { state: 'failed', error, plan: undefined, basis: undefined });
const workingScope = () => scope('ada', 30, 30, [], { state: 'working', plan: undefined, basis: undefined });
// The first status holds what a tap said, the second what the plans did.
const status = () => screen.getAllByRole('status')[1];
const tidyUp = () => fireEvent.click(screen.getByRole('button', { name: 'Tidy up all notes' }));
const overLimit = () =>
  json({ error: 'scope s-bosun: these choices would leave 33 notes and 30 is the most', over_limit: { scope: 's-bosun', after: 33, limit: 30, excess: 3 } }, 400);

test('a scope whose check failed lists the notes waiting on it and who proposed them', () => {
  show({ notes: [note('n1', 'ada', 'the gate needs tmux')], scopes: [failedScope('These notes are too many to plan together.')] });
  const region = open('ada');
  says(region, /Proposed by Dory: ?the gate needs tmux/);
  expect(region.textContent).not.toMatch(/No changes/);
});

test('the tidy message goes once the new plan is ready', async () => {
  const page = show(twoScopes());
  tidyUp();
  await screen.findByText('Tidying up. The plan updates here.');
  const working = twoScopes();
  working.scopes[0] = { ...working.scopes[0], state: 'working', tidy: true, plan: undefined };
  page.push(working);
  expect(screen.getByText('Tidying up. The plan updates here.')).toBeTruthy();
  const next = twoScopes();
  next.scopes[0] = { ...next.scopes[0], plan: 'p-ada-2' };
  page.push(next);
  expect(screen.queryByText('Tidying up. The plan updates here.')).toBeNull();
});

test('nothing to tidy is no longer said once the plans change', async () => {
  replies[TIDY] = () => json({ id: '', changes: 0 });
  const page = show(twoScopes());
  tidyUp();
  await screen.findByText('There is nothing to tidy.');
  const next = twoScopes();
  next.scopes[0] = { ...next.scopes[0], plan: 'p-ada-2' };
  page.push(next);
  expect(screen.queryByText('There is nothing to tidy.')).toBeNull();
});

test('a refusal over 30 goes with the plan it was about, and never hides another scope that is over', async () => {
  const over = twoScopes();
  over.scopes[0] = scope('ada', 40, 32, [change('c1', 'drop', { saved: [line(1)] })]);
  const page = show(over);
  replies[route('accept')] = overLimit;
  fireEvent.click(accept());
  await screen.findByText(/bosun · Fleet would have 33 of 30 notes\. Keep enough of the changes that 3 more notes come out\./);
  expect(screen.getByText(/ada · Fleet would have 32 of 30 notes/)).toBeTruthy();
  const next = { ...over, scopes: [over.scopes[0], { ...over.scopes[1], plan: 'p-bosun-2' }] };
  page.push(next);
  expect(screen.queryByText(/would have 33 of 30/)).toBeNull();
});

test('another refusal of an accept goes when a plan changes', async () => {
  const page = show(twoScopes());
  replies[route('accept')] = () => json({ error: 'the notes file could not be written' }, 500);
  fireEvent.click(accept());
  await screen.findByText('the notes file could not be written');
  const next = twoScopes();
  next.scopes[0] = { ...next.scopes[0], plan: 'p-ada-2' };
  page.push(next);
  expect(screen.queryByText('the notes file could not be written')).toBeNull();
});

test('a new note that was edited and then left out still shows the edited text, and Put back restores it', () => {
  show({ notes: [note('n1', 'ada', 'as proposed')], scopes: [scope('ada', 1, 2, [change('c1', 'add', { note: 'as proposed', proposals: ['n1'] })])] });
  const region = open('ada');
  press(nth(region, 1), 'Leave out');
  says(nth(region, 1), /Note: ?as proposed/);
  press(nth(region, 1), 'Put back');
  edit(nth(region, 1), 'my own words');
  press(nth(region, 1), 'Leave out');
  says(nth(region, 1), /Note: ?my own words/);
  press(nth(region, 1), 'Put back');
  expect(within(nth(region, 1)).getByRole<HTMLInputElement>('textbox', { name: 'Note' }).value).toBe('my own words');
});

test('every proposal stays counted when a change made from two of them is left out', () => {
  show({ notes: [note('n1'), note('n2')], scopes: [scope('ada', 1, 2, [change('c1', 'add', { proposals: ['n1', 'n2'] })])] });
  expect(screen.getByText(/notes proposed/).textContent).toMatch(/^2 notes proposed: 2 new\./);
  press(nth(open('ada'), 1), 'Leave out');
  expect(screen.getByText(/notes proposed/).textContent).toMatch(/^2 notes proposed: 2 left out\./);
});

test('saved notes are counted apart from the proposed ones', () => {
  show(coveredRemoval());
  expect(screen.getByText(/note proposed/).textContent).toMatch(/^1 note proposed: 1 combined\. Saved notes: 1 removed\./);
});

test('a plan becoming ready and a check failing are each announced', () => {
  const page = show({ notes: [note('n1')], scopes: [workingScope()] });
  const region = status();
  expect(region.textContent).toBe('');
  page.push({ notes: [note('n1')], scopes: [scope('ada', 1, 2, [add('c1', 'n1')])] });
  expect(status()).toBe(region);
  expect(region.textContent).toBe('The plan for ada · Fleet is ready.');
  page.push({ notes: [note('n1')], scopes: [workingScope()] });
  expect(region.textContent).toBe('');
  page.push({ notes: [note('n1')], scopes: [failedScope('The model did not answer.')] });
  expect(region.textContent).toBe("The check didn't run for ada · Fleet.");
});

const replanned = (changes: Change[], extra: Partial<Scope> = {}) => {
  const next = twoScopes();
  next.scopes[0] = scope('ada', 20, 22, changes, { plan: 'p-ada-2', ...extra });
  return next;
};
const reworded = (id: string, proposal: string) => change(id, 'add', { proposals: [proposal], note: `reworded ${id}` });
const field = (n: number) => within(screen.getByRole('region', { name: 'ada · Fleet' })).getByRole<HTMLInputElement>('textbox', { name: 'Note' });
const kept = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Your edit' }).value;

test('an edit and a left out note go to the change made from the same notes, and the field keeps the focus', async () => {
  const page = show(twoScopes());
  const ada = open('ada');
  press(nth(ada, 1), 'Leave out');
  edit(nth(ada, 2), 'my own words');
  const box = field(2);
  box.focus();
  page.push(replanned([add('c9', 'n9'), reworded('c1b', 'n1'), reworded('c2b', 'n2')]));
  const moved = within(screen.getByRole('region', { name: 'ada · Fleet' })).getByRole<HTMLInputElement>('textbox', { name: 'Note' });
  expect(moved).toBe(box);
  expect(moved.value).toBe('my own words');
  expect(document.activeElement).toBe(box);
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({ c1b: { leave_out: true }, c2b: { note: 'my own words' } });
});

test('while the plan is worked out again the edit stays in its field and Accept waits for it', async () => {
  const page = show(twoScopes());
  edit(nth(open('ada'), 2), 'my own words');
  const box = field(2);
  box.focus();
  page.push(replanned([], { state: 'working', plan: undefined, basis: undefined }));
  expect(field(2)).toBe(box);
  expect(box.disabled).toBe(false);
  expect(document.activeElement).toBe(box);
  expect(accept().disabled).toBe(true);
  says(accept().parentElement!, /your edit in ada · Fleet/i);
  page.push(replanned([reworded('c1b', 'n1'), reworded('c2b', 'n2')]));
  expect(box.value).toBe('my own words');
  expect(accept().disabled).toBe(false);
});

test('an edit whose notes changed stays on the page to be copied, through later choices', () => {
  const page = show(twoScopes());
  const ada = open('ada');
  edit(nth(ada, 1), 'my own words');
  page.push(replanned([change('c5', 'add', { proposals: ['n1', 'n2'] })]));
  expect(kept()).toBe('my own words');
  says(document.body, /notes under your edit in ada · Fleet changed/i);
  press(nth(screen.getByRole('region', { name: 'ada · Fleet' }), 1), 'Leave out');
  expect(kept()).toBe('my own words');
});

test('an edit box opened and not typed in follows the new plan and is not sent as an edit', async () => {
  const page = show(twoScopes());
  edit(nth(open('ada'), 1), add('c1', 'n1').note);
  page.push(replanned([reworded('c1b', 'n1'), reworded('c2b', 'n2')]));
  expect(field(1).value).toBe('reworded c1b');
  expect(screen.queryByRole('textbox', { name: 'Your edit' })).toBeNull();
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({});
});

test('two changes made from the same lines keep their own choices', async () => {
  const twice = (id: string) => change(id, 'drop', { saved: ['- 2026-12-01 (s): same line'] });
  show({ notes: [], scopes: [scope('ada', 3, 1, [twice('d1'), twice('d1-2')], { tidy: true })] });
  press(nth(open('ada'), 1), 'Leave out');
  expect(within(screen.getByRole('region', { name: 'ada · Fleet' })).getAllByRole('button', { name: 'Put back' })).toHaveLength(1);
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({ d1: { leave_out: true } });
});

test('an accept does not claim a left out or covered proposal was applied', async () => {
  show({ notes: [note('n1'), note('n2')], scopes: [scope('ada', 3, 4, [add('c1', 'n1'), change('c2', 'skip', { proposals: ['n2'], covered_by: 'already said' })])] });
  replies[route('accept')] = () => json({ answered: id });
  press(nth(open('ada'), 1), 'Leave out');
  fireEvent.click(accept());
  await screen.findByText('Applied. 2 proposals: 1 already covered, 1 left out.');
});

test('an accept of both kinds of change says so with one colon', async () => {
  show({ notes: [note('n1')], scopes: [scope('ada', 3, 3, [add('c1', 'n1'), change('d1', 'drop', { saved: ['- 2026-12-01 (s): old'] })])] });
  replies[route('accept')] = () => json({ answered: id });
  fireEvent.click(accept());
  await screen.findByText('Applied. 1 proposal: 1 new; 1 saved note removed.');
});

test('an edit is kept on the page when the new plan fails or its scope leaves the item', () => {
  const page = show(twoScopes());
  edit(nth(open('ada'), 1), 'my own words');
  page.push(replanned([], { state: 'failed', error: 'The model did not answer.', plan: undefined, basis: undefined }));
  expect(kept()).toBe('my own words');
  const next = twoScopes();
  next.scopes = [next.scopes[1]];
  page.push(next);
  expect(kept()).toBe('my own words');
});

test('a left out note is said to be dropped when the new plan has no change for it', () => {
  const page = show(twoScopes());
  press(nth(open('ada'), 1), 'Leave out');
  page.push(replanned([], { state: 'failed', error: 'The model did not answer.', plan: undefined, basis: undefined }));
  says(screen.getByRole('region', { name: 'ada · Fleet' }), /choices on them were dropped/);
});

test('Edit puts the cursor in the box it opens', () => {
  show(twoScopes());
  const region = open('ada');
  press(nth(region, 1), 'Edit');
  expect(document.activeElement).toBe(within(nth(region, 1)).getByRole('textbox', { name: 'Note' }));
});

test('after Accept and after Undo the focus is on something still on the page', async () => {
  show(twoScopes());
  accept().focus();
  fireEvent.click(accept());
  const undo = await screen.findByRole('button', { name: 'Undo' });
  await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  undo.focus();
  fireEvent.click(undo);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull());
  await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  expect(document.activeElement?.isConnected).toBe(true);
});

const heading = () => document.querySelector('.peek-head h2');

test('a tap that neither accepts nor undoes leaves the focus where the reader is', async () => {
  show(twoScopes());
  replies[TIDY] = () => json({ id: '', changes: 0 });
  tidyUp();
  await screen.findByText('There is nothing to tidy.');
  expect(document.activeElement).not.toBe(heading());
  replies[route('accept')] = () => json({ error: 'the notes file could not be written' }, 500);
  fireEvent.click(accept());
  await screen.findByText('the notes file could not be written');
  await waitFor(() => expect(accept().getAttribute('aria-busy')).not.toBe('true'));
  expect(document.activeElement).not.toBe(heading());
});

test('a tidy message that has gone stays gone when the plans look as before, and the failed check is announced', async () => {
  const plan = { notes: [note('n1')], scopes: [failedScope('The model did not answer.')] };
  const page = show(plan);
  tidyUp();
  await screen.findByText('Tidying up. The plan updates here.');
  page.push({ notes: [note('n1')], scopes: [workingScope()] });
  page.push({ notes: [note('n1')], scopes: [failedScope('The model did not answer.')] });
  expect(screen.queryByText('Tidying up. The plan updates here.')).toBeNull();
  expect(status().textContent).toBe("The check didn't run for ada · Fleet.");
});

test('a message about a ready plan does not return when the same plan does', async () => {
  replies[TIDY] = () => json({ id: '', changes: 0 });
  const page = show(twoScopes());
  tidyUp();
  await screen.findByText('There is nothing to tidy.');
  const working = twoScopes();
  working.scopes[0] = { ...working.scopes[0], state: 'working' };
  page.push(working);
  page.push(twoScopes());
  expect(screen.queryByText('There is nothing to tidy.')).toBeNull();
});

test('a tidy still being worked out does not say there is nothing to change', () => {
  show({ notes: [], scopes: [scope('ada', 12, 12, [], { state: 'working', tidy: true, plan: undefined, basis: undefined })] });
  expect(screen.queryByText(/Nothing to change/)).toBeNull();
});

test('a failed tidy opens to a line about the saved notes', () => {
  show({ notes: [], scopes: [scope('ada', 12, 12, [], { state: 'failed', error: 'The model did not answer.', tidy: true, plan: undefined, basis: undefined })] });
  expect(screen.queryByText(/Nothing to change/)).toBeNull();
  says(open('ada'), /saved notes are as they were/);
});

test.each([
  ['ready', "The plan for ada · Fleet is ready.", () => scope('ada', 1, 2, [add('c1', 'n1')])],
  ['failed', "The check didn't run for ada · Fleet.", () => failedScope('The model did not answer.')],
])('a scope turning %s is announced while another is still being tidied', async (_, said, turned) => {
  const other = scope('bosun', 5, 6, [add('c3', 'n3')]);
  const working = { ...other, state: 'working' as const, tidy: true, plan: undefined, basis: undefined };
  const notes = [note('n1'), note('n3', 'bosun')];
  const page = show({ notes, scopes: [scope('ada', 1, 2, [add('c1', 'n1')]), other] });
  tidyUp();
  await screen.findByText('Tidying up. The plan updates here.');
  page.push({ notes, scopes: [workingScope(), working] });
  page.push({ notes, scopes: [turned(), working] });
  expect(screen.getByText('Tidying up. The plan updates here.')).toBeTruthy();
  expect(status().textContent).toBe(said);
});

test('a tidy that is finished is not said to be under way again when a later note is worked out', async () => {
  const page = show(twoScopes());
  tidyUp();
  await screen.findByText('Tidying up. The plan updates here.');
  page.push({ notes: [], scopes: [workingScope()] });
  page.push(twoScopes());
  expect(screen.queryByText('Tidying up. The plan updates here.')).toBeNull();
  page.push({ notes: [], scopes: [workingScope()] });
  expect(screen.queryByText('Tidying up. The plan updates here.')).toBeNull();
});

test('a refused accept leaves the advice for a scope that is over as it stands, until the choices bring it under', async () => {
  show({ notes: [note('n1')], scopes: [scope('ada', 30, 31, [add('c1', 'n1')])] });
  replies[route('accept')] = () => json({ error: 'over', over_limit: { scope: 's-ada', after: 31, limit: 30, excess: 1 } }, 400);
  const advice = 'ada · Fleet would have 31 of 30 notes. Leave out new notes, or remove saved notes on the Crew page.';
  fireEvent.click(accept());
  await waitFor(() => expect(accept().disabled).toBe(false));
  expect(screen.getByText(advice)).toBeTruthy();
  fireEvent.click(within(screen.getByRole('region', { name: 'ada · Fleet' })).getByRole('button', { name: 'Leave out' }));
  expect(screen.queryByText(/would have/)).toBeNull();
});

test('a scope that is only taking in a new note is not said to be a tidy', async () => {
  const page = show(twoScopes());
  tidyUp();
  await screen.findByText('Tidying up. The plan updates here.');
  const next = twoScopes();
  next.scopes[0] = { ...next.scopes[0], plan: 'p-ada-2' };
  next.scopes[1] = { ...next.scopes[1], state: 'working', plan: undefined };
  page.push(next);
  expect(screen.queryByText('Tidying up. The plan updates here.')).toBeNull();
});

const mixed = (): Plan => ({
  notes: [note('n1'), note('n3', 'bosun')],
  scopes: [scope('ada', 1, 2, [add('c1', 'n1')]), scope('bosun', 5, 5, [], { state: 'failed', error: 'The model did not answer.', plan: undefined, basis: undefined })],
});
const adaReplanned = (plan: Plan) => (plan.scopes[0] = { ...plan.scopes[0]!, plan: 'p-ada-2' });
const bosunReady = (plan: Plan) => (plan.scopes[1] = scope('bosun', 5, 6, [add('c3', 'n3')]));

test.each([
  ["Accept what's ready", () => route('accept'), bosunReady],
  ['Retry', () => route('retry'), adaReplanned],
  ['Tidy up all notes', () => TIDY, adaReplanned],
])("%s failing is still said when another member's plan changes during the request", async (button, path, change) => {
  let answer = (_: Response) => {};
  replies[path()] = () => new Promise<Response>((resolve) => (answer = resolve));
  const page = show(mixed());
  fireEvent.click(screen.getByRole('button', { name: button }));
  await waitFor(() => expect(posts).toHaveLength(1));
  const next = mixed();
  change(next);
  page.push(next);
  answer(json({ error: 'the notes file could not be written' }, 500));
  expect(await screen.findByText('the notes file could not be written')).toBeTruthy();
});

test('a stale refusal that lands after a plan changed during the request leaves no error', async () => {
  let answer = (_: Response) => {};
  replies[route('accept')] = () => new Promise<Response>((resolve) => (answer = resolve));
  const page = show(twoScopes());
  fireEvent.click(accept());
  await waitFor(() => expect(posts).toHaveLength(1));
  const next = twoScopes();
  next.scopes[1] = { ...next.scopes[1]!, plan: 'p-bosun-2' };
  page.push(next);
  answer(json({ error: 'the plan changed since you read it', stale: ['s-bosun'] }, 409));
  await waitFor(() => expect(accept().disabled).toBe(false));
  expect(screen.queryByText('the plan changed since you read it')).toBeNull();
  expect(screen.queryByText(/New notes arrived/)).toBeNull();
});

const itemOf = (of: string, plan: Plan) =>
  ({ version: 1, id: of, session: '_admiral', name: 'Admiral', kind: 'crew_notes', title: 'Crew notes for Westwind', created: '2026-11-12T10:00:00Z', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', ...plan } }) as unknown as InboxItem;
const serve = (of: string, plan: Plan) =>
  act(async () => {
    inboxItems.value = [itemOf(of, plan)];
  });
// The link moves between items only inside the whole Inbox, which is what a reload would throw away.
const inbox = (plan: Plan) => {
  go(`/app/inbox/_admiral/item/${id}`, '?fleet=zulu');
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  inboxItems.value = [itemOf(id, plan)];
  render(<InboxPanel surface={{ id: 'inbox', title: 'Inbox', scoped: false, line: '' } as unknown as Surface} title phone={false} />);
};

type How = 'Accept' | 'Undo';
/** Accepts, undoes it if asked, then follows the page's link to the item the fleet has open next. */
const acceptAndFollow = async (how: How, next: Plan) => {
  fireEvent.click(accept());
  const undo = await screen.findByRole('button', { name: 'Undo' });
  if (how === 'Undo') {
    fireEvent.click(undo);
    await screen.findByText(/^Undone\./);
  }
  id = `${id}-next`;
  replies[route('accept')] = () => json({ answered: id });
  await serve(id, next);
  const link = left()!;
  link.focus();
  expect(fireEvent.click(link)).toBe(false);
  expect(loc.value.path).toBe(`/app/inbox/_admiral/item/${id}`);
  expect(loc.value.search).toBe('?fleet=zulu');
};

// Bosun is planned again while its choices are on screen, so the accept leaves it to the fleet's next item.
const acceptAroundChoices = async (next: (kept: { notes: Note[]; bosun: Scope }) => Plan) => {
  const bosun = scope('bosun', 5, 7, [add('c3', 'n3'), add('c4', 'n4')]);
  const notes = [note('n1'), note('n3', 'bosun'), note('n4', 'bosun')];
  const ada = scope('ada', 20, 21, [add('c1', 'n1')]);
  inbox({ notes, scopes: [ada, bosun] });
  const region = open('bosun');
  edit(nth(region, 1), 'my own words');
  press(nth(region, 2), 'Leave out');
  // A new plan combines the two, so the edit matches nothing and no longer holds Accept when bosun is planned once more.
  const merged = { ...bosun, plan: 'p-bosun-merged', changes: [change('m1', 'combine', { proposals: ['n3', 'n4'] })] };
  await serve(id, { notes, scopes: [ada, merged] });
  await serve(id, { notes, scopes: [ada, { ...merged, state: 'working' }] });
  const kept = { notes: notes.slice(1), bosun };
  await acceptAndFollow('Accept', next(kept));
  return kept;
};

test('choices on a member still being planned are still made on the item it moves to', async () => {
  const { notes, bosun } = await acceptAroundChoices(({ notes, bosun }) => ({ notes, scopes: [{ ...bosun, state: 'working', plan: '', changes: [] }] }));
  open('bosun');

  await serve(id, { notes, scopes: [{ ...bosun, plan: 'p-bosun-2', changes: [add('d3', 'n3'), add('d4', 'n4')] }] });
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({ d3: { note: 'my own words' }, d4: { leave_out: true } });
});

test('choices that match nothing on the next item are said to be dropped and the typed text is kept', async () => {
  await acceptAroundChoices(({ notes, bosun }) => ({ notes, scopes: [{ ...bosun, plan: 'p-bosun-2', changes: [change('d5', 'combine', { proposals: ['n3', 'n4'] })] }] }));
  expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Your edit' }).value).toBe('my own words');
  screen.getByText('These notes changed, so your choices on them were dropped.');
});

test.each(['Accept', 'Undo'] as const)('an edit on a left out change is still there behind Put back on the item the link after %s opens', async (how) => {
  const bosun = scope('bosun', 5, 6, [add('c3', 'n3')]);
  const notes = [note('n1'), note('n3', 'bosun')];
  const ada = scope('ada', 20, 21, [add('c1', 'n1')]);
  inbox({ notes, scopes: [ada, bosun] });
  const region = open('bosun');
  edit(nth(region, 1), 'my own words');
  press(nth(region, 1), 'Leave out');
  await serve(id, { notes, scopes: [ada, { ...bosun, state: 'working' }] });
  const working: Scope = { ...bosun, state: 'working', plan: '', changes: [] };
  // Undo brings ada's proposal back beside bosun's.
  await acceptAndFollow(how, how === 'Undo' ? { notes, scopes: [ada, working] } : { notes: notes.slice(1), scopes: [working] });

  // The link went with the old page, so the new one takes the focus.
  expect(document.activeElement?.tagName).toBe('H2');
  const next = open('bosun');
  expect(screen.queryByRole('textbox', { name: 'Your edit' })).toBeNull();
  within(nth(next, 1)).getByRole('button', { name: 'Put back' });
  within(nth(next, 1)).getByText('my own words');
  await serve(id, { notes: notes.slice(1), scopes: [{ ...bosun, plan: 'p-bosun-2', changes: [add('d3', 'n3')] }] });
  press(nth(next, 1), 'Put back');
  fireEvent.click(accept());
  await waitFor(() => expect(sent('accept')).toHaveLength(1));
  expect(sent('accept')[0].changes).toEqual({ d3: { note: 'my own words' } });
});

test('a member with nothing left to change is still listed to say its choices were dropped', async () => {
  const cook = scope('cook', 3, 4, [add('c9', 'n9')]);
  await acceptAroundChoices(({ notes, bosun }) => ({ notes: [...notes, note('n9', 'cook')], scopes: [cook, { ...bosun, plan: 'p-bosun-2', after: 5, changes: [] }] }));
  screen.getByText('These notes changed, so your choices on them were dropped.');
});
