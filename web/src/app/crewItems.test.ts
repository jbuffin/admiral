import { describe, expect, it } from 'vitest';
import { createNoteDecisions, crewMemberFold, markHidden, crewRemoveFold, missionFold, noteEditProblems, noteFact, overCapScopes, readCrewMember, readCrewNotes, readMission } from './crewItems';

const note = (id: string, extra: Record<string, unknown> = {}) => ({ id, member: 'scout', role: 'scribe', scope: 'fleet', note: `Fact ${id}`, replaces: null, ...extra });

describe('reading a crew item a ship wrote', () => {
  it('degrades anything that is not an object to an empty item, never a throw', () => {
    for (const raw of [undefined, null, 'x', 42, [], true]) {
      expect(readCrewNotes(raw)).toEqual({ fleet: '', ship: '', run_date: '', notes: [] });
      expect(readCrewMember(raw)).toEqual({ fleet: '', ship: '', run_date: '', member: '', role: '', ad_hoc_run: '', definition: '', notes: [] });
    }
  });

  it('reads wrong-typed fields as empty and drops notes it cannot address', () => {
    const item = readCrewNotes({ fleet: 7, ship: ['a'], run_date: null, notes: [note('n1', { note: 5, member: {}, role: null }), 'junk', null, { member: 'no id' }, note('n1'), note('n2')] });
    expect(item.fleet).toBe('');
    expect(item.ship).toBe('');
    expect(item.run_date).toBe('');
    expect(item.notes.map((n) => n.id)).toEqual(['n1', 'n2']);
    expect(item.notes[0]).toMatchObject({ note: '', member: '', role: '' });
    expect(readCrewNotes({ notes: 'not a list' }).notes).toEqual([]);
  });

  it('keeps item order, a string replaces, and gives a fleet note no repo key', () => {
    const item = readCrewNotes({
      fleet: 'zulu',
      ship: 'Dory',
      run_date: '2026-11-12',
      notes: [note('n1', { replaces: 'old line' }), note('n2', { scope: 'repo', repo: 'acme/api' }), note('n3', { replaces: 4 })],
    });
    expect(item).toMatchObject({ fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12' });
    expect(item.notes.map((n) => n.id)).toEqual(['n1', 'n2', 'n3']);
    expect(item.notes[0].replaces).toBe('old line');
    expect(item.notes[2].replaces).toBeNull();
    expect('repo' in item.notes[0]).toBe(false);
    expect(item.notes[1]).toMatchObject({ scope: 'repo', repo: 'acme/api' });
  });

  it('keeps a proposal still processing or never checked, with no reference, and drops a label it does not know', () => {
    const item = readCrewNotes({ notes: [note('n1', { check: 'processing' }), note('n2', { check: 'not_checked' }), note('n3', { check: 'guessed' })] });
    expect(item.notes.map((n) => n.check)).toEqual(['processing', 'not_checked', undefined]);
    expect(item.notes.some((n) => 'check_ref' in n || 'check_item' in n)).toBe(false);
  });

  it('keeps the judge labels: extends with its suggested line beside the ship\'s own replaces, new with no reference', () => {
    const suggested = '2026-09-02 (run-old): tests need tmux 3';
    const item = readCrewNotes({
      notes: [
        note('n1', { check: 'extends', check_ref: suggested, check_item: 'crew-notes-stray', replaces: '2026-09-01 (run-old): theirs' }),
        note('n2', { check: 'new', check_ref: suggested }),
        note('n3', { check: 'extends', check_ref: 7 }),
      ],
    });
    expect(item.notes.map((n) => n.check)).toEqual(['extends', 'new', 'extends']);
    expect(item.notes.map((n) => n.check_ref)).toEqual([suggested, undefined, '']);
    expect(item.notes[0].replaces).toBe('2026-09-01 (run-old): theirs');
    expect(item.notes.some((n) => 'check_item' in n)).toBe(false);
    expect('check_ref' in item.notes[1]).toBe(false);
  });

  it('reads when the item opened, and which proposals are still processing and from which runs', () => {
    const sources = [{ run: 'r1', ship: 'Dory', run_date: '2026-11-12' }, { run: 'r2', ship: 'Nemo', run_date: '2026-11-13' }];
    const item = readCrewNotes({ opened: '2026-11-12T08:00:00Z', notes: [note('n1', { status: 'processing', sources }), note('n2', { status: 'checked' })] });
    expect(item.opened).toBe('2026-11-12T08:00:00Z');
    expect(item.notes[0]).toMatchObject({ status: 'processing', sources });
    expect(item.notes[1].status).not.toBe('processing');
    expect(item.notes[1].sources).toEqual([]);
  });

  it('reads a wrong-typed opened, status or sources as empty, and drops a source that names no ship', () => {
    const item = readCrewNotes({
      opened: 7,
      notes: [
        note('n1', { status: 5, sources: 'Dory' }),
        note('n2', { status: ['processing'], sources: [null, 'x', 4, [], { run: 'r1' }, { ship: 9, run_date: '2026-11-12' }, { run: 3, ship: 'Dory', run_date: {} }] }),
      ],
    });
    expect(item.opened ?? '').toBe('');
    expect(item.notes.map((n) => n.status === 'processing')).toEqual([false, false]);
    expect(item.notes[0].sources).toEqual([]);
    expect(item.notes[1].sources).toEqual([{ run: '', ship: 'Dory', run_date: '' }]);
  });

  it('reads a member item with its definition and notes, and degrades its missing fields', () => {
    const m = readCrewMember({ fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', member: 'deckhand', role: 'implementer', ad_hoc_run: 'run-c', definition: '---\nname: deckhand\n---\n', notes: [note('n1', { member: 'deckhand' })] });
    expect(m).toMatchObject({ member: 'deckhand', role: 'implementer', ad_hoc_run: 'run-c', definition: '---\nname: deckhand\n---\n' });
    expect(m.notes).toHaveLength(1);
    expect(readCrewMember({ member: 'deckhand', definition: 9, notes: null })).toMatchObject({ member: 'deckhand', definition: '', notes: [] });
  });
});

describe('the crew notes decisions and their payload', () => {
  const notes = () => readCrewNotes({ notes: [note('n1', { replaces: 'old line' }), note('n2'), note('n3', { scope: 'repo', repo: 'acme/api' })] }).notes;

  it('starts a covered proposal on Drop and a new, duplicate or extends one on Keep', () => {
    const list = readCrewNotes({
      notes: [note('n1', { check: 'covered', check_ref: '2026-09-01 (run-old): Fact n1' }), note('n2'), note('n3', { check: 'duplicate', check_ref: 'Fact n2' }), note('n4', { replaces: 'old line' })],
    }).notes;
    const d = createNoteDecisions(list);
    expect(d.canSend()).toBe(true);
    expect(d.payload()).toEqual({ notes: { n1: { decision: 'drop' }, n2: { decision: 'keep' }, n3: { decision: 'keep' }, n4: { decision: 'keep' } } });
  });

  it('gives a processing proposal no decision, even when asked', () => {
    const d = createNoteDecisions(readCrewNotes({ notes: [note('n1'), note('n2', { status: 'processing' })] }).notes);
    d.keep('n2');
    expect(d.decision('n2')).toBeUndefined();
    expect(d.canSend()).toBe(true);
    expect(d.payload()).toEqual({ notes: { n1: { decision: 'keep' } } });
  });

  it('can send an item whose proposals are all processing, with no decisions in it', () => {
    const d = createNoteDecisions(readCrewNotes({ notes: [note('n1', { status: 'processing' }), note('n2', { status: 'processing' })] }).notes);
    expect(d.canSend()).toBe(true);
    expect(d.payload()).toEqual({ notes: {} });
  });

  it('sends a keep and a drop as the decision alone, never a replaces', () => {
    const d = createNoteDecisions(notes());
    d.keep('n1');
    d.drop('n2');
    d.keep('n3');
    expect(d.payload()).toEqual({ notes: { n1: { decision: 'keep' }, n2: { decision: 'drop' }, n3: { decision: 'keep' } } });
    expect(JSON.stringify(d.payload())).not.toContain('replaces');
  });

  it('sends an edit with note and scope, repo only for repo scope, and leaves replaces out', () => {
    const d = createNoteDecisions(notes());
    d.save('n1', { note: 'Edited fleet fact', scope: 'fleet', repo: 'acme/stale' });
    d.save('n2', { note: 'Edited repo fact', scope: 'repo', repo: 'acme/web' });
    d.drop('n3');
    expect(d.payload()).toEqual({
      notes: {
        n1: { decision: 'edit', note: 'Edited fleet fact', scope: 'fleet' },
        n2: { decision: 'edit', note: 'Edited repo fact', scope: 'repo', repo: 'acme/web' },
        n3: { decision: 'drop' },
      },
    });
    expect(JSON.stringify(d.payload())).not.toContain('replaces');
  });

  it('lets a later decision replace an earlier one, and ignores an id the item does not have', () => {
    const d = createNoteDecisions(notes());
    d.save('n2', { note: 'Edited', scope: 'fleet' });
    d.drop('n2');
    d.keep('nope');
    expect(d.decision('n2')).toBe('drop');
    expect(d.decision('nope')).toBeUndefined();
    expect(Object.keys(d.payload().notes)).not.toContain('nope');
  });
});

describe("a saved line's fact", () => {
  it('is the text after the first "): ", and empty on a line without one', () => {
    expect(noteFact('2026-11-01 (some-run): uses pnpm')).toBe('uses pnpm');
    expect(noteFact('2026-11-01 (a): see (b): twice')).toBe('see (b): twice');
    expect(noteFact('uses pnpm')).toBe('');
  });
});

describe('which scopes an answer would take past 30 saved lines', () => {
  const line = (fact: string) => `2026-11-01 (run-a): ${fact}`;
  const lines = (n: number) => Array.from({ length: n }, (_, i) => line(`saved ${i + 1}`));
  const crewOf = (fleet: string[], repos: Record<string, string[]> = {}) => ({ members: [{ name: 'ada', notes: { fleet, repos } }], unclaimed: [] }) as unknown as Parameters<typeof overCapScopes>[0];
  const proposals = (...extra: Record<string, unknown>[]) => readCrewNotes({ notes: extra.map((e, i) => note(`n${i + 1}`, { member: 'ada', ...e })) }).notes;
  const keep = { decision: 'keep' as const };
  const over = (n: number) => [{ member: 'ada', scope: 'fleet', over: n }];

  it('counts each new kept proposal on top of the saved lines', () => {
    expect(overCapScopes(crewOf(lines(30)), proposals({ note: 'one' }, { note: 'two' }), { notes: { n1: keep, n2: keep } })).toEqual(over(2));
    expect(overCapScopes(crewOf(lines(29)), proposals({ note: 'one' }), { notes: { n1: keep } })).toEqual([]);
  });

  it('adds nothing for a fact a saved line already holds, exactly, or for one added twice', () => {
    const list = proposals({ note: 'saved 1' }, { note: 'Saved 2' }, { note: 'new' }, { note: 'new' });
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: keep, n2: keep, n3: keep, n4: keep } })).toEqual(over(2));
  });

  it('counts no dropped or processing proposal', () => {
    const list = proposals({ note: 'one' }, { note: 'two', status: 'processing' }, { note: 'three' });
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: { decision: 'drop' }, n3: keep } })).toEqual(over(1));
  });

  it('takes a removed saved line off the count', () => {
    const list = proposals({ note: 'one' }, { note: 'two' });
    const remove = { member: 'ada', scope: 'fleet' as const, line: line('saved 1'), decision: 'remove' as const };
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: keep, n2: keep }, saved: [remove] })).toEqual(over(1));
  });

  it('takes a replaced line off the count only when another saved line holds the new fact', () => {
    const swap = (fact: string) => ({ member: 'ada', scope: 'fleet' as const, line: line('saved 1'), decision: 'replace' as const, note: fact });
    const list = proposals({ note: 'one' });
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: keep }, saved: [swap('reworded')] })).toEqual(over(1));
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: keep }, saved: [swap('saved 2')] })).toEqual([]);
  });

  it('counts a proposal with replaces as a rewrite, and as a removal when another line holds its fact', () => {
    const list = proposals({ note: 'reworded', replaces: line('saved 1') }, { note: 'one' });
    expect(overCapScopes(crewOf(lines(30)), list, { notes: { n1: keep, n2: keep } })).toEqual(over(1));
    const held = proposals({ note: 'saved 2', replaces: line('saved 1') }, { note: 'one' });
    expect(overCapScopes(crewOf(lines(30)), held, { notes: { n1: keep, n2: keep } })).toEqual([]);
    expect(overCapScopes(crewOf(lines(30)), proposals({ note: 'reworded', replaces: line('saved 1') }, { note: 'one' }, { note: 'two' }), { notes: { n1: { decision: 'drop' }, n2: keep, n3: keep } })).toEqual(over(2));
  });

  it('counts an edited proposal in its edited scope with its edited text', () => {
    const crew = crewOf(lines(30), { 'acme/api': lines(30) });
    const list = proposals({ note: 'one' });
    expect(overCapScopes(crew, list, { notes: { n1: { decision: 'edit', note: 'one', scope: 'repo', repo: 'acme/api' } } })).toEqual([{ member: 'ada', scope: 'repo', repo: 'acme/api', over: 1 }]);
    expect(overCapScopes(crew, list, { notes: { n1: { decision: 'edit', note: 'saved 3', scope: 'fleet' } } })).toEqual([]);
  });

  it("reads an unclaimed member's saved lines too", () => {
    const crew = { members: [], unclaimed: [{ member: 'ada', notes: { fleet: lines(30), repos: {} } }] } as unknown as Parameters<typeof overCapScopes>[0];
    expect(overCapScopes(crew, proposals({ note: 'one' }), { notes: { n1: keep } })).toEqual(over(1));
  });

  it('lists members by name, each with Fleet before its repos in order', () => {
    const crew = { members: ['cook', 'ada'].map((name) => ({ name, notes: { fleet: lines(30), repos: { 'acme/web': lines(30), 'acme/api': lines(30) } } })), unclaimed: [] } as unknown as Parameters<typeof overCapScopes>[0];
    const list = proposals({ member: 'cook' }, { scope: 'repo', repo: 'acme/web' }, { scope: 'repo', repo: 'acme/api' }, {});
    const found = overCapScopes(crew, list, { notes: { n1: keep, n2: keep, n3: keep, n4: keep } });
    expect(found.map((s) => `${s.member} ${s.repo ?? 'fleet'}`)).toEqual(['ada fleet', 'ada acme/api', 'ada acme/web', 'cook fleet']);
  });
});

