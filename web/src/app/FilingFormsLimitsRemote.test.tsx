// Limits links and the Reload after a conflict in the standing-order forms, on another station's fleet and on this one's.
import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, expect, test, vi } from 'vitest';
import { AWAY, boot, fleet, GONE, reachedStudio, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const RELAY = `/api/v1/stations/${STUDIO}`;
const LIMITS = `/app/preferences/${STUDIO}%3Azulu/limits`;
const ORDERS = { checks: [], guidance: '', preset: 'work', sentences: [{ field: 'ships', sentence: 'Ships ask first.' }], overridden: [] };
const DRAFT = {
  draft: { limits: { ceilings: { wall: 1440 } }, checks: ['Run the tests'], guidance: '' },
  sentences: [],
  changes: [{ field: 'ceilings.wall', sentence: 'Ships run for a day' }],
  loosens: [],
  problems: [],
};
const away = { ...fleet('zulu', 'Far harbor'), station: STUDIO } as never;

type Server = ReturnType<typeof stubServer>;

/** Answers one request with a status the stub's own tables can't give for it. */
function refuse(server: Server, request: string, status: number, error: string) {
  const stubbed = globalThis.fetch;
  vi.stubGlobal('fetch', (url: string, init: RequestInit = {}) => {
    const path = new URL(String(url), 'http://admiral.test').pathname;
    if (`${init.method ?? 'GET'} ${path}` !== request) return stubbed(url, init);
    server.sent.push(request);
    return Promise.resolve(new Response(JSON.stringify({ error }), { status, headers: { 'Content-Type': 'application/json' } }));
  });
}

async function setup(url: string, offline?: typeof GONE) {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { limits: { ceilings: { wall: 60 } } })];
  server.answers[`${RELAY}/fleets/zulu/standing-orders/draft`] = DRAFT;
  server.answers[`${RELAY}/fleets/zulu/standing-orders`] = ORDERS;
  const page = await boot(url, { offline });
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  return { server, page };
}

async function drafted() {
  const { NewStandingOrder } = await import('./FilingForms');
  render(<NewStandingOrder fleet={away} shown={{ checks: [], guidance: '' }} unsaved={false} onFiled={() => {}} />);
  fireEvent.input(screen.getByRole('textbox', { name: 'New standing order' }), { target: { value: 'run for a day' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }));
  return screen.findByRole<HTMLButtonElement>('button', { name: /^Confirm/ });
}

test("opens another station's fleet Limits page from the draft review, keeping that fleet", async () => {
  const { page } = await setup(`/app/routines/standing-orders?fleet=${AWAY}`);
  await drafted();
  const link = screen.getByRole('link', { name: 'open the Limits page' });
  expect(link.getAttribute('href')).toBe(`${LIMITS}?fleet=${encodeURIComponent(AWAY)}`);
  fireEvent.click(link);
  expect(page.router.loc.value).toEqual({ path: LIMITS, search: `?fleet=${encodeURIComponent(AWAY)}` });
  expect(link.getAttribute('href')).toBe(page.router.loc.value.path + page.router.loc.value.search);
});

test("opens another station's fleet Limits page from the plain form, keeping that fleet", async () => {
  const { server, page } = await setup(`/app/routines/standing-orders?fleet=${AWAY}`);
  refuse(server, `POST ${RELAY}/fleets/zulu/standing-orders/draft`, 409, 'Drafting is off');
  const { NewStandingOrder } = await import('./FilingForms');
  render(<NewStandingOrder fleet={away} shown={{ checks: [], guidance: '' }} unsaved={false} onFiled={() => {}} />);
  fireEvent.input(screen.getByRole('textbox', { name: 'New standing order' }), { target: { value: 'run for a day' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }));
  fireEvent.click(await screen.findByRole('radio', { name: "It's a Limit" }));
  const link = screen.getByRole('link', { name: 'Open Limits' });
  expect(link.getAttribute('href')).toBe(`${LIMITS}?fleet=${encodeURIComponent(AWAY)}`);
  expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
  fireEvent.click(link);
  expect(page.router.loc.value).toEqual({ path: LIMITS, search: `?fleet=${encodeURIComponent(AWAY)}` });
  expect(link.getAttribute('href')).toBe(page.router.loc.value.path + page.router.loc.value.search);
});

test("opens another station's fleet Limits page from a standing-orders sentence, keeping that fleet", async () => {
  const { page } = await setup(`/app/routines/standing-orders?fleet=${AWAY}`);
  const { StandingOrdersPage } = await import('./StandingOrdersPage');
  render(<StandingOrdersPage fleet={away} title />);
  const link = await screen.findByRole('link', { name: 'Ships ask first.' });
  expect(link.getAttribute('href')).toBe(`${LIMITS}?field=ships&fleet=${encodeURIComponent(AWAY)}`);
  fireEvent.click(link);
  expect(page.router.loc.value).toEqual({ path: LIMITS, search: `?field=ships&fleet=${encodeURIComponent(AWAY)}` });
  expect(link.getAttribute('href')).toBe(page.router.loc.value.path + page.router.loc.value.search);
});

