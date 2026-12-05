/** Fleet addresses still parse when shipAddress.ts is the first module loaded. */
import { thisStation } from './shipAddress';
import { fleetAddressOf } from './fleetAddress';
import { expect, it } from 'vitest';

it('parses a ref after shipAddress.ts loaded first', () => {
  expect(thisStation.value).toBe('');
  expect(fleetAddressOf('fedcba9876543210fedcba9876543210:work')).toEqual({ station: 'fedcba9876543210fedcba9876543210', key: 'work' });
});
