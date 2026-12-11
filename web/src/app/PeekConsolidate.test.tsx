// The consolidation item's view in the Peek: what it shows and what an answer posts.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { noteEditProblems } from './crewItems';
import { fleets } from './fleets';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { go } from './router';
import { ships } from './shipsLink';

interface Sent {
  path: string;
  body: unknown;
}

// A button's pending key outlives its test, so each test gets its own item id.
let seq = 0;
let id: string;
let sent: Sent[];
let reply: () => Response;

beforeEach(() => {
  id = `consolidation-${++seq}`;
  sent = [];
  reply = () => new Response(JSON.stringify({ answered: id }));
  ships.value = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] } as unknown as Fleet];
  go('/app/inbox', '?fleet=zulu');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      sent.push({ path, body: init?.body ? JSON.parse(init.body as string) : undefined });
      return reply();
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const line = (fact: string) => `2026-11-01 (run-a): ${fact}`;
const change = (n: number, over: Record<string, unknown> = {}) => ({
  id: `c${n}`,
  type: 'merge',
  member: 'ada',
  scope: 'fleet',
  lines: [line(`first fact ${n}`), line(`second fact ${n}`)],
  note: `combined fact ${n}`,
  source: 'text',
  ...over,
});
const removal = (n: number, over: Record<string, unknown> = {}) => change(n, { type: 'remove', lines: [line(`stale fact ${n}`)], note: '', source: 'judge', ...over });
const reword = (n: number, over: Record<string, unknown> = {}) => change(n, { type: 'reword', lines: [line(`muddy fact ${n}`)], note: `clear fact ${n}`, source: 'judge', ...over });

const entry = (consolidation: unknown): Entry =>
  ({
    key: `item:_admiral/${id}`,
    type: 'item',
    session: '_admiral',
    id,
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Westwind', color: '#336699' },
    item: { id, kind: 'consolidation', name: 'Admiral', title: 'Consolidate crew notes for Westwind', consolidation },
  }) as unknown as Entry;

const item = (changes: unknown[], over: Record<string, unknown> = {}) => entry({ fleet: 'zulu', judged: true, changes, ...over });

const open = (e: Entry, fold = vi.fn()) => ({ ...render(<Peek entry={e} fold={fold} />), fold });

const card = (n: number) => screen.getByRole('region', { name: `Change card ${n}` });
const button = (name: string, scope: HTMLElement = document.body) => within(scope).getByRole('button', { name }) as HTMLButtonElement;
const press = (name: string, scope?: HTMLElement) => fireEvent.click(button(name, scope));
const pressed = (n: number, name: string) => button(name, card(n)).getAttribute('aria-pressed');
const field = (n: number) => within(card(n)).getByRole('textbox') as HTMLTextAreaElement;
const type = (n: number, value: string) => fireEvent.input(field(n), { target: { value } });
const send = () => button('Send');
const answer = () => `/api/v1/inbox/_admiral/${id}/consolidation`;

