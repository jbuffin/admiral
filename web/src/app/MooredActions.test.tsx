import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { MooredActions } from './MooredActions';
import { watchShips } from './shipsLink';
import { loadStations, watchStations } from './stations';
import { FakeSocket, STUDIO, stubStations } from './testStations';

afterEach(() => vi.unstubAllGlobals());

const ship = (session: string, prs: Ship['prs'] = [{ url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false }]) => ({ session, name: 'Zulu', prs }) as Ship;

function stub(status = 200, body = '{}') {
  const calls: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => {
    calls.push(`${init.method} ${path}`);
    return new Response(body, { status });
  }));
  return calls;
}

const names = () => screen.getAllByRole('button').map((b) => b.textContent);

test('a Ships row offers Wake, Dismiss and Don\'t follow reviews, and the PR tab only Don\'t follow reviews', () => {
  const row = render(<MooredActions ship={ship('actions-row')} onError={() => undefined} />);
  expect(names()).toEqual(['Wake', 'Dismiss', "Don't follow reviews"]);
  row.unmount();
  render(<MooredActions ship={ship('actions-tab')} onError={() => undefined} tab />);
  expect(names()).toEqual(["Don't follow reviews"]);
});

test('a ship that reviews a PR offers no Don\'t follow reviews', () => {
  const reviewed = ship('actions-reviewing', [{ url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, reviewing: true }]);
  render(<MooredActions ship={reviewed} onError={() => undefined} />);
  expect(names()).toEqual(['Wake', 'Dismiss']);
});

test('Don\'t follow reviews posts the unfollow, and every button stays off after it succeeds', async () => {
  const calls = stub();
  render(<MooredActions ship={ship('actions-unfollow')} onError={() => undefined} tab />);

  fireEvent.click(screen.getByRole('button', { name: "Don't follow reviews" }));
  await waitFor(() => expect(calls).toEqual(['POST /api/v1/ships/actions-unfollow/unfollow']));

  await waitFor(() => expect((screen.getByRole('button', { name: "Don't follow reviews" }) as HTMLButtonElement).disabled).toBe(true));
});

test('Dismiss and Wake post their own routes', async () => {
  const calls = stub();
  const first = render(<MooredActions ship={ship('actions-dismiss')} onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(calls).toEqual(['POST /api/v1/ships/actions-dismiss/dismiss']));
  first.unmount();

  const wakes = stub();
  render(<MooredActions ship={ship('actions-wake')} onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Wake' }));
  await waitFor(() => expect(wakes).toEqual(['POST /api/v1/ships/actions-wake/wake']));
});

test('a refused request reports its message and leaves the buttons on', async () => {
  stub(500, JSON.stringify({ error: 'could not remove the moored record' }));
  const onError = vi.fn();
  render(<MooredActions ship={ship('actions-refused')} onError={onError} />);

  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(onError).toHaveBeenLastCalledWith('could not remove the moored record'));

  await waitFor(() => expect((screen.getByRole('button', { name: 'Dismiss' }) as HTMLButtonElement).disabled).toBe(false));
});

const remoteShip = (session: string) => ({ ...ship(session), station: STUDIO }) as Ship;
const REASON = 'Studio needs an update for this';

async function studioWith(missing: string[], online = true) {
  const server = stubStations({ [STUDIO]: { name: 'Studio', online, missing } });
  await loadStations();
  return server;
}

test("an online station without the fleet relay keeps a ship's actions, off, and a tap says why", async () => {
  const server = await studioWith(['fleet-relay']);
  render(<MooredActions ship={remoteShip('relay-off')} onError={() => undefined} />);
  expect(names()).toEqual(['Wake', 'Dismiss', "Don't follow reviews"]);
  for (const b of screen.getAllByRole('button')) expect(b.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: 'Wake' }));
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(server.sent.filter((s) => s.startsWith('POST'))).toEqual([]);
});

test.each([
  ['lacking only a capability no action needs', ['station-status'], true],
  ['offline, which keeps its own reason', ['fleet-relay'], false],
])('a ship of a station %s keeps its actions on', async (_, missing, online) => {
  await studioWith(missing, online);
  render(<MooredActions ship={remoteShip('relay-on')} onError={() => undefined} />);
  for (const b of screen.getAllByRole('button')) expect(b.getAttribute('aria-disabled')).toBeNull();
});

test.each([
  ['has been updated', { missing: ['fleet-relay'] }, { missing: [] }, 'true', null],
  ['was offline and returns without the relay', { online: false }, { missing: ['fleet-relay'] }, null, 'true'],
])("a ship's actions follow when the server says its station %s", async (_, before, after, was, becomes) => {
  vi.stubGlobal('WebSocket', FakeSocket);
  const server = stubStations({ [STUDIO]: { name: 'Studio', ...before } });
  const reads = () => server.sent.filter((s) => s === 'GET /api/v1/stations').length;
  const stops = [watchShips(), watchStations()];
  const wake = () => screen.getByRole('button', { name: 'Wake' }).getAttribute('aria-disabled');
  try {
    render(<MooredActions ship={remoteShip(`changed-${becomes}`)} onError={() => undefined} />);
    await waitFor(() => expect(wake()).toBe(was));
    const tell = (stations_rev: number) => FakeSocket.ships()[0]!.receive({ type: 'ships', ships: [], stations_rev });
    // The stub answers with the list as it was asked, so this read cannot show what changes next.
    tell(1);
    await waitFor(() => expect(reads()).toBeGreaterThan(1));
    server.paired = { [STUDIO]: { name: 'Studio', ...after } };
    tell(2);
    await waitFor(() => expect(wake()).toBe(becomes));
    if (becomes) {
      fireEvent.click(screen.getByRole('button', { name: 'Wake' }));
      expect(screen.getByRole('tooltip').textContent).toBe(REASON);
    }
  } finally {
    stops.forEach((stop) => stop());
    FakeSocket.all = [];
  }
});

const NO_WINDOWS = "This Commodore doesn't run on Windows yet";

test("Wake on a ship whose Commodore can't run here is disabled with the reason and posts nothing, while Dismiss still works", async () => {
  const calls = stub();
  render(<MooredActions ship={{ ...ship('actions-windows'), commodore_reason: NO_WINDOWS }} onError={() => undefined} />);

  const wake = screen.getByRole('button', { name: 'Wake' });
  expect(wake.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(wake);
  expect(screen.getByRole('tooltip').textContent).toBe(NO_WINDOWS);
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(calls).toEqual(['POST /api/v1/ships/actions-windows/dismiss']));
});
