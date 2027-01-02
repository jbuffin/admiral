// The fleet switcher with other stations' fleets: order, color, station chip, and what is disabled.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ATTIC, AWAY, boot, STUDIO, GONE, listed, socket, stopAll, studio, stubServer, urlRef } from './testRemoteFleets';

afterEach(stopAll);

const trigger = () => document.querySelector('.switcher > button[aria-haspopup]') as HTMLElement;
const rows = () => screen.getAllByRole('menuitemradio');
const names = () => rows().map((r) => ['Homeport', 'Westwind', 'Far harbor', 'Far reef', 'Loft', 'Cellar'].find((n) => r.textContent?.includes(n)));
const row = (name: string) => rows().find((r) => r.textContent?.includes(name)) as HTMLElement;
const dot = (name: string) => (row(name).querySelector('.dot') as HTMLElement).style.background;
const isDisabled = (el: HTMLElement) => el.hasAttribute('disabled') || el.getAttribute('aria-disabled') === 'true';
const attic = () =>
  listed(ATTIC, 'Attic', [
    { key: 'loft', name: 'Loft' },
    { key: 'cellar', name: 'Cellar' },
  ]);

async function open(url = '/app/ships?fleet=alpha', setup: (server: ReturnType<typeof stubServer>) => void = () => {}) {
  const server = stubServer();
  setup(server);
  const page = await boot(url);
  const { FleetSwitcher } = await import('./FleetSwitcher');
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  await vi.waitFor(() => expect(server.count('GET /api/v1/stations')).toBeGreaterThan(0));
  render(<FleetSwitcher sheet={false} />);
  fireEvent.click(trigger());
  return { server, ...page };
}
const listedRows = (n: number) => vi.waitFor(() => expect(rows()).toHaveLength(n));

test("lists this station's fleets first, then each other station's together", async () => {
  await open(undefined, (server) => {
    server.stations = [studio(), attic()];
  });
  await listedRows(6);
  const all = names();
  expect(all.slice(0, 2)).toEqual(['Homeport', 'Westwind']);
  expect([all.slice(2, 4).join(), all.slice(4).join()].sort()).toEqual(['Far harbor,Far reef', 'Loft,Cellar']);
});

test("keeps each fleet's own color, and gives one listed without a color its place in its station's group", async () => {
  await open(undefined, (server) => {
    server.stations = [studio(), attic()];
  });
  await listedRows(6);
  expect(dot('Far harbor')).toBe('#aa3366');
  expect(dot('Far reef')).toBe('#2a9d8f');
  expect(dot('Loft')).toBe('var(--fleet-0)');
  expect(dot('Cellar')).toBe('var(--fleet-1)');
});

test("marks another station's fleets with its station, and this station's with none", async () => {
  await open();
  await listedRows(4);
  expect(within(row('Far harbor')).getByTitle('On Studio').textContent).toContain('Studio');
  expect(within(row('Far reef')).getByTitle('On Studio')).toBeTruthy();
  expect(row('Homeport').querySelector('[title]')).toBeNull();
  expect(row('Westwind').querySelector('[title]')).toBeNull();
});

test('writes the ref of a chosen remote fleet and marks its station on the switcher button', async () => {
  await open();
  await listedRows(4);
  fireEvent.click(row('Far harbor'));
  expect(urlRef()).toBe(AWAY);
  await vi.waitFor(() => expect(within(trigger()).getByTitle('On Studio')).toBeTruthy());
  expect(trigger().textContent).toContain('Far harbor');
});

test("keeps an offline station's fleet listed, dashed with its station's chip, and opens it", async () => {
  const page = await open();
  await listedRows(4);
  expect(within(row('Far harbor')).getByTitle('On Studio')).toBeTruthy();
  page.link.offline.value = GONE;
  await vi.waitFor(() => expect(within(row('Far harbor')).getByTitle('Studio is offline')).toBeTruthy());
  expect(within(row('Far harbor')).getByText('Studio · offline')).toBeTruthy();
  expect(row('Far harbor').querySelector('.station-chip.offline')).not.toBeNull();
  expect(within(row('Far reef')).getByTitle('Studio is offline')).toBeTruthy();
  expect(isDisabled(row('Far harbor'))).toBe(false);
  fireEvent.click(row('Far harbor'));
  expect(urlRef()).toBe(AWAY);
  await vi.waitFor(() => expect(within(trigger()).getByTitle('Studio is offline')).toBeTruthy());
});

test("draws the chip from the relay's offline map alone, not from the station list's own probe", async () => {
  await open(undefined, (server) => {
    server.stations = [studio({ online: false })];
  });
  await listedRows(4);
  expect(within(row('Far harbor')).getByTitle('On Studio')).toBeTruthy();
  expect(row('Far harbor').querySelector('.station-chip.offline')).toBeNull();
});

test("draws the chip solid again once the station returns", async () => {
  const page = await open();
  await listedRows(4);
  page.link.offline.value = GONE;
  await vi.waitFor(() => expect(row('Far harbor').querySelector('.station-chip.offline')).not.toBeNull());
  page.link.offline.value = {};
  await vi.waitFor(() => expect(within(row('Far harbor')).getByTitle('On Studio')).toBeTruthy());
  expect(row('Far harbor').querySelector('.station-chip.offline')).toBeNull();
});