describe('what the item shows', () => {
  test('changes are grouped by member and then by scope', () => {
    open(
      item([
        change(1),
        change(2, { member: 'bo' }),
        change(3, { scope: 'repo', repo: 'acme/api' }),
        change(4),
      ]),
    );
    const adaFleet = screen.getByRole('region', { name: /^ada\b.*\bfleet\b/i });
    const adaRepo = screen.getByRole('region', { name: /^ada\b.*acme\/api/i });
    const bo = screen.getByRole('region', { name: /^bo\b.*\bfleet\b/i });
    expect(adaFleet.contains(card(1))).toBe(true);
    expect(adaFleet.contains(card(4))).toBe(true);
    expect(adaRepo.contains(card(3))).toBe(true);
    expect(bo.contains(card(2))).toBe(true);
    const order = [adaFleet, adaRepo, bo].sort((a, b) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
    expect(Math.abs(order.indexOf(adaFleet) - order.indexOf(adaRepo))).toBe(1);
  });

  test('a change shows its type, its source, every affected line with its stamp, and the proposed note', () => {
    open(item([change(1), removal(2), reword(3)]));
    expect(card(1).textContent).toContain('Merge · Found by text match');
    expect(card(1).textContent).toMatch(/text match/i);
    expect(card(1).textContent).not.toMatch(/judge/i);
    for (const text of ['2026-11-01 (run-a)', 'first fact 1', 'second fact 1', 'combined fact 1']) expect(card(1).textContent).toContain(text);

    expect(card(2).textContent).toContain('Remove');
    expect(card(2).textContent).toMatch(/judge/i);
    expect(card(2).textContent).toContain('stale fact 2');

    expect(card(3).textContent).toContain('Reword');
    expect(card(3).textContent).toContain('muddy fact 3');
    expect(card(3).textContent).toContain('clear fact 3');
  });

  test('HTML in a saved line or a proposed note renders no element', () => {
    const html = (tag: string) => `<img src=x onerror=alert(1)> <blink>${tag}</blink>`;
    open(item([change(1, { lines: [line(html('in line')), line('plain')], note: html('in note') })]));
    expect(card(1).textContent).toContain('<blink>in line</blink>');
    expect(card(1).textContent).toContain('<blink>in note</blink>');
    expect(card(1).querySelector('img, blink')).toBeNull();
  });

  test('a hidden character in a saved line is shown marked', () => {
    open(item([change(1, { lines: [line('run​make'), line('plain')] })]));
    expect(card(1).textContent).toContain('run⟨U+200B⟩make');
  });

  test('a removal has no Edit and says that Keep deletes the lines shown', () => {
    open(item([removal(1), change(2)]));
    expect(within(card(1)).queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(card(1).textContent).toMatch(/Keep deletes/i);
    expect(button('Edit', card(2))).toBeTruthy();
    expect(card(2).textContent).not.toMatch(/Keep deletes/i);
  });

  test('a malformed change is left out and the rest can still be answered', async () => {
    open(item([null, 'junk', { type: 'merge' }, change(1)]));
    expect(screen.getAllByRole('region', { name: /^Change card/ })).toHaveLength(1);
    press('Send');
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].body).toEqual({ changes: { c1: { decision: 'keep' } } });
  });
});

describe('the judge', () => {
  const processing = [
    { member: 'ada', scope: 'fleet' },
    { member: 'bo', scope: 'repo', repo: 'acme/api' },
  ];

  test('while scopes are processing it says how many, shows the changes so far and holds Send', () => {
    open(item([change(1)], { judged: false, processing }));
    expect(screen.getByText(/still checking/i).textContent).toMatch(/\b2\b/);
    expect(card(1).textContent).toContain('combined fact 1');
    expect(send().disabled).toBe(true);
    expect(screen.queryByText(/no judge ran/i)).toBeNull();
    fireEvent.click(send());
    expect(sent).toEqual([]);
  });

  test('the rewritten item adds its changes, keeps the decisions made and frees Send', () => {
    const view = open(item([change(1)], { judged: false, processing }));
    press('Drop', card(1));
    // The new change goes first, so a decision held by position would move to it.
    view.rerender(<Peek entry={item([removal(2), change(1)])} fold={view.fold} />);
    expect(card(2).textContent).toContain('combined fact 1');
    expect(pressed(2, 'Drop')).toBe('true');
    expect(pressed(1, 'Keep')).toBe('true');
    expect(screen.queryByText(/still checking/i)).toBeNull();
    expect(send().disabled).toBe(false);
  });

  test('an open edit keeps the typed text through the rewrite and still holds Send', () => {
    const view = open(item([change(1)], { judged: false, processing }));
    press('Edit', card(1));
    type(1, 'half typed');
    view.rerender(<Peek entry={item([change(1), removal(2)])} fold={view.fold} />);
    expect(field(1).value).toBe('half typed');
    expect(send().disabled).toBe(true);
  });

  test('a decision for a change the rewrite no longer lists is not posted', async () => {
    const view = open(item([change(1), change(2)], { judged: false, processing }));
    press('Drop', card(2));
    view.rerender(<Peek entry={item([change(1)])} fold={view.fold} />);
    press('Send');
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].body).toEqual({ changes: { c1: { decision: 'keep' } } });
  });

  test('with no judge it says so and that only exact text matches are proposed', () => {
    open(item([change(1)], { judged: false }));
    expect(screen.getByText(/no judge ran/i).textContent).toMatch(/text match/i);
    expect(send().disabled).toBe(false);
  });

  test('a judge that checked every scope gets no notice', () => {
    open(item([change(1)]));
    expect(card(1)).toBeTruthy();
    expect(screen.queryByText(/no judge ran|still checking/i)).toBeNull();
  });

  // judged is also false when only some scopes got a reply.
  test('when the judge answered for only some scopes it says so, not that no judge ran', () => {
    open(item([change(1), reword(2)], { judged: false }));
    expect(card(2).textContent).toMatch(/judge/i);
    expect(screen.getByText(/every scope/i).textContent).toMatch(/judge/i);
    expect(screen.queryByText(/no judge ran/i)).toBeNull();
  });
});

