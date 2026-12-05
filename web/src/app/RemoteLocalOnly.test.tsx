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

test("turns off Copy and the Limits links on another station's standing orders", async () => {
  const server = stubServer();
  server.answers[`${REMOTE}/standing-orders`] = ORDERS;
  // This station's zulu has no judge; the other station's says nothing about it.
  server.answers['/api/v1/harness-capabilities'] = { fleets: [{ key: 'zulu', name: 'Westwind', harnesses: [], judge: { harness: null } }] };
  const page = await boot('/app/routines/standing-orders?fleet=zulu');
  const { StandingOrdersPage } = await import('./StandingOrdersPage');
  const { stationName } = await import('./stations');
  await vi.waitFor(() => expect(stationName(STUDIO)).toBe('Studio'));
  await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
  render(<StandingOrdersPage fleet={{ ...fleet('zulu', 'Far harbor'), station: STUDIO } as never} title />);
  await vi.waitFor(() => expect(screen.getByText('Ships ask first.')).toBeTruthy());

  const { capabilitiesLoaded } = await import('./capabilities');
  await vi.waitFor(() => expect(capabilitiesLoaded.value).toBe(true));
  expect(screen.queryByRole('region', { name: 'Needs the judge' })).toBeNull();
  expect(button('Copy to another fleet').disabled).toBe(true);
  expect(button('Ships ask first.').disabled).toBe(true);
  expect(screen.queryByRole('link', { name: 'Ships ask first.' })).toBeNull();
  expect(screen.getAllByText('Only on Studio itself')).toHaveLength(2);
  fireEvent.click(button('Copy to another fleet'));
  expect(screen.queryByRole('combobox', { name: 'Copy to' })).toBeNull();
  expect(server.sent.filter((r) => r.includes('/copy'))).toEqual([]);
});

test("offers only the fleet's Hold fire on another station's fleet", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.answers[`${REMOTE}/hold-fire`] = { global: { on: false }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  server.answers[`${REMOTE}/hold-fire/on`] = {};
  await boot(`/app/routines?fleet=${AWAY}`);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  const toggle = (name: string) => screen.getByRole('switch', { name }) as HTMLButtonElement;
  await vi.waitFor(() => expect(toggle('Hold fire').disabled).toBe(false));

  expect(toggle('Hold fire, all fleets').disabled).toBe(true);
  expect(screen.getAllByText('Only on Studio itself').length).toBeGreaterThan(0);
  fireEvent.click(toggle('Hold fire, all fleets'));
  fireEvent.click(toggle('Hold fire'));
  await vi.waitFor(() => expect(server.count(`POST ${REMOTE}/hold-fire/on`)).toBe(1));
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

  expect(all().disabled).toBe(true);
  expect(all().getAttribute('aria-checked')).toBe(String(on));
  await vi.waitFor(() => expect(document.querySelector('.holdfire-banner span')?.textContent ?? null).toEqual(said && expect.stringContaining(said)));
});
