// The campaign list across this station and another's fleet: what is kept, shown and reordered.
import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, onTestFinished, test, vi } from 'vitest';
import type { Campaign } from './campaign';
import { ATTIC, AWAY, boot, listed, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';
import { ship } from './testStations';

const timers = vi.spyOn(globalThis, 'setInterval');
afterEach(() => {
  cleanup();
  for (const r of timers.mock.results) clearInterval(r.value as ReturnType<typeof setInterval>);
  timers.mockClear();
  stopAll();
});

const HERE = '/api/v1/campaigns';
const there = (station: string) => `/api/v1/stations/${station}/campaigns`;
const camp = (id: string, title: string, extra: Partial<Campaign> = {}): Campaign => ({
  id,
  url: `https://github.com/acme/widgets/issues/${id}`,
  fleet: 'zulu',
  work_repo: '',
  ended: false,
  last_read: '',
  read_error: '',
  progress: { closed: 0, total: 1 },
  counts: {},
  title,
  number: 20,
  repo: 'https://github.com/acme/widgets',
  followed_at: '',
  ready_with_you: 0,
  ready_without_you: 0,
  reading: false,
  ...extra,
});

async function start(url = `/app/campaigns?fleet=${AWAY}`) {
  const server = stubServer();
  server.stations = [studio(), listed(ATTIC, 'Attic', [{ key: 'zulu', name: 'Top loft', color: '#445566', ink: '#ffffff' }])];
  server.answers[HERE] = { campaigns: [camp('a', 'Local anchor'), camp('b', 'Local buoy')] };
  server.answers[there(STUDIO)] = { campaigns: [camp('a', 'Far anchor'), camp('f', 'Far buoy')] };
  server.answers[there(ATTIC)] = { campaigns: [camp('t', 'Loft anchor')] };
  const page = await boot(url);
  const campaigns = await import('./campaignsLink');
  await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
  await vi.waitFor(() => expect(page.fleets.activeFleet.value).toBeTruthy());
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  const held = () => campaigns.campaignList.value.map((c) => `${c.station === STUDIO ? 'studio' : c.station === ATTIC ? 'attic' : c.station ? c.station : 'here'}: ${c.title}`).sort();
  return { server, campaigns, held, ...page };
}

const LOCAL = ['here: Local anchor', 'here: Local buoy'];
const BOTH = [...LOCAL, 'studio: Far anchor', 'studio: Far buoy'];

describe('the campaigns kept', () => {
  test("another station's campaigns are marked with it and kept beside this station's", async () => {
    const page = await start();
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual(BOTH));
  });

  test("a later read replaces each station's own campaigns only, and a failed read keeps what that station last said", async () => {
    const page = await start();
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual(BOTH));

    page.server.answers[there(STUDIO)] = { campaigns: [camp('g', 'Far gull')] };
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual([...LOCAL, 'studio: Far gull']));

    delete page.server.answers[there(STUDIO)];
    page.server.answers[HERE] = { campaigns: [camp('c', 'Local cleat')] };
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual(['here: Local cleat', 'studio: Far gull']));
  });

  test("showing another station's fleet reads that station, and leaving it drops its campaigns", async () => {
    const page = await start('/app/campaigns?fleet=zulu');
    onTestFinished(page.campaigns.watchCampaigns());
    await vi.waitFor(() => expect(page.held()).toEqual(LOCAL));

    page.fleets.chooseFleet(AWAY);
    await vi.waitFor(() => expect(page.held()).toEqual(BOTH));
    page.fleets.chooseFleet(`${ATTIC}:zulu`);
    await vi.waitFor(() => expect(page.held()).toEqual(['attic: Loft anchor', ...LOCAL]));
    page.fleets.chooseFleet('zulu');
    await vi.waitFor(() => expect(page.held()).toEqual(LOCAL));
  });

  test('stopping the watch ends its reads: the pending one, the minute one and those a change asks for', async () => {
    const page = await start();
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    const stop = page.campaigns.watchCampaigns();
    await vi.advanceTimersByTimeAsync(0);
    stop();
    const reads = () => page.server.sent.filter((r) => r.endsWith('/campaigns')).length;
    const before = reads();
    page.fleets.chooseFleet(`${ATTIC}:zulu`);
    page.link.ships.value = [];
    await vi.advanceTimersByTimeAsync(60_000);
    vi.useRealTimers();
    expect(reads()).toBe(before);
  });

  test.each([
    { whose: 'this station', path: HERE, outcome: 'succeeds', then: ['here: Newer', ...BOTH.slice(2)] },
    { whose: 'another station', path: there(STUDIO), outcome: 'succeeds', then: [...LOCAL, 'studio: Newer'] },
    { whose: 'another station', path: there(STUDIO), outcome: 'fails', then: [...LOCAL, 'studio: Newer'] },
  ])('refreshes asked for while a read of $whose is in flight share one more read when it $outcome', async ({ path, outcome, then }) => {
    const page = await start();
    const before = page.server.count(`GET ${path}`);
    const reads = () => page.server.count(`GET ${path}`) - before;
    const answerFirst = page.server.hold(path);
    const first = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(reads()).toBe(1));
    let done = 0;
    const later = [1, 2, 3].map(() => page.campaigns.refreshCampaigns().then(() => void done++));
    expect(reads()).toBe(1);

    const answerSecond = page.server.hold(path);
    // A path with no answer is a 404.
    if (outcome === 'fails') delete page.server.answers[path];
    answerFirst();
    await vi.waitFor(() => expect(reads()).toBe(2));
    expect(done).toBe(0);
    page.server.answers[path] = { campaigns: [camp('n', 'Newer')] };
    answerSecond();
    await Promise.all([first, ...later]);
    expect(page.held()).toEqual(then);
    await act(() => new Promise<void>((r) => setTimeout(r)));
    expect(reads()).toBe(2);
  });

  test("a slow other station holds up none of this station's reads, and is not asked again meanwhile", async () => {
    const page = await start();
    const answer = page.server.hold(there(STUDIO));
    const first = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual(LOCAL));

    page.server.answers[HERE] = { campaigns: [camp('c', 'Local cleat')] };
    const second = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.held()).toEqual(['here: Local cleat']));
    expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(1);
    answer();
    await Promise.all([first, second]);
  });

  test.each(['no longer shown', 'offline'])('a waiting read of another station is not sent once that station is %s', async (gone) => {
    const page = await start();
    const answer = page.server.hold(there(STUDIO));
    const first = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(1));
    const second = page.campaigns.refreshCampaigns();

    if (gone === 'offline') page.link.offline.value = { [STUDIO]: { reason: 'no answer for 2 minutes' } };
    else page.fleets.chooseFleet('zulu');
    await vi.waitFor(() => expect(gone === 'offline' || page.fleets.activeFleetAddress.value?.station !== STUDIO).toBe(true));
    answer();
    await Promise.all([first, second]);
    await act(() => new Promise<void>((r) => setTimeout(r)));
    expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(1);
  });

  test('a campaign noted from another station never overwrites the one here with the same id', async () => {
    const page = await start();
    page.campaigns.noteCampaign(camp('a', 'Local anchor'));
    page.campaigns.noteCampaign(camp('a', 'Far anchor'), STUDIO);
    expect(page.held()).toEqual(['here: Local anchor', 'studio: Far anchor']);
    page.campaigns.noteCampaign(camp('a', 'Far anchor again'), STUDIO);
    expect(page.held()).toEqual(['here: Local anchor', 'studio: Far anchor again']);
  });

  test("a reorder here keeps another station's campaigns", async () => {
    const page = await start();
    page.campaigns.noteCampaign(camp('a', 'Local anchor'));
    page.campaigns.noteCampaign(camp('b', 'Local buoy'));
    page.campaigns.noteCampaign(camp('a', 'Far anchor'), STUDIO);
    page.server.answers['/api/v1/campaigns/order'] = { campaigns: [camp('b', 'Local buoy'), camp('a', 'Local anchor')] };

    await page.campaigns.reorderCampaigns(['b', 'a']);

    expect(page.held()).toEqual([...LOCAL, 'studio: Far anchor']);
    expect(page.campaigns.campaignList.value.filter((c) => !c.station).map((c) => c.id)).toEqual(['b', 'a']);
  });
});

