// The order of the station picker's cards.
import { expect, test } from 'vitest';
import { orderStations } from './stationOrder';

const station = (name: string, why = '') => ({ id: name.toLowerCase(), name, why });
const self = station('Mac');
const names = (list: { name: string }[]) => list.map((s) => s.name);
const others = [station('Echo'), station('Anvil'), station('Dory'), station('Cove'), station('Barnacle')];

test('up to two recent stations follow the home station, newest first, and the rest go by name', () => {
  expect(names(orderStations(self, others, ['echo', 'dory', 'cove']))).toEqual(['Mac', 'Echo', 'Dory', 'Anvil', 'Barnacle', 'Cove']);
});

test('a recent station that is the home one, not listed, offline or grayed takes no recent place', () => {
  const list = [station('Anvil', 'Offline'), station('Barnacle', 'no fleet to use'), station('Cove'), station('Dory'), station('Echo')];
  const recent = ['mac', 'gone', 'anvil', 'barnacle', 'echo', 'dory'];
  expect(names(orderStations(self, list, recent))).toEqual(['Mac', 'Echo', 'Dory', 'Cove', 'Anvil', 'Barnacle']);
});

test('a given home station comes first and is not listed again as a recent one', () => {
  // Where this station goes when it is not home is not decided, so it is left out of the assertion.
  const got = names(orderStations(self, others, ['dory', 'echo', 'cove'], 'dory')).filter((n) => n !== 'Mac');
  expect(got).toEqual(['Dory', 'Echo', 'Cove', 'Anvil', 'Barnacle']);
});

test.each(['Offline', 'All fleets linked'])('a home station that is grayed as %s still comes first', (why) => {
  expect(names(orderStations(self, [station('Anvil'), station('Echo', why)], [], 'echo'))[0]).toBe('Echo');
});

test('a home station id no station has puts this one first', () => {
  expect(names(orderStations(self, others, [], 'gone'))[0]).toBe('Mac');
});
