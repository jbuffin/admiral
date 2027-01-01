// An Inbox row names the station its item or ship is on, never that of another ship sharing its session.
import { render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { InboxPanel } from './InboxPanel';
import { fleets } from './fleets';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, ships, shipsLoaded, watchShips } from './shipsLink';
import { loadStations, watchStations } from './stations';
import { surfaceById } from './surfaces';
import { FakeSocket, SELF, ship, STUDIO, stubStations, UNKNOWN } from './testStations';

afterEach(() => {
  fleets.value = [];
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  inboxItems.value = [];
  inboxLoaded.value = false;
  vi.unstubAllGlobals();
});

test('an Inbox row that names a ship shows this station beside it', async () => {
  stubStations();
  await loadStation();
  await loadStations();
  ships.value = [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby')];
  shipsLoaded.value = true;
  inboxItems.value = [{ version: 1, id: 'q-1', session: 's-1', kind: 'question', created: '2026-11-01T10:00:00Z', title: 'Which port?', name: 'Nearby' } as never];
  inboxLoaded.value = true;
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  const row = screen.getByRole('link', { name: /Which port/ });
  expect(row.textContent).toContain('Nearby');
  expect(row.textContent).toContain('MacBook Pro');
  expect(row.textContent).not.toContain('Studio');
});

const item = (station: string, id: string) => ({ version: 1, station, id, session: 's-1', kind: 'question' as const, created: '2026-11-01T10:00:00Z', title: 'Which host?', name: 'Faraway' });

test('another station’s item names its station, though a local ship shares its session', async () => {
  stubStations();
  await loadStation();
  await loadStations();
  ships.value = [ship(SELF, 's-1', 'Nearby')];
  shipsLoaded.value = true;
  inboxItems.value = [item(STUDIO, 'q-far')];
  inboxLoaded.value = true;
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  const row = screen.getByRole('link', { name: /Which host/ });
  expect(row.textContent).toContain('Studio');
  expect(row.textContent).not.toContain('MacBook Pro');
});

test('another station’s item takes its fleet’s color and name, though this station has a fleet with that key', async () => {
  stubStations({ [STUDIO]: { name: 'Studio', fleets: [{ key: 'zulu', name: 'Studio Zulu', color: '#222222', ink: '#ffffff' }] } });
  await loadStation();
  await loadStations();
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#111111', ink: '#ffffff', docks: [] } as never];
  inboxItems.value = [{ ...item(STUDIO, 'q-far'), fleet: 'zulu', fleet_color: '#333333' } as never];
  inboxLoaded.value = true;
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  const row = screen.getByRole('link', { name: /Which host/ });
  expect(row.textContent).toContain('Studio Zulu');
  expect(row.textContent).not.toContain('Westwind');
  expect(row.querySelector<HTMLElement>('.dot')!.style.background).toBe('#222222');
});

test('an Inbox item of a station the list does not name reloads the list', async () => {
  const server = stubStations();
  await loadStation();
  const stop = watchStations();
  const reads = () => server.sent.filter((s) => s === 'GET /api/v1/stations').length;
  try {
    await vi.waitFor(() => expect(reads()).toBe(1));
    inboxItems.value = [item(UNKNOWN, 'q-new')];
    await vi.waitFor(() => expect(reads()).toBe(2));
  } finally {
    stop();
  }
});

test('a station pill takes the new name when the server says the stations changed', async () => {
  const server = stubStations();
  vi.stubGlobal('WebSocket', FakeSocket);
  await loadStation();
  const stops = [watchShips(), watchStations()];
  try {
    const socket = FakeSocket.ships()[0]!;
    const tell = (stations_rev: number) => socket.receive({ type: 'ships', ships: [ship(STUDIO, 's-1', 'Faraway')], stations_rev });
    inboxItems.value = [item(STUDIO, 'q-far')];
    inboxLoaded.value = true;
    render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
    const pill = (name: string) => vi.waitFor(() => expect(screen.getByRole('link', { name: /Which host/ }).textContent).toContain(name));
    await pill('Studio');
    server.paired = { [STUDIO]: 'Shed' };
    tell(1);
    await pill('Shed');
    server.paired = { [STUDIO]: 'Atelier' };
    tell(2);
    await pill('Atelier');
  } finally {
    stops.forEach((stop) => stop());
    FakeSocket.all = [];
  }
});
