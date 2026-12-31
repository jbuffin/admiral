import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Ship } from './api';
import type { InboxItem } from './inbox';
import { alertDestination, alertSearch, createAlertHandler } from './alerts';
import { thisStation } from './shipAddress';
import { createToasts } from './toasts';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
});

const ship = (extra: Partial<Ship>) => ({ session: 's1', name: 'Dory', fleet: 'a', status: 'needs_you', reason: 'permission:Bash', crew: [], ...extra }) as unknown as Ship;
const item = (id: string, session = 's1') => ({ version: 1, id, session, kind: 'question', created: '2026-10-22T10:00:00Z', title: 'Which port?' }) as InboxItem;
const none = { ships: [] as Ship[], items: [] as InboxItem[] };

describe('where a tapped toast lands', () => {
  it('opens Peek on the waiting ship', () => {
    expect(alertDestination({ target: 'peek', session: 's1' }, { ...none, ships: [ship({})] })).toBe('/app/inbox/s1');
  });

  it('opens Peek on an Inbox item that is still there', () => {
    expect(alertDestination({ target: 'peek', session: 's1', item: 'q-1' }, { ...none, items: [item('q-1')] })).toBe('/app/inbox/s1/item/q-1');
  });

  it('opens Peek on a crew boat that is still waiting', () => {
    const crew = [{ name: 'scout', status: 'needs_you', reason: 'question' }] as Ship['crew'];
    expect(alertDestination({ target: 'peek', session: 's1', crew: 'scout' }, { ...none, ships: [ship({ crew })] })).toBe('/app/inbox/s1/crew/scout');
  });

  it('opens a ship that is ready to merge on its merge entry', () => {
    const moored = ship({ status: 'moored', stack_ready: true });
    expect(alertDestination({ target: 'peek', session: 's1', merge: true }, { ...none, ships: [moored] })).toBe('/app/inbox/s1/merge');
  });

  it('opens a routine from a push that names no ship', () => {
    expect(alertDestination({ target: 'routine', session: '', routine: 'r1' }, none)).toBe('/app/routines/r1');
  });

  it('opens the Inbox alone when the item, the stop or the ship is gone', () => {
    expect(alertDestination({ target: 'peek', session: 's1', item: 'q-1' }, none)).toBe('/app/inbox');
    expect(alertDestination({ target: 'peek', session: 's1', item: 'q-1' }, { ...none, items: [item('q-2')] })).toBe('/app/inbox');
    expect(alertDestination({ target: 'peek', session: 's1' }, { ...none, ships: [ship({ status: 'underway' })] })).toBe('/app/inbox');
    expect(alertDestination({ target: 'peek', session: 's1' }, none)).toBe('/app/inbox');
    expect(alertDestination({ target: 'peek', session: 's1', merge: true }, { ...none, ships: [ship({ status: 'moored', stack_ready: false })] })).toBe('/app/inbox');
  });

  it('opens the ship a routine launched, whatever it is doing, on this station or another', () => {
    expect(alertDestination({ target: 'ship', session: 's1' }, { ...none, ships: [ship({ status: 'underway' })] })).toBe('/app/ships/s1');
    const station = 'b'.repeat(32);
    expect(alertDestination({ target: 'ship', station, session: 's1' }, { ...none, ships: [ship({ station, status: 'underway' })] })).toBe(`/app/stations/${station}/ships/s1`);
  });

  it('opens an anchored ship’s own view, which the Inbox never lists', () => {
    expect(alertDestination({ target: 'ship', session: 's1' }, { ...none, ships: [ship({ status: 'anchored' })] })).toBe('/app/ships/s1');
    expect(alertDestination({ target: 'ship', session: 's1' }, none)).toBe('/app/inbox');
  });
});

describe('a prompt only the terminal answers', () => {
  const terminal = { permission: true };

  it('opens the ship’s Terminal tab', () => {
    const tap = { target: 'terminal', session: 's1', fleet: 'a' };
    expect(alertDestination(tap, { ...none, ships: [ship({ terminal })] })).toBe('/app/ships/s1');
    expect(alertSearch(tap)).toBe('?fleet=a&tab=terminal');
  });

  it('opens the waiting boat’s Terminal tab', () => {
    const tap = { target: 'terminal', session: 's1', crew: 'scout' };
    const crew = [{ name: 'scout', status: 'needs_you', terminal }] as unknown as Ship['crew'];
    expect(alertDestination(tap, { ...none, ships: [ship({ status: 'underway', crew })] })).toBe('/app/ships/s1');
    expect(alertSearch(tap)).toBe('?tab=terminal&crew=scout');
  });

  it('opens the Inbox alone once the prompt is gone', () => {
    expect(alertDestination({ target: 'terminal', session: 's1' }, { ...none, ships: [ship({})] })).toBe('/app/inbox');
    expect(alertDestination({ target: 'terminal', session: 's1', crew: 'scout' }, { ...none, ships: [ship({ terminal })] })).toBe('/app/inbox');
  });
});

