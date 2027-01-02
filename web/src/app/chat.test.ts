import { describe, expect, it, vi } from 'vitest';

// router.ts reads the page's location when it loads; the card's ship link comes from it.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
  vi.stubGlobal('history', { replaceState: () => {} });
});


import { commitmentCardView, messageTime, needsTerminal, resetLabel, shipTurnsView, threadOf, timedBubbles, youAnswered, type ChatSnapshot, type ThreadItem } from './chat';
import { chatSettingsPath } from './router';
import { shipPath } from './shipAddress';

const card = (id: string) => ({ version: 1, id, session: '_chat-harbor', kind: 'question' as const, created: '2026-01-02T03:04:05Z', title: 'Which panel?', question: { questions: [] } });
const snap = (over: Partial<ChatSnapshot>): ChatSnapshot => ({ fleet: 'harbor', running: true, state: 'idle', messages: [], questions: [], ...over });

describe('the thread', () => {
  it('lists messages oldest first, whatever order they arrive in', () => {
    const t = threadOf(
      snap({
        messages: [
          { id: 'a-2', kind: 'message', role: 'assistant', text: 'second', at: '2026-01-02T03:04:07Z' },
          { id: 'u-1', kind: 'message', role: 'user', text: 'first', at: '2026-01-02T03:04:05Z' },
        ],
      }),
    );
    expect(t.map((i) => i.id)).toEqual(['u-1', 'a-2']);
  });

  it('carries a campaign draft card with its title, link and outcome', () => {
    const card = { title: 'Map', url: 'https://github.com/acme/widgets/issues/99', created: true, failed: 'follow failed' };
    const t = threadOf(snap({ messages: [{ id: 'c-1', kind: 'campaign_draft_card', text: 'Created "Map".', at: '2026-01-02T03:04:05Z', card }] }));
    expect(t).toEqual([{ kind: 'campaign_draft', id: 'c-1', text: 'Created "Map".', at: '2026-01-02T03:04:05Z', card }]);
  });

  it('carries a Following card with the ship, the campaign and its title', () => {
    const card = { ship: 'saltpaw', campaign_id: 'c-7', title: 'Map' };
    const t = threadOf(snap({ messages: [{ id: 'f-1', kind: 'following_card', text: 'Following Map', at: '2026-01-02T03:04:05Z', card }] }));
    expect(t).toEqual([{ kind: 'following', id: 'f-1', text: 'Following Map', at: '2026-01-02T03:04:05Z', card }]);
  });

  it('keeps the served order for entries with one time', () => {
    const at = '2026-01-02T03:04:05Z';
    const t = threadOf(
      snap({
        messages: [
          { id: 'u-1', kind: 'message', role: 'user', text: 'a', at },
          { id: 'a-1', kind: 'message', role: 'assistant', text: 'b', at },
        ],
      }),
    );
    expect(t.map((i) => i.id)).toEqual(['u-1', 'a-1']);
  });

  it('shows a reset entry as a marker between the messages around it', () => {
    const t = threadOf(
      snap({
        messages: [
          { id: 'u-1', kind: 'message', role: 'user', text: 'before', at: '2026-01-02T03:04:05Z' },
          { id: 'reset-1', kind: 'reset', text: 'New chat', at: '2026-01-02T03:04:06Z' },
          { id: 'u-2', kind: 'message', role: 'user', text: 'after', at: '2026-01-02T03:04:07Z' },
        ],
      }),
    );
    expect(t.map((i) => i.kind)).toEqual(['message', 'reset', 'message']);
  });

  it('keeps an interrupted entry in order, with its text and time', () => {
    const t = threadOf(
      snap({
        messages: [
          { id: 'u-2', kind: 'message', role: 'user', text: 'after', at: '2026-01-02T03:04:08Z' },
          { id: 'int-1', kind: 'interrupted', text: 'Interrupted', at: '2026-01-02T03:04:07Z' },
          { id: 'u-1', kind: 'message', role: 'user', text: 'before', at: '2026-01-02T03:04:05Z' },
        ],
      }),
    );
    expect(t.map((i) => i.id)).toEqual(['u-1', 'int-1', 'u-2']);
    expect(t[1]).toMatchObject({ kind: 'interrupted', text: 'Interrupted', at: '2026-01-02T03:04:07Z' });
  });

  it('carries a reset entry\'s own text to its marker', () => {
    const t = threadOf(snap({ messages: [{ id: 'reset-2', kind: 'reset', text: 'Context refreshed', at: '2026-01-02T03:04:06Z' }] }));
    expect(t[0]).toMatchObject({ kind: 'reset', text: 'Context refreshed' });
  });

  it('shows a question as open while its answer is null, answered once it has one, and withdrawn when the fleet no longer lists it', () => {
    const at = '2026-01-02T03:04:05Z';
    const t = threadOf(
      snap({
        messages: [
          { id: 'q-open', kind: 'question', text: 'Which panel?', at, card: card('open') },
          { id: 'q-done', kind: 'question', text: 'Which panel?', at: '2026-01-02T03:04:06Z', card: card('done') },
          { id: 'q-gone', kind: 'question', text: 'Which panel?', at: '2026-01-02T03:04:07Z', card: card('gone') },
        ],
        questions: [
          { ...card('open'), answer: null },
          { ...card('done'), answer: { answers: { '1': { choice: 'Freeform' } } } },
        ],
      }),
    );
    expect(t.map((i) => (i.kind === 'question' ? i.state : i.kind))).toEqual(['open', 'answered', 'withdrawn']);
  });

  it('shows a question the server removed after its answer as answered, with the answer the log kept', () => {
    const at = '2026-01-02T03:04:05Z';
    const t = threadOf(
      snap({
        messages: [
          { id: 'q-campaign-c1-ab12-1', kind: 'question', text: 'Start it?', at, card: card('campaign-c1-ab12-1') },
          { id: 'a-campaign-c1-ab12-1', kind: 'answer', text: 'Yes, start it with you', at: '2026-01-02T03:04:06Z' },
        ],
        questions: [],
      }),
    );
    expect(t).toHaveLength(1);
    expect(t[0]).toMatchObject({ kind: 'question', state: 'answered', kept: 'Yes, start it with you' });
  });
});