test("a reorder on another station keeps this station's campaigns and saves only that station's order", async () => {
  const page = await start();
  const bodies = recordBodies();
  page.campaigns.noteCampaign(camp('a', 'Local anchor'));
  page.campaigns.noteCampaign(camp('b', 'Local buoy'));
  page.campaigns.noteCampaign(camp('a', 'Far anchor'), STUDIO);
  page.campaigns.noteCampaign(camp('f', 'Far buoy'), STUDIO);
  page.server.answers[`${there(STUDIO)}/order`] = { campaigns: [camp('f', 'Far buoy'), camp('a', 'Far anchor')] };

  await page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);

  expect(page.held()).toEqual(BOTH);
  const order = (station?: string) => page.campaigns.campaignList.value.filter((c) => c.station === station).map((c) => c.id);
  expect(order(STUDIO)).toEqual(['f', 'a']);
  expect(order(undefined)).toEqual(['a', 'b']);
  expect(page.server.sent).toContain(`PUT ${there(STUDIO)}/order`);
  expect(page.server.sent).not.toContain('PUT /api/v1/campaigns/order');
  expect(bodies[`${there(STUDIO)}/order`]).toEqual([{ ids: ['f', 'a'] }]);
});

describe("a reorder of another station's campaigns is held while it is saved", () => {
  const FAR_ORDER = [camp('f', 'Far buoy'), camp('a', 'Far anchor')];
  const order = (page: Awaited<ReturnType<typeof start>>) => page.campaigns.campaignList.value.filter((c) => c.station === STUDIO).map((c) => c.id);
  async function ready() {
    const page = await start();
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(order(page)).toEqual(['a', 'f']));
    page.server.answers[`${there(STUDIO)}/order`] = { campaigns: FAR_ORDER };
    return page;
  }

  test('a read that began before it never puts the old order back, even answering after the save', async () => {
    const page = await ready();
    const answerRead = page.server.hold(there(STUDIO));
    const read = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(2));
    const answerSave = page.server.hold(`${there(STUDIO)}/order`);
    const saved = page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);
    answerRead();
    await read;
    expect(order(page)).toEqual(['f', 'a']);
    answerSave();
    await saved;
    expect(order(page)).toEqual(['f', 'a']);
  });

  test('a read that begins while it is saved never puts the old order back', async () => {
    const page = await ready();
    const answerSave = page.server.hold(`${there(STUDIO)}/order`);
    const saved = page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);
    await vi.waitFor(() => expect(page.server.count(`PUT ${there(STUDIO)}/order`)).toBe(1));
    await page.campaigns.refreshCampaigns();
    expect(order(page)).toEqual(['f', 'a']);
    answerSave();
    await saved;
    expect(order(page)).toEqual(['f', 'a']);
  });

  test('a read that begins while it is saved never puts the old order back, even answering after the save', async () => {
    const page = await ready();
    const answerSave = page.server.hold(`${there(STUDIO)}/order`);
    const saved = page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);
    await vi.waitFor(() => expect(page.server.count(`PUT ${there(STUDIO)}/order`)).toBe(1));
    const answerRead = page.server.hold(there(STUDIO));
    const read = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(2));
    answerSave();
    await saved;
    answerRead();
    await read;
    expect(order(page)).toEqual(['f', 'a']);
  });

  test('a read after the save is answered is applied', async () => {
    const page = await ready();
    await page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);
    page.server.answers[there(STUDIO)] = { campaigns: [camp('g', 'Far gull'), ...FAR_ORDER] };
    await page.campaigns.refreshCampaigns();
    expect(order(page)).toEqual(['g', 'f', 'a']);
  });

  test('a read waiting for an older one is applied when it begins after the save', async () => {
    const page = await ready();
    const answerFirst = page.server.hold(there(STUDIO));
    const first = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(2));
    const waiting = page.campaigns.refreshCampaigns();
    expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(2);
    await page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);

    const answerSecond = page.server.hold(there(STUDIO));
    answerFirst();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(3));
    page.server.answers[there(STUDIO)] = { campaigns: [camp('g', 'Far gull'), ...FAR_ORDER] };
    answerSecond();
    await Promise.all([first, waiting]);
    expect(order(page)).toEqual(['g', 'f', 'a']);
  });

  test("this station's own reads go on while it is saved", async () => {
    const page = await ready();
    const answerSave = page.server.hold(`${there(STUDIO)}/order`);
    const saved = page.campaigns.reorderCampaigns(['f', 'a'], STUDIO);
    await vi.waitFor(() => expect(page.server.count(`PUT ${there(STUDIO)}/order`)).toBe(1));
    page.server.answers[HERE] = { campaigns: [camp('c', 'Local cleat')] };
    await page.campaigns.refreshCampaigns();
    expect(page.campaigns.campaignList.value.filter((c) => !c.station).map((c) => c.id)).toEqual(['c']);
    answerSave();
    await saved;
  });
});