describe('what an edited note must satisfy before Save', () => {
  it('accepts a note of 1 to 300 characters on one line, for fleet scope', () => {
    expect(noteEditProblems({ note: 'x', scope: 'fleet' })).toEqual({});
    expect(noteEditProblems({ note: 'x'.repeat(300), scope: 'fleet' })).toEqual({});
  });

  it('counts characters, not UTF-16 units, against the 300 limit', () => {
    expect(noteEditProblems({ note: '🧭'.repeat(300), scope: 'fleet' })).toEqual({});
    expect(noteEditProblems({ note: '🧭'.repeat(301), scope: 'fleet' }).note).toBeTruthy();
  });

  it('refuses an empty note, one over 300 characters, and one with a line break', () => {
    expect(noteEditProblems({ note: '', scope: 'fleet' }).note).toBeTruthy();
    expect(noteEditProblems({ note: '   ', scope: 'fleet' }).note).toBeTruthy();
    expect(noteEditProblems({ note: 'x'.repeat(301), scope: 'fleet' }).note).toBeTruthy();
    expect(noteEditProblems({ note: 'one\ntwo', scope: 'fleet' }).note).toBeTruthy();
  });

  it('wants <owner>/<repo> for repo scope and ignores the repo for fleet scope', () => {
    expect(noteEditProblems({ note: 'x', scope: 'repo', repo: 'acme/api' })).toEqual({});
    for (const repo of ['', 'acme', 'acme/api/x', '/api', 'acme/', 'ac me/api']) {
      expect(noteEditProblems({ note: 'x', scope: 'repo', repo }).repo, repo).toBeTruthy();
    }
    expect(noteEditProblems({ note: 'x', scope: 'fleet', repo: 'nonsense' })).toEqual({});
  });
});

