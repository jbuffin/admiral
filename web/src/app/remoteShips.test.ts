// A remote ship makes its own Inbox entries, and a lookup by session alone never finds it.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { alertDestination } from './alerts';
import type { Ship } from './api';
import { syncSharedQueue } from './attention';
import { childShipsKey, shipOfChild } from './campaign';
import { commitmentCardView, launchLineView, shipCardView } from './chat';
import { triggerWords } from './chatSettings';
import { createInboxQueue, sharedInboxQueue, type InboxItem } from './inbox';
import { launchCardView } from './launchCard';
import { shipsOnOrder } from './moored';
import { shipAt, shipPath, thisStation } from './shipAddress';
import { shipLinkSet, shipsOfLinkSet } from './shipLinkSet';
import { staleNotices } from './staleNotices';
import { SELF, ship, STUDIO } from './testStations';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
});

beforeEach(() => {
  thisStation.value = SELF;
});
afterEach(() => {
  thisStation.value = '';
});

const NOW = Date.parse('2026-11-01T11:00:00Z');
const at = '2026-11-01T10:00:00Z';
const needs = { status: 'needs_you', reason: 'permission:Bash', stop_since: at } as const;
const remote = (extra = {}) => ship(STUDIO, 's1', 'Faraway', { first_launched: at, ...extra });

