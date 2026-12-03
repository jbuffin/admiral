// An underway campaign child names its ship's station.
import { cleanup, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { CampaignPage } from './CampaignPage';
import { campaignList } from './campaignsLink';
import { fleets } from './fleets';
import { loadStation, thisStation } from './shipAddress';
import { ships } from './shipsLink';
import { loadStations } from './stations';
import { SELF, ship, stubStations } from './testStations';

afterEach(() => {
  cleanup();
  thisStation.value = '';
  ships.value = [];
  fleets.value = [];
  campaignList.value = [];
  vi.unstubAllGlobals();
});

test('an underway child shows its ship’s station', async () => {
  const url = 'https://github.com/acme/widgets/issues/21';
  const node = (extra: object) => ({ repo: 'acme/widgets', mode: 'with-you', skill: { kind: 'none', name: '', args: '' }, default_mode: 'with-you', default_skill: { kind: 'none', name: '', args: '' }, overridden: false, labels: [], ...extra });
  const root = node({ number: 20, title: 'Widgets overhaul', url: 'https://github.com/acme/widgets/issues/20', parent: true, status: 'ready', children: [node({ number: 21, title: 'Map the parser', url, status: 'underway' })] });
  const campaign = { id: 'camp-1', url: 'https://github.com/acme/widgets/issues/20', fleet: 'zulu', work_repo: '', ended: false, last_read: '', read_error: '', progress: { closed: 0, total: 1 }, counts: {}, title: 'Widgets overhaul', number: 20, repo: 'https://github.com/acme/widgets', followed_at: '', ready_with_you: 0, ready_without_you: 0, reading: false, root };
  stubStations(undefined, { '/api/v1/campaigns/camp-1': campaign, '/api/v1/campaigns': { campaigns: [campaign] } });
  await loadStation();
  await loadStations();
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }] } as never];
  ships.value = [ship(SELF, 's-1', 'Nearby', { source: 'campaign', url })];
  render(<CampaignPage id="camp-1" title />);
  const child = await screen.findByRole('button', { name: /Map the parser/ });
  expect(child.textContent).toContain('Underway · Nearby');
  await waitFor(() => expect(child.textContent).toContain('MacBook Pro'));
});
