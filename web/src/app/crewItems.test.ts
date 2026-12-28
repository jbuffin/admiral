import { describe, expect, it } from 'vitest';
import { crewMemberFold, markHidden, crewRemoveFold, missionFold, noteFact, readCrewMember, readCrewNotes, readMission } from './crewItems';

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

  it('reads which runs sent each proposal', () => {
    const sources = [{ run: 'r1', ship: 'Dory', run_date: '2026-11-12' }, { run: 'r2', ship: 'Nemo', run_date: '2026-11-13' }];
    const item = readCrewNotes({ notes: [note('n1', { sources }), note('n2')] });
    expect(item.notes[0]).toMatchObject({ sources });
    expect(item.notes[1].sources).toEqual([]);
  });

  it('reads wrong-typed sources as empty, and drops a source that names no ship', () => {
    const item = readCrewNotes({
      notes: [
        note('n1', { sources: 'Dory' }),
        note('n2', { sources: [null, 'x', 4, [], { run: 'r1' }, { ship: 9, run_date: '2026-11-12' }, { run: 3, ship: 'Dory', run_date: {} }] }),
      ],
    });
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

describe("a saved line's fact", () => {
  it('is the text after the first "): ", and empty on a line without one', () => {
    expect(noteFact('2026-11-01 (some-run): uses pnpm')).toBe('uses pnpm');
    expect(noteFact('2026-11-01 (a): see (b): twice')).toBe('see (b): twice');
    expect(noteFact('uses pnpm')).toBe('');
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