describe('what an edited note must satisfy before Save, beyond length', () => {
  it('refuses the hidden characters the server refuses', () => {
    for (const note of ['a\tb', 'a\u200Bb', '👨\u200D💻', 'a\u202Eb', 'a\u2028b', 'a\uE000b']) {
      expect(noteEditProblems({ note, scope: 'fleet' }).note, JSON.stringify(note)).toBeTruthy();
    }
  });

  it('counts the 300 limit on the trimmed note', () => {
    expect(noteEditProblems({ note: `  ${'x'.repeat(300)}  `, scope: 'fleet' })).toEqual({});
  });
});

describe('marking the characters a reader cannot see', () => {
  it('shows a bidi override, a zero-width space and a tag character by code point', () => {
    expect(markHidden('a\u202Eb')).toEqual({ text: 'a⟨U+202E⟩b', count: 1 });
    expect(markHidden('a\u200Bb')).toEqual({ text: 'a⟨U+200B⟩b', count: 1 });
    expect(markHidden('a\u{E0041}b')).toEqual({ text: 'a⟨U+E0041⟩b', count: 1 });
  });

  it('marks the joiner inside an emoji sequence and nothing else in it', () => {
    expect(markHidden('👨\u200D💻')).toEqual({ text: '👨⟨U+200D⟩💻', count: 1 });
  });

  it('leaves a tab, a newline and plain text as they are', () => {
    expect(markHidden('a\tb\nc é')).toEqual({ text: 'a\tb\nc é', count: 0 });
  });
});

