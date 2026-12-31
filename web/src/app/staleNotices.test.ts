import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Ship } from './api';
import type { InboxItem } from './inbox';
import { thisStation } from './shipAddress';
import { staleNotices } from './staleNotices';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
});

const ship = (extra: Partial<Ship>) => ({ session: 's1', name: 'Dory', fleet: 'a', status: 'needs_you', reason: 'permission:Bash', crew: [], ...extra }) as unknown as Ship;
const item = (id: string) => ({ version: 1, id, session: 's1', kind: 'question', created: '2026-10-22T10:00:00Z', title: 'Which port?' }) as InboxItem;
const note = (tag: string, data: Record<string, unknown>) => ({ tag, data });

describe('which shown notifications to close when the app opens', () => {
  it('closes only those whose entry is gone, matching on the payload and never the tag', () => {
    // The item's and the crew boat's tags have the same shape; the item is gone and the crew boat still needs you.
    const crew = [{ name: 'abc', status: 'needs_you', reason: 'question' }] as Ship['crew'];
    const now = { ships: [ship({ crew })], items: [] as InboxItem[] };
    const gone = note('s1/abc', { target: 'peek', session: 's1', item: 'abc' });
    const stays = note('s1/abc', { target: 'peek', session: 's1', crew: 'abc' });
    expect(staleNotices([gone, stays], now)).toEqual([gone]);
  });

  it('keeps one whose item is still in the Inbox, and the ship stop that still waits', () => {
    const now = { ships: [ship({})], items: [item('q-1')] };
    const a = note('s1/q-1', { target: 'peek', session: 's1', item: 'q-1' });
    const b = note('s1', { target: 'peek', session: 's1' });
    expect(staleNotices([a, b], now)).toEqual([]);
  });

  it('closes a ship stop once the ship no longer needs you', () => {
    const answered = note('s1', { target: 'peek', session: 's1' });
    expect(staleNotices([answered], { ships: [ship({ status: 'underway' })], items: [] })).toEqual([answered]);
  });

  it('closes a ship stop once it is seen, though it still waits in the Inbox', () => {
    const stop = note('s1', { target: 'peek', session: 's1' });
    expect(staleNotices([stop], { ships: [ship({ seen: true })], items: [] })).toEqual([stop]);
  });

  it('keeps the notification of an item and of a crew boat on a ship whose stop is seen', () => {
    const crew = [{ name: 'abc', status: 'needs_you', reason: 'question' }] as Ship['crew'];
    const now = { ships: [ship({ seen: true, crew })], items: [item('q-1')] };
    const a = note('s1/q-1', { target: 'peek', session: 's1', item: 'q-1' });
    const b = note('s1/abc', { target: 'peek', session: 's1', crew: 'abc' });
    expect(staleNotices([a, b], now)).toEqual([]);
  });

  it('closes an anchored notice once its ship recovers, and keeps a routine’s while the ship it launched is there', () => {
    const anchored = note('s1:anchored', { target: 'ship', session: 's1', tag: 's1:anchored' });
    const routine = note('routine:r1:t1', { target: 'ship', session: 's1', tag: 'routine:r1:t1' });
    expect(staleNotices([anchored, routine], { ships: [ship({ status: 'anchored' })], items: [] })).toEqual([]);
    expect(staleNotices([anchored, routine], { ships: [ship({ status: 'underway' })], items: [] })).toEqual([anchored]);
    expect(staleNotices([anchored, routine], { ships: [], items: [] })).toEqual([anchored, routine]);
  });

  it('closes none while nothing has been shown', () => {
    expect(staleNotices([], { ships: [], items: [] })).toEqual([]);
  });
});

describe('a notification from another station', () => {
  const HERE = 'a'.repeat(32);
  const THERE = 'b'.repeat(32);
  afterEach(() => { thisStation.value = ''; });
  const theirs = note(`${THERE}:s1`, { target: 'peek', station: THERE, session: 's1' });
  const mine = ship({ station: HERE, seen: true });

  it('stays while only this station’s lists have arrived, though the same session here is seen', () => {
    thisStation.value = HERE;
    expect(staleNotices([theirs], { ships: [mine], items: [] })).toEqual([]);
  });

  it('closes once that station’s ships show its stop is over, and stays while it waits', () => {
    thisStation.value = HERE;
    expect(staleNotices([theirs], { ships: [mine, ship({ station: THERE })], items: [] })).toEqual([]);
    expect(staleNotices([theirs], { ships: [mine, ship({ station: THERE, status: 'underway' })], items: [] })).toEqual([theirs]);
  });

  it('keeps an item’s notice while only that station’s ships are listed, and closes it once its items show it gone', () => {
    thisStation.value = HERE;
    const asked = note(`${THERE}:s1/q-1`, { target: 'peek', station: THERE, session: 's1', item: 'q-1' });
    const ships = [mine, ship({ station: THERE })];
    expect(staleNotices([asked], { ships, items: [] })).toEqual([]);
    expect(staleNotices([asked], { ships, items: [{ ...item('q-2'), station: THERE }] })).toEqual([asked]);
  });

  it('tells that station’s anchored ship from the one its routine launched', () => {
    thisStation.value = HERE;
    const anchored = note('a', { target: 'ship', station: THERE, session: 's1', tag: `${THERE}:s1:anchored` });
    const routine = note('r', { target: 'ship', station: THERE, session: 's1', tag: `${THERE}:routine:r1:t1` });
    expect(staleNotices([anchored, routine], { ships: [mine, ship({ station: THERE, status: 'underway' })], items: [] })).toEqual([anchored]);
  });
});