const EMPTY = 'Follow a campaign with Add campaign, or with Follow on an order.';
const titles = () => Array.from(document.querySelectorAll('.camp-card .camp-name')).map((e) => e.textContent);

async function showList() {
  const page = await start();
  const { CampaignsList } = await import('./CampaignPage');
  render(<CampaignsList phone={false} title />);
  return page;
}

const farBuoy = () => screen.getByRole('link', { name: /Far buoy/ });
const lifted = () => document.querySelector('[data-lifted]');
/** The JSON bodies sent, by path, from now on. */
function recordBodies() {
  const bodies: Record<string, unknown[]> = {};
  const inner = globalThis.fetch;
  vi.stubGlobal('fetch', (input: string, init: RequestInit = {}) => {
    const path = new URL(String(input), 'http://admiral.test').pathname;
    if (typeof init.body === 'string') (bodies[path] ??= []).push(JSON.parse(init.body));
    return inner(input, init);
  });
  return bodies;
}
const puts = (page: { server: { sent: string[] } }) => page.server.sent.filter((r) => r.startsWith('PUT '));

describe("the list of another station's fleet", () => {
  test("shows that fleet's campaigns only, each linking to it", async () => {
    const page = await showList();
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(titles()).toEqual(['Far anchor', 'Far buoy']));
    const card = screen.getByRole('link', { name: /Far buoy/ });
    expect(card.getAttribute('href')).toBe(`/app/campaigns/f?fleet=${encodeURIComponent(AWAY)}`);
    fireEvent.click(card);
    expect(page.router.loc.value).toEqual({ path: '/app/campaigns/f', search: `?fleet=${encodeURIComponent(AWAY)}` });
  });

  test("says there are no campaigns only once that station answers with none", async () => {
    const page = await start();
    page.server.answers[there(STUDIO)] = { campaigns: [] };
    const answer = page.server.hold(there(STUDIO));
    const { CampaignsList } = await import('./CampaignPage');
    render(<CampaignsList phone={false} title />);
    const read = page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(page.server.count(`GET ${there(STUDIO)}`)).toBe(1));
    await act(() => new Promise<void>((r) => setTimeout(r)));
    expect(screen.queryByText(EMPTY)).toBeNull();
    answer();
    await read;
    await vi.waitFor(() => expect(screen.getByText(EMPTY)).toBeTruthy());
  });

  test('is reordered by the keyboard, and saves only that fleet\'s ids on that station', async () => {
    const page = await showList();
    const bodies = recordBodies();
    page.server.answers[`${there(STUDIO)}/order`] = { campaigns: [camp('f', 'Far buoy'), camp('a', 'Far anchor')] };
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(titles()).toEqual(['Far anchor', 'Far buoy']));

    fireEvent.keyDown(farBuoy(), { key: 'ArrowUp', altKey: true });

    await vi.waitFor(() => expect(titles()).toEqual(['Far buoy', 'Far anchor']));
    await vi.waitFor(() => expect(puts(page)).toEqual([`PUT ${there(STUDIO)}/order`]));
    expect(bodies[`${there(STUDIO)}/order`]).toEqual([{ ids: ['f', 'a'] }]);
    expect(screen.queryByText(/Only on/)).toBeNull();
  });

  test.each(['mouse', 'touch'])('lifts a card on a %s press', async (pointerType) => {
    const page = await showList();
    await page.campaigns.refreshCampaigns();
    await vi.waitFor(() => expect(titles()).toEqual(['Far anchor', 'Far buoy']));
    expect(document.querySelector('.camp-cards.sortable')).not.toBeNull();
    const pointer = { pointerId: 7, isPrimary: true, button: 0, pointerType, clientX: 10, clientY: 10 };
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      fireEvent.pointerDown(farBuoy(), pointer);
      // A mouse lifts by moving, a finger by holding still.
      if (pointerType === 'mouse') fireEvent.pointerMove(farBuoy(), { ...pointer, clientY: 40 });
      act(() => void vi.advanceTimersByTime(400));
      expect(lifted()).not.toBeNull();
      expect(screen.queryByText(/Only on/)).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

test("a drafting ship of another station's same-named fleet shows its Drafting row, as the Ships list does", async () => {
  const page = await start('/app/campaigns?fleet=zulu');
  const { CampaignsList } = await import('./CampaignPage');
  page.link.ships.value = [ship(STUDIO, 'far-1', 'Farpaw', { drafting: true })];
  render(<CampaignsList phone={false} title />);
  expect(screen.getByRole('link', { name: /Drafting a campaign.*Farpaw/ })).toBeTruthy();
});
