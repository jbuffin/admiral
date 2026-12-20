// Another station's fleet shows that station's crew and sends every read and edit to it, never to this station's fleet of the same key.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { AWAY, boot, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const CREW = `/api/v1/stations/${STUDIO}/fleets/zulu/crew`;
const LOCAL_CREW = '/api/v1/fleets/zulu/crew';

const member = (name: string, pick: string, over: Record<string, unknown> = {}) => ({ name, role: 'scribe', 'based-on': null, skills: [], model: null, harness: null, 'pick-me-when': pick, instructions: '', layer: 'fleet', customized: false, notes: { fleet: [], repos: {} }, ...over });

async function show(name: string | null = null, members: unknown[] = [member('far-ada', 'Pick for the far harbor.')]) {
  const server = stubServer();
  server.answers[CREW] = { harness: 'claude', members, unclaimed: [], warnings: [], errors: [] };
  const page = await boot(`/app/crew?fleet=${AWAY}`);
  const { CrewPage } = await import('./CrewPage');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const remote = { ...fleet('zulu', 'Far harbor', { crew_sharing: { enabled: true, share_repo: 'far/crew', sources: [] } }), station: STUDIO } as unknown as Fleet;
  render(<CrewPage fleet={remote} name={name} title phone={false} />);
  return { server, ...page };
}

const crewRequests = (server: ReturnType<typeof stubServer>) => server.sent.filter((r) => r.includes('/crew'));

test("another station's crew lists that station's members, read from that station and not this one's fleet of the same key", async () => {
  const { server } = await show();
  expect(await screen.findByRole('link', { name: /far-ada/ })).toBeTruthy();
  expect(screen.queryByText('Only on Studio itself')).toBeNull();
  expect(server.count(`GET ${CREW}`)).toBeGreaterThan(0);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Import, Share and the update check stay off for another station's fleet", async () => {
  const shared = { owner: 'far', repo: 'crew', commit: 'abc1234', tag: null, detached: false };
  const { server } = await show('far-ada', [member('far-ada', 'Pick for the far harbor.', { published: true, shared })]);
  await screen.findByRole('heading', { name: 'far-ada', level: 2 });
  expect(screen.queryByRole('button', { name: 'Unpublish' })).toBeNull();
  expect(screen.queryByText(/Sharing needs GitHub/)).toBeNull();
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  expect(crewRequests(server).filter((r) => /\/(sharing|updates|imports|sources|published)/.test(r))).toEqual([]);
});

test("Delete on another station's member goes to that station", async () => {
  const { server } = await show('far-ada');
  fireEvent.click(await screen.findByRole('button', { name: 'Delete', exact: true } as never));
  fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }));
  await waitFor(() => expect(server.count(`DELETE ${CREW}/members/far-ada`)).toBe(1));
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Customize for this fleet on another station's built-in member goes to that station", async () => {
  const { server } = await show('scout', [member('scout', 'Pick for the log.', { layer: 'built-in' })]);
  fireEvent.click(await screen.findByRole('button', { name: 'Customize for this fleet' }));
  await waitFor(() => expect(server.count(`POST ${CREW}/members/scout/customize`)).toBe(1));
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Draft and Save of a new member on another station go to that station", async () => {
  const draft = { name: 'purser', role: 'scribe', skills: [], 'pick-me-when': 'Pick for the accounts.', instructions: 'Keep the books.' };
  const { server, router } = await show();
  server.answers[`${CREW}/draft`] = { draft, problems: [] };
  server.answers[`${CREW}/members`] = { name: 'purser' };
  await screen.findByRole('link', { name: /far-ada/ });
  router.go('/app/crew', `?fleet=${AWAY}&add=1`);
  const panel = await screen.findByRole('region', { name: 'Add crew' });
  fireEvent.input(within(panel).getByRole('textbox', { name: 'Describe the member' }), { target: { value: 'A purser who keeps the accounts.' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Draft' }));
  const form = await screen.findByRole('form', { name: 'New crew member' });
  fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(server.count(`POST ${CREW}/members`)).toBe(1));
  expect(server.count(`POST ${CREW}/draft`)).toBe(1);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Consolidate crew notes on another station's fleet posts to that station and opens the item in that station's Peek", async () => {
  const { server, router } = await show();
  server.answers[`${CREW}/notes/consolidate`] = { id: 'consolidation-abc', changes: 2 };
  fireEvent.click(await screen.findByRole('button', { name: 'Consolidate crew notes' }));
  await waitFor(() => expect(router.loc.value.path).toBe(`/app/stations/${STUDIO}/inbox/_admiral/item/consolidation-abc`));
  expect(server.count(`POST ${CREW}/notes/consolidate`)).toBe(1);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});