describe('You answered', () => {
  it('names each choice and a typed answer', () => {
    expect(youAnswered({ answers: { '1': { choice: 'Freeform' } } })).toBe('You answered: Freeform');
    expect(youAnswered({ answers: { '1': { choice: ['A', 'B'] }, '2': { other: 'my own' } } })).toBe('You answered: A, B, my own');
  });
});

describe('the reset marker', () => {
  it('reads "<text> · <time>"', () => {
    expect(resetLabel('New chat', '2026-01-02T14:02:00Z')).toMatch(/^New chat · \S+/);
    expect(resetLabel('Context refreshed', '2026-01-02T14:02:00Z')).toMatch(/^Context refreshed · \S+/);
  });
  it('is just the text when the entry has no usable time', () => {
    expect(resetLabel('Context refreshed', undefined)).toBe('Context refreshed');
    expect(resetLabel('New chat', 'not a time')).toBe('New chat');
  });
});

describe('needsTerminal', () => {
  it('is true only when the server sets the flag', () => {
    expect(needsTerminal(snap({ error: 'Open the terminal to finish starting the chat', needsTerminal: true }))).toBe(true);
    expect(needsTerminal(snap({ error: "Admiral can't read this chat's transcript" }))).toBe(false);
    expect(needsTerminal(snap({}))).toBe(false);
  });
});

