import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import type { CrewBoat, Fleet, Ship } from './api';
import type { Entry, InboxItem } from './inbox';
import { entryAge, fleetLabel, reasonWords, rowShip, rowVerb } from './inboxRow';
import { thisStation } from './shipAddress';
import { SELF, STUDIO } from './testStations';

const T0 = Date.parse('2026-10-22T10:00:00Z');

const fleet = (key: string, name: string, extra: Partial<Fleet> = {}): Fleet => ({
  key,
  name,
  notify: true,
  crew_sharing: { enabled: false, share_repo: '', sources: [] },
  preset: 'work',
  limits: {} as Fleet['limits'],
  sentences: [],
  overridden: [],
  color: `#${key}`,
  ink: '#000',
  search_roots: [],
  owners: [],
  wake_reviewers: [],
  clone_root: '',
  can_launch: true,
  docks: [],
  chat: { harness: 'claude', model: 'sonnet', effort: '', context_threshold: 150000, on: false, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] },
  ...extra,
});

const ship = { session: 's1', name: 'Dory', fleet: 'a', status: 'needs_you', reason: 'question' } as unknown as Ship;
const itemEntry = (extra: Partial<InboxItem>, over: Partial<Entry> = {}): Entry => ({
  key: 'item:s1/q-1',
  type: 'item',
  session: 's1',
  id: 'q-1',
  item: { version: 1, id: 'q-1', session: 's1', kind: 'question', created: '2026-10-22T10:00:00Z', title: 'Which port?', name: 'Dory', ...extra },
  folded: null,
  since: T0,
  ...over,
});
const stopEntry = (reason: string, over: Partial<Entry> = {}): Entry => ({
  key: 'stop:s1',
  type: 'stop',
  session: 's1',
  ship: { ...ship, reason } as Ship,
  folded: null,
  since: T0,
  ...over,
});

describe('rowVerb', () => {
  it('words an item by its kind', () => {
    expect(rowVerb(itemEntry({ kind: 'question' }))).toBe('asked');
    expect(rowVerb(itemEntry({ kind: 'review' }))).toBe('requested a review');
  });

  it('counts the finding cards', () => {
    expect(rowVerb(itemEntry({ kind: 'findings', findings: { cards: [{}, {}, {}] } }))).toBe('sent 3 finding cards');
    expect(rowVerb(itemEntry({ kind: 'findings', findings: { cards: [{}] } }))).toBe('sent 1 finding card');
  });

  it('words the two crew kinds', () => {
    expect(rowVerb(itemEntry({ kind: 'crew_notes', session: '_admiral', name: 'Admiral' }))).toBe('proposes crew notes');
    expect(rowVerb(itemEntry({ kind: 'crew_member', session: '_admiral', name: 'Admiral' }))).toBe('asks to keep a crew member');
    expect(rowVerb(itemEntry({ kind: 'crew_member', session: '_admiral', name: 'Admiral', crew_member: { ship: 'Dory' } }))).toBe('asks to keep a crew member from Dory');
  });

  it('counts the changes a crew note merge plan proposes', () => {
    const adds = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `c${i}`, action: 'add', proposals: [`n${i}`] }));
    const row = (n: number) => rowVerb(itemEntry({ kind: 'crew_notes', session: '_admiral', name: 'Admiral', crew_notes: { scopes: [{ id: 's-ada', state: 'ready', changes: adds(n) }], notes: adds(n).map((c) => ({ id: c.proposals[0] })) } }));
    expect(row(3)).toBe('proposes 3 changes to crew notes');
    expect(row(1)).toBe('proposes 1 change to crew notes');
  });

  it('counts the rules an allow rule proposal carries and names its fleet', () => {
    const allow = (n: number, fleetEntry: Partial<Entry>) =>
      itemEntry({ kind: 'allow_rules', session: '_admiral', name: 'Admiral', allow_rules: { fleet: 'a', cards: Array.from({ length: n }, () => ({})) } }, fleetEntry);
    const f = { fleet: { key: 'a', name: 'Alpha', color: '#abc' } };
    expect(rowVerb(allow(1, f))).toBe('proposes 1 allow rule for Alpha');
    expect(rowVerb(allow(3, f))).toBe('proposes 3 allow rules for Alpha');
    expect(rowVerb(allow(2, { fleet: { key: 'a', name: '', color: '#abc' } }))).toBe('proposes 2 allow rules for a');
  });

  it('names the fleet whose crew notes a consolidation item would change', () => {
    const row = (fleet: Entry['fleet']) => rowVerb(itemEntry({ kind: 'consolidation', session: '_admiral', name: 'Admiral' } as unknown as Partial<InboxItem>, { fleet }));
    expect(row({ key: 'a', name: 'Alpha', color: '#abc' })).toBe('proposes crew note changes for Alpha');
    expect(row({ key: 'a', name: '', color: '#abc' })).toBe('proposes crew note changes for a');
  });

  it('words a mission with the ship it came from, and names the repo of a repo proposal', () => {
    const mission = (m?: unknown) => itemEntry({ kind: 'mission', session: '_admiral', name: 'Admiral', mission: m });
    expect(rowVerb(mission())).toBe('proposes a mission');
    expect(rowVerb(mission({ ship: 'Dory', scope: 'fleet', repo: null }))).toBe('proposes a mission from Dory');
    expect(rowVerb(mission({ ship: 'Dory', scope: 'repo', repo: 'acme/api' }))).toBe('proposes a mission from Dory for acme/api');
  });

  it('words a drafting ship that ended, not as a notice', () => {
    const ended = itemEntry({ kind: 'drafting_ended', session: '_admiral', name: 'Admiral', title: 'Saltpaw ended without filing a campaign', drafting_ended: { ship: 'saltpaw', name: 'Saltpaw', fleet: 'a', harness: 'claude' } });
    expect(rowShip(ended)).toBe('Admiral');
    expect(rowVerb(ended)).toBe('a drafting ship ended');
  });

  it('words a stop by its reason', () => {
    expect(rowVerb(stopEntry('permission:Bash'))).toBe('wants to run Bash');
    expect(rowVerb(stopEntry('stop'))).toBe('finished and is waiting');
  });
});

