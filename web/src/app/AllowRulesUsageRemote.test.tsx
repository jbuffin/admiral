// Another station's fleet: its Allow rules and Usage pages read and write that station.
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { AllowRule, AllowRules, Fleet } from './api';
import { AWAY, boot, fleet, stopAll, stubServer, STUDIO } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const far = (route: string) => `/api/v1/stations/${STUDIO}/${route}`;
const tok = (input: number) => ({ input, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 });
const usage = (harness: string, tokens: number) => {
  const h = [{ harness, tokens: tok(tokens), money: null, spenders: {} }];
  return { key: 'zulu', name: 'Zulu', periods: { today: { harnesses: h }, '7d': { harnesses: h }, '30d': { harnesses: h }, month: { harnesses: [] } }, quota: [] };
};

const farRule: AllowRule = { harness: 'claude', repo: 'far/widgets', rule: 'Bash(far ship:*)', added: '2026-11-02T15:00:00Z' };
const farSkip: AllowRule = { harness: 'copilot', repo: 'far/widgets', rule: 'shell(far test)', added: '2026-11-04T15:00:00Z' };
const westRule: AllowRule = { harness: 'claude', repo: 'west/widgets', rule: 'Bash(west ship:*)', added: '2026-11-03T15:00:00Z' };
const same = (a: AllowRule, b: AllowRule) => JSON.stringify(a) === JSON.stringify(b);

/** Studio and this station each hold their own `zulu`, so a lookup by key alone lands on the wrong one. */
async function seed(url = `/app/ships?fleet=${AWAY}`) {
  const server = stubServer();
  server.local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind')];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor'), fleet('yankee', 'Far reef')];
  const rules: Record<string, AllowRules> = { far: { rules: [farRule], skipped: [farSkip] }, west: { rules: [westRule], skipped: [] } };
  const writes: string[] = [];
  const urls: string[] = [];
  const held: { far?: Promise<void>; west?: Promise<void> } = {};
  const read = { far: () => {} };
  const answers: Record<string, unknown> = { [far('usage')]: usage('claude', 150), '/api/v1/usage': usage('codex', 360) };
  const inner = globalThis.fetch;
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const u = new URL(String(input), 'http://admiral.test');
    const method = init.method ?? 'GET';
    urls.push(`${method} ${u.pathname}${u.search}`);
    const m = /^\/api\/v1\/(?:stations\/[0-9a-f]{32}\/)?fleets\/zulu\/allow-rules(\/remove|\/skipped\/remove)?$/.exec(u.pathname);
    if (m) {
      const side = u.pathname.includes('/stations/') ? 'far' : 'west';
      if (method === 'POST') {
        const { rule } = JSON.parse(String(init.body)) as { rule: AllowRule };
        writes.push(`${side} ${m[1]}`);
        const from = rules[side];
        rules[side] = m[1] === '/remove' ? { ...from, rules: from.rules.filter((r) => !same(r, rule)) } : { ...from, skipped: from.skipped.filter((r) => !same(r, rule)) };
      }
      if (side === 'far' && held.far) {
        const gate = held.far;
        return { ok: true, status: 200, text: async () => (await gate, read.far(), JSON.stringify(rules.far)) };
      }
      if (side === 'west' && held.west) await held.west;
      return json(rules[side]);
    }
    if (u.pathname === far('usage') || u.pathname === '/api/v1/usage') return json(answers[u.pathname]);
    return inner(input, init);
  });
  const page = await boot(url);
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  return { server, rules, writes, urls, page, held, read };
}

const farFleet = (): Fleet => ({ key: 'zulu', station: STUDIO, name: 'Far harbor' }) as Fleet;
const westFleet = (): Fleet => ({ key: 'zulu', name: 'Westwind' }) as Fleet;
const list = (name: string) => within(screen.getByRole('list', { name })).getAllByRole('listitem');

test("Allow rules on another station's fleet lists that station's rules and skips, not this station's same-key fleet", async () => {
  const { urls } = await seed();
  const { AllowRulesPage } = await import('./AllowRulesPage');
  render(<AllowRulesPage fleet={farFleet()} />);
  await screen.findByRole('list', { name: 'Allow rules' });
  expect(list('Allow rules').map((r) => r.querySelector('code')?.textContent)).toEqual(['Bash(far ship:*)']);
  expect(list('Skipped proposals').map((r) => r.querySelector('code')?.textContent)).toEqual(['shell(far test)']);
  expect(urls).toContain(`GET ${far('fleets/zulu/allow-rules')}`);
  expect(urls).not.toContain('GET /api/v1/fleets/zulu/allow-rules');
});

