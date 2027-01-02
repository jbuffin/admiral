// Importing into another station's fleet, and from a station too old to import.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { AWAY, boot, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const MISSIONS = `/api/v1/stations/${STUDIO}/fleets/zulu/missions`;
const listing = { harness: 'claude', commodore_reason: null, built_in_reason: null, missions: [], built_in: [], broken: [], warnings: [] };
const sharing = { crew_sharing: { enabled: true, share_repo: 'octocat/admiral-crew', sources: [] }, connected: true, login: 'octocat', login_error: '', published: [], published_error: '' };

// preview answers a Preview on the station with this refusal, and returns the Import panel.
async function preview(refusal: { status: number; error: string }) {
  const server = stubServer();
  server.answers[MISSIONS] = listing;
  server.answers[`${MISSIONS}/sharing`] = sharing;
  server.refuse[`${MISSIONS}/imports/preview`] = refusal;
  const page = await boot(`/app/missions?fleet=${AWAY}`);
  const { MissionsPage } = await import('./MissionsPage');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const remote = { ...fleet('zulu', 'Far harbor'), station: STUDIO, crew_sharing: sharing.crew_sharing } as unknown as Fleet;
  render(<MissionsPage fleet={remote} name={null} title phone={false} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Add mission' }), { detail: 1 });
  fireEvent.click(await screen.findByRole('button', { name: 'Import' }), { detail: 1 });
  const panel = await screen.findByRole('region', { name: 'Import' });
  fireEvent.input(await within(panel).findByLabelText(/ref or url/i), { target: { value: 'hubot/plans/missions/sweep' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Preview' }), { detail: 1 });
  return server;
}

test('a station too old to import says it needs an update and hides Import', async () => {
  const server = await preview({ status: 404, error: 'not found' });

  expect(await screen.findByText('Studio needs an update for this', { exact: false })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull();
  expect(server.count(`POST ${MISSIONS}/imports/preview`)).toBe(1);
});

test("a file another station can't find shows its error and keeps Import", async () => {
  await preview({ status: 404, error: 'missions/sweep.md was not found in hubot/plans.' });

  expect(await screen.findByText(/was not found in hubot\/plans/)).toBeTruthy();
  expect(screen.queryByText(/needs an update/)).toBeNull();
  expect(screen.getByRole('button', { name: 'Preview' })).toBeTruthy();
});
