// Another station's Harness capabilities page shows that station's harnesses and accepted risks and changes them there.
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, FleetCapabilities, HarnessCapabilities as Harness, RiskAcceptanceEntry } from './api';
import { ALL_IDS, jsonOf, putMergeToken, riskEntry } from './riskFixtures';
import { day } from './RiskSheet';
import { AWAY, boot, byHand, fleet, SELF, STUDIO, stopAll, stubServer } from './testRemoteFleets';
import { ship } from './testStations';

let unmount = () => {};
beforeEach(() => {
  unmount = putMergeToken();
});
afterEach(() => {
  unmount();
  cleanup();
  stopAll();
});

const RELAY = `/api/v1/stations/${STUDIO}`;
const AT = '2026-12-09T15:00:00Z';
const harness = (name: string, version = ''): Harness => ({ harness: name, version, detected_at: null, features: [] }) as Harness;
const caps = (...names: string[]): { fleets: FleetCapabilities[] } => ({ fleets: [{ key: 'zulu', name: 'zulu', harnesses: names.map((n) => harness(n)), judge: { harness: null, reason: '' } }] });
const accepted = (version: string): RiskAcceptanceEntry => riskEntry({ record: { ids: ALL_IDS, version, date: AT }, counts: true, version });

const farFleet = (): Fleet => ({ key: 'zulu', station: STUDIO, name: 'Far harbor' }) as Fleet;
const westFleet = (): Fleet => ({ key: 'zulu', name: 'Westwind' }) as Fleet;

/** Studio's zulu runs claude, codex and copilot with copilot's risks accepted; this station's zulu runs claude and copilot with none accepted. */
async function seed(url = `/app/ships?fleet=${AWAY}`) {
  const server = stubServer();
  server.local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind')];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  server.answers[`${RELAY}/harness-capabilities`] = caps('claude', 'codex', 'copilot');
  server.answers['/api/v1/harness-capabilities'] = caps('claude', 'copilot');
  const risks = { far: accepted('1.0.126'), west: riskEntry({ version: '1.0.99' }) };
  const calls: string[] = [];
  const inner = globalThis.fetch;
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const u = new URL(String(input), 'http://admiral.test');
    const method = init.method ?? 'GET';
    calls.push(`${method} ${u.pathname}`);
    const side = u.pathname.startsWith(RELAY) ? 'far' : 'west';
    const route = u.pathname.replace(RELAY, '');
    if (route === '/api/v1/risk-acceptance' || route === '/risk-acceptance') return jsonOf({ platform: 'darwin', entries: [risks[side]] });
    if (/\/fleets\/zulu\/risk-acceptance\/copilot\/darwin$/.test(route)) {
      risks[side] = method === 'DELETE' ? riskEntry({ version: risks[side].version }) : accepted(risks[side].version ?? '');
      return jsonOf(risks[side]);
    }
    return inner(input, init);
  });
  const page = await boot(url);
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  await vi.waitFor(() => expect(page.address.thisStation.value).toBe(SELF));
  return { server, calls, risks, page };
}

const group = (name: string) => screen.findByRole('group', { name });
const rowOf = (el: HTMLElement) => [...el.querySelectorAll('li')].find((li) => /accepted/i.test(li.textContent ?? '')) as HTMLElement;
const textOf = (li: HTMLElement) => {
  const c = li.cloneNode(true) as HTMLElement;
  c.querySelectorAll('button').forEach((b) => b.remove());
  return (c.textContent ?? '').replace(/\s+/g, ' ').trim();
};

async function openFar() {
  const world = await seed();
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  render(<HarnessCapabilities fleet={farFleet()} />);
  return world;
}

test("the page on another station's fleet lists that station's harnesses, not this station's same-key fleet's", async () => {
  const { calls } = await openFar();
  await group('Codex');
  expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Claude', 'Codex', 'Copilot']);
  expect(calls).toContain(`GET ${RELAY}/harness-capabilities`);
  expect(calls).not.toContain('GET /api/v1/harness-capabilities');
});

test("the page reads that station's list again when it becomes visible", async () => {
  const { calls } = await openFar();
  await group('Codex');
  const reads = calls.filter((c) => c.endsWith('/harness-capabilities')).length;
  document.dispatchEvent(new Event('visibilitychange'));
  await vi.waitFor(() => expect(calls.filter((c) => c.endsWith('/harness-capabilities')).length).toBe(reads + 1));
  expect(calls.filter((c) => c === 'GET /api/v1/harness-capabilities')).toEqual([]);
});

