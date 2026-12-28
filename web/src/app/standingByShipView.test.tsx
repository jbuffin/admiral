/** A standing_by ship's lines: the offline ship page's "Standing by since" and the harness card's running count. */
import { cleanup, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { capabilities, capabilitiesLoaded } from './capabilities';
import type { Fleet, FleetCapabilities } from './api';
import { HarnessCapabilities } from './HarnessCapabilities';
import { loc } from './router';
import { Shell } from './Shell';
import { thisStation } from './shipAddress';
import { offline, ships, shipsLoaded } from './shipsLink';
import { SELF, STUDIO, ship } from './testStations';

afterEach(() => {
  cleanup();
  ships.value = [];
  shipsLoaded.value = false;
  offline.value = {};
  thisStation.value = '';
  capabilities.value = {};
  capabilitiesLoaded.value = {};
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

test('an offline station’s standing_by ship says when it last stopped', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  thisStation.value = SELF;
  offline.value = { [STUDIO]: {} };
  ships.value = [ship(STUDIO, 's1', 'Dory', { status: 'standing_by', reason: 'stop', stop_since: '2026-12-01T10:05:00Z' })];
  shipsLoaded.value = true;
  loc.value = { path: `/app/stations/${STUDIO}/ships/s1`, search: '' };
  render(<Shell />);
  expect(screen.getByText(/^Last stop: /)).toBeTruthy();
});

test('the harness card counts a standing_by ship as running under the accepted risks', async () => {
  const harness = { harness: 'claude', version: '', detected_at: null, features: [] };
  const fleets = [{ key: 'zulu', name: 'Westwind', harnesses: [harness], judge: { harness: null, reason: '' } }] as unknown as FleetCapabilities[];
  capabilities.value = { '': fleets };
  capabilitiesLoaded.value = { '': true };
  ships.value = [ship(SELF, 's1', 'Dory', { status: 'standing_by' })];
  thisStation.value = SELF;
  const entry = { fleet: 'zulu', harness: 'claude', platform: 'darwin', risks: [{ id: 'r1', title: 'R', wording: 'w' }], record: { ids: ['r1'], version: '1', date: '2026-12-01' }, counts: true, new: [] };
  vi.stubGlobal('fetch', async (url: string) =>
    new Response(JSON.stringify(url.includes('/risk-acceptance') ? { platform: 'darwin', entries: [entry] } : { fleets }), { status: 200 }),
  );
  render(<HarnessCapabilities fleet={{ key: 'zulu', name: 'Westwind' } as Fleet} />);
  expect(await screen.findByText(/1 ship running/)).toBeTruthy();
});

test('an offline station’s ship waiting in its terminal is not said to have asked a question', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  thisStation.value = SELF;
  offline.value = { [STUDIO]: {} };
  ships.value = [ship(STUDIO, 's1', 'Dory', { status: 'needs_you', reason: 'question', terminal: { permission: false } })];
  shipsLoaded.value = true;
  loc.value = { path: `/app/stations/${STUDIO}/ships/s1`, search: '' };
  render(<Shell />);
  expect(screen.getByText('Last Needs you: Waiting in its terminal')).toBeTruthy();
});