describe('rowShip', () => {
  it('names the ship the item came from', () => {
    expect(rowShip(itemEntry({ name: 'Dory' }))).toBe('Dory');
  });

  it('names the admiral on a notice', () => {
    expect(rowShip(itemEntry({ kind: 'notice', name: 'Admiral', session: '_admiral' }))).toBe('Admiral');
  });

  it('falls back to the ship record when the item has no name', () => {
    expect(rowShip(itemEntry({ name: undefined }, { ship }))).toBe('Dory');
  });

  it('names a crew boat after its ship with the › separator', () => {
    const crew = { name: 'mate', status: 'needs_you' } as CrewBoat;
    expect(rowShip(stopEntry('question', { ship, crew }))).toBe('Dory › mate');
  });
});

describe('fleetLabel', () => {
  const fleets = [fleet('a', 'Alpha', { color_index: 2 }), fleet('b', 'Bravo', { color: '#123456' })];

  it('paints the dot as the Ships list does, from the fleets signal', () => {
    const e = itemEntry({}, { fleet: { key: 'a', name: 'Stale', color: '#feed00' } });
    expect(fleetLabel(e, fleets)).toEqual({ name: 'Stale', fill: 'var(--fleet-2)' });
    const b = itemEntry({}, { fleet: { key: 'b', name: 'Bravo', color: '#feed00' } });
    expect(fleetLabel(b, fleets)!.fill).toBe('#123456');
  });

  it('takes the name from the fleets signal when the entry has none', () => {
    const e = itemEntry({}, { fleet: { key: 'a', name: '', color: '#feed00' } });
    expect(fleetLabel(e, fleets)!.name).toBe('Alpha');
  });

  it('falls back to the key and the entry\'s own color for a fleet no longer configured', () => {
    const e = itemEntry({}, { fleet: { key: 'gone', name: '', color: '#feed00' } });
    expect(fleetLabel(e, fleets)).toEqual({ name: 'gone', fill: '#feed00' });
  });

  it('has no fleet on a notice', () => {
    expect(fleetLabel(itemEntry({ kind: 'notice' }), fleets)).toBeNull();
  });

  describe('when two stations use one fleet key', () => {
    beforeEach(() => {
      thisStation.value = SELF;
    });
    afterEach(() => {
      thisStation.value = '';
    });

    const mine = fleet('work', 'Work', { color: '#111111' });
    const theirs = fleet('work', 'Studio Work', { color: '#222222', station: STUDIO });
    const from = (station: string | undefined, name = '', color = '#feed00') => itemEntry({}, { station, fleet: { key: 'work', name, color } });

    it('labels each station\'s entry from that station\'s fleet', () => {
      const listed = [mine, theirs];
      expect(fleetLabel(from(STUDIO), listed)).toEqual({ name: 'Studio Work', fill: '#222222' });
      expect(fleetLabel(from(STUDIO, 'Carried'), listed)).toEqual({ name: 'Carried', fill: '#222222' });
      expect(fleetLabel(from(SELF), listed)).toEqual({ name: 'Work', fill: '#111111' });
      expect(fleetLabel(from(undefined), listed)).toEqual({ name: 'Work', fill: '#111111' });
    });

    it.each([
      ['its carried color', '#feed00', '#feed00'],
      ['no color when the carried one is not a hex color', 'url(https://example.test/x)', ''],
    ])('gives another station\'s unlisted fleet %s, never this station\'s', (_, carried, fill) => {
      expect(fleetLabel(from(STUDIO, '', carried), [mine])).toEqual({ name: 'work', fill });
    });
  });
});

