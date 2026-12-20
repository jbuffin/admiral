import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { useState } from 'preact/hooks';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { missionFold, readCrewMember } from './crewItems';
import type { Entry } from './inbox';
import { lockedBy } from './itemActions';
import { CrewMemberBody, CrewNotesBody, type MemberStep, MissionBody, useCrewNotes } from './PeekCrew';
import { Failure, useActing } from './PeekItem';

const gets: string[] = [];
beforeEach(() => {
  serve(() => new Response('{}'));
});
afterEach(() => {
  gets.length = 0;
  vi.unstubAllGlobals();
});

const entry = (id: string, item: Record<string, unknown>) => ({ key: `item:_admiral/${id}`, type: 'item', session: '_admiral', id, folded: null, since: 0, item: { id, ...item } }) as unknown as Entry;

interface Sent {
  path: string;
  body: unknown;
}

/** Answers every GET with the crew's saved lines, and every other request with `reply`; returns the other requests. */
function serve(reply: (path: string) => Response, crew: () => Response | Promise<Response> = () => crewReply({})) {
  const sent: Sent[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'GET') {
        gets.push(path);
        return crew();
      }
      sent.push({ path, body: init?.body ? JSON.parse(init.body as string) : undefined });
      return reply(path);
    }),
  );
  return sent;
}

type SavedLines = { fleet?: string[]; repos?: Record<string, string[]> };
const crewReply = (members: Record<string, SavedLines>, more: Record<string, unknown> = {}) =>
  new Response(JSON.stringify({ harness: 'claude', members: Object.entries(members).map(([name, n]) => ({ name, notes: { fleet: n.fleet ?? [], repos: n.repos ?? {} } })), unclaimed: [], warnings: [], errors: [], ...more }));
const line = (n: number) => `2026-11-01 (run-a): saved fact ${n}`;
const lines = (count: number) => Array.from({ length: count }, (_, i) => line(i + 1));

const LOADING = 'Loading saved lines…';
const ready = () => waitFor(() => expect(screen.queryByText(LOADING)).toBeNull());

const press = (name: string, scope: HTMLElement | Document = document) => fireEvent.click(within(scope as HTMLElement).getByRole('button', { name }));
const note = (id: string, member: string, over: Record<string, unknown> = {}) => ({ id, member, role: '', scope: 'fleet', note: `${member} keeps notes`, replaces: null, ...over });

function Notes({ e, fold }: { e: Entry; fold: (t: string) => void }) {
  const acting = useActing(e, fold, lockedBy);
  const state = useCrewNotes(e);
  return <CrewNotesBody entry={e} acting={acting} state={state} decided={() => undefined} fold={fold} />;
}

const notes = (id: string, list: unknown[]) => entry(id, { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: list } });

test('crew notes: keep one, edit another to repo scope, and Send posts only those decisions once', async () => {
  const sent = serve(() => new Response('{}'));
  const fold = vi.fn();
  render(<Notes e={notes('cn-send', [note('n1', 'scout', { role: 'scribe', note: 'Scout dates every entry', replaces: 'scout keeps the log short' }), note('n2', 'ada', { note: 'Ada runs make check first' })])} fold={fold} />);
  const card = (n: number) => screen.getByRole('region', { name: `Note card ${n}` });
  const send = screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement;
  expect(screen.getByText('Scout dates every entry')).toBeTruthy();
  expect(card(1).textContent).toContain('Replaces:');
  expect(card(1).textContent).toContain('scout keeps the log short');
  await ready();
  expect(send.disabled).toBe(false);
  press('Edit', card(2));
  expect(send.disabled).toBe(true);
  expect(screen.getByText('Save or Cancel the open edit first.')).toBeTruthy();
  const text = within(card(2)).getByRole('textbox', { name: 'Edit note 2' });
  const save = () => within(card(2)).getByRole('button', { name: 'Save' }) as HTMLButtonElement;
  fireEvent.input(text, { target: { value: '' } });
  expect(save().disabled).toBe(true);
  fireEvent.input(text, { target: { value: 'Ada runs make check before anything' } });
  press('Repo', card(2));
  expect(within(card(2)).getByRole('button', { name: 'Repo' }).getAttribute('aria-pressed')).toBe('true');
  expect(within(card(2)).getByRole('button', { name: 'Fleet' }).getAttribute('aria-pressed')).toBe('false');
  const repo = within(card(2)).getByRole('textbox', { name: 'Repo (owner/repo)' });
  fireEvent.input(repo, { target: { value: 'acme' } });
  expect(save().disabled).toBe(true);
  fireEvent.input(repo, { target: { value: 'acme/api' } });
  press('Save', card(2));
  expect(within(card(2)).getByRole('button', { name: 'Edit' }).getAttribute('aria-pressed')).toBe('true');
  expect(send.disabled).toBe(false);

  fireEvent.click(send);
  await waitFor(() => expect(fold).toHaveBeenCalledWith('Crew notes sent: 1 kept, 1 edited, 0 dropped'));
  expect(sent).toEqual([
    {
      path: '/api/v1/inbox/_admiral/cn-send/crew-notes',
      body: { notes: { n1: { decision: 'keep' }, n2: { decision: 'edit', note: 'Ada runs make check before anything', scope: 'repo', repo: 'acme/api' } } },
    },
  ]);
});

