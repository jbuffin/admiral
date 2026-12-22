// Another station's fleet shows that station's crew and sends every read and edit to it, never to this station's fleet of the same key.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { AWAY, boot, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const CREW = `/api/v1/stations/${STUDIO}/fleets/zulu/crew`;
const LOCAL_CREW = '/api/v1/fleets/zulu/crew';

const member = (name: string, pick: string, over: Record<string, unknown> = {}) => ({ name, role: 'scribe', 'based-on': null, skills: [], model: null, harness: null, 'pick-me-when': pick, instructions: '', layer: 'fleet', customized: false, notes: { fleet: [], repos: {} }, ...over });

const sharingView = (over: Record<string, unknown> = {}) => ({ crew_sharing: { enabled: true, share_repo: 'far/crew', sources: ['hubot/crew'] }, connected: true, login: 'farhand', login_error: '', published: [], published_error: '', ...over });
const sharedFrom = { owner: 'hubot', repo: 'crew', commit: 'a'.repeat(40), tag: 'v1', detached: false };

async function show(name: string | null = null, members: unknown[] = [member('far-ada', 'Pick for the far harbor.')], setup: (server: ReturnType<typeof stubServer>) => void = () => undefined) {
  const server = stubServer();
  server.answers[CREW] = { harness: 'claude', members, unclaimed: [], warnings: [], errors: [] };
  server.answers[`${CREW}/sharing`] = sharingView();
  server.answers[`${CREW}/updates`] = { updates: {} };
  setup(server);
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

test("Import, Share, Unpublish and the update check show for another station's fleet and ask that station", async () => {
  const published = member('far-ada', 'Pick for the far harbor.', { published: true, shared: sharedFrom, update: 'available' });
  const { server } = await show('far-ada', [published], (s) => (s.answers[`${CREW}/updates`] = { updates: { 'far-ada': 'available' } }));
  await screen.findByRole('heading', { name: 'far-ada', level: 2 });
  expect(await screen.findByRole('button', { name: 'Unpublish' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Import' })).toBeTruthy();
  expect(await screen.findByRole('button', { name: 'Update', exact: true } as never)).toBeTruthy();
  expect(server.count(`GET ${CREW}/sharing`)).toBeGreaterThan(0);
  expect(server.count(`GET ${CREW}/updates`)).toBeGreaterThan(0);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

const GITHUB_PAGE = `/app/preferences/${encodeURIComponent(AWAY)}/github`;

test("Sharing needs GitHub on another station's fleet links Connect GitHub to that station's GitHub page", async () => {
  const { router } = await show('far-ada', [member('far-ada', 'Pick for the far harbor.')], (s) => (s.answers[`${CREW}/sharing`] = sharingView({ connected: false, login: '' })));
  expect(await screen.findByText(/Sharing needs GitHub/)).toBeTruthy();
  const link = screen.getByRole('link', { name: 'Connect GitHub' });
  expect(link.getAttribute('href')).toBe(GITHUB_PAGE + `?fleet=${encodeURIComponent(AWAY)}`);
  fireEvent.click(link);
  expect(router.loc.value.path).toBe(GITHUB_PAGE);
  expect(router.loc.value.search).toBe(`?fleet=${encodeURIComponent(AWAY)}`);
});

test("the Import panel on another station's fleet links Connect GitHub to that station's GitHub page", async () => {
  const { server, router } = await show(null, undefined, (s) => (s.answers[`${CREW}/sharing`] = sharingView({ connected: false, login: '' })));
  fireEvent.click(await screen.findByRole('button', { name: 'Import' }));
  const panel = await screen.findByRole('region', { name: 'Import' });
  expect(await within(panel).findByText(/Connect GitHub \(github.com\) for this fleet first/)).toBeTruthy();
  const link = within(panel).getByRole('link', { name: 'Connect GitHub' });
  expect(link.getAttribute('href')).toBe(GITHUB_PAGE + `?fleet=${encodeURIComponent(AWAY)}`);
  fireEvent.click(link);
  expect(router.loc.value.path).toBe(GITHUB_PAGE);
  expect(router.loc.value.search).toBe(`?fleet=${encodeURIComponent(AWAY)}`);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("the member list shows on another station's fleet while that station's sharing never answers", async () => {
  const { server } = await show(null, undefined, (s) => void s.hold(`${CREW}/sharing`));
  expect(await screen.findByRole('link', { name: /far-ada/ })).toBeTruthy();
  expect(server.count(`GET ${CREW}/sharing`)).toBeGreaterThan(0);
});

test("Import on another station's fleet previews, imports and saves sources on that station", async () => {
  const pv = { bytes: '---\nname: scout\n---\n\nWork.\n', card: { name: 'scout', role: 'triager', 'based-on': null, skills: ['nope'], model: null, harness: null, 'pick-me-when': 'Pick scout.' }, owner: 'hubot', repo: 'crew', path: 'crew/scout.md', commit: 'a'.repeat(40), tag: 'v1', blob: 'b'.repeat(40), sha256: 'abc', clash: null, missing_skills: ['nope'], scan: { state: 'clean', findings: [] } };
  const { server } = await show(null, undefined, (s) => {
    s.answers[`${CREW}/imports/preview`] = pv;
    s.answers[`${CREW}/imports`] = { name: 'scout', missing_skills: ['nope'] };
    s.answers[`${CREW}/sources`] = { sources: ['hubot/crew', 'acme/crew'] };
    s.answers[`${CREW}/sources/hubot/crew`] = { members: [{ name: 'mate', path: 'crew/mate.md', blob: 'b2', imported: null, published: false }] };
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Import' }));
  const panel = await screen.findByRole('region', { name: 'Import' });
  await within(panel).findAllByRole('button', { name: 'Browse' }).then(([, hubot]) => fireEvent.click(hubot));
  await waitFor(() => expect(server.count(`GET ${CREW}/sources/hubot/crew`)).toBe(1));
  fireEvent.input(within(panel).getByLabelText('Source repo'), { target: { value: 'acme/crew' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Add source' }));
  await waitFor(() => expect(server.count(`PUT ${CREW}/sources`)).toBe(1));
  fireEvent.input(within(panel).getByLabelText(/ref or url/i), { target: { value: 'hubot/crew/scout' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Preview' }));
  await waitFor(() => expect(server.count(`POST ${CREW}/imports/preview`)).toBe(1));
  await within(panel).findByLabelText('File to import');
  fireEvent.click(within(panel).getAllByRole('button', { name: 'Import' })[0]);
  await waitFor(() => expect(server.count(`POST ${CREW}/imports`)).toBe(1));
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Import on another station's fleet names that station for the skills it lacks, where a local fleet says here", async () => {
  const pv = { bytes: 'x', card: { name: 'scout', role: 'triager', 'based-on': null, skills: ['nope'], model: null, harness: null, 'pick-me-when': 'Pick scout.' }, owner: 'hubot', repo: 'crew', path: 'crew/scout.md', commit: 'a'.repeat(40), tag: null, blob: 'b'.repeat(40), sha256: 'abc', clash: null, missing_skills: ['nope'], scan: { state: 'clean', findings: [] } };
  await show(null, undefined, (s) => {
    s.answers[`${CREW}/imports/preview`] = pv;
    s.answers[`${CREW}/imports`] = { name: 'scout', missing_skills: ['nope'] };
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Import' }));
  const panel = await screen.findByRole('region', { name: 'Import' });
  fireEvent.input(await within(panel).findByLabelText(/ref or url/i), { target: { value: 'hubot/crew/scout' } });
  fireEvent.click(within(panel).getByRole('button', { name: 'Preview' }));
  fireEvent.click(await within(panel).findByRole('button', { name: 'Import' }));
  expect(await screen.findByText('Imported as scout. Not installed on Studio: nope.')).toBeTruthy();
});

test("Share on another station's fleet previews and publishes on that station, with the relay's budget", async () => {
  const clean = { path: 'crew/far-ada.md', bytes: '---\nname: far-ada\n---\n\nDo it.\n', sha256: 'abc', repo: 'far/crew', private: false, replaces_blob: null, published_bytes: null, scan: { state: 'clean', findings: [] } };
  const { server } = await show('far-ada', undefined, (s) => {
    s.answers[`${CREW}/members/far-ada/share/preview`] = clean;
    s.answers[`${CREW}/members/far-ada/share`] = { commit_url: 'https://github.com/far/crew/commit/abc123' };
  });
  const delays: number[] = [];
  const real = globalThis.setTimeout;
  vi.spyOn(globalThis, 'setTimeout').mockImplementation(((fn: TimerHandler, ms?: number, ...rest: unknown[]) => {
    if (typeof ms === 'number') delays.push(ms);
    return real(fn as () => void, ms, ...rest);
  }) as typeof setTimeout);
  fireEvent.click(await screen.findByRole('button', { name: 'Share' }));
  expect(await screen.findByText('crew/far-ada.md in far/crew')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Publish' }));
  await waitFor(() => expect(server.count(`POST ${CREW}/members/far-ada/share`)).toBe(1));
  expect(server.count(`POST ${CREW}/members/far-ada/share/preview`)).toBe(1);
  expect(delays).toContain(210_000);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("Unpublish on another station's fleet reads and deletes the published file on that station", async () => {
  const got = { bytes: '---\nname: far-ada\n---\n\nOld.\n', blob: 'blob1', repo: 'far/crew', path: 'crew/far-ada.md' };
  const { server } = await show('far-ada', [member('far-ada', 'Pick for the far harbor.', { published: true, shared: sharedFrom })], (s) => (s.answers[`${CREW}/published/far-ada`] = got));
  fireEvent.click(await screen.findByRole('button', { name: 'Unpublish' }));
  await screen.findByLabelText('Published file');
  fireEvent.click(await screen.findByRole('button', { name: 'Confirm unpublish' }));
  await waitFor(() => expect(server.count(`DELETE ${CREW}/published/far-ada`)).toBe(1));
  expect(server.count(`GET ${CREW}/published/far-ada`)).toBe(1);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
});

test("the update check on another station's fleet previews and applies the update on that station", async () => {
  const preview = { name: 'far-ada', repo: 'hubot/crew', path: 'crew/far-ada.md', current_bytes: 'Old.\n', current_sha256: 'c'.repeat(64), bytes: 'New.\n', sha256: 'd'.repeat(64), commit: 'b'.repeat(40), tag: 'v2', blob: 'e'.repeat(40), card: { name: 'far-ada', role: 'scribe', 'pick-me-when': 'Pick.' }, missing_skills: [], scan: { state: 'clean', findings: [] }, up_to_date: false };
  const { server } = await show('far-ada', [member('far-ada', 'Pick for the far harbor.', { shared: sharedFrom, update: 'available' })], (s) => {
    s.answers[`${CREW}/updates`] = { updates: { 'far-ada': 'available' } };
    s.answers[`${CREW}/members/far-ada/update/preview`] = preview;
    s.answers[`${CREW}/members/far-ada/update`] = {};
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Update', exact: true } as never));
  fireEvent.click(await screen.findByRole('button', { name: 'Apply' }));
  await waitFor(() => expect(server.count(`POST ${CREW}/members/far-ada/update`)).toBe(1));
  expect(server.count(`POST ${CREW}/members/far-ada/update/preview`)).toBe(1);
  expect(server.sent.filter((r) => r.includes(LOCAL_CREW))).toEqual([]);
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