test("when that station's list cannot be loaded the alert names it", async () => {
  const world = await seed();
  delete world.server.answers[`${RELAY}/harness-capabilities`];
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  render(<HarnessCapabilities fleet={farFleet()} />);
  const alert = await screen.findByRole('alert');
  expect(alert.textContent).toContain('Studio');
});

test("its accepted risks are that station's record and count only that station's running ships", async () => {
  const { page, calls } = await seed();
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  page.link.ships.value = [
    ship(STUDIO, 's1', 'one', { harness: 'copilot' }),
    ship(STUDIO, 's2', 'two', { harness: 'copilot', status: 'needs_you' }),
    ship(STUDIO, 's3', 'three', { harness: 'copilot', status: 'moored' }),
    ship(STUDIO, 's4', 'four', { harness: 'copilot', fleet: 'yankee' }),
    ship(STUDIO, 's5', 'five', { harness: 'claude' }),
    ship(undefined, 's6', 'six', { harness: 'copilot' }),
    ship(SELF, 's7', 'seven', { harness: 'copilot' }),
  ];
  render(<HarnessCapabilities fleet={farFleet()} />);
  const copilot = await group('Copilot');
  await vi.waitFor(() => expect(rowOf(copilot)).toBeTruthy());
  expect(textOf(rowOf(copilot))).toBe(`5 risks accepted ${day(AT)} on Copilot 1.0.126 · 2 ships running`);
  expect(calls).toContain(`GET ${RELAY}/risk-acceptance`);
  expect(calls).not.toContain('GET /api/v1/risk-acceptance');
});

test("withdrawing a risk on another station's fleet withdraws it on that station and counts that station's ships", async () => {
  const { page, calls, risks } = await seed();
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  page.link.ships.value = [ship(STUDIO, 's1', 'one', { harness: 'copilot' }), ship(STUDIO, 's2', 'two', { harness: 'copilot' }), ship(undefined, 's3', 'three', { harness: 'copilot' })];
  render(<HarnessCapabilities fleet={farFleet()} />);
  const copilot = await group('Copilot');
  await vi.waitFor(() => expect(rowOf(copilot)).toBeTruthy());
  fireEvent.click(within(rowOf(copilot)).getByRole('button', { name: 'Withdraw' }));
  const dialog = await screen.findByRole('dialog', { name: 'Withdraw Copilot on the Mac?' });
  expect(dialog.textContent).toContain('2 Copilot ships are running under it on the Mac.');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Withdraw' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(calls.filter((c) => c.startsWith('DELETE'))).toEqual([`DELETE ${RELAY}/fleets/zulu/risk-acceptance/copilot/darwin`]);
  expect(risks.far.record).toBeNull();
  await vi.waitFor(() => expect(textOf(rowOf(screen.getByRole('group', { name: 'Copilot' })))).toMatch(/^Not accepted/));
});

