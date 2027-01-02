// Another station's fleet reads and writes missions there, and an older station is told to update instead.
import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { AWAY, boot, fleet, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const MISSIONS = `/api/v1/stations/${STUDIO}/fleets/zulu/missions`;

const listing = {
  harness: 'claude',
  commodore_reason: null,
  built_in_reason: null,
  missions: [{ name: 'far-sweep', 'pick-me-when': 'Pick for the far harbor.', 'source-of-truth': 'The issue.', 'task-force': ['implementer'], builder: 'implementer', checker: 'engineer', 'stop-rule': 'Done.', delivery: 'A pull request.', procedure: 'Do it.', revision: 'rev-far' }],
  built_in: [],
  broken: [],
  warnings: [],
};

async function show(name: string | null, setup: (server: ReturnType<typeof stubServer>) => void) {
  const server = stubServer();
  setup(server);
  const page = await boot(`/app/missions${name ? `/${name}` : ''}?fleet=${AWAY}`);
  const { MissionsPage } = await import('./MissionsPage');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const remote = { ...fleet('zulu', 'Far harbor'), station: STUDIO } as unknown as Fleet;
  render(<MissionsPage fleet={remote} name={name} title phone={false} />);
  return { server, ...page };
}

test("another station's missions are read from and deleted on that station", async () => {
  const { server } = await show('far-sweep', (s) => (s.answers[MISSIONS] = listing));
  fireEvent.click(await screen.findByRole('button', { name: 'Delete' }), { detail: 1 });
  fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }), { detail: 1 });
  await waitFor(() => expect(server.count(`DELETE ${MISSIONS}/far-sweep`)).toBe(1));
  expect(server.sent.filter((r) => r.includes('/api/v1/fleets/zulu/missions'))).toEqual([]);
});

const NEEDS_UPDATE = 'Studio needs an update for this';

test('a station without the missions capability says it needs an update and is not asked', async () => {
  const { server } = await show(null, (s) => (s.stations = [studio({ missing: ['missions'] })]));
  expect(await screen.findByText(NEEDS_UPDATE, { exact: false })).toBeTruthy();
  expect(server.sent.filter((r) => r.includes('/missions'))).toEqual([]);
});

test('a station that answers the mission list with 404 says it needs an update', async () => {
  const { server } = await show(null, () => undefined);
  expect(await screen.findByText(NEEDS_UPDATE, { exact: false })).toBeTruthy();
  expect(server.count(`GET ${MISSIONS}`)).toBeGreaterThan(0);
});

test('a station too old to draft says it needs an update, and a mission can still be written', async () => {
  const { server } = await show(null, (s) => {
    s.answers[MISSIONS] = listing;
    s.refuse[`${MISSIONS}/draft`] = { status: 404, error: 'not found' };
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Add mission' }), { detail: 1 });
  fireEvent.input(await screen.findByLabelText(/describe the mission/i), { target: { value: 'Sweep the far harbor.' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }), { detail: 1 });
  await waitFor(() => expect(server.count(`POST ${MISSIONS}/draft`)).toBe(1));
  expect(await screen.findByText(NEEDS_UPDATE, { exact: false })).toBeTruthy();
  expect((screen.getByLabelText(/describe the mission/i) as HTMLTextAreaElement).value).toBe('Sweep the far harbor.');
  expect(screen.getByRole('button', { name: 'Write it yourself' })).toBeTruthy();
});


test('a typed description is still there after the station drops out and returns', async () => {
  await show(null, (s) => (s.answers[MISSIONS] = listing));
  const { offline } = await import('./shipsLink');
  fireEvent.click(await screen.findByRole('button', { name: 'Add mission' }), { detail: 1 });
  fireEvent.input(screen.getByRole('textbox', { name: 'Describe the mission' }), { target: { value: 'Sweep the far harbor.' } });
  offline.value = { [STUDIO]: { name: 'Studio', state: 'unreachable' } as never };
  await waitFor(() => expect(screen.queryByRole('textbox')).toBeNull());
  offline.value = {};
  expect(await screen.findByRole('textbox', { name: 'Describe the mission' })).toHaveProperty('value', 'Sweep the far harbor.');
});

for (const error of ['fleet zulu not found', 'no such station']) {
  test(`a draft refused with "${error}" shows that, and asks for no update`, async () => {
    await show(null, (s) => {
      s.answers[MISSIONS] = listing;
      s.refuse[`${MISSIONS}/draft`] = { status: 404, error };
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Add mission' }), { detail: 1 });
    fireEvent.input(screen.getByRole('textbox', { name: 'Describe the mission' }), { target: { value: 'Sweep the far harbor.' } });
    fireEvent.click(screen.getByRole('button', { name: 'Draft' }), { detail: 1 });
    expect((await screen.findByRole('alert')).textContent).toBe(error);
  });
}
