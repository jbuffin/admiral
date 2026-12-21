/** A standing_by ship's place in the ship list, the order rows and the stack bar. */
import { describe, expect, it } from 'vitest';
import type { Order, Ship } from './api';
import { orderRowAction, shipsOnOrder } from './moored';
import { stackBarAction } from './prTab';
import { GROUP_TITLES, groupShips, isRunning, shipRowAge } from './shipList';
import { worksUrl } from './shipAddress';

const STANDING = 'standing_by' as never;
const url = 'https://github.com/acme/api/issues/5';

const ship = (name: string, status: string, extra: Partial<Ship> = {}): Ship =>
  ({ session: `s-${name}`, name, fleet: 'zulu', harness: 'claude', status: status as never, order_id: '', title: '', tail: '', fleet_color: '', launched: '2026-11-14T08:00:00Z', crew_live: 0, dir: '', repo: '', exit_code: null, exit_signal: null, crew: [], url, ...extra }) as Ship;
const order: Order = { id: 'acme/api#5', title: 'An order', url };

describe('ship list', () => {
  it('titles its own group Standing by', () => {
    expect((GROUP_TITLES as Record<string, string>)['standing_by']).toBe('Standing by');
  });

  it('puts a Standing by group between Needs you and Underway', () => {
    const groups = groupShips([ship('a', 'anchored'), ship('b', 'underway'), ship('c', 'needs_you'), ship('d', 'standing_by'), ship('e', 'moored')], 'zulu');
    expect(groups.map((g) => g.status)).toEqual(['needs_you', 'standing_by', 'underway', 'moored', 'anchored']);
    expect(groups[1].ships.map((s) => s.name)).toEqual(['d']);
  });

  it('counts a standing_by ship as running, so its clock runs from launch', () => {
    const now = Date.parse('2026-11-14T09:30:00Z');
    expect(isRunning({ status: STANDING })).toBe(true);
    expect(shipRowAge(ship('d', 'standing_by'), now)).toBe('1h 30m');
  });
});

describe('order rows', () => {
  it('counts a standing_by ship as on its order', () => {
    expect(shipsOnOrder([ship('d', 'standing_by')], order).map((s) => s.name)).toEqual(['d']);
    expect(worksUrl(ship('d', 'standing_by'), [url])).toBe(true);
  });

  it('ranks it after needs_you and before underway, never as NaN', () => {
    const list = [ship('under', 'underway'), ship('moored', 'moored'), ship('standing', 'standing_by'), ship('needs', 'needs_you')];
    expect(shipsOnOrder(list, order).map((s) => s.name)).toEqual(['needs', 'standing', 'under', 'moored']);
  });

  it('shows the Standing by word on its pill without coloring it as Needs you', () => {
    const row = orderRowAction([ship('d', 'standing_by')], order);
    expect(row).toMatchObject({ kind: 'ship', word: 'Standing by', needsYou: false });
  });
});

describe('stack bar', () => {
  it('says to stack after the ship moors while it stands by', () => {
    const shape = { shape: 'chained', prs: ['https://github.com/acme/api/pull/7', 'https://github.com/acme/api/pull/8'] } as never;
    expect(stackBarAction(shape, STANDING)).toBe('after-moor');
  });
});