describe('a commitment card', () => {
  const entry = (outcome: 'launched' | 'reminded' | 'cant_run' | 'dropped' | 'aged', extra: { ship?: string; reason?: string } = {}) => ({
    id: `commitment-c1-${outcome}`,
    kind: 'commitment' as const,
    text: 'ferry the harbor quartz',
    at: '2026-01-02T03:04:06Z',
    card: { commitment: 'c1', outcome, ...extra },
  });
  const itemOf = (outcome: 'launched' | 'reminded' | 'cant_run' | 'dropped' | 'aged', extra = {}) => {
    const item = threadOf(snap({ messages: [entry(outcome, extra)] })).find((i) => i.kind === 'commitment');
    expect(item, 'threadOf kept no commitment item').toBeDefined();
    return item as Extract<ThreadItem, { kind: 'commitment' }>;
  };

  it('stays in the thread among the messages around it', () => {
    const t = threadOf(
      snap({
        messages: [
          { id: 'u-1', kind: 'message', role: 'user', text: 'before', at: '2026-01-02T03:04:05Z' },
          entry('reminded'),
          { id: 'u-2', kind: 'message', role: 'user', text: 'after', at: '2026-01-02T03:04:07Z' },
        ],
      }),
    );
    expect(t.map((i) => i.id)).toEqual(['u-1', 'commitment-c1-reminded', 'u-2']);
  });

  it('says what happened, with the commitment text, and links a launched ship by its page', () => {
    const v = commitmentCardView(itemOf('launched', { ship: 'saltpaw-2' }));
    expect(v.text).toBe('ferry the harbor quartz');
    expect(v.eyebrow.toLowerCase()).toContain('launched');
    expect(v.shipHref).toBe(shipPath({ session: 'saltpaw-2' }));
  });

  it('shows a reminder and a drop without a ship link, and gives the reason of a refusal', () => {
    expect(commitmentCardView(itemOf('reminded')).eyebrow.toLowerCase()).toContain('remind');
    expect(commitmentCardView(itemOf('reminded')).shipHref).toBe('');
    const cant = commitmentCardView(itemOf('cant_run', { reason: 'no such checkout' }));
    expect(cant.eyebrow.toLowerCase()).toContain("can't");
    expect(cant.reason).toBe('no such checkout');
    expect(commitmentCardView(itemOf('dropped', { reason: 'the ship was dismissed' })).reason).toBe('the ship was dismissed');
  });

  it('keeps an aged card in the thread and gives it an eyebrow of its own that asks whether you still want it', () => {
    const t = threadOf(snap({ messages: [entry('aged')] }));
    expect(t.map((i) => i.id)).toEqual(['commitment-c1-aged']);
    const v = commitmentCardView(itemOf('aged'));
    expect(v.eyebrow, 'an aged card has no eyebrow').toBeTruthy();
    expect(v.eyebrow.toLowerCase()).toContain('still want');
    expect(v.text).toBe('ferry the harbor quartz');
    expect(v.shipHref).toBe('');
    const others = (['launched', 'reminded', 'cant_run', 'dropped'] as const).map((o) => commitmentCardView(itemOf(o)).eyebrow);
    expect(others).not.toContain(v.eyebrow);
  });

  it("links an aged card on another station's fleet to that fleet's AdmiralBot page, not this station's", () => {
    const station = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';
    const there = commitmentCardView(itemOf('aged'), { station, key: 'harbor' }).settingsHref;
    expect(there).toMatch(/^\/app\/preferences\/.*admiralbot$/);
    expect(decodeURIComponent(there)).toContain(`${station}:harbor`);
    expect(there).not.toBe(chatSettingsPath('harbor'));
    expect(commitmentCardView(itemOf('launched'), { station, key: 'harbor' }).settingsHref).toBe('');
  });

  it('points an aged card to the fleet\'s AdmiralBot page, where Cancel is, and no other outcome', () => {
    expect(commitmentCardView(itemOf('aged'), { key: 'harbor' }).settingsHref).toBe(chatSettingsPath('harbor'));
    for (const o of ['launched', 'reminded', 'cant_run', 'dropped'] as const) expect(commitmentCardView(itemOf(o), { key: 'harbor' }).settingsHref).toBe('');
  });
});

