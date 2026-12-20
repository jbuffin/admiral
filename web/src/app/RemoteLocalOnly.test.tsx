// Controls on another station's fleet that only that station can use.
import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, expect, onTestFinished, test, vi } from 'vitest';
import { AWAY, boot, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const REMOTE = `/api/v1/stations/${STUDIO}/fleets/zulu`;
const ORDERS = { checks: [], guidance: '', preset: 'work', sentences: [{ field: 'ships', sentence: 'Ships ask first.' }], overridden: [] };
const button = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement;

test("copies another station's standing orders to that station's other fleets, and opens its Limits page from the sentence links", async () => {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor'), fleet('yankee', 'Far reef')];
  server.answers[`${REMOTE}/standing-orders/copy`] = { ...ORDERS, loosens: [] };
  server.answers[`${REMOTE}/standing-orders`] = ORDERS;
  // This station's zulu has no judge; the other station's has one.
  server.answers['/api/v1/harness-capabilities'] = { fleets: [{ key: 'zulu', name: 'Westwind', harnesses: [], judge: { harness: null } }] };
  server.answers[`/api/v1/stations/${STUDIO}/harness-capabilities`] = { fleets: [{ key: 'zulu', name: 'Far harbor', harnesses: [], judge: { harness: 'claude' } }] };
  const page = await boot('/app/routines/standing-orders?fleet=zulu');
  const { StandingOrdersPage } = await import('./StandingOrdersPage');
  const { stationName } = await import('./stations');
  await vi.waitFor(() => expect(stationName(STUDIO)).toBe('Studio'));
  await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
  render(<StandingOrdersPage fleet={{ ...fleet('zulu', 'Far harbor'), station: STUDIO } as never} title />);
  await vi.waitFor(() => expect(screen.getByText('Ships ask first.')).toBeTruthy());

  // This station's list is loaded too, so reading it by mistake would show the judge as missing.
  const { capabilitiesLoadedOf, loadCapabilities } = await import('./capabilities');
  await loadCapabilities();
  await vi.waitFor(() => expect(capabilitiesLoadedOf(STUDIO)).toBe(true));
  expect(screen.queryByRole('region', { name: 'Needs the judge' })).toBeNull();
  expect(button('Copy to another fleet').disabled).toBe(false);
  expect(screen.getByRole('link', { name: 'Ships ask first.' }).getAttribute('href')).toBe(`/app/preferences/${STUDIO}%3Azulu/limits?field=ships&fleet=zulu`);
  expect(screen.queryByText('Only on Studio itself')).toBeNull();

  fireEvent.click(button('Copy to another fleet'));
  const targets = screen.getByRole('combobox', { name: 'Copy to' });
  expect([...targets.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['Far reef']);
  fireEvent.click(button('Copy'));
  const configReads = server.count(`GET /api/v1/stations/${STUDIO}/config`);
  fireEvent.click(button('Replace Far reef’s'));
  await vi.waitFor(() => expect(screen.getByText('Copied to Far reef.')).toBeTruthy());
  expect(server.sent.filter((r) => r.includes('/copy'))).toEqual([`POST ${REMOTE}/standing-orders/copy`]);
  // That station's config is where the target's orders live, so it is read again.
  expect(server.count(`GET /api/v1/stations/${STUDIO}/config`)).toBeGreaterThan(configReads);
});

test("switches the fleet's and the all-fleets Hold fire on another station's fleet at that station", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.answers[`${REMOTE}/hold-fire`] = { global: { on: false }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  server.answers[`${REMOTE}/hold-fire/on`] = {};
  server.answers[`/api/v1/stations/${STUDIO}/hold-fire/on`] = {};
  await boot(`/app/routines?fleet=${AWAY}`);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  const toggle = (name: string) => screen.getByRole('switch', { name }) as HTMLButtonElement;
  await vi.waitFor(() => expect(toggle('Hold fire').disabled).toBe(false));

  expect(toggle('Hold fire, all fleets').disabled).toBe(false);
  expect(screen.queryByText('Only on Studio itself')).toBeNull();
  fireEvent.click(toggle('Hold fire, all fleets'));
  await vi.waitFor(() => expect(server.count(`POST /api/v1/stations/${STUDIO}/hold-fire/on`)).toBe(1));
  // Both switches share one busy flag, so the second waits for the first to settle.
  await vi.waitFor(() => expect(toggle('Hold fire').disabled).toBe(false));
  fireEvent.click(toggle('Hold fire'));
  await vi.waitFor(() => expect(server.count(`POST ${REMOTE}/hold-fire/on`)).toBe(1));
  expect(server.sent.filter((r) => r.startsWith('POST /api/v1/hold-fire'))).toEqual([]);
});

test("turns the all-fleets Hold fire off on another station's fleet at that station", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.answers[`${REMOTE}/hold-fire`] = { on: true, global: { on: true }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  server.answers[`/api/v1/stations/${STUDIO}/hold-fire/off`] = {};
  await boot(`/app/routines?fleet=${AWAY}`);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  const all = () => screen.getByRole('switch', { name: 'Hold fire, all fleets' }) as HTMLButtonElement;
  await vi.waitFor(() => expect(all().getAttribute('aria-checked')).toBe('true'));
  fireEvent.click(all());
  await vi.waitFor(() => expect(server.count(`POST /api/v1/stations/${STUDIO}/hold-fire/off`)).toBe(1));
  expect(server.sent.filter((r) => r.startsWith('POST /api/v1/hold-fire'))).toEqual([]);
});

test.each([
  ['on', true, 'Hold fire is on for all fleets on Studio: routines ask first.'],
  ['off', false, null],
])("on another station's fleet the banner and the all-fleets switch both show that station's hold %s", async (_, on, said) => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.answers[`${REMOTE}/hold-fire`] = { on, global: { on }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  await boot(`/app/routines?fleet=${AWAY}`);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  const all = () => screen.getByRole('switch', { name: 'Hold fire, all fleets' }) as HTMLButtonElement;
  await vi.waitFor(() => expect((screen.getByRole('switch', { name: 'Hold fire' }) as HTMLButtonElement).disabled).toBe(false));

  expect(all().disabled).toBe(false);
  expect(all().getAttribute('aria-checked')).toBe(String(on));
  await vi.waitFor(() => expect(document.querySelector('.holdfire-banner span')?.textContent ?? null).toEqual(said && expect.stringContaining(said)));
});