test('a crew note the server cannot place shows its error on that card and keeps every decision', async () => {
  serve(() => new Response(JSON.stringify({ error: 'nothing was changed: no such line', note: 'n1' }), { status: 422 }));
  render(<Notes e={notes('cn-refused', [note('n1', 'scout'), note('n2', 'ada')])} fold={vi.fn()} />);
  const card = (n: number) => screen.getByRole('region', { name: `Note card ${n}` });
  await ready();
  press('Send');
  expect((await within(card(1)).findByRole('alert')).textContent).toContain('nothing was changed');
  expect(within(card(2)).queryByRole('alert')).toBeNull();
  expect(within(card(1)).getByRole('button', { name: 'Keep' }).getAttribute('aria-pressed')).toBe('true');

  press('Drop', card(1));
  expect(within(card(1)).queryByRole('alert')).toBeNull();
});

function Member({ e, fold, start = 'idle' }: { e: Entry; fold: (t: string) => void; start?: MemberStep }) {
  const acting = useActing(e, fold, lockedBy);
  const [step, setStep] = useState<MemberStep>(start);
  return (
    <>
      <CrewMemberBody entry={e} item={readCrewMember(e.item?.crew_member)} step={step} setStep={setStep} acting={acting} decided={() => undefined} />
      <Failure message={acting.error} />
    </>
  );
}