describe('the Inbox queue', () => {
  const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'needs_you', reason: 'question', exit_code: null, exit_signal: null, launched: at };
  it.each([
    ['stop', needs],
    ['merge', { status: 'moored', stack_ready: true } as const],
    ['crew stop', { crew: [boat], crew_live: 1 }],
    ['re-review', { status: 'moored', prs: [{ url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE', conflicts: false, ready: true, reviewing: true, author: 'dana', responded: true }] }],
  ])('builds a %s entry for each station’s ship of one session', (_, fields) => {
    const extra = fields as Partial<Ship>;
    const queue = createInboxQueue();
    queue.sync({ items: [], ships: [ship(SELF, 's1', 'Nearby', extra), remote(extra)] }, NOW);
    expect(queue.entries().map((e) => e.station).sort()).toEqual([SELF, STUDIO]);
  });

  it.each([
    ['the remote', STUDIO, SELF],
    ['the local', SELF, STUDIO],
  ])('folds only %s stop when only its ship goes back underway', (_, answered, other) => {
    const queue = createInboxQueue();
    const both = (status: Partial<Ship>) => [ship(answered, 's1', 'Answered', status), ship(other, 's1', 'Waiting', needs)];
    queue.sync({ items: [], ships: both(needs) }, NOW);
    queue.sync({ items: [], ships: both({ status: 'underway' }) }, NOW + 1000);
    expect(Object.fromEntries(queue.entries().map((e) => [e.station, e.folded]))).toEqual({ [answered]: 'Back underway', [other]: null });
  });
});

describe('a lookup by session', () => {
  it('sends a ship alert to the Inbox when only a remote ship has the session', () => {
    expect(alertDestination({ session: 's1' }, { ships: [remote(needs)], items: [] })).toBe('/app/inbox');
  });

  it('keeps the local stop’s notification though a remote ship of the session has seen its own', () => {
    const note = { data: { target: 'peek', session: 's1' } };
    const ships = [remote({ ...needs, seen: true }), ship(SELF, 's1', 'Nearby', needs)];
    expect(staleNotices([note], { ships, items: [] })).toEqual([]);
  });

  it('finds the other station’s ship though a local session is spelled like its key', () => {
    const ships = [ship(SELF, `${STUDIO}:s1`, 'Nearby'), remote()];
    expect(shipAt(ships, { station: STUDIO, session: 's1' })?.name).toBe('Faraway');
    expect(shipAt(ships, { session: `${STUDIO}:s1` })?.name).toBe('Nearby');
  });

  it('keeps a local item’s notification and its Peek while this station’s ID is unknown', () => {
    thisStation.value = '';
    const target = { target: 'peek', session: '_admiral', item: 'wake-1' } as const;
    const now = { ships: [], items: [{ station: SELF, session: '_admiral', id: 'wake-1', kind: 'wake_proposal' } as InboxItem] };
    expect(staleNotices([{ data: target }], now)).toEqual([]);
    expect(alertDestination(target, now)).toBe('/app/inbox/_admiral/item/wake-1');
    thisStation.value = SELF;
    expect(staleNotices([{ data: target }], now)).toEqual([]);
  });

  const line = { kind: 'launch_line', card: { kind: 'scout', ship: 's1', first_launched: at, text: '' } };
  const card = { kind: 'ship', card: { skill_kind: 'scout', ship: 's1', first_launched: at, result: 'done', prs: [] } };

  it("doesn't link a remote ship with the same session from a local chat's launch line or ship card", () => {
    expect(launchLineView(line as never, [remote()]).shipHref).toBe('');
    expect(shipCardView(card as never, [remote()]).shipHref).toBe('');
  });

  it("links another station's ship, not this station's of the same session, from that station's chat", () => {
    const there = shipPath({ station: STUDIO, session: 's1' });
    const ships = [ship(SELF, 's1', 'Nearby', { first_launched: at }), remote()];
    expect(launchLineView(line as never, ships, STUDIO).shipHref).toBe(there);
    expect(shipCardView(card as never, ships, STUDIO).shipHref).toBe(there);
    const local = [ship(SELF, 's1', 'Nearby', { first_launched: at })];
    expect(launchLineView(line as never, local, STUDIO).shipHref).toBe('');
    expect(shipCardView(card as never, local, STUDIO).shipHref).toBe('');
  });

  it("links a commitment's ship on the chat's station", () => {
    const item = (outcome: string) => ({ kind: 'commitment', text: 'x', card: { outcome, ship: 's1' } });
    const away = { station: STUDIO, key: 'zulu' };
    expect(commitmentCardView(item('launched') as never, away).shipHref).toBe(shipPath({ station: STUDIO, session: 's1' }));
  });

  it('reads no status for a routine’s ship from a remote ship', () => {
    const item = { text: '', card: { level: 'A1', ship: 's1' } };
    const view = launchCardView(item as never, { ships: [remote()], undone: false });
    expect(view.status).toBe('');
    expect(view.actions.stop).toBe(false);
  });

  it('names a commitment’s ship by its session when only a remote ship has it', () => {
    expect(triggerWords({ kind: 'ship_sailed', subject: 's1' } as never, [remote()]).text).toBe('When s1 sails off');
  });

  it('finds no ship on an order or a campaign child among remote ships', () => {
    const url = 'https://github.com/acme/api/issues/1';
    const ships = [remote({ url, source: 'campaign' })];
    expect(shipsOnOrder(ships, { id: 'acme/api#1', title: '', url } as never)).toEqual([]);
    expect(shipOfChild({ url }, ships)).toBeUndefined();
    expect(childShipsKey([{ url }], ships)).toBe('');
  });

  it.each([
    ['this station', undefined, ['near', 'sent-here']],
    ['another station', STUDIO, ['far', 'sent-there']],
  ])('matches a campaign child of %s only to the ships working that station’s campaign', (_, station, sessions) => {
    const url = 'https://github.com/acme/api/issues/1';
    const on = (at: string, session: string, order_station?: string) => ship(at, session, session, { url, source: 'campaign', order_station });
    const ships = [on(SELF, 'sent-there', STUDIO), on(STUDIO, 'sent-here', SELF), on(SELF, 'near'), on(STUDIO, 'far')];
    const matched = ships.filter((s) => shipOfChild({ url }, [s], station)).map((s) => s.session);
    expect(matched.sort()).toEqual(sessions);
    const keyed = ships.filter((s) => childShipsKey([{ url }], [s], station)).map((s) => s.session);
    expect(keyed.sort()).toEqual(sessions);
  });

  it('gives a chat reply no remote ship to link', () => {
    expect(shipsOfLinkSet(shipLinkSet([remote({ via: 'admiralbot' })], 'zulu'))).toEqual([]);
  });
});

describe('the shared queue', () => {
  it('rebuilds when this station’s ID arrives after the ships', () => {
    thisStation.value = '';
    const items: never[] = [];
    const ships = [ship(SELF, 's9', 'Nearby', needs)];
    syncSharedQueue(items, ships);
    expect(sharedInboxQueue().entries()).toHaveLength(0);
    thisStation.value = SELF;
    syncSharedQueue(items, ships);
    expect(sharedInboxQueue().entries()).toHaveLength(1);
  });
});