describe('the answer', () => {
  test('every change starts at Keep, and Send posts one decision per change and folds', async () => {
    const view = open(item([change(1), removal(2), reword(3)]));
    for (const n of [1, 2, 3]) expect(pressed(n, 'Keep')).toBe('true');
    press('Send');
    press('Send');
    await waitFor(() => expect(view.fold).toHaveBeenCalledOnce());
    expect(view.fold.mock.calls[0][0]).toMatch(/3 kept, 0 edited, 0 dropped/);
    expect(sent).toEqual([{ path: answer(), body: { changes: { c1: { decision: 'keep' }, c2: { decision: 'keep' }, c3: { decision: 'keep' } } } }]);
  });

  test('kept, edited and dropped changes are posted together with a note only on the edit', async () => {
    const view = open(item([change(1), removal(2), reword(3)]));
    press('Drop', card(2));
    expect(pressed(2, 'Drop')).toBe('true');
    expect(pressed(2, 'Keep')).toBe('false');
    press('Edit', card(3));
    expect(field(3).value).toBe('clear fact 3');
    expect(send().disabled).toBe(true);
    type(3, 'plainer fact');
    press('Save', card(3));
    expect(pressed(3, 'Edit')).toBe('true');
    expect(card(3).textContent).toContain('plainer fact');
    press('Send');
    await waitFor(() => expect(view.fold).toHaveBeenCalledOnce());
    expect(view.fold.mock.calls[0][0]).toMatch(/1 kept, 1 edited, 1 dropped/);
    expect(sent).toEqual([{ path: answer(), body: { changes: { c1: { decision: 'keep' }, c2: { decision: 'drop' }, c3: { decision: 'edit', note: 'plainer fact' } } } }]);
  });

  test('an edit that is cancelled, or replaced by Keep, sends no note', async () => {
    open(item([change(1), change(2)]));
    press('Edit', card(1));
    type(1, 'abandoned');
    press('Cancel', card(1));
    press('Edit', card(2));
    type(2, 'saved then undone');
    press('Save', card(2));
    press('Keep', card(2));
    press('Send');
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].body).toEqual({ changes: { c1: { decision: 'keep' }, c2: { decision: 'keep' } } });
  });

  test.each([
    ['empty', '   '],
    ['two lines', 'one\ntwo'],
    ['a hidden character', 'one​two'],
    ['over 300 characters', 'x'.repeat(301)],
  ])('an edit that is %s says why and holds Send', (_name, bad) => {
    open(item([change(1)]));
    press('Edit', card(1));
    type(1, bad);
    const why = noteEditProblems({ note: bad, scope: 'fleet' }).note!;
    expect(why).toBeTruthy();
    expect(card(1).textContent).toContain(why);
    expect(button('Save', card(1)).disabled).toBe(true);
    expect(send().disabled).toBe(true);
    type(1, 'x'.repeat(300));
    expect(card(1).textContent).not.toContain(why);
    expect(button('Save', card(1)).disabled).toBe(false);
  });

  test('an item with no changes says nothing needs consolidating, and Send clears it', async () => {
    const view = open(item([]));
    expect(screen.getByText(/nothing needs consolidating/i)).toBeTruthy();
    press('Send');
    await waitFor(() => expect(view.fold).toHaveBeenCalledOnce());
    expect(sent).toEqual([{ path: answer(), body: { changes: {} } }]);
  });

  test.each([
    [400, 'change c1 would not load as a crew note'],
    [409, 'a saved note this item names has changed, so nothing was written; remove the item and consolidate again'],
  ])("a %i shows the server's message once and keeps the decisions", async (status, message) => {
    reply = () => new Response(JSON.stringify({ error: message }), { status });
    const view = open(item([change(1)]));
    press('Drop', card(1));
    press('Send');
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(pressed(1, 'Drop')).toBe('true');
    expect(view.fold).not.toHaveBeenCalled();
    expect(button('Remove from inbox')).toBeTruthy();
  });
});

test('Remove says it counts as Drop, Cancel backs out, and the confirm removes the item', async () => {
  const view = open(item([change(1)]));
  press('Remove from inbox');
  expect(screen.getByText(/counts as Drop/i).textContent).toMatch(/crew note/i);
  press('Cancel');
  expect(screen.queryByText(/counts as Drop/i)).toBeNull();
  press('Remove from inbox');
  press('Remove');
  await waitFor(() => expect(view.fold).toHaveBeenCalledOnce());
  expect(sent.map((s) => s.path)).toEqual([`/api/v1/inbox/_admiral/${id}/remove`]);
});