const member = (id: string, over: Record<string, unknown> = {}) => entry(id, { kind: 'crew_member', crew_member: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', member: 'deckhand', role: 'hand', ad_hoc_run: 'run-c', definition: 'You swab the deck.\n', notes: [note('n1', 'deckhand', { note: 'Deckhand swabs before it paints' })], ...over } });

test('an ad hoc member shows whole, Keep asks first, and the confirm sends one keep', async () => {
  const sent = serve(() => new Response('{}'));
  const fold = vi.fn();
  render(<Member e={member('cm-keep')} fold={fold} />);
  expect(screen.getByText('deckhand', { selector: 'b' })).toBeTruthy();
  expect(screen.getByText('Ad hoc run run-c')).toBeTruthy();
  expect(screen.getByText(/You swab the deck\./)).toBeTruthy();
  expect(screen.getByText('Deckhand swabs before it paints')).toBeTruthy();

  press('Keep');
  expect(screen.getByText("This adds the member to the fleet's crew for every later run and keeps its notes.")).toBeTruthy();
  expect(sent).toEqual([]);
  press('Keep deckhand');
  await waitFor(() => expect(fold).toHaveBeenCalledWith("Kept deckhand in the fleet's crew"));
  expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/cm-keep/crew-member', body: { decision: 'keep' } }]);
});

test('Drop on an ad hoc member says its file is deleted, Cancel backs out, and the confirm sends one drop', async () => {
  const sent = serve(() => new Response(JSON.stringify({ file_removed: true })));
  const fold = vi.fn();
  render(<Member e={member('cm-drop')} fold={fold} />);
  press('Drop');
  expect(screen.getByText('The ad hoc file is deleted and its notes are discarded.')).toBeTruthy();
  press('Cancel');
  expect(screen.getByRole('button', { name: 'Keep' })).toBeTruthy();
  expect(sent).toEqual([]);

  press('Drop');
  press('Drop deckhand');
  await waitFor(() => expect(fold).toHaveBeenCalled());
  expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/cm-drop/crew-member', body: { decision: 'drop' } }]);
});

test('a definition with hidden characters shows them marked, with how many', () => {
  render(<Member e={member('cm-hidden', { definition: 'You swab​ the deck.' })} fold={vi.fn()} />);
  expect(screen.getByText(/You swab⟨U\+200B⟩ the deck\./)).toBeTruthy();
  expect(screen.getByText('This definition has 1 hidden characters, shown as ⟨U+…⟩.')).toBeTruthy();
});

function Mission({ e, fold }: { e: Entry; fold: (t: string) => void }) {
  const acting = useActing(e, fold, lockedBy);
  const [step, setStep] = useState<MemberStep>('idle');
  const m = e.item?.mission as { name: string; text: string; scope: 'fleet' | 'repo'; repo?: string };
  return (
    <>
      <MissionBody entry={e} item={{ fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', repo: '', ...m }} step={step} setStep={setStep} acting={acting} decided={() => undefined} />
      <Failure message={acting.error} />
    </>
  );
}

const mission = (id: string, over: Record<string, unknown> = {}) => entry(id, { kind: 'mission', mission: { name: 'docs-sweep', scope: 'fleet', text: 'Sweep the docs.\nFix the links.\n', ...over } });

test('a mission shows its name and text, Keep says it is saved for the fleet, and the confirm sends one keep', async () => {
  const sent = serve(() => new Response(JSON.stringify({ file_written: true })));
  const fold = vi.fn();
  render(<Mission e={mission('ms-keep')} fold={fold} />);
  expect(screen.getByText('docs-sweep', { selector: 'b' })).toBeTruthy();
  expect(screen.getByText('Fleet')).toBeTruthy();
  expect(screen.getByText(/Sweep the docs\./)).toBeTruthy();

  press('Keep');
  expect(screen.getByText('The mission is saved for every later ship in the fleet.')).toBeTruthy();
  press('Keep docs-sweep');
  await waitFor(() => expect(fold).toHaveBeenCalledWith(missionFold('keep', 'docs-sweep', { file_written: true })));
  expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/ms-keep/mission', body: { decision: 'keep' } }]);
});

test('Drop on a mission says nothing is saved and sends one drop', async () => {
  const sent = serve(() => new Response('{}'));
  const fold = vi.fn();
  render(<Mission e={mission('ms-drop')} fold={fold} />);
  press('Drop');
  expect(screen.getByText('The mission is discarded and nothing is saved.')).toBeTruthy();
  expect(sent).toEqual([]);
  press('Drop docs-sweep');
  await waitFor(() => expect(fold).toHaveBeenCalledWith('Dropped mission docs-sweep'));
  expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/ms-drop/mission', body: { decision: 'drop' } }]);
});

test('a repo mission names its repo and marks hidden characters', () => {
  render(<Mission e={mission('ms-repo', { name: 'api-sweep', scope: 'repo', repo: 'acme/api', text: 'Sweep​ the api.' })} fold={vi.fn()} />);
  expect(screen.getByText('Repo acme/api')).toBeTruthy();
  expect(screen.getByText(/Sweep⟨U\+200B⟩ the api\./)).toBeTruthy();
  expect(screen.getByText('This mission has 1 hidden characters, shown as ⟨U+…⟩.')).toBeTruthy();
});

test('a mission Keep the server refuses shows its error and leaves Keep available', async () => {
  serve(() => new Response(JSON.stringify({ error: 'the fleet already has a mission docs-sweep with other text' }), { status: 409 }));
  render(<Mission e={mission('ms-refused')} fold={vi.fn()} />);
  press('Keep');
  press('Keep docs-sweep');
  expect((await screen.findByRole('alert')).textContent).toContain('already has a mission docs-sweep with other text');
  await waitFor(() => expect((screen.getByRole('button', { name: 'Keep docs-sweep' }) as HTMLButtonElement).disabled).toBe(false));
});

const card = (n: number) => screen.getByRole('region', { name: `Note card ${n}` });
const STAMPED = '2026-11-01 (some-run): uses **pnpm**';

test('a crew note renders its markdown: bold, inline code and a safe link, with no literal markers', () => {
  render(<Notes e={notes('cn-md', [note('n1', 'scout', { note: 'Use **pnpm**, run `make check` and read [the docs](https://example.com/docs)' })])} fold={vi.fn()} />);
  const c = card(1);
  expect(within(c).getByText('pnpm').tagName).toBe('STRONG');
  expect(within(c).getByText('make check').tagName).toBe('CODE');
  const link = within(c).getByRole('link', { name: 'the docs' });
  expect(link.getAttribute('href')).toBe('https://example.com/docs');
  expect(c.textContent).not.toContain('**');
  expect(c.textContent).not.toContain('`');
});

test('a crew note with a fenced block renders it as a code block', () => {
  render(<Notes e={notes('cn-fence', [note('n1', 'scout', { note: 'Run this:\n\n```sh\nmake check\n```\n' })])} fold={vi.fn()} />);
  const code = card(1).querySelector('pre > code');
  expect(code).not.toBeNull();
  expect(code!.textContent).toContain('make check');
  expect(card(1).textContent).not.toContain('```');
});

test('the Replaces line keeps its label, shows the stamp as text and renders the fact as markdown', () => {
  render(<Notes e={notes('cn-replaces', [note('n1', 'scout', { replaces: STAMPED })])} fold={vi.fn()} />);
  const c = card(1);
  expect(within(c).getByText('Replaces:', { selector: 'b' })).toBeTruthy();
  expect(c.textContent).toContain('2026-11-01 (some-run):');
  expect(within(c).getByText('pnpm').tagName).toBe('STRONG');
  expect(c.textContent).not.toContain('**');
  expect(c.querySelector('p p')).toBeNull();
});

test('a Replaces line with no stamp renders as markdown too', () => {
  render(<Notes e={notes('cn-unstamped', [note('n1', 'scout', { replaces: 'uses **pnpm**' })])} fold={vi.fn()} />);
  expect(within(card(1)).getByText('pnpm').tagName).toBe('STRONG');
});

test('raw HTML in a crew note or its Replaces line shows as text and creates no element', () => {
  render(<Notes e={notes('cn-html', [note('n1', 'scout', { note: '<img src=x onerror=alert(1)> and <script>alert(2)</script>', replaces: '2026-11-01 (some-run): <img src=y onerror=alert(3)>' })])} fold={vi.fn()} />);
  const c = card(1);
  expect(c.querySelector('img')).toBeNull();
  expect(c.querySelector('script')).toBeNull();
  expect(c.textContent).toContain('<img src=x onerror=alert(1)>');
  expect(c.textContent).toContain('<script>');
  expect(c.textContent).toContain('<img src=y onerror=alert(3)>');
});

test('a hidden character in a crew note or its Replaces line still shows marked', () => {
  render(<Notes e={notes('cn-hidden', [note('n1', 'scout', { note: 'Scout trusts‮ the log', replaces: '2026-11-01 (some-run): old‮ line' })])} fold={vi.fn()} />);
  expect(card(1).textContent).toContain('Scout trusts⟨U+202E⟩ the log');
  expect(card(1).textContent).toContain('old⟨U+202E⟩ line');
});

test('a hidden character written as an entity shows marked, in a crew note and in its Replaces line', () => {
  render(<Notes e={notes('cn-entity', [note('n1', 'scout', { note: 'Scout trusts &#x202E;the log', replaces: '2026-11-01 (some-run): old &#8203;line' })])} fold={vi.fn()} />);
  expect(card(1).textContent).toContain('Scout trusts ⟨U+202E⟩the log');
  expect(card(1).textContent).toContain('old ⟨U+200B⟩line');
  expect(card(1).textContent).not.toContain('\u202E');
});

test("a link's target shows next to its text when they differ", () => {
  render(<Notes e={notes('cn-link', [note('n1', 'scout', { note: 'Read [the docs](https://example.com/x) and https://example.com/y', replaces: '2026-11-01 (some-run): see [setup](https://example.com/s)' })])} fold={vi.fn()} />);
  const t = card(1).textContent!;
  expect(t).toContain('the docs (https://example.com/x)');
  expect(t).toContain('setup (https://example.com/s)');
  expect(t).not.toContain('https://example.com/y (');
});

test('a crew note that renders to nothing shows its source as text', () => {
  render(<Notes e={notes('cn-empty', [note('n1', 'scout', { note: '[a]: https://example.com "t"' })])} fold={vi.fn()} />);
  expect(card(1).textContent).toContain('[a]: https://example.com "t"');
});

test('the crew notes under a crew member render markdown the same way', () => {
  render(<Member e={member('cm-md', { notes: [note('n1', 'deckhand', { note: 'Swab **first**, then `paint`', replaces: STAMPED })] })} fold={vi.fn()} />);
  const c = card(1);
  expect(within(c).getByText('first').tagName).toBe('STRONG');
  expect(within(c).getByText('paint').tagName).toBe('CODE');
  expect(within(c).getByText('pnpm').tagName).toBe('STRONG');
  expect(c.textContent).not.toContain('**');
  expect(c.textContent).toContain('2026-11-01 (some-run):');
});

test('an edited crew note shows its edited text rendered', () => {
  render(<Notes e={notes('cn-edit-md', [note('n1', 'scout')])} fold={vi.fn()} />);
  press('Edit', card(1));
  fireEvent.input(within(card(1)).getByRole('textbox', { name: 'Edit note 1' }), { target: { value: 'Scout runs **make check** first' } });
  press('Save', card(1));
  expect(within(card(1)).getByText('make check').tagName).toBe('STRONG');
  expect(card(1).textContent).not.toContain('**');
});

const SAVED = '2026-09-01 (run-old): the build needs make';

test('a covered or duplicate crew note names what it matches before any answer, and an unlabeled one does not', () => {
  render(
    <Notes
      e={notes('cn-check', [
        note('n1', 'scout', { note: 'The build needs make.', check: 'covered', check_ref: SAVED }),
        note('n2', 'ada', { note: 'tests need tmux', check: 'duplicate', check_ref: 'Tests need tmux <img src=x onerror=alert(1)>', check_item: 'crew-notes-0123456789abcdef' }),
        note('n3', 'bo', { note: 'Bo reads the log' }),
      ])}
      fold={vi.fn()}
    />,
  );
  press('Already saved (1)');
  expect(card(1).textContent).toMatch(/Covered/);
  expect(card(1).textContent).toContain('2026-09-01 (run-old):');
  expect(card(1).textContent).toContain('the build needs make');
  expect(card(1).textContent).not.toMatch(/Duplicate/);
  expect(card(2).textContent).toMatch(/Duplicate/);
  expect(card(2).textContent).toContain('Tests need tmux <img src=x onerror=alert(1)>');
  expect(card(2).querySelector('img')).toBeNull();
  expect(card(2).textContent).not.toMatch(/Covered/);
  expect(card(3).textContent).not.toMatch(/Covered|Duplicate/);
  expect(screen.queryByText(/over 30/)).toBeNull();
});

test('what a covered or duplicate crew note matches renders as markdown', () => {
  render(
    <Notes
      e={notes('cn-check-md', [
        note('n1', 'scout', { check: 'covered', check_ref: '2026-09-01 (run-old): run `make build` first' }),
        note('n2', 'ada', { check: 'duplicate', check_ref: 'run **any** test', check_item: 'crew-notes-0123456789abcdef' }),
      ])}
      fold={vi.fn()}
    />,
  );
  press('Already saved (1)');
  expect(within(card(1)).getByText('make build').tagName).toBe('CODE');
  expect(within(card(2)).getByText('any').tagName).toBe('STRONG');
});

const button = (name: string, scope: HTMLElement = document.body) => within(scope).getByRole('button', { name }) as HTMLButtonElement;
const pressed = (name: string, scope: HTMLElement) => button(name, scope).getAttribute('aria-pressed') === 'true';
const follows = (a: Element, b: Element) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
const inOrder = (...els: Element[]) => els.every((el, i) => i === 0 || follows(els[i - 1], el));
const panel = (scope: string) => screen.findByRole('region', { name: `Make room for ${scope}` });
const savedLine = (scope: HTMLElement, text: string) => within(scope).getByRole('group', { name: text });

const grouped = () => [note('n1', 'scout'), note('n2', 'ada', { scope: 'repo', repo: 'acme/web', note: 'web fact' }), note('n3', 'ada'), note('n4', 'ada', { scope: 'repo', repo: 'acme/api', note: 'api fact' })];

test('proposals are grouped by member by name, then Fleet before each repo in order', () => {
  render(<Notes e={notes('cn-groups', grouped())} fold={vi.fn()} />);
  const names = ['ada', 'ada · Fleet', 'ada · Repo acme/api', 'ada · Repo acme/web', 'scout', 'scout · Fleet'];
  const headers = names.map((n) => button(n));
  expect(screen.getAllByRole('button', { expanded: true })).toHaveLength(names.length);
  expect(inOrder(headers[0], headers[1], card(3), headers[2], card(4), headers[3], card(2), headers[4], headers[5], card(1))).toBe(true);
});

test('a scope header or a member header collapses its proposals and opens them again, decisions kept', () => {
  render(<Notes e={notes('cn-collapse', grouped())} fold={vi.fn()} />);
  const gone = (n: number) => screen.queryByRole('region', { name: `Note card ${n}` }) === null;
  press('Drop', card(2));
  press('ada · Repo acme/web');
  expect(button('ada · Repo acme/web').getAttribute('aria-expanded')).toBe('false');
  expect([1, 2, 3, 4].map(gone)).toEqual([false, true, false, false]);

  press('ada');
  expect(button('ada').getAttribute('aria-expanded')).toBe('false');
  expect([1, 2, 3, 4].map(gone)).toEqual([false, true, true, true]);

  press('ada');
  press('ada · Repo acme/web');
  expect([1, 2, 3, 4].map(gone)).toEqual([false, false, false, false]);
  expect(pressed('Drop', card(2))).toBe(true);
});

test('covered proposals wait collapsed under Already saved, start on Drop and name the saved line they match', async () => {
  const sent = serve(() => new Response('{}'));
  render(<Notes e={notes('cn-saved', [note('n1', 'bo', { check: 'covered', check_ref: SAVED }), note('n2', 'scout')])} fold={vi.fn()} />);
  const header = button('Already saved (1)');
  expect(header.getAttribute('aria-expanded')).toBe('false');
  expect(screen.queryByRole('region', { name: 'Note card 1' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'bo' })).toBeNull();
  expect(inOrder(button('scout · Fleet'), card(2), header)).toBe(true);

  fireEvent.click(header);
  expect(inOrder(header, card(1))).toBe(true);
  expect(pressed('Drop', card(1))).toBe(true);
  expect(card(1).textContent).toContain('bo');
  expect(card(1).textContent).toContain('Fleet');
  expect(card(1).textContent).toContain('the build needs make');

  await ready();
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([{ notes: { n1: { decision: 'drop' }, n2: { decision: 'keep' } } }]));
});

test('new, duplicate and extending proposals start on Keep, with the line one replaces shown and no progress count', async () => {
  const sent = serve(() => new Response('{}'));
  render(<Notes e={notes('cn-defaults', [note('n1', 'scout'), note('n2', 'ada', { check: 'duplicate', check_ref: 'ada keeps notes' }), note('n3', 'bo', { replaces: STAMPED })])} fold={vi.fn()} />);
  expect([1, 2, 3].map((n) => pressed('Keep', card(n)))).toEqual([true, true, true]);
  expect(card(3).textContent).toContain('Replaces:');
  expect(screen.queryByText(/decided/)).toBeNull();
  await ready();
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([{ notes: { n1: { decision: 'keep' }, n2: { decision: 'keep' }, n3: { decision: 'keep' } } }]));
});

test('each source of a proposal shows as its own chip with ship and date, marked like any ship text', () => {
  const sources = [
    { run: 'r1', ship: 'Dory', run_date: '2026-11-12' },
    { run: 'r2', ship: 'Ne\u202Emo', run_date: '2026-11-13' },
  ];
  render(<Notes e={notes('cn-chips', [note('n1', 'scout', { sources }), note('n2', 'ada')])} fold={vi.fn()} />);
  expect(within(card(1)).getByText('Dory · 2026-11-12')).toBeTruthy();
  expect(within(card(1)).getByText('Ne⟨U+202E⟩mo · 2026-11-13')).toBeTruthy();
  expect(within(card(2)).queryByText(/ · \d{4}-\d{2}-\d{2}/)).toBeNull();
});

const PROCESSING = { status: 'processing' };

test('processing proposals get a count line instead of rows, and are left out of the answer', async () => {
  const sent = serve(() => new Response('{}'));
  render(<Notes e={notes('cn-processing', [note('n1', 'scout'), note('n2', 'ada', PROCESSING), note('n3', 'bo', PROCESSING)])} fold={vi.fn()} />);
  expect(screen.getByText('2 still processing; they move to the next item when you send.')).toBeTruthy();
  expect(screen.getAllByRole('region', { name: /^Note card/ })).toHaveLength(1);
  expect(screen.queryByRole('button', { name: 'ada' })).toBeNull();
  await ready();
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([{ notes: { n1: { decision: 'keep' } } }]));
});

test('an item whose proposals are all processing sends an empty answer', async () => {
  const sent = serve(() => new Response('{}'));
  render(<Notes e={notes('cn-all-processing', [note('n1', 'scout', PROCESSING)])} fold={vi.fn()} />);
  await ready();
  expect(button('Send').disabled).toBe(false);
  press('Send');
  await waitFor(() => expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/cn-all-processing/crew-notes', body: { notes: {} } }]));
});

const two = () => [note('n1', 'ada', { note: 'ada fact one' }), note('n2', 'ada', { note: 'ada fact two' })];
const full = (fleet = lines(30), repos: Record<string, string[]> = {}) => () => crewReply({ ada: { fleet, repos } });
const EDIT_FIRST = 'Save or Cancel the open edit first.';
const REPLACE_FIRST = 'Save or Cancel the open replacement first.';
const OVER = 'ada · Fleet is 2 over 30: drop a proposal or remove a saved line.';

test("a scope past 30 saved lines gets a panel in its group, built from the fleet's crew, and blocks Send saying why", async () => {
  serve(() => new Response('{}'), full());
  render(<Notes e={notes('cn-over', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  expect(gets).toEqual(['/api/v1/fleets/zulu/crew']);
  expect(within(room).getByText('ada · Fleet: 2 over 30')).toBeTruthy();
  expect(within(room).getAllByRole('group')).toHaveLength(30);
  expect(inOrder(button('ada · Fleet'), room)).toBe(true);
  expect(button('Send').disabled).toBe(true);
  expect(screen.getByText(OVER)).toBeTruthy();

  press('Edit', card(1));
  expect([EDIT_FIRST, OVER].filter((t) => screen.queryByText(t) !== null)).toHaveLength(1);
  press('Cancel', card(1));
  press('Drop', card(1));
  press('Drop', card(2));
  expect(button('Send').disabled).toBe(false);
  expect(screen.queryByText(OVER)).toBeNull();
});

test('Send names the first scope over and counts the others', async () => {
  serve(() => new Response('{}'), full(lines(30), { 'acme/api': lines(30) }));
  render(<Notes e={notes('cn-two-over', [note('n1', 'ada'), note('n2', 'ada', { scope: 'repo', repo: 'acme/api' })])} fold={vi.fn()} />);
  await panel('ada · Repo acme/api');
  const why = screen.getByText(/^ada · Fleet is 1 over 30: drop a proposal or remove a saved line\./);
  expect(why.textContent).toMatch(/\b1 (more|other)/);
  expect(button('Send').disabled).toBe(true);
});

test('removing and replacing saved lines makes room, and the answer names each exactly as it was listed', async () => {
  const api = ['2026-11-02 (run-b): api saved', ...lines(29)];
  const sent = serve(() => new Response('{}'), full(lines(30), { 'acme/api': api }));
  render(<Notes e={notes('cn-room', [...two(), note('n3', 'ada', { scope: 'repo', repo: 'acme/api', note: 'ada api fact' })])} fold={vi.fn()} />);
  const fleet = await panel('ada · Fleet');
  press('Remove', savedLine(fleet, line(1)));
  expect(within(fleet).getByText('ada · Fleet: 1 over 30')).toBeTruthy();
  press('Undo', savedLine(fleet, line(1)));
  expect(within(fleet).getByText('ada · Fleet: 2 over 30')).toBeTruthy();
  press('Remove', savedLine(fleet, line(1)));

  press('Replace', savedLine(fleet, line(2)));
  expect(button('Send').disabled).toBe(true);
  expect(screen.getByText(REPLACE_FIRST)).toBeTruthy();
  const field = within(savedLine(fleet, line(2))).getByRole('textbox', { name: 'Replacement fact' });
  const save = () => button('Save', savedLine(fleet, line(2)));
  expect(save().disabled).toBe(true);
  fireEvent.input(field, { target: { value: 'x'.repeat(301) } });
  expect(save().disabled).toBe(true);
  fireEvent.input(field, { target: { value: 'saved fact 3' } });
  fireEvent.click(save());
  expect(savedLine(fleet, line(2)).textContent).toContain('saved fact 3');
  expect(button('Undo', savedLine(fleet, line(2)))).toBeTruthy();
  expect(screen.queryByText(REPLACE_FIRST)).toBeNull();
  expect(within(fleet).queryByText(/: \d+ over 30$/)).toBeNull();
  expect(button('Send').disabled).toBe(true);

  press('Remove', savedLine(await panel('ada · Repo acme/api'), api[0]));
  expect(button('Send').disabled).toBe(false);
  press('Send');
  await waitFor(() => expect(sent).toHaveLength(1));
  const body = sent[0].body as { notes: unknown; saved: unknown[] };
  expect(body.notes).toEqual({ n1: { decision: 'keep' }, n2: { decision: 'keep' }, n3: { decision: 'keep' } });
  expect(body.saved).toHaveLength(3);
  expect(body.saved).toEqual(
    expect.arrayContaining([
      { member: 'ada', scope: 'fleet', line: line(1), decision: 'remove' },
      { member: 'ada', scope: 'fleet', line: line(2), decision: 'replace', note: 'saved fact 3' },
      { member: 'ada', scope: 'repo', repo: 'acme/api', line: api[0], decision: 'remove' },
    ]),
  );
});

test('a line a kept proposal replaces cannot also be removed, and no answer names it twice', async () => {
  const sent = serve(() => new Response('{}'), full());
  render(<Notes e={notes('cn-replaced', [note('n1', 'ada', { note: 'reworded', replaces: line(5) }), ...two().map((n, i) => ({ ...n, id: `n${i + 2}` }))])} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  const offered = (name: string) => within(savedLine(room, line(5))).queryByRole('button', { name }) as HTMLButtonElement | null;
  expect(['Remove', 'Replace'].map((n) => offered(n)?.disabled ?? true)).toEqual([true, true]);

  press('Drop', card(1));
  press('Remove', savedLine(room, line(5)));
  press('Keep', card(1));
  press('Remove', savedLine(room, line(1)));
  press('Remove', savedLine(room, line(2)));
  press('Send');
  await waitFor(() => expect(sent).toHaveLength(1));
  expect((sent[0].body as { saved: { line: string }[] }).saved.map((s) => s.line).sort()).toEqual([line(1), line(2)]);
});

test("the item's over_cap opens a panel but never blocks Send while the count fits", async () => {
  const sent = serve(() => new Response('{}'), full(lines(10)));
  const over_cap = [{ member: 'ada', scope: 'fleet' }];
  render(<Notes e={entry('cn-hint', { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: two(), over_cap } })} fold={vi.fn()} />);
  expect(within(await panel('ada · Fleet')).getAllByRole('group')).toHaveLength(10);
  expect(button('Send').disabled).toBe(false);
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([{ notes: { n1: { decision: 'keep' }, n2: { decision: 'keep' } } }]));
});

test.each([
  ['a failed read', () => new Response(JSON.stringify({ error: 'boom' }), { status: 500 })],
  ['a crew with errors', () => crewReply({}, { errors: [{ layer: 'fleet', file: 'a.md', code: 'parse', field: '', message: 'bad' }] })],
])('%s says the saved lines could not be loaded and leaves Send to the server', async (_, crew) => {
  serve(() => new Response('{}'), crew);
  const over_cap = [{ member: 'ada', scope: 'fleet' }];
  render(<Notes e={entry('cn-unread', { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: two(), over_cap } })} fold={vi.fn()} />);
  expect(within(await panel('ada · Fleet')).getByText("Saved lines couldn't be loaded.")).toBeTruthy();
  expect(button('Send').disabled).toBe(false);
});

test("a 409 for a full scope shows the error on its proposal and each scope's overage in an opened panel", async () => {
  const error = 'nothing was changed: ada has no room';
  const sent = serve(() => new Response(JSON.stringify({ error, note: 'n1', over_cap: [{ member: 'ada', scope: 'fleet', repo: '', over: 3 }] }), { status: 409 }), full());
  render(<Notes e={notes('cn-409-full', [note('n1', 'ada', { note: 'saved fact 1' })])} fold={vi.fn()} />);
  await ready();
  expect(gets).toHaveLength(1);
  expect(screen.queryByRole('region', { name: 'Make room for ada · Fleet' })).toBeNull();
  press('ada · Fleet');
  press('Send');
  const room = await panel('ada · Fleet');
  expect(room.textContent).toContain('3 over 30');
  expect(button('ada · Fleet').getAttribute('aria-expanded')).toBe('true');
  expect((await within(card(1)).findByRole('alert')).textContent).toContain(error);
  expect(sent).toHaveLength(1);
});

test('a 409 naming a saved change by its index marks that saved line', async () => {
  const error = 'nothing was changed: that line is gone';
  const sent = serve(() => new Response(JSON.stringify({ error, saved: 0 }), { status: 409 }), full());
  render(<Notes e={notes('cn-409-saved', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  press('Remove', savedLine(room, line(1)));
  press('Remove', savedLine(room, line(2)));
  press('Send');
  await waitFor(() => expect(sent).toHaveLength(1));
  const [named, other] = (sent[0].body as { saved: { line: string }[] }).saved.map((s) => s.line);
  expect((await within(savedLine(room, named)).findByRole('alert')).textContent).toContain(error);
  expect(within(savedLine(room, other)).queryByRole('alert')).toBeNull();
});

test('when the open item is rewritten, decisions and open edits stay for the proposals still there and new ones start decided', async () => {
  const sent = serve(() => new Response('{}'));
  const first = [note('n1', 'scout'), note('n2', 'ada'), note('n3', 'bo')];
  const { rerender } = render(<Notes e={notes('cn-rewrite', first)} fold={vi.fn()} />);
  await ready();
  press('Drop', card(1));
  press('Edit', card(2));
  fireEvent.input(within(card(2)).getByRole('textbox', { name: 'Edit note 2' }), { target: { value: 'half typed' } });

  rerender(<Notes e={notes('cn-rewrite', [first[0], first[1], note('n4', 'cy', { check: 'covered', check_ref: SAVED })])} fold={vi.fn()} />);
  press('Already saved (1)');
  expect(screen.queryByRole('button', { name: 'bo' })).toBeNull();
  expect(pressed('Drop', card(1))).toBe(true);
  expect(pressed('Drop', card(3))).toBe(true);
  expect((within(card(2)).getByRole('textbox', { name: 'Edit note 2' }) as HTMLTextAreaElement).value).toBe('half typed');
  press('Save', card(2));
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([{ notes: { n1: { decision: 'drop' }, n2: { decision: 'edit', note: 'half typed', scope: 'fleet' }, n4: { decision: 'drop' } } }]));
});

test('Send waits while the saved lines are loading, and says so', async () => {
  let answerRead!: (r: Response) => void;
  const read = new Promise<Response>((resolve) => (answerRead = resolve));
  const sent = serve(() => new Response('{}'), () => read);
  render(<Notes e={notes('cn-loading', two())} fold={vi.fn()} />);
  expect(button('Send').disabled).toBe(true);
  expect(screen.getByText(LOADING)).toBeTruthy();
  press('Send');
  expect(sent).toEqual([]);

  answerRead(crewReply({}));
  await ready();
  expect(button('Send').disabled).toBe(false);
});

test('a proposal that replaces a line is counted before a new one with that line\'s old fact', async () => {
  serve(() => new Response('{}'), full());
  render(<Notes e={notes('cn-order', [note('n1', 'ada', { note: 'reworded', replaces: line(5) }), note('n2', 'ada', { note: 'saved fact 5' })])} fold={vi.fn()} />);
  expect(within(await panel('ada · Fleet')).getByText('ada · Fleet: 1 over 30')).toBeTruthy();
  expect(button('Send').disabled).toBe(true);
});

test("a crew notes item from another station shows that station's saved crew notes", async () => {
  const e = { ...entry('cn-far', { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: two() } }), station: 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2' };
  serve(() => new Response('{}'), () => crewReply({ ada: { fleet: lines(2) } }));
  render(<Notes e={e} fold={vi.fn()} />);
  await ready();
  expect(gets).toEqual(['/api/v1/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/fleets/zulu/crew']);
  expect(screen.queryByText("Saved lines couldn't be loaded.")).toBeNull();
  expect(button('Send').disabled).toBe(false);
});

test("a 409's overage stops showing once the answer it refused changes", async () => {
  const sent = serve(() => new Response(JSON.stringify({ error: 'nothing was changed: ada has no room', over_cap: [{ member: 'ada', scope: 'fleet', repo: '', over: 3 }] }), { status: 409 }), full());
  render(<Notes e={notes('cn-409-stale', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  press('Remove', savedLine(room, line(1)));
  press('Remove', savedLine(room, line(2)));
  press('Send');
  await within(room).findByText('ada · Fleet: 3 over 30');
  expect(sent).toHaveLength(1);

  press('Remove', savedLine(room, line(3)));
  expect(within(room).queryByText(/over 30/)).toBeNull();
  expect(button('Send').disabled).toBe(false);
});

test('a proposal edited into another scope keeps the line it replaces there from being removed', async () => {
  serve(() => new Response('{}'), full([], { 'acme/api': [line(5)] }));
  const over_cap = [{ member: 'ada', scope: 'repo', repo: 'acme/api' }];
  render(<Notes e={entry('cn-moved', { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: [note('n1', 'ada', { note: 'reworded', replaces: line(5) })], over_cap } })} fold={vi.fn()} />);
  const room = await panel('ada · Repo acme/api');
  expect(button('Remove', savedLine(room, line(5))).disabled).toBe(false);

  press('Edit', card(1));
  press('Repo', card(1));
  fireEvent.input(within(card(1)).getByRole('textbox', { name: 'Repo (owner/repo)' }), { target: { value: 'acme/api' } });
  press('Save', card(1));
  const moved = savedLine(await panel('ada · Repo acme/api'), line(5));
  expect(moved.textContent).toContain('A kept proposal replaces this line.');
  expect([button('Remove', moved).disabled, button('Replace', moved).disabled]).toEqual([true, true]);
});

const SET_ASIDE = 'Set aside: a kept proposal replaces this line.';
const replaceSaved = (row: () => HTMLElement, text: string) => {
  press('Replace', row());
  fireEvent.input(within(row()).getByRole('textbox', { name: 'Replacement fact' }), { target: { value: text } });
  press('Save', row());
};

test.each([
  ['Remove', (row: () => HTMLElement) => press('Remove', row()), 'Will be removed.'],
  ['Replace', (row: () => HTMLElement) => replaceSaved(row, 'my own words'), 'Will be replaced with'],
])('a %s mark on a line a kept proposal takes shows as set aside, not as what will happen, and can be undone', async (_, mark, outcome) => {
  serve(() => new Response('{}'), full());
  const over_cap = [{ member: 'ada', scope: 'fleet' }];
  render(<Notes e={entry(`cn-aside-${outcome}`, { kind: 'crew_notes', crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', notes: [note('n1', 'ada', { note: 'reworded', replaces: line(5) })], over_cap } })} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  const row = () => savedLine(room, line(5));
  press('Drop', card(1));
  mark(row);
  expect(row().textContent).toContain(outcome);

  press('Keep', card(1));
  expect(row().textContent).not.toContain(outcome);
  expect(row().textContent).toContain(SET_ASIDE);
  press('Undo', row());
  expect(row().textContent).not.toContain(SET_ASIDE);
  expect(row().textContent).toContain('A kept proposal replaces this line.');
});

test('a replacement fact renders as markdown, like the saved line beside it', async () => {
  serve(() => new Response('{}'), full());
  render(<Notes e={notes('cn-replacement-md', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  const row = () => savedLine(room, line(1));
  replaceSaved(row, 'run `make check` first');
  expect(row().textContent).toContain('Will be replaced with:');
  expect(within(row()).getByText('make check').tagName).toBe('CODE');
  expect(row().textContent).not.toContain('`');
});

const refuseSaved = (saved: number) => serve(() => new Response(JSON.stringify({ error: 'nothing was changed: that line is gone', saved }), { status: 409 }), full());

test('a refusal naming a saved change that was not sent still shows its error', async () => {
  refuseSaved(5);
  render(<Notes e={notes('cn-409-range', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  press('Remove', savedLine(room, line(1)));
  press('Remove', savedLine(room, line(2)));
  press('Send');
  expect((await screen.findByRole('alert')).textContent).toContain('that line is gone');
  expect(screen.getAllByRole('alert')).toHaveLength(1);
  expect(within(room).queryByRole('alert')).toBeNull();
});

test('a refused saved change keeps its error in sight when its group is closed', async () => {
  refuseSaved(0);
  render(<Notes e={notes('cn-409-closed', two())} fold={vi.fn()} />);
  const room = await panel('ada · Fleet');
  press('Remove', savedLine(room, line(1)));
  press('Remove', savedLine(room, line(2)));
  press('Send');
  await within(room).findByRole('alert');
  press('ada · Fleet');
  expect(screen.getAllByRole('alert')).toHaveLength(1);
  expect(screen.getByRole('alert').textContent).toContain('that line is gone');
});

test('the X on a card dismisses that note alone, and Send then decides only the notes left', async () => {
  const sent = serve((path) => new Response(JSON.stringify(path.endsWith('/dismiss') ? { dismissed: 'n2' } : {})));
  const fold = vi.fn();
  render(<Notes e={notes('cn-dismiss', [note('n1', 'scout'), note('n2', 'ada')])} fold={fold} />);
  press('Dismiss note 2', card(2));
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Note card 2' })).toBeNull());
  expect(sent).toEqual([{ path: '/api/v1/inbox/_admiral/cn-dismiss/crew-notes/n2/dismiss', body: undefined }]);
  expect(fold).not.toHaveBeenCalled();
  expect(card(1)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'ada' })).toBeNull();

  await ready();
  press('Send');
  await waitFor(() => expect(sent.map((s) => s.body)).toEqual([undefined, { notes: { n1: { decision: 'keep' } } }]));
});

test('dismissing the last note folds the item the server answered', async () => {
  serve(() => new Response(JSON.stringify({ answered: 'cn-dismiss-last' })));
  const fold = vi.fn();
  render(<Notes e={notes('cn-dismiss-last', [note('n1', 'scout')])} fold={fold} />);
  press('Dismiss note 1', card(1));
  await waitFor(() => expect(fold).toHaveBeenCalledWith('Crew notes dismissed'));
});

test('a refused dismissal keeps the card and shows why on it', async () => {
  serve(() => new Response(JSON.stringify({ error: 'item cn-dismiss-refused is already answered' }), { status: 409 }));
  const fold = vi.fn();
  render(<Notes e={notes('cn-dismiss-refused', [note('n1', 'scout'), note('n2', 'ada')])} fold={fold} />);
  press('Dismiss note 1', card(1));
  await waitFor(() => expect(within(card(1)).getByRole('alert').textContent).toBe('item cn-dismiss-refused is already answered'));
  expect(card(2)).toBeTruthy();
  expect(fold).not.toHaveBeenCalled();
});