test('disables the fleets of an online station that needs an update, saying so', async () => {
  await open(undefined, (server) => {
    server.stations = [studio({ missing: ['fleet-relay'] })];
  });
  await listedRows(4);
  expect(isDisabled(row('Far harbor'))).toBe(true);
  fireEvent.click(row('Far harbor'));
  expect(urlRef()).toBe('alpha');
  await vi.waitFor(() => expect(screen.getAllByText(/Studio needs an update for this/).length).toBeGreaterThan(0));
});

test('reads the station list again when it is opened', async () => {
  const page = await open();
  await listedRows(4);
  fireEvent.click(trigger());
  const before = page.server.count('GET /api/v1/stations');
  fireEvent.click(trigger());
  await vi.waitFor(() => expect(page.server.count('GET /api/v1/stations')).toBeGreaterThan(before));
});

test("opens another station's fleet settings on that fleet", async () => {
  const page = await open(`/app/ships?fleet=${AWAY}`);
  const settings = await screen.findByRole('menuitem', { name: /Far harbor fleet settings/ });
  await vi.waitFor(() => expect(isDisabled(settings)).toBe(false));
  fireEvent.click(settings);
  expect(page.router.loc.value.path).toMatch(/^\/app\/preferences\//);
  expect(page.router.loc.value.path).toContain(STUDIO);
  expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
});

test("says why another station's fleet settings are off when that station is offline or needs an update", async () => {
  const page = await open(`/app/ships?fleet=${AWAY}`);
  const settings = await screen.findByRole('menuitem', { name: /Far harbor fleet settings/ });
  page.link.offline.value = { [STUDIO]: { reason: 'no answer for 2 minutes' } };
  await vi.waitFor(() => expect(isDisabled(settings)).toBe(true));
  fireEvent.click(settings);
  await vi.waitFor(() => expect(screen.getAllByText(/Studio is offline/).length).toBeGreaterThan(0));
  expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
});

describe('on this station', () => {
  test("opens a local fleet's settings as before", async () => {
    const page = await open('/app/ships?fleet=zulu');
    fireEvent.click(await screen.findByRole('menuitem', { name: /Westwind fleet settings/ }));
    expect(page.router.loc.value.path).toMatch(/^\/app\/preferences\/zulu\//);
  });

  test('lists only its own fleets, unmarked, when no station is paired', async () => {
    await open(undefined, (server) => {
      server.stations = [];
    });
    expect(names()).toEqual(['Homeport', 'Westwind']);
    expect(screen.getByRole('menu', { name: 'Switch fleet' }).querySelector('[title]')).toBeNull();
  });
});

describe('when the server says the stations changed', () => {
  const tell = (stations_rev?: number, offline?: typeof GONE) => socket().receive({ type: 'ships', ships: [], offline, stations_rev });
  const chip = (title: string) => vi.waitFor(() => expect(within(row('Far harbor')).getByTitle(title)).toBeTruthy());

  test('shows a renamed station by its new name, and reads the list only when the revision moves', async () => {
    const { server } = await open();
    await listedRows(4);
    tell(1);
    server.stations = [studio({ name: 'Atelier' })];
    tell(2);
    await chip('On Atelier');

    const reads = server.count('GET /api/v1/stations');
    tell(2);
    tell();
    server.stations = [studio({ name: 'Loft room' })];
    tell(3);
    await chip('On Loft room');
    expect(server.count('GET /api/v1/stations')).toBe(reads + 1);
  });

  // The server's count starts over when it restarts, so a number seen before the socket opened again says nothing.
  test('reads the list for a revision seen before the socket opened again', async () => {
    const { server } = await open();
    await listedRows(4);
    server.stations = [studio({ name: 'Atelier' })];
    tell(5);
    await chip('On Atelier');

    // Opening reads the list itself; that read is shown before the next change, so it cannot be what shows it.
    server.stations = [studio({ name: 'Loft room' })];
    socket().onopen?.();
    await chip('On Loft room');
    server.stations = [studio({ name: 'Shed' })];
    tell(5);
    await chip('On Shed');
  });

  test("enables the fleets of a station that has been updated", async () => {
    const { server } = await open(undefined, (s) => {
      s.stations = [studio({ missing: ['fleet-relay'] })];
    });
    await listedRows(4);
    expect(isDisabled(row('Far harbor'))).toBe(true);
    // The new name shows the first read has landed, so only the next one can enable the row.
    server.stations = [studio({ name: 'Atelier', missing: ['fleet-relay'] })];
    tell(1);
    await chip('On Atelier');
    server.stations = [studio({ name: 'Atelier' })];
    tell(2);
    await vi.waitFor(() => expect(isDisabled(row('Far harbor'))).toBe(false));
  });

  test('disables the fleets of a station that was offline and returns without the relay', async () => {
    const { server } = await open(undefined, (s) => {
      s.stations = [studio({ online: false })];
    });
    await listedRows(4);
    server.stations = [studio({ name: 'Atelier', online: false })];
    tell(1, GONE);
    await chip('Atelier is offline');
    expect(isDisabled(row('Far harbor'))).toBe(false);
    server.stations = [studio({ name: 'Atelier', missing: ['fleet-relay'] })];
    tell(2);
    await vi.waitFor(() => expect(isDisabled(row('Far harbor'))).toBe(true));
  });
});