describe('the fold line after a crew member is answered', () => {
  it('says a kept member joined the fleet crew', () => {
    expect(crewMemberFold('keep', 'scout', { file_removed: true })).toBe("Kept scout in the fleet's crew");
  });

  it('says a drop that deleted the file, and one that left it in place', () => {
    const gone = crewMemberFold('drop', 'scout', { file_removed: true });
    const left = crewMemberFold('drop', 'scout', { file_removed: false });
    expect(gone).toContain('Dropped scout');
    expect(gone).not.toContain('left in place');
    expect(left).toBe('Dropped scout; the ad hoc file was left in place');
  });

  it('says the same for Remove, which counts as a drop', () => {
    expect(crewRemoveFold({ file_removed: false }, 'scout')).toContain('left in place');
    expect(crewRemoveFold({ file_removed: true }, 'scout')).not.toContain('left in place');
    expect(crewRemoveFold({}, 'scout')).toContain('left in place');
  });
});

describe('reading a mission item', () => {
  it('reads every field of a fleet proposal, with the whole text', () => {
    const text = '---\nname: ship-docs\n---\n\nStep one.\n'.repeat(500);
    expect(readMission({ fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', name: 'ship-docs', scope: 'fleet', repo: null, text })).toEqual({
      fleet: 'zulu',
      ship: 'Dory',
      run_date: '2026-11-12',
      name: 'ship-docs',
      scope: 'fleet',
      repo: '',
      text,
    });
  });

  it('keeps the proposing repo of a repo proposal', () => {
    expect(readMission({ name: 'ship-docs', scope: 'repo', repo: 'acme/api', text: 'x' })).toMatchObject({ scope: 'repo', repo: 'acme/api' });
  });

  it('degrades a missing object and wrong-typed fields to empty values', () => {
    const empty = { fleet: '', ship: '', run_date: '', name: '', scope: 'fleet', repo: '', text: '' };
    for (const raw of [undefined, null, 'x', 7, [], { name: 3, text: {}, ship: [], fleet: false }]) {
      expect(readMission(raw), JSON.stringify(raw)).toEqual(empty);
    }
    expect(readMission({ name: 'a', scope: 'galaxy' }).scope).toBe('fleet');
  });
});

describe('the fold line after a mission is answered', () => {
  it('says a kept mission was kept, by name', () => {
    expect(missionFold('keep', 'ship-docs', { file_written: true })).toBe('Kept mission ship-docs');
  });

  it('says a kept mission was already saved when nothing was written', () => {
    const line = missionFold('keep', 'ship-docs', { file_written: false });
    expect(line).toContain('ship-docs');
    expect(line).toContain('already saved');
  });

  it('says a dropped mission was dropped, whatever the answer holds', () => {
    expect(missionFold('drop', 'ship-docs', {})).toBe('Dropped mission ship-docs');
    expect(missionFold('drop', 'ship-docs', { file_written: false })).toBe('Dropped mission ship-docs');
  });
});