describe('the fleet a tap carries', () => {
  it('is the alert’s own fleet, not the one on show', () => {
    expect(alertSearch({ fleet: 'zulu' })).toBe('?fleet=zulu');
    expect(alertSearch({})).toBe('');
  });
});

describe('the alert message', () => {
  function wired(muted = false) {
    const chimes: number[] = [];
    const toasts = createToasts({ now: () => 1 });
    const handler = createAlertHandler({ toasts, chime: () => chimes.push(1), muted: () => muted });
    return { chimes, toasts, handler };
  }
  const msg = { type: 'alert', name: 'Dory', line: 'needs your approval', tag: 's1', target: 'peek', session: 's1' };

  it('chimes once and shows a toast', () => {
    const { chimes, toasts, handler } = wired();
    handler({ ...msg });
    expect(chimes).toHaveLength(1);
    expect(toasts.list()).toHaveLength(1);
  });

  it('shows the toast and stays quiet when muted', () => {
    const { chimes, toasts, handler } = wired(true);
    handler({ ...msg });
    expect(chimes).toHaveLength(0);
    expect(toasts.list()).toHaveLength(1);
  });

  it('does nothing for the other messages on the socket', () => {
    const { chimes, toasts, handler } = wired();
    handler({ type: 'inbox', items: [{}] });
    handler({ type: 'ships', ships: [] });
    expect(chimes).toHaveLength(0);
    expect(toasts.list()).toHaveLength(0);
  });
});

describe('where a tapped reply toast lands', () => {
  it('opens the fleet chat at the message', () => {
    expect(alertDestination({ target: 'chat', fleet: 'work', message: 'm-7' }, none)).toBe('/app/chat/work/message/m-7');
  });

  it('keeps a fleet key and message id that need encoding intact', () => {
    expect(alertDestination({ target: 'chat', fleet: 'a/b', message: 'x y#1' }, none)).toBe('/app/chat/a%2Fb/message/x%20y%231');
  });

  it('opens the Inbox for a chat target that names no fleet or message', () => {
    expect(alertDestination({ target: 'chat', fleet: 'work', message: 'm-7' }, none)).not.toBe('/app/inbox');
    expect(alertDestination({ target: 'chat' }, none)).toBe('/app/inbox');
  });
});

describe('a tap on another station’s push', () => {
  const HERE = 'a'.repeat(32);
  const THERE = 'b'.repeat(32);
  beforeEach(() => { thisStation.value = HERE; });
  afterEach(() => { thisStation.value = ''; });

  // The same session name here and there, with only the other station's waiting.
  const both = [ship({ station: HERE, status: 'underway' }), ship({ station: THERE })];

  it('opens Peek on that station’s waiting ship, not this station’s of the same name', () => {
    expect(alertDestination({ target: 'peek', station: THERE, session: 's1' }, { ...none, ships: both })).toBe(`/app/stations/${THERE}/inbox/s1`);
  });

  it('opens that station’s anchored ship and terminal prompt', () => {
    const anchored = [ship({ station: HERE, status: 'underway' }), ship({ station: THERE, status: 'anchored', terminal: { permission: true } })];
    expect(alertDestination({ target: 'ship', station: THERE, session: 's1' }, { ...none, ships: anchored })).toBe(`/app/stations/${THERE}/ships/s1`);
    expect(alertDestination({ target: 'terminal', station: THERE, session: 's1' }, { ...none, ships: anchored })).toBe(`/app/stations/${THERE}/ships/s1`);
  });

  it('opens that station’s Inbox item, never this station’s of the same name', () => {
    const tap = { target: 'peek', station: THERE, session: 's1', item: 'q-1' };
    const theirs = { ...item('q-1'), station: THERE } as InboxItem;
    expect(alertDestination(tap, { ...none, items: [item('q-1'), theirs] })).toBe(`/app/stations/${THERE}/inbox/s1/item/q-1`);
    expect(alertDestination(tap, { ...none, items: [item('q-1')] })).toBe('/app/inbox');
  });

  it('opens that station’s chat and fleet', () => {
    const chat = { target: 'chat', station: THERE, fleet: 'work', message: 'm-7', session: '' };
    expect(alertDestination(chat, none)).toBe(`/app/chat/${THERE}%3Awork/message/m-7`);
    for (const target of ['chat', 'peek', 'routine']) {
      expect(new URLSearchParams(alertSearch({ target, station: THERE, fleet: 'work' })).get('fleet')).toBe(`${THERE}:work`);
    }
  });

  it('opens the Inbox alone for a station that is no station ID', () => {
    expect(alertDestination({ target: 'peek', station: '..', session: 's1' }, { ...none, ships: [ship({})] })).toBe('/app/inbox');
  });
});