describe('the message time', () => {
  const now = new Date(2026, 5, 17, 15, 30);
  const at = (y: number, m: number, d: number, h = 12, min = 0) => new Date(y, m, d, h, min);
  const iso = (d: Date) => d.toISOString();
  const clock = (d: Date) => d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  const weekday = (d: Date) => d.toLocaleDateString([], { weekday: 'long' });
  const dated = (d: Date) =>
    d.toLocaleString([], { month: 'short', day: 'numeric', ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' as const } : {}), hour: 'numeric', minute: '2-digit' });

  it('shows just the time for any moment today', () => {
    for (const d of [at(2026, 5, 17, 0, 0), at(2026, 5, 17, 9, 5), at(2026, 5, 17, 23, 59)]) expect(messageTime(iso(d), now)).toBe(clock(d));
  });

  it('shows just the time for a moment after now, as clock skew', () => {
    const d = at(2026, 5, 17, 15, 31);
    expect(messageTime(iso(d), now)).toBe(clock(d));
  });

  it('says Yesterday for any moment on the previous calendar day', () => {
    expect(messageTime(iso(at(2026, 5, 16, 23, 59)), now)).toBe('Yesterday');
    expect(messageTime(iso(at(2026, 5, 16, 0, 0)), now)).toBe('Yesterday');
  });

  it('shows the weekday from 2 to 6 calendar days back', () => {
    for (const back of [2, 6]) {
      const d = at(2026, 5, 17 - back, 8, 15);
      expect(messageTime(iso(d), now)).toBe(weekday(d));
    }
  });

  it('shows the date and time from 7 calendar days back, and not the weekday', () => {
    const d = at(2026, 5, 10, 8, 15);
    expect(messageTime(iso(d), now)).toBe(dated(d));
    expect(messageTime(iso(d), now)).not.toBe(weekday(d));
  });

  it('leaves the year out for an older message in the same year', () => {
    const d = at(2026, 0, 5, 9, 30);
    expect(messageTime(iso(d), now)).toBe(dated(d));
    expect(messageTime(iso(d), now)).not.toContain('2026');
  });

  it('includes the year for a message from an earlier year', () => {
    const d = at(2025, 11, 30, 9, 30);
    expect(messageTime(iso(d), now)).toBe(dated(d));
    expect(messageTime(iso(d), now)).toContain('2025');
  });

  it('shows nothing for a missing or unparseable time', () => {
    expect(messageTime(undefined, now)).toBe('');
    expect(messageTime('', now)).toBe('');
    expect(messageTime('not a date', now)).toBe('');
  });
});

describe('which bubbles show a time', () => {
  type Row = { who: string | null; at?: string };
  const t = (h: number, m: number, sec = 0, day = 17) => new Date(2026, 5, day, h, m, sec).toISOString();
  const bubble = (r: Row) => (r.who ? { sender: r.who, at: r.at } : null);
  const shown = (rows: Row[]) => timedBubbles(rows, bubble);

  it('shows only the last of three assistant messages seconds apart', () => {
    expect(shown([{ who: 'a', at: t(10, 0, 0) }, { who: 'a', at: t(10, 0, 10) }, { who: 'a', at: t(10, 0, 20) }])).toEqual([false, false, true]);
  });

  it('lets a non-bubble between two close bubbles leave them one group', () => {
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: null, at: t(10, 1) }, { who: 'a', at: t(10, 2) }])).toEqual([false, false, true]);
  });

  it('starts a new group when the sender changes', () => {
    expect(shown([{ who: 'u', at: t(10, 0) }, { who: 'a', at: t(10, 0, 5) }])).toEqual([true, true]);
  });

  it('splits on a gap over five minutes and keeps exactly five together', () => {
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: 'a', at: t(10, 6) }])).toEqual([true, true]);
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: 'a', at: t(10, 5) }])).toEqual([false, true]);
  });

  it('measures the gap from the previous bubble, not the first', () => {
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: 'a', at: t(10, 4) }, { who: 'a', at: t(10, 8) }])).toEqual([false, false, true]);
  });

  it('splits at a change of local calendar day even within five minutes', () => {
    expect(shown([{ who: 'a', at: t(23, 58, 0, 16) }, { who: 'a', at: t(0, 1, 0, 17) }])).toEqual([true, true]);
  });

  it('gives a bubble with no usable time no time and ends the group around it', () => {
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: 'a' }, { who: 'a', at: t(10, 1) }])).toEqual([true, false, true]);
    expect(shown([{ who: 'a', at: t(10, 0) }, { who: 'a', at: 'not a date' }, { who: 'a', at: t(10, 1) }])).toEqual([true, false, true]);
  });

  it('splits two same-sender bubbles whose times run backwards by more than five minutes', () => {
    expect(shown([{ who: 'a', at: t(10, 10) }, { who: 'a', at: t(10, 0) }])).toEqual([true, true]);
  });

  it('shows no time on a non-bubble and handles an empty list', () => {
    expect(shown([{ who: null, at: t(10, 0) }])).toEqual([false]);
    expect(shown([])).toEqual([]);
  });
});