describe('entryAge', () => {
  it('prints the short form of the Ships list', () => {
    expect(entryAge(itemEntry({}, { since: T0 }), T0 + 30_000)).toBe('now');
    expect(entryAge(itemEntry({}, { since: T0 }), T0 + 3 * 60_000)).toBe('3m');
    expect(entryAge(itemEntry({}, { since: T0 }), T0 + 61 * 60_000)).toBe('1h');
  });

  it('prints nothing when the start is unknown', () => {
    expect(entryAge(itemEntry({}, { since: 0 }), T0)).toBe('');
  });
});

describe('reasonWords', () => {
  it('words a stop reason', () => {
    expect(reasonWords('permission:Edit')).toBe('Wants to use Edit');
    expect(reasonWords('bell')).toBe('Rang the bell');
  });
});

describe('a merge entry', () => {
  const mergeEntry = (over: Partial<Entry> = {}): Entry => ({
    key: 'merge:s1',
    type: 'merge',
    session: 's1',
    ship: { ...ship, status: 'moored' } as Ship,
    folded: null,
    since: T0,
    ...over,
  });

  it('names the ship from its record and reads after it as ready to merge', () => {
    expect(rowShip(mergeEntry())).toBe('Dory');
    expect(rowVerb(mergeEntry())).toBe('is ready to merge');
  });
});

describe('a rereview entry', () => {
  const layer = (n: number, over: Record<string, unknown> = {}) => ({ url: `https://github.com/acme/api/pull/${n}`, state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, reviewing: true, author: 'dana', ...over });
  const entry = (prs: unknown[]): Entry => ({
    key: 'rereview:s1',
    type: 'rereview',
    session: 's1',
    ship: { ...ship, status: 'moored', prs } as unknown as Ship,
    folded: null,
    since: T0,
  });

  it('reads after the ship name as the author responding on the one PR', () => {
    expect(rowShip(entry([layer(7, { responded: true })]))).toBe('Dory');
    expect(rowVerb(entry([layer(7, { responded: true })]))).toBe('@dana responded on #7');
  });

  it('names the lowest responded layer, skipping one that has not responded', () => {
    expect(rowVerb(entry([layer(6), layer(7, { responded: true })]))).toBe('@dana responded on #7');
  });

  it('adds the second layer by number, and counts any more', () => {
    expect(rowVerb(entry([layer(7, { responded: true }), layer(8, { responded: true })]))).toBe('@dana responded on #7 and #8');
    expect(rowVerb(entry([layer(7, { responded: true }), layer(8, { responded: true }), layer(9, { responded: true })]))).toBe('@dana responded on #7 and 2 more');
    expect(rowVerb(entry([7, 8, 9, 10].map((n) => layer(n, { responded: true }))))).toBe('@dana responded on #7 and 3 more');
  });

  it('takes the author of the lowest responded layer', () => {
    expect(rowVerb(entry([layer(7, { responded: true, author: 'dana' }), layer(8, { responded: true, author: 'lee' })]))).toBe('@dana responded on #7 and #8');
  });

  it('counts only reviewed layers that responded, not the fleet\'s own', () => {
    expect(rowVerb(entry([layer(7, { responded: true, reviewing: false, author: 'fake-viewer' }), layer(8, { responded: true })]))).toBe('@dana responded on #8');
  });
});

describe('reasonWords: not_started', () => {
  it('says the session has not started, in words of its own', () => {
    expect(reasonWords('not_started')).toMatch(/start/i);
    expect(reasonWords('not_started')).not.toBe(reasonWords('idle'));
    expect(reasonWords('not_started')).not.toBe('not_started');
  });
});