test.each([
  ['is offline', /Studio is offline/, GONE, {}],
  ['needs an update', /Studio needs an update for this/, undefined, { missing: ['fleet-relay'] }],
])("keeps the Limits links off, saying so, while the station %s", async (_, said, offline, extra) => {
  const server = stubServer();
  server.stations = [studio(extra)];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  server.answers[`${RELAY}/fleets/zulu/standing-orders`] = ORDERS;
  // An offline station's orders are never asked for, so that row loses the station after the load.
  const page = await boot(`/app/routines/standing-orders?fleet=${AWAY}`);
  const { StandingOrdersPage } = await import('./StandingOrdersPage');
  render(<StandingOrdersPage fleet={away} title />);
  await vi.waitFor(() => expect(screen.getByText('Ships ask first.')).toBeTruthy());
  if (offline) await act(async () => void (page.link.offline.value = offline));
  expect(screen.queryByRole('link', { name: 'Ships ask first.' })).toBeNull();
  await vi.waitFor(() => expect(screen.getAllByText(said).length).toBeGreaterThan(0));
  expect(screen.queryByText(/Only on Studio itself/)).toBeNull();
});

test.each([
  ['is offline', /Studio is offline/, GONE, {}],
  ['needs an update', /Studio needs an update for this/, undefined, { missing: ['fleet-relay'] }],
])("keeps the filing forms' Limits links off, saying so, while the station %s", async (_, said, offline, extra) => {
  const server = stubServer();
  server.stations = [studio(extra)];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  server.answers[`${RELAY}/fleets/zulu/standing-orders/draft`] = DRAFT;
  await boot(`/app/routines/standing-orders?fleet=${AWAY}`, { offline });
  await drafted();
  expect(screen.queryByRole('link', { name: 'open the Limits page' })).toBeNull();
  await vi.waitFor(() => expect(screen.getAllByText(said).length).toBeGreaterThan(0));
  cleanup();
  refuse(server, `POST ${RELAY}/fleets/zulu/standing-orders/draft`, 409, 'Drafting is off');
  const { NewStandingOrder } = await import('./FilingForms');
  render(<NewStandingOrder fleet={away} shown={{ checks: [], guidance: '' }} unsaved={false} onFiled={() => {}} />);
  fireEvent.input(screen.getByRole('textbox', { name: 'New standing order' }), { target: { value: 'run for a day' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }));
  fireEvent.click(await screen.findByRole('radio', { name: "It's a Limit" }));
  expect(screen.queryByRole('link', { name: 'Open Limits' })).toBeNull();
  expect(screen.getAllByText(said).length).toBeGreaterThan(0);
});

test("a conflict on another station's fleet Limits offers Reload, which rereads that station's config", async () => {
  const { server, page } = await setup(`/app/routines/standing-orders?fleet=${AWAY}`);
  const here = page.fleets.fleets.value;
  const local = server.count('GET /api/v1/config');
  refuse(server, `PUT ${RELAY}/fleets/zulu`, 409, 'conflict: the config file changed');
  fireEvent.click(await drafted());
  const reload = await screen.findByRole('button', { name: 'Reload' });
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { limits: { ceilings: { wall: 90 } } })];
  const reads = server.count(`GET ${RELAY}/config`);
  fireEvent.click(reload);
  await vi.waitFor(() => expect(server.count(`GET ${RELAY}/config`)).toBeGreaterThan(reads));
  await vi.waitFor(() => expect(page.fleets.remoteConfigs.value[STUDIO]?.find((f) => f.key === 'zulu')?.limits).toEqual({ ceilings: { wall: 90 } }));
  await vi.waitFor(() => expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull());
  expect(server.count('GET /api/v1/config')).toBe(local);
  expect(page.fleets.fleets.value).toBe(here);
});

test("a conflict saving another station's orders offers the same Reload", async () => {
  const { server } = await setup(`/app/routines/standing-orders?fleet=${AWAY}`);
  const local = server.count('GET /api/v1/config');
  refuse(server, `PUT ${RELAY}/fleets/zulu/standing-orders`, 409, 'conflict: the config file changed');
  fireEvent.click(await drafted());
  const reload = await screen.findByRole('button', { name: 'Reload' });
  const reads = server.count(`GET ${RELAY}/config`);
  fireEvent.click(reload);
  await vi.waitFor(() => expect(server.count(`GET ${RELAY}/config`)).toBeGreaterThan(reads));
  expect(server.count('GET /api/v1/config')).toBe(local);
});

test("a conflict on this station's fleet Limits still rereads this station's config on Reload", async () => {
  const { server } = await setup('/app/routines/standing-orders?fleet=zulu');
  server.answers['/api/v1/fleets/zulu/standing-orders/draft'] = DRAFT;
  server.answers['/api/v1/fleets/zulu/standing-orders'] = ORDERS;
  refuse(server, 'PUT /api/v1/fleets/zulu', 409, 'conflict: the config file changed');
  const { NewStandingOrder } = await import('./FilingForms');
  render(<NewStandingOrder fleet={fleet('zulu', 'Westwind') as never} shown={{ checks: [], guidance: '' }} unsaved={false} onFiled={() => {}} />);
  fireEvent.input(screen.getByRole('textbox', { name: 'New standing order' }), { target: { value: 'run for a day' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }));
  fireEvent.click(await screen.findByRole('button', { name: /^Confirm/ }));
  const reload = await screen.findByRole('button', { name: 'Reload' });
  const reads = server.count('GET /api/v1/config');
  fireEvent.click(reload);
  await vi.waitFor(() => expect(server.count('GET /api/v1/config')).toBeGreaterThan(reads));
  expect(reachedStudio(server)).toEqual([]);
});
