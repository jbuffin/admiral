import { describe, expect, it } from 'vitest';
import type { Item } from './api';
import { blocksOf, capOutput, roundLabel, roundNote, toolRowLabel, workingLabel, lastTurn } from './turns';

const times = (name: string, n: number) => Array<string>(n).fill(name);

describe('toolRowLabel', () => {
  it('says how long a finished turn took and what its tools did', () => {
    expect(toolRowLabel(360_000, [...times('Read', 9), ...times('Bash', 2)])).toBe('Worked for 6m · read 9 files, ran 2 commands');
  });

  it('counts a tool with no verb as a tool used', () => {
    expect(toolRowLabel(120_000, ['Grep', 'Glob', 'WebFetch'])).toBe('Worked for 2m · used 3 tools');
  });

  it('counts Edit and Write together as edits', () => {
    expect(toolRowLabel(60_000, ['Edit', 'Write', 'Edit'])).toBe('Worked for 1m · edited 3 files');
  });
});

describe('toolRowLabel for Copilot', () => {
  it('counts the shell it has on Windows as a command', () => {
    expect(toolRowLabel(60_000, ['powershell', 'powershell'])).toBe('Worked for 1m · ran 2 commands');
  });

  it('folds its lowercase tool names with the same verbs as Claude', () => {
    expect(toolRowLabel(360_000, [...times('view', 2), ...times('bash', 2), 'edit', 'create'])).toBe('Worked for 6m · read 2 files, ran 2 commands, edited 2 files');
  });
});

describe('workingLabel', () => {
  const at = (iso: string) => Date.parse(iso);
  const items = [
    { kind: 'user', at: '2026-05-01T10:00:00Z' },
    { kind: 'assistant', at: '2026-05-01T10:01:00Z' },
    { kind: 'user', at: '2026-05-01T10:05:00Z' },
    { kind: 'tool_call', at: '2026-05-01T10:05:30Z' },
  ];

  it('counts from the last user message', () => {
    expect(workingLabel(items, at('2026-05-01T10:07:10Z'))).toBe('Working · 2m');
  });

  it('counts on as the clock moves', () => {
    expect(workingLabel(items, at('2026-05-01T10:12:10Z'))).toBe('Working · 7m');
  });
});

describe('blocksOf', () => {
  const mk = (id: string, kind: Item['kind'], extra: Partial<Item> = {}): Item => ({ id, kind, ...extra });
  const call = (id: string) => mk(id, 'tool_call', { tool: { name: 'Read', done: true } });
  const shape = (items: Item[]) => blocksOf(items).map((b) => (b.kind === 'item' ? b.item.id : `${b.calls.map((c) => c.id).join('+')}${b.durationMs === undefined ? '' : `@${b.durationMs}`}`));

  it('folds a finished turn into one row where its first call was', () => {
    expect(shape([mk('u', 'user'), mk('a1', 'assistant'), call('t1'), call('t2'), mk('a2', 'assistant'), mk('e', 'turn_end', { durationMs: 5 })])).toEqual(['u', 'a1', 't1+t2@5', 'a2']);
  });

  it('leaves the calls of a turn that is still running unfolded', () => {
    expect(shape([mk('u', 'user'), call('t1')])).toEqual(['u', 't1']);
  });

  it('does not fold calls a new message cut off before a turn end', () => {
    expect(shape([call('t1'), mk('u', 'user'), call('t2'), mk('e', 'turn_end', { durationMs: 7 })])).toEqual(['t1', 'u', 't2@7']);
  });

  it('starts a new group after a compaction', () => {
    expect(shape([call('t1'), mk('c', 'compaction'), call('t2'), mk('e', 'turn_end', { durationMs: 1 })])).toEqual(['t1', 'c', 't2@1']);
  });

  it('starts a new group after a round divider, so its calls never fold into the round before', () => {
    expect(shape([call('t1'), mk('r1', 'round', { round: 1 }), call('r1:t2'), mk('r1:e', 'turn_end', { durationMs: 2 })])).toEqual(['t1', 'r1', 'r1:t2@2']);
  });
});

describe('capOutput', () => {
  const lines = (n: number) => Array.from({ length: n }, (_, i) => `l${i}`).join('\n');

  it('leaves output of 200 lines whole', () => {
    expect(capOutput(lines(200), false)).toEqual({ text: lines(200) });
  });

  it('cuts longer output to its first 200 lines and says how many there are', () => {
    const r = capOutput(lines(500), false);
    expect(r.total).toBe(500);
    expect(r.text.split('\n')).toHaveLength(200);
  });

  it('shows everything once asked', () => {
    expect(capOutput(lines(500), true)).toEqual({ text: lines(500) });
  });
});

describe('roundLabel', () => {
  it('names the round, and adds its time when the server recorded one', () => {
    expect(roundLabel({ id: 'r2', kind: 'round', round: 2 })).toBe('Feedback round 2');
    const at = new Date(2026, 10, 11, 9, 30).toISOString();
    expect(roundLabel({ id: 'r1', kind: 'round', round: 1, at })).toMatch(/^Feedback round 1 · .*Nov.*11.*09:30/);
  });
});

describe('roundNote', () => {
  it('says why a round shows no messages, and nothing for a round that does', () => {
    expect([roundNote('none'), roundNote('gone'), roundNote('unreadable'), roundNote(undefined)]).toEqual([
      'No conversation for this round',
      'Conversation no longer available',
      "Admiral can't read this conversation",
      undefined,
    ]);
  });
});

describe('lastTurn', () => {
  const mk = (id: string, kind: Item['kind']): Item => ({ id, kind });
  const ids = (items: Item[]) => items.map((i) => i.id);

  it('keeps the items from the last user message on', () => {
    const items = [mk('u1', 'user'), mk('a1', 'assistant'), mk('e1', 'turn_end'), mk('u2', 'user'), mk('a2', 'assistant'), mk('q', 'question')];
    expect(ids(lastTurn(items))).toEqual(['u2', 'a2', 'q']);
  });

  it('keeps everything when no user message has been sent', () => {
    expect(ids(lastTurn([mk('a1', 'assistant'), mk('t1', 'tool_call')]))).toEqual(['a1', 't1']);
  });

  it('is empty for an empty conversation', () => {
    expect(lastTurn([])).toEqual([]);
  });

  it('is just the message when the ship has not answered it yet', () => {
    expect(ids(lastTurn([mk('a0', 'assistant'), mk('u', 'user')]))).toEqual(['u']);
  });

  it('does not start at a meta user item, which the chat does not show', () => {
    const items = [mk('u1', 'user'), mk('a1', 'assistant'), { ...mk('m', 'user'), meta: true }, mk('a2', 'assistant')];
    expect(ids(lastTurn(items))).toEqual(['u1', 'a1', 'm', 'a2']);
  });
});

describe('blocksOf at an interrupted divider', () => {
  const mk = (id: string, kind: Item['kind'], extra: Partial<Item> = {}): Item => ({ id, kind, ...extra });
  const call = (id: string) => mk(id, 'tool_call', { tool: { name: 'Read', done: true } });

  it('starts a new tool group for the calls after it', () => {
    const blocks = blocksOf([call('a'), mk('x', 'interrupted', { text: 'Interrupted' }), call('b')]);
    expect(blocks.map((b) => (b.kind === 'item' ? b.item.id : b.calls.map((c) => c.id).join('+')))).toEqual(['a', 'x', 'b']);
  });
});
