/** What a standing_by ship's message box, alert links, stale notices and seen mark do. */
import { describe, expect, it, vi } from 'vitest';
import type { Ship } from './api';
import { alertDestination } from './alerts';
import { boxState } from './messageBox';
import { unseenStop } from './seen';
import { staleNotices } from './staleNotices';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
});

const standing = (extra: Partial<Ship> = {}) => ({ session: 's1', name: 'Dory', fleet: 'a', status: 'standing_by', reason: 'stop', stop_since: '2026-12-01T10:00:00Z', crew: [], ...extra }) as unknown as Ship;

describe('message box', () => {
  it('takes a next prompt, as for a needs_you stop', () => {
    expect(boxState({ status: 'standing_by' as never, reason: 'stop', exit_code: null, exit_signal: null })).toEqual({ enabled: true });
  });
});

describe('alerts', () => {
  it('sends a ship alert for a standing_by ship to its peek', () => {
    expect(alertDestination({ target: 'peek', session: 's1' } as never, { ships: [standing()], items: [] })).toBe('/app/inbox/s1');
  });
});

describe('stale notices', () => {
  const stop = { tag: 's1', data: { target: 'peek', session: 's1' } };

  it('closes the notice of a standing_by stop that is seen, and keeps an unseen one', () => {
    expect(staleNotices([stop], { ships: [standing({ seen: true })], items: [] })).toEqual([stop]);
    expect(staleNotices([stop], { ships: [standing()], items: [] })).toEqual([]);
  });
});

describe('seen', () => {
  it('marks the stop of an unseen standing_by ship, and none once it is seen', () => {
    expect(unseenStop(standing())).toBe('2026-12-01T10:00:00Z');
    expect(unseenStop(standing({ seen: true }))).toBeUndefined();
  });
});
