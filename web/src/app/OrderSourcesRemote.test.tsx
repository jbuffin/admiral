// Plugin sources of another station's fleet are read and changed on that station, never on this one.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Source } from './api';
import { fleets, remoteConfigs } from './fleets';
import { OrderSources } from './OrderSources';
import { UNCHANGED } from './sourceSettings';
import { STUDIO } from './testStations';

const far = { key: 'zulu', name: 'Far harbor', color: '#aa3366', ink: '#fff', station: STUDIO } as unknown as Fleet;
const reef = { key: 'yankee', name: 'Far reef', color: '#2a9d8f', ink: '#fff', station: STUDIO } as unknown as Fleet;
const home = [
  { key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff' },
  { key: 'alpha', name: 'Homeport', color: '#993366', ink: '#fff' },
] as unknown as Fleet[];
const plugin = (key: string, over: Partial<Source> = {}): Source => ({ key, name: key, plugin: key, fleet: 'zulu', icon_url: '', has_schema: false, views: [], state: 'ok', error: null, warnings: [], ...over });

const RELAY = `/api/v1/stations/${STUDIO}`;
const SCHEMA = {
  properties: {
    token: { type: 'string', format: 'password', title: 'Token' },
    hosts: { type: 'array', items: { type: 'string', format: 'password' }, title: 'Hosts' },
    region: { type: 'string', title: 'Region' },
  },
};
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

let sources: Source[];
let sent: string[];
let bodies: Record<string, unknown[]>;
let restarted: boolean;
let readsAfterRestart: number;

beforeEach(() => {
  sources = [plugin('farplug', { has_schema: true })];
  sent = [];
  bodies = {};
  restarted = false;
  readsAfterRestart = 0;
  fleets.value = home;
  remoteConfigs.value = { [STUDIO]: [far, reef] };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      sent.push(`${method} ${path}`);
      if (init?.body) (bodies[`${method} ${path}`] ??= []).push(JSON.parse(String(init.body)));
      if (path === `${RELAY}/plugins`) return json([{ name: 'github', description: '', icon_url: '', valid: true, error: '' }, { name: 'farplug', description: '', icon_url: '', valid: true, error: '' }]);
      if (method === 'GET' && path === `${RELAY}/sources`) {
        if (!restarted) return json(sources);
        // The first read after Restart still shows the runner starting; later reads show it settled.
        return json(sources.map((s) => ({ ...s, state: readsAfterRestart++ === 0 ? 'starting' : 'ok' })));
      }
      if (path === `${RELAY}/sources/farplug/schema`) return json(SCHEMA);
      if (path === `${RELAY}/sources/farplug/settings`) return json({ name: 'Far plug', settings: { token: UNCHANGED, hosts: [UNCHANGED, 'b.example'], region: 'eu' } });
      if (method === 'POST' && path === `${RELAY}/sources`) {
        const body = JSON.parse(String(init!.body)) as { plugin: string; fleet: string };
        sources = [...sources, plugin(`${body.plugin}-2`, { plugin: body.plugin, fleet: body.fleet })];
        return json(sources.at(-1));
      }
      if (method === 'POST' && path === `${RELAY}/sources/farplug/restart`) {
        restarted = true;
        return json({});
      }
      if (method === 'PUT' && path.startsWith(`${RELAY}/sources/`)) {
        const key = path.split('/').at(-1);
        sources = sources.map((s) => (s.key === key ? { ...s, ...(JSON.parse(String(init!.body)) as Partial<Source>) } : s));
        return json(sources.find((s) => s.key === key));
      }
      if (method === 'DELETE' && path === `${RELAY}/sources/farplug`) {
        sources = [];
        return new Response(null, { status: 204 });
      }
      return json({ error: 'not a route of this test' }, 404);
    }),
  );
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  remoteConfigs.value = {};
});

const strays = () => sent.filter((r) => /\/api\/v1\/(sources|plugins)/.test(r));
const card = (name: string) => screen.getByRole('region', { name });

test("a plugin source's icon loads from its station, and a foreign icon URL renders no image", async () => {
  sources = [plugin('farplug', { icon_url: '/api/plugins/farplug/icon' }), plugin('evil', { icon_url: 'https://attacker.example/p.png' })];
  const { container } = render(<OrderSources fleet={far} />);
  await screen.findByRole('region', { name: 'evil' });
  const imgs = [...container.querySelectorAll('img')].map((i) => i.getAttribute('src'));
  expect(imgs).toEqual([`${RELAY}/plugins/farplug/icon`]);
  expect(strays()).toEqual([]);
});

