/** A standing_by ship is still at sea. */
import { expect, it } from 'vitest';
import { atSea } from './crew';

it('counts a standing_by ship as at sea', () => {
  expect(atSea({ status: 'standing_by' })).toBe(true);
  expect(atSea({ status: 'anchored' })).toBe(false);
});
