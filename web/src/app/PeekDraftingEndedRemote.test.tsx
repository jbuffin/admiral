// Follow an issue on another station's ended drafting ship searches and follows at that station.
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { boot, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

test("Follow an issue… on another station's item searches and follows that station's fleet", async () => {
  const server = stubServer();
  const there = `/api/v1/stations/${STUDIO}`;
  const url = 'https://github.com/acme/widgets/issues/20';
  server.answers[`${there}/fleets/alpha/campaigns/search`] = { results: [{ title: 'Far parser', reference: url, url, state: 'open', parent: true, progress: { closed: 0, total: 1 }, status: '' }] };
  server.answers['/api/v1/fleets/alpha/campaigns/search'] = server.answers[`${there}/fleets/alpha/campaigns/search`];
  const page = await boot('/app/inbox?fleet=zulu');
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  const { Peek } = await import('./Peek');
  const entry = {
    station: STUDIO,
    key: `item:${STUDIO}/_admiral/d1`,
    type: 'item',
    session: '_admiral',
    id: 'd1',
    folded: null,
    since: 0,
    fleet: { key: 'alpha', name: 'Homeport', color: '#2a9d8f' },
    item: { id: 'd1', kind: 'drafting_ended', name: 'Admiral', title: 'Saltpaw ended without filing a campaign', fleet: 'alpha', fleet_name: 'Homeport', drafting_ended: { ship: 'saltpaw', name: 'Saltpaw', fleet: 'alpha', harness: 'claude' } },
  } as unknown as Entry;
  render(<Peek entry={entry} fold={() => {}} />);

  fireEvent.click(screen.getByRole('button', { name: 'Follow an issue…' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Add campaign' }));
  fireEvent.click(await dialog.findByRole('button', { name: /Far parser/ }));

  await vi.waitFor(() => expect(server.sent.filter((r) => r.startsWith('POST ') && r.endsWith('/campaigns'))).toEqual([`POST ${there}/campaigns`]));
  expect(server.sent).toContain(`GET ${there}/fleets/alpha/campaigns/search`);
  expect(server.sent).not.toContain('GET /api/v1/fleets/alpha/campaigns/search');
});
