// The Routines tab of another station's fleet: what it reads from that station, and what it says while that station is offline.
import { render, screen } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ship } from './testStations';
import { askedStudio, AWAY, boot, dock, fleet, GONE, OFFLINE_LINE, reachedStudio, settled, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const ROUTINES = `/api/v1/stations/${STUDIO}/fleets/zulu/routines`;

async function show(offline?: Record<string, { seen?: string; reason?: string }>) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  server.answers[ROUTINES] = { routines: [{ id: 'r1', name: 'Far sweep', enabled: true, when: '30 3 * * *', do: { launch: { harness: 'claude', dir: '/h/proj', text: 'go' } }, before_acting: 'act', notify: false }] };
  const page = await boot(`/app/routines?fleet=${AWAY}`, { offline });
  const { Shell } = await import('./Shell');
  render(<Shell />);
  return { server, ...page };
}

describe('an offline station', () => {
  test("reads that it is offline in the fleet's Routines tab, and asks the station for nothing", async () => {
    const { server, ...page } = await show(GONE);
    await settled(page);
    expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
    expect(screen.queryByText(/No routines yet/)).toBeNull();
    expect(reachedStudio(server)).toEqual([]);
    expect(askedStudio()).toEqual([]);
  });

  test('lists the far routines again, with no reload, once the station returns', async () => {
    const { server, ...page } = await show(GONE);
    await settled(page);
    await screen.findByText(OFFLINE_LINE);
    await act(async () => {
      page.link.offline.value = {};
    });
    expect(await screen.findByText('Far sweep')).toBeTruthy();
    expect(screen.queryByText(OFFLINE_LINE)).toBeNull();
    expect(server.count(`GET ${ROUTINES}`)).toBeGreaterThan(0);
  });

  test('lists the routines of an online station as before', async () => {
    const { server, ...page } = await show();
    await settled(page);
    expect(await screen.findByText('Far sweep')).toBeTruthy();
    expect(screen.queryByText(OFFLINE_LINE)).toBeNull();
    expect(server.count(`GET ${ROUTINES}`)).toBeGreaterThan(0);
  });
});

describe("a run of another station's routine", () => {
  const launched = { id: 'run-1', at: '2026-01-02T03:04:05Z', routine: 'r1', outcome: 'launched', ship: 'calm-otter' };

  test("names that station's ship and links to its ship view, not a same-session ship here", async () => {
    const { server, ...page } = await show();
    server.answers[`${ROUTINES}/r1/runs`] = { runs: [launched] };
    page.link.ships.value = [ship(undefined, 'calm-otter', 'Nearby'), ship(STUDIO, 'calm-otter', 'Faraway')];
    page.router.go('/app/routines/r1', `?fleet=${AWAY}`);
    await screen.findByText(/Launched/);
    const link = await screen.findByRole('link', { name: /Faraway/ });
    expect(link.textContent).toBe('Launched Faraway');
    expect(link.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/ships/calm-otter(\\?|$)`));
    expect(screen.queryByText(/Nearby/)).toBeNull();
  });

  describe('a proposal it made', () => {
    const proposed = { id: 'run-2', at: '2026-01-02T03:04:05Z', routine: 'r1', outcome: 'proposed', tier: 'propose' };
    const held = (station?: string) => ({ id: 'event-run-2', session: '_admiral', kind: 'event_proposal', station }) as never;

    test("links to the item on that station, which this station's item of the same id doesn't hide", async () => {
      const { server, ...page } = await show();
      server.answers[`${ROUTINES}/r1/runs`] = { runs: [proposed] };
      page.link.inboxItems.value = [held(), held(STUDIO)];
      page.router.go('/app/routines/r1', `?fleet=${AWAY}`);
      const link = await screen.findByRole('link', { name: 'Open the proposal' });
      expect(link.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/inbox/_admiral/item/event-run-2(\\?|$)`));
    });

    test("has no link while only this station's Inbox holds an item of that id", async () => {
      const { server, ...page } = await show();
      server.answers[`${ROUTINES}/r1/runs`] = { runs: [proposed] };
      page.link.inboxItems.value = [held()];
      page.router.go('/app/routines/r1', `?fleet=${AWAY}`);
      await screen.findByText(/^Proposed/);
      expect(screen.queryByRole('link', { name: 'Open the proposal' })).toBeNull();
    });
  });
});