test('removing a rule and then a skip writes each to that station and the list rereads from it', async () => {
  const { writes, urls, rules } = await seed();
  const { AllowRulesPage } = await import('./AllowRulesPage');
  render(<AllowRulesPage fleet={farFleet()} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Remove rule Bash(far ship:*)' }));
  await screen.findByText('No allow rules yet.');
  expect(urls).toContain(`POST ${far('fleets/zulu/allow-rules/remove')}`);
  fireEvent.click(screen.getByRole('button', { name: 'Remove skip shell(far test)' }));
  await screen.findByText('No skipped proposals.');
  expect(urls).toContain(`POST ${far('fleets/zulu/allow-rules/skipped/remove')}`);
  expect(writes).toEqual(['far /remove', 'far /skipped/remove']);
  expect(rules.west.rules).toEqual([westRule]);
  expect(urls.filter((r) => r.startsWith('POST /api/v1/fleets/'))).toEqual([]);
});

test('a page that moves between two fleets with one key on different stations rereads the new one', async () => {
  const { urls, held, read } = await seed();
  let release = () => {};
  held.far = new Promise<void>((resolve) => (release = resolve));
  const consumed = new Promise<void>((resolve) => (read.far = resolve));
  const { AllowRulesPage } = await import('./AllowRulesPage');
  const { rerender } = render(<AllowRulesPage fleet={farFleet()} />);
  await waitFor(() => expect(urls).toContain(`GET ${far('fleets/zulu/allow-rules')}`));
  rerender(<AllowRulesPage fleet={westFleet()} />);
  await screen.findByText('Bash(west ship:*)');
  release();
  await act(async () => {
    await consumed;
    await new Promise((resolve) => setTimeout(resolve));
  });
  expect(screen.getByText('Bash(west ship:*)')).toBeTruthy();
  expect(screen.queryByText('Bash(far ship:*)')).toBeNull();
  expect(urls).toContain('GET /api/v1/fleets/zulu/allow-rules');
});

test("Usage on another station's fleet reads that station's usage for the fleet", async () => {
  const { urls } = await seed();
  const { FleetUsagePage } = await import('./UsagePage');
  render(<FleetUsagePage fleet={{ station: STUDIO, key: 'zulu' }} phone={false} />);
  await waitFor(() => expect(screen.getByRole('region', { name: 'Today' }).textContent).toContain('150 tokens'));
  expect(screen.queryByText(/360 tokens/)).toBeNull();
  expect(urls).toContain(`GET ${far('usage')}?fleet=zulu`);
  expect(urls).not.toContain('GET /api/v1/usage?fleet=zulu');
});

test('the Allow rules and Usage pages open from Preferences on that station\'s fleet', async () => {
  const { page, urls } = await seed();
  const { Preferences } = await import('./Preferences');
  page.router.go(`/app/preferences/${encodeURIComponent(AWAY)}/fleet`, `?fleet=${AWAY}`);
  render(<Preferences phone={false} />);
  const nav = (name: string) => within(screen.getByRole('group', { name: 'Far harbor fleet' })).getByRole('link', { name });
  await waitFor(() => expect(nav('Allow rules').getAttribute('aria-disabled')).not.toBe('true'));
  fireEvent.click(nav('Allow rules'));
  await screen.findByText('Bash(far ship:*)');
  fireEvent.click(nav('Usage'));
  await waitFor(() => expect(screen.getByRole('region', { name: 'Today' }).textContent).toContain('150 tokens'));
  expect(nav('Harness capabilities').getAttribute('aria-disabled')).not.toBe('true');
  expect(urls).toContain(`GET ${far('fleets/zulu/allow-rules')}`);
  expect(urls).toContain(`GET ${far('usage')}?fleet=zulu`);
});

test("switching from another station's zulu to this station's zulu drops the far rules while the local list loads", async () => {
  const { page, held } = await seed();
  const { Preferences } = await import('./Preferences');
  page.router.go(`/app/preferences/${encodeURIComponent(AWAY)}/allow-rules`, `?fleet=${AWAY}`);
  render(<Preferences phone={false} />);
  await screen.findByText('Bash(far ship:*)');
  let release = () => {};
  held.west = new Promise<void>((resolve) => (release = resolve));
  page.router.go('/app/preferences/zulu/allow-rules', '?fleet=zulu');
  await waitFor(() => expect(screen.getByRole('group', { name: 'Westwind fleet' })).toBeTruthy());
  expect(screen.queryByText('Bash(far ship:*)')).toBeNull();
  release();
  await screen.findByText('Bash(west ship:*)');
});

test("the cross-fleet Usage page stays this station's", async () => {
  const { urls } = await seed();
  const { AllUsagePage } = await import('./UsagePage');
  render(<AllUsagePage phone={false} />);
  await waitFor(() => expect(urls).toContain('GET /api/v1/usage'));
  expect(urls.filter((r) => r.includes(STUDIO) && r.includes('usage'))).toEqual([]);
});
