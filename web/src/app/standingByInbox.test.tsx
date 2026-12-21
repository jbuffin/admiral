/** A standing_by ship's Inbox entry: its queue, its group, its row and its fold. */
import { render, screen } from '@testing-library/preact';
import { peekKey } from './peekLink';
import { usePeekEntry } from './InboxPanel';
import { shipsLoaded } from './shipsLink';
import { describe, expect, it, vi } from 'vitest';
import type { Ship } from './api';
import { createInboxQueue, type Entry } from './inbox';
import { inboxOrder } from './inboxOrder';
import { Row } from './InboxPanel';

const T0 = Date.parse('2026-12-01T10:00:00Z');
const ship = (session: string, status: string, extra: Partial<Ship> = {}): Ship =>
  ({ session, name: session.toUpperCase(), fleet: 'a', fleet_name: 'A', fleet_color: '#a', harness: 'claude', status, reason: 'stop', stop_since: new Date(T0).toISOString(), tail: '', order_id: '', title: '', launched: new Date(T0).toISOString(), crew_live: 0, dir: '', repo: '', exit_code: null, exit_signal: null, crew: [], ...extra }) as unknown as Ship;
const sync = (ships: Ship[], now = T0) => {
  const q = createInboxQueue();
  q.sync({ items: [], ships }, now);
  return q;
};
const types = (q: ReturnType<typeof createInboxQueue>) => q.entries().map((e) => `${e.type}:${e.session}`);

describe('queue', () => {
  it('lists a standing_by ship as its own entry type, not as a stop, since its stop_since', () => {
    const q = sync([ship('s1', 'standing_by'), ship('s2', 'needs_you')]);
    expect(types(q).sort()).toEqual(['standing_by:s1', 'stop:s2']);
    expect(q.entries().find((e) => e.session === 's1')!.since).toBe(T0);
  });

  it('moves a ship from the stop entry to the standing_by entry when its status turns', () => {
    const q = sync([ship('s1', 'needs_you')]);
    q.sync({ items: [], ships: [ship('s1', 'standing_by')] }, T0 + 1000);
    expect(q.entries().filter((e) => e.folded === null).map((e) => e.type)).toEqual(['standing_by']);
  });

  it('folds a standing_by entry as Back underway when the ship sets sail, and drops it silently when it anchors', () => {
    const q = sync([ship('s1', 'standing_by'), ship('s2', 'standing_by')]);
    q.sync({ items: [], ships: [ship('s1', 'underway', { reason: undefined }), ship('s2', 'anchored', { reason: undefined })] }, T0 + 1000);
    expect(q.entries().map((e) => [e.session, e.folded])).toEqual([['s1', 'Back underway']]);
  });
});

describe('groups', () => {
  it('puts a standing_by entry under To review and a stop under Needs an answer', () => {
    const q = sync([ship('s1', 'standing_by'), ship('s2', 'needs_you')]);
    const got = inboxOrder(q.entries(), { answer: 'oldest', review: 'oldest' });
    expect(got.answer.map((e) => e.session)).toEqual(['s2']);
    expect(got.review.map((e) => e.session)).toEqual(['s1']);
  });
});

describe('row', () => {
  const entry = (extra: Partial<Ship> = {}) =>
    ({ key: 'standing_by:s1', type: 'standing_by', session: 's1', folded: null, since: 0, fleet: { key: 'a', name: 'A', color: '#a' }, ship: ship('s1', 'standing_by', { name: 'Dory', tail: 'Opened the PR and the checks are green.', ...extra }) }) as unknown as Entry;
  const row = (e: Entry) => render(<ul><Row e={e} now={0} phone={false} selected={false} fold={vi.fn()} /></ul>);

  it("shows the ship's last message as the preview and links to its peek", () => {
    row(entry());
    expect(screen.getByText(/Opened the PR and the checks are green\./)).toBeTruthy();
    expect(screen.getByRole('link').getAttribute('href')).toBe('/app/inbox/s1');
  });

  it('mutes a seen row and names it seen to a reader, as a stop does', () => {
    row(entry({ seen: true }));
    expect(screen.getByRole('link').classList.contains('inbox-seen')).toBe(true);
    expect(screen.getByText(/seen/i)).toBeTruthy();
  });
});

describe('peek', () => {
  it('opens the Peek of a standing_by row at its own path', () => {
    shipsLoaded.value = true;
    const q = sync([ship('s1', 'standing_by')]);
    let opened: string | undefined;
    const Probe = () => {
      opened = usePeekEntry({ session: 's1' }, q.entries(), q, () => {}, () => {}).open?.type;
      return null;
    };
    render(<Probe />);
    expect(opened).toBe('standing_by');
  });

  it('keys every entry type by what peekKey rebuilds from its target', () => {
    const q = sync([
      ship('s1', 'standing_by'),
      ship('s2', 'needs_you'),
      ship('s3', 'moored', { stack_ready: true, moored_at: '2026-12-01T10:00:00Z', prs: [] }),
      ship('s4', 'needs_you', { reason: 'crew', crew: [{ name: 'boat', status: 'needs_you' }] as Ship['crew'] }),
    ]);
    q.sync({ items: [{ id: 'i1', session: 's5', kind: 'question', created: new Date(T0).toISOString() } as never], ships: q.entries().map((e) => e.ship!).filter((s, i, a) => a.indexOf(s) === i) }, T0);
    const targetOf = (e: Entry) => ({ session: e.session, ...(e.type === 'merge' ? { merge: true as const } : e.type === 'rereview' ? { rereview: true as const } : e.type === 'item' ? { item: e.id } : e.crew ? { crew: e.crew.name } : {}) });
    const all = q.entries();
    expect(new Set(all.map((e) => e.type))).toContain('standing_by');
    for (const e of all) expect(peekKey(targetOf(e)), e.key).toBe(e.key);
  });
});

describe('preview', () => {
  it('shows a tail with a link and inline code as plain text, with nothing to follow or press inside the row', () => {
    const e = {
      key: 'stop:s1', type: 'standing_by', session: 's1', folded: null, since: 0, fleet: { key: 'a', name: 'A', color: '#a' },
      ship: ship('s1', 'standing_by', { name: 'Dory', tail: 'Opened https://github.com/o/r/pull/9 and ran `make check`.\nAll green.' }),
    } as unknown as Entry;
    const { container } = render(<ul><Row e={e} now={0} phone={false} selected={false} fold={vi.fn()} /></ul>);
    const link = screen.getByRole('link');
    expect(link.querySelectorAll('a, [role=button], br')).toHaveLength(0);
    expect(link.textContent).toContain('`make check`');
    expect(container.querySelectorAll('a')).toHaveLength(1);
  });
});