describe("folding a ship's nudges and ended turns", () => {
  type Entry = ChatSnapshot['messages'][number];
  const at = (n: number) => `2026-01-02T03:${String(n).padStart(2, '0')}:00Z`;
  const entry = (id: string, n: number, over: Record<string, unknown>) => ({ id, text: id, at: at(n), ...over }) as unknown as Entry;
  const VOYAGE = '2026-01-02T03:04:05Z';
  const nudge = (id: string, n: number, ship = 'calm-otter', first_launched = VOYAGE) =>
    entry(id, n, { kind: 'admiralbot_message', card: { ship, name: ship, first_launched, status: 'delivered', nudge: 'no_report' } });
  const stop = (id: string, n: number, ship = 'calm-otter', over: Record<string, unknown> = {}) =>
    entry(id, n, { kind: 'need_card', card: { ship, item: id, item_kind: 'stop', answerable: true, state: 'open', ...over } });
  // One array per thing drawn: a folded entry's members, or the entry itself.
  const drawn = (messages: Entry[]) =>
    threadOf(snap({ messages })).map((i) => ('members' in i ? (i as unknown as { members: { id: string }[] }).members.map((m) => m.id) : [i.id]));

  const FAR = 'b'.repeat(32);
  const farStop = (id: string, n: number) => stop(id, n, 'calm-otter', { station: FAR });

  it('folds a crossed ship apart from the local ship of the same session', () => {
    expect(drawn([stop('s1', 1), farStop('f1', 2), stop('s2', 3), farStop('f2', 4)])).toEqual([['s1', 's2'], ['f1', 'f2']]);
  });

  it.each([
    ['local', stop, { station: FAR }],
    ['crossed', (id: string, n: number) => farStop(id, n), {}],
  ])("keeps the %s ship's fold open past the other same-session ship's card", (_name, ownStop, other) => {
    const card = entry('x', 2, { kind: 'ship_card', card: { ship: 'calm-otter', first_launched: VOYAGE, prs: [], ...other } });
    expect(drawn([ownStop('s1', 1), card, ownStop('s2', 3)])).toEqual([['x'], ['s1', 's2']]);
  });

  it("names and links a crossed ship's entry on its own station, not the local ship of the same session", () => {
    const [item] = threadOf(snap({ messages: [farStop('f1', 1)] }));
    const listed = [
      { session: 'calm-otter', name: 'Near Otter', status: 'underway' },
      { session: 'calm-otter', station: FAR, name: 'Far Otter', status: 'standing_by', reason: 'stop' },
    ];
    const view = shipTurnsView(item as Extract<ThreadItem, { kind: 'ship_turns' }>, listed as never);
    expect([view.name, view.shipHref, view.needsYou]).toEqual(['Far Otter', shipPath({ session: 'calm-otter', station: FAR }), true]);
  });

  it('folds nudges and stops of one ship, settled stops included, into one entry', () => {
    expect(drawn([nudge('n1', 1), stop('s1', 2, 'calm-otter', { state: 'moved_on' }), nudge('n2', 3), stop('s2', 4)])).toEqual([['n1', 's1', 'n2', 's2']]);
  });

  it('places the entry where its newest member falls, past another ship', () => {
    expect(drawn([nudge('n1', 1), stop('h1', 2, 'brisk-heron'), stop('s1', 3)])).toEqual([['h1'], ['n1', 's1']]);
  });

  it("folds each ship's own entries when two ships take turns", () => {
    expect(drawn([nudge('n1', 1), nudge('h1', 2, 'brisk-heron'), stop('s1', 3), stop('h2', 4, 'brisk-heron')])).toEqual([['n1', 's1'], ['h1', 'h2']]);
  });

  it.each([
    ['an engineer message', { kind: 'message', role: 'user' }],
    ['an AdmiralBot message', { kind: 'message', role: 'assistant' }],
    ['a reset', { kind: 'reset' }],
    ['an interruption', { kind: 'interrupted' }],
    ['a stall line', { kind: 'stall' }],
    ["the ship's permission card", { kind: 'need_card', card: { ship: 'calm-otter', item: 'p1', item_kind: 'permission', tool: 'Bash', answerable: true, state: 'open' } }],
    ['an unmarked message sent to the ship', { kind: 'admiralbot_message', card: { ship: 'calm-otter', first_launched: VOYAGE, status: 'delivered' } }],
    ['a message from the ship', { kind: 'ship_message', card: { ship: 'calm-otter', first_launched: VOYAGE } }],
    ["the ship's launch line", { kind: 'launch_line', card: { ship: 'calm-otter', first_launched: VOYAGE } }],
    ["the ship's ship card", { kind: 'ship_card', card: { ship: 'calm-otter', first_launched: VOYAGE, prs: [] } }],
  ])('does not fold across %s', (_name, over) => {
    expect(drawn([nudge('n1', 1), stop('s1', 2), entry('x', 3, over), nudge('n2', 4), stop('s2', 5)])).toEqual([['n1', 's1'], ['x'], ['n2', 's2']]);
  });

  const otherCard = entry('ship-heron', 0, { kind: 'ship_card', card: { ship: 'brisk-heron', first_launched: VOYAGE, prs: [] } });
  const turn = entry('t1', 2, { kind: 'message', role: 'user', thread: 'ship-heron' });

  it("folds across a report turn that sits under another ship's card", () => {
    expect(drawn([otherCard, nudge('n1', 1), turn, stop('s1', 3)])).toEqual([['ship-heron'], ['n1', 's1']]);
  });

  it('does not fold across a report turn still in the thread', () => {
    expect(drawn([nudge('n1', 1), turn, stop('s1', 3)])).toEqual([['n1'], ['t1'], ['s1']]);
  });

  it('does not fold two voyages of one session, with or without a stop between them', () => {
    const later = '2026-02-03T00:00:00Z';
    expect(drawn([nudge('n1', 1), nudge('n2', 2, 'calm-otter', later)])).toEqual([['n1'], ['n2']]);
    const groups = drawn([nudge('n1', 1), stop('s1', 2), nudge('n2', 3, 'calm-otter', later)]);
    expect(groups.find((g) => g.includes('n1'))).not.toContain('n2');
    expect(groups.flat().sort()).toEqual(['n1', 'n2', 's1']);
  });

  it('folds a nudge with no voyage stamp with its neighbors, and still keeps two voyages apart', () => {
    expect(drawn([nudge('n1', 1, 'calm-otter', ''), nudge('n2', 2)])).toEqual([['n1', 'n2']]);
    expect(drawn([nudge('n1', 1), nudge('n2', 2, 'calm-otter', ''), nudge('n3', 3, 'calm-otter', '2026-02-03T00:00:00Z')])).toEqual([['n1', 'n2'], ['n3']]);
  });

  const line = (messages: Entry[], ship: Record<string, unknown> = {}) => {
    const [item] = threadOf(snap({ messages }));
    return shipTurnsView(item as Extract<ThreadItem, { kind: 'ship_turns' }>, [{ session: 'calm-otter', name: 'Calm Otter', first_launched: VOYAGE, status: 'standing_by', ...ship } as never]);
  };
  const sent = (status: string) => entry('n1', 1, { kind: 'admiralbot_message', card: { ship: 'calm-otter', name: 'Old Otter', first_launched: VOYAGE, status, nudge: 'no_report' } });

  it("says Needs you with the listed ship, its link and tail, though a nudge is from another voyage", () => {
    const later = { first_launched: '2026-02-03T00:00:00Z', tail: 'Which port?' };
    const v = line([sent('delivered'), stop('s1', 2)], { ...later, status: 'needs_you', reason: 'stop' });
    expect(v).toMatchObject({ needsYou: true, name: 'Calm Otter', tail: 'Which port?', words: 'nudged once' });
    expect(v.shipHref).not.toBe('');
    expect(line([sent('delivered'), stop('s1', 2)], later)).toMatchObject({ needsYou: false, name: 'Old Otter', shipHref: '', tail: '' });
  });

  it.each([
    ['waiting', "Waiting for the ship's turn to end · looked stalled, so Admiral nudged it"],
    ['unconfirmed', 'Delivery unconfirmed · looked stalled, so Admiral nudged it'],
    ['delivered', 'looked stalled, so Admiral nudged it'],
  ])('puts the status of a %s nudge ahead of the sentence', (status, words) => {
    expect(line([sent(status)]).words).toBe(words);
  });

  it('counts the nudges ahead of the settled words', () => {
    expect(line([sent('delivered'), stop('s1', 2, 'calm-otter', { state: 'moved_on' })]).words).toBe('finished its turn · nudged once · Moved on');
    expect(line([sent('delivered'), stop('s1', 2)], { tail: 'All pass' })).toMatchObject({ words: 'finished its turn · nudged once', tail: 'All pass' });
  });

  it('leaves unmarked messages and other need cards one entry each', () => {
    const plain = (id: string, n: number) => entry(id, n, { kind: 'admiralbot_message', card: { ship: 'calm-otter', first_launched: VOYAGE, status: 'delivered' } });
    const perm = (id: string, n: number) => entry(id, n, { kind: 'need_card', card: { ship: 'calm-otter', item: id, item_kind: 'not_started', answerable: false, state: 'open' } });
    expect(drawn([plain('m1', 1), plain('m2', 2), perm('p1', 3), perm('p2', 4)])).toEqual([['m1'], ['m2'], ['p1'], ['p2']]);
  });
});
