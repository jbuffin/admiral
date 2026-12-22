// Campaign filing on another station's fleet reads that station's GitHub sources and their settings, never this station's of the same key.
import { cleanup, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { boot, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const PEER = `/api/v1/stations/${STUDIO}`;
const KEY = 'github-zulu';
const source = { key: KEY, name: 'GitHub', plugin: 'github', fleet: 'zulu', icon_url: '', has_schema: true, views: [], state: 'ok', error: null, warnings: [] };
const repos = { repos: [{ path: '/work/widgets', name: 'widgets', kind: 'checkout', remotes: ['github.com/acme/widgets'] }] };

function serve() {
  const server = stubServer();
  for (const base of [PEER, '/api/v1']) {
    server.answers[`${base}/sources`] = [source];
    server.answers[`${base}/fleets/zulu/repos`] = base === PEER ? repos : { repos: [{ path: '/west/gadgets', name: 'gadgets', kind: 'checkout', remotes: ['github.com/west/gadgets'] }] };
    server.answers[`${base}/sources/${KEY}/settings`] = { name: 'GitHub', settings: { account: base === PEER ? 'farhand' : 'westhand', host: 'github.com' } };
  }
  server.answers[`${PEER}/fleets/zulu/campaigns/draft`] = { title: 'Far title', body: 'Far body' };
  return server;
}

const reads = (server: ReturnType<typeof stubServer>, base: string) => server.sent.filter((r) => r.startsWith('GET') && r.includes(`${base}/sources`));

test("Make campaign on another station's fleet names the account in that station's GitHub source settings", async () => {
  const server = serve();
  await boot('/app/orders?fleet=zulu');
  const { MakeCampaignSheet } = await import('./MakeCampaignSheet');
  const issues = [{ url: 'https://github.com/acme/widgets/issues/20', title: 'Widgets', ref: 'acme/widgets issue 20' }];
  render(<MakeCampaignSheet fleet={{ station: STUDIO, key: 'zulu' }} sourceKeys={[KEY]} issues={issues} projects={[]} onClose={() => {}} />);
  await screen.findByText(/Admiral creates a parent issue on GitHub as/);
  expect(await screen.findByText(/as @farhand/)).toBeTruthy();
  expect(screen.queryByText(/@westhand/)).toBeNull();
  expect(server.count(`GET ${PEER}/sources/${KEY}/settings`)).toBe(1);
  expect(reads(server, '/api/v1').filter((r) => !r.includes(PEER))).toEqual([]);
});

test("a campaign draft from another station's fleet reads that station's GitHub sources and their settings", async () => {
  const server = serve();
  const page = await boot('/app/inbox?fleet=zulu');
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  const { Peek } = await import('./Peek');
  const entry = {
    station: STUDIO,
    key: `item:${STUDIO}/_admiral/d1`,
    type: 'item',
    session: '_admiral',
    id: 'd1',
    folded: null,
    since: 0,
    fleet: { key: 'zulu', name: 'Far harbor', color: '#2a9d8f' },
    item: { id: 'd1', kind: 'campaign_draft', name: 'AdmiralBot', title: 'AdmiralBot drafted a campaign', fleet: 'zulu', campaign_draft: { fleet: 'zulu', repo: 'acme/widgets', title: 'Far title', body: 'Far body', via: 'admiralbot' } },
  } as unknown as Entry;
  render(<Peek entry={entry} fold={() => {}} />);
  await screen.findByRole('textbox', { name: 'Title' });
  await vi.waitFor(() => expect(server.count(`GET ${PEER}/sources`)).toBeGreaterThan(0));
  await vi.waitFor(() => expect(server.count(`GET ${PEER}/sources/${KEY}/settings`)).toBeGreaterThan(0));
  expect(server.count(`GET ${PEER}/fleets/zulu/repos`)).toBeGreaterThan(0);
  expect(server.sent.filter((r) => r.includes('/api/v1/fleets/zulu/repos'))).toEqual([]);
  expect(reads(server, '/api/v1').filter((r) => !r.includes(PEER))).toEqual([]);
});
