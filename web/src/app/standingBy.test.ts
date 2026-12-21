import { describe, expect, it } from 'vitest';
import { shellStatus } from './standingBy';

describe('shellStatus', () => {
  it('reads a standing_by ship as needs_you and keeps the rest of it', () => {
    expect(shellStatus({ session: 's', status: 'standing_by', reason: 'stop' })).toEqual({ session: 's', status: 'needs_you', reason: 'stop' });
  });

  it('leaves every other status as it is', () => {
    const ship = { session: 's', status: 'underway' };
    expect(shellStatus(ship)).toBe(ship);
  });
});
