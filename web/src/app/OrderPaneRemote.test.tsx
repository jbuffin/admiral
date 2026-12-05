// An order's campaign action looks only at the campaigns of the order's own station.
import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Order, Source } from './api';
import type { Campaign } from './campaign';
import type { OrderRow } from './ordersView';
import { AWAY, boot, SELF, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const url = 'https://github.com/acme/widgets/issues/20';
const campaign = (id: string): Campaign => ({ id, url, fleet: 'zulu', work_repo: '', ended: false, last_read: '', read_error: '', progress: { closed: 0, total: 1 }, counts: {}, title: 'Widgets overhaul', number: 20, repo: 'https://github.com/acme/widgets', followed_at: '', ready_with_you: 0, ready_without_you: 0, reading: false });

async function pane(station: string | undefined, noted: [string, string | undefined][], stamped = station) {
  const server = stubServer();
  const page = await boot(`/app/orders?fleet=${station ? AWAY : 'zulu'}`);
  const campaigns = await import('./campaignsLink');
  await vi.waitFor(() => expect(page.fleets.activeFleetAddress.value?.station).toBe(station));
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  for (const [id, from] of noted) campaigns.noteCampaign({ ...campaign(id), ...(from && { station: from }) }, from);
  const { OrderPane } = await import('./OrderPane');
  const order = { id: 'acme/widgets#20', title: 'Widgets overhaul', url, sub_issues: 2 } as Order;
  const row = { key: 'gh:acme/widgets#20', source: 'gh', order, reason: '', state: '', needsYou: false, inView: true, launchable: false } as OrderRow;
  const sources = [{ key: 'gh', plugin: 'github', fleet: 'zulu', views: [], ...(stamped && { station: stamped }) }] as unknown as Source[];
  render(<OrderPane row={row} sources={sources} now={Date.now()} heading={false} onLaunch={() => undefined} />);
  return { server, ...page };
}

const follow = () => screen.queryByRole('button', { name: 'Follow as campaign' });
const open = () => screen.queryByRole('link', { name: 'Open campaign' });

describe("an order on another station's fleet", () => {
  test('is not matched to a campaign followed here, and follows at its own station', async () => {
    const page = await pane(STUDIO, [['camp-here', undefined]]);
    expect(open()).toBeNull();
    fireEvent.click(follow()!);
    const post = `POST /api/v1/stations/${STUDIO}/campaigns`;
    await vi.waitFor(() => expect(page.server.sent.filter((r) => r.startsWith('POST '))).toEqual([post]));
  });

  test("opens its own station's campaign in that fleet", async () => {
    await pane(STUDIO, [
      ['camp-here', undefined],
      ['camp-far', STUDIO],
    ]);
    expect(open()?.getAttribute('href')).toBe(`/app/campaigns/camp-far?fleet=${encodeURIComponent(AWAY)}`);
  });
});

test("an order from another station's source follows at that station, whatever fleet is shown", async () => {
  const page = await pane(undefined, [], STUDIO);
  fireEvent.click(follow()!);
  const post = `POST /api/v1/stations/${STUDIO}/campaigns`;
  await vi.waitFor(() => expect(page.server.sent.filter((r) => r.startsWith('POST '))).toEqual([post]));
});

test("a source stamped with this station's own id matches the campaigns here", async () => {
  await pane(undefined, [['camp-here', undefined]], SELF);
  expect(open()?.getAttribute('href')).toBe('/app/campaigns/camp-here?fleet=zulu');
});

test("an order here is not matched to another station's campaign", async () => {
  await pane(undefined, [['camp-far', STUDIO]]);
  expect(open()).toBeNull();
  expect(follow()).toBeTruthy();
});