test('a masked secret, one inside a list too, goes back to the station unchanged on a save', async () => {
  render(<OrderSources fleet={far} />);
  const region = (await screen.findByLabelText('Region')) as HTMLInputElement;
  await waitFor(() => expect(region.value).toBe('eu'));
  fireEvent.input(region, { target: { value: 'us' } });
  fireEvent.click(within(card('farplug')).getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(bodies[`PUT ${RELAY}/sources/farplug`]).toEqual([{ name: 'Far plug', settings: { token: UNCHANGED, hosts: [UNCHANGED, 'b.example'], region: 'us' } }]));
  expect(sent).toContain(`GET ${RELAY}/sources/farplug/schema`);
  expect(strays()).toEqual([]);
});

test("Move to fleet lists the station's other fleets, not this station's, and moves the source there", async () => {
  render(<OrderSources fleet={far} />);
  await screen.findByRole('region', { name: 'farplug' });
  const move = card('farplug').querySelector('select') as HTMLSelectElement;
  expect([...move.options].map((o) => o.textContent)).toEqual(['Far reef']);
  fireEvent.click(within(card('farplug')).getByRole('button', { name: 'Move' }));
  await waitFor(() => expect(bodies[`PUT ${RELAY}/sources/farplug`]).toEqual([{ fleet: 'yankee' }]));
  await waitFor(() => expect(screen.queryByRole('region', { name: 'farplug' })).toBeNull());
  expect(strays()).toEqual([]);
});

test("Add source offers the station's plugins and adds the pick to the station's fleet", async () => {
  render(<OrderSources fleet={far} />);
  await screen.findByRole('region', { name: 'farplug' });
  fireEvent.click(screen.getByRole('button', { name: 'Add source' }));
  const group = await screen.findByRole('group', { name: 'Add source' });
  await waitFor(() => expect(within(group).getAllByRole('option').map((o) => o.textContent)).toEqual(['farplug']));
  fireEvent.click(within(group).getByRole('button', { name: 'Add to Far harbor' }));
  await screen.findByRole('region', { name: 'farplug-2' });
  expect(bodies[`POST ${RELAY}/sources`]).toEqual([{ plugin: 'farplug', fleet: 'zulu' }]);
  expect(strays()).toEqual([]);
});

test('Remove deletes the source on the station', async () => {
  render(<OrderSources fleet={far} />);
  await screen.findByRole('region', { name: 'farplug' });
  const open = within(card('farplug')).getByRole('button', { name: 'Remove' });
  await waitFor(() => expect(open.hasAttribute('disabled')).toBe(false));
  fireEvent.click(open);
  const confirm = await screen.findByRole('group', { name: 'Remove farplug' });
  const yes = within(confirm).getByRole('button', { name: 'Remove source' });
  await waitFor(() => expect(yes.hasAttribute('disabled')).toBe(false));
  fireEvent.click(yes);
  await waitFor(() => expect(sent).toContain(`DELETE ${RELAY}/sources/farplug`));
  await waitFor(() => expect(screen.queryByRole('region', { name: 'farplug' })).toBeNull());
  expect(strays()).toEqual([]);
});

test("Restart restarts the source on the station and follows its state there until it settles", async () => {
  render(<OrderSources fleet={far} />);
  await screen.findByRole('region', { name: 'farplug' });
  await waitFor(() => expect((screen.getByLabelText('Region') as HTMLInputElement).value).toBe('eu'));
  const restart = within(card('farplug')).getByRole('button', { name: 'Restart' });
  await waitFor(() => expect(restart.hasAttribute('disabled')).toBe(false));
  vi.useFakeTimers();
  fireEvent.click(restart);
  // The poll waits on the clock; step it until the station has been read as settled twice.
  for (let i = 0; i < 5; i++) await act(async () => void (await vi.advanceTimersByTimeAsync(500)));
  expect(sent.filter((r) => r === `POST ${RELAY}/sources/farplug/restart`)).toHaveLength(1);
  expect(within(card('farplug')).getByText('plugin · ok')).toBeTruthy();
  expect(strays()).toEqual([]);
});