test("the Accept sheet on another station's fleet names that fleet, reads the risks there and records the acceptance there", async () => {
  const { calls, risks } = await seed();
  risks.far = riskEntry({ version: '1.0.126' });
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  render(<HarnessCapabilities fleet={farFleet()} />);
  const copilot = await group('Copilot');
  await vi.waitFor(() => expect(rowOf(copilot)).toBeTruthy());
  fireEvent.click(within(rowOf(copilot)).getByRole('button', { name: 'Review and accept' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  await within(dialog).findByRole('list');
  expect(dialog.textContent).toContain('Far harbor fleet');
  expect(dialog.textContent).not.toContain('Westwind');
  expect(calls.filter((c) => c === `GET ${RELAY}/risk-acceptance`).length).toBeGreaterThan(1);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(calls.filter((c) => c.startsWith('POST'))).toEqual([`POST ${RELAY}/fleets/zulu/risk-acceptance/copilot/darwin`]);
});

test("Check again on the page runs the probes on that station and stays on Checking through its 504s", async () => {
  const { server } = await seed();
  const check = byHand(server, 'POST', `${RELAY}/harness-capabilities/check`);
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  render(<HarnessCapabilities fleet={farFleet()} />);
  const codex = await group('Codex');
  fireEvent.click(within(codex).getByRole('button', { name: 'Check again Codex' }));
  await check.answer(504, { error: 'Studio did not answer in time' });
  await vi.waitFor(() => expect(check.asked()).toBe(2));
  expect(within(codex).getByText('Checking…')).toBeTruthy();
  expect(within(codex).queryByRole('alert')).toBeNull();
  await check.answer(200, { harness: 'codex', version: '9.9', detected_at: null, features: [] });
  await vi.waitFor(() => expect(within(screen.getByRole('group', { name: 'Codex' })).getByText('version 9.9')).toBeTruthy());
  expect(check.bodies).toEqual([{ fleet: 'zulu', harness: 'codex' }, { fleet: 'zulu', harness: 'codex' }]);
});

test("the nav entry opens that station's page from its fleet's Preferences", async () => {
  const { page, calls } = await seed();
  const { Preferences } = await import('./Preferences');
  page.router.go(`/app/preferences/${encodeURIComponent(AWAY)}/fleet`, `?fleet=${AWAY}`);
  render(<Preferences phone={false} />);
  const link = () => within(screen.getByRole('group', { name: 'Far harbor fleet' })).getByRole('link', { name: 'Harness capabilities' });
  await waitFor(() => expect(link().getAttribute('aria-disabled')).not.toBe('true'));
  fireEvent.click(link());
  await group('Codex');
  expect(page.router.loc.value.path).toBe(`/app/preferences/${encodeURIComponent(AWAY)}/capabilities`);
  expect(calls).toContain(`GET ${RELAY}/harness-capabilities`);
});

test("another station's late list after a switch to this station's fleet of the same key does not land", async () => {
  const { server, page, calls } = await seed(`/app/preferences/${encodeURIComponent(AWAY)}/capabilities?fleet=${AWAY}`);
  const release = server.hold(`${RELAY}/harness-capabilities`);
  const releaseRisks = server.hold(`${RELAY}/risk-acceptance`);
  const { Preferences } = await import('./Preferences');
  render(<Preferences phone={false} />);
  await vi.waitFor(() => expect(calls).toContain(`GET ${RELAY}/harness-capabilities`));

  page.router.go('/app/preferences/zulu/capabilities', '?fleet=zulu');
  await group('Copilot');
  releaseRisks();
  release();
  const store = await import('./capabilities');
  await vi.waitFor(() => expect(store.capabilitiesOf({ key: 'zulu', station: STUDIO })).toBeTruthy());
  await act(async () => {});
  expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Claude', 'Copilot']);
  await vi.waitFor(() => expect(textOf(rowOf(screen.getByRole('group', { name: 'Copilot' })))).toMatch(/^Not accepted/));
});

test("this station's late list after a switch to another station's fleet of the same key does not land", async () => {
  const { server, page, calls } = await seed(`/app/preferences/zulu/capabilities?fleet=zulu`);
  const release = server.hold('/api/v1/harness-capabilities');
  const { Preferences } = await import('./Preferences');
  render(<Preferences phone={false} />);
  await vi.waitFor(() => expect(calls).toContain('GET /api/v1/harness-capabilities'));

  page.router.go(`/app/preferences/${encodeURIComponent(AWAY)}/capabilities`, `?fleet=${AWAY}`);
  await group('Codex');
  release();
  const store = await import('./capabilities');
  await vi.waitFor(() => expect(store.capabilitiesOf({ key: 'zulu' })).toBeTruthy());
  await act(async () => {});
  expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Claude', 'Codex', 'Copilot']);
  await vi.waitFor(() => expect(textOf(rowOf(screen.getByRole('group', { name: 'Copilot' })))).toMatch(/^5 risks accepted/));
});

test("this station's own fleet reads and withdraws here and never asks a station", async () => {
  const { calls, risks } = await seed('/app/ships');
  risks.west = accepted('1.0.99');
  const { HarnessCapabilities } = await import('./HarnessCapabilities');
  render(<HarnessCapabilities fleet={westFleet()} />);
  const copilot = await group('Copilot');
  await vi.waitFor(() => expect(rowOf(copilot)).toBeTruthy());
  expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Claude', 'Copilot']);
  fireEvent.click(within(rowOf(copilot)).getByRole('button', { name: 'Withdraw' }));
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Withdraw' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(calls.filter((c) => c.startsWith('DELETE'))).toEqual(['DELETE /api/v1/fleets/zulu/risk-acceptance/copilot/darwin']);
  expect(calls.filter((c) => c.includes(STUDIO) && /risk|capabilit/.test(c))).toEqual([]);
});
