import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, FleetCapabilities, HarnessCapabilities as Harness, RiskAcceptanceEntry, Ship } from './api';
import { capabilities, capabilitiesFailed, capabilitiesLoaded, checkErrors, checking } from './capabilities';
import { fleets } from './fleets';
import { HarnessCapabilities } from './HarnessCapabilities';
import { ALL_IDS, COPILOT_RISKS, jsonOf, putMergeToken, riskEntry } from './riskFixtures';
import { day } from './RiskSheet';
import { thisStation } from './shipAddress';
import { ships } from './shipsLink';

// Settings → Harness capabilities: the Accepted risks rows under Codex and Copilot.
const harness = (name: string): Harness => ({ harness: name, version: '', detected_at: null, features: [] }) as Harness;
const fleet = { key: 'zulu', name: 'Zulu' } as Fleet;
const caps: FleetCapabilities[] = [{ key: 'zulu', name: 'Zulu', harnesses: [harness('claude'), harness('codex'), harness('copilot')], judge: { harness: null, reason: '' } }];

const ACCEPTED_AT = '2026-12-09T15:00:00Z';
const accepted = (over: Partial<RiskAcceptanceEntry> = {}) => riskEntry({ record: { ids: ALL_IDS, version: '1.0.126', date: ACCEPTED_AT }, counts: true, ...over });

interface World {
  platform: string;
  entries: RiskAcceptanceEntry[];
  withdraw: () => Response;
}
interface Sent {
  method: string;
  path: string;
  token: string | null;
  body: unknown;
}
let world: World;
let sent: Sent[];
let unmount: () => void;

const ship = (over: Partial<Ship>): Ship => ({ fleet: 'zulu', harness: 'copilot', status: 'underway', ...over }) as Ship;

beforeEach(() => {
  unmount = putMergeToken();
  world = { platform: 'darwin', entries: [accepted()], withdraw: () => jsonOf(riskEntry()) };
  sent = [];
  capabilities.value = [];
  capabilitiesLoaded.value = false;
  capabilitiesFailed.value = false;
  checking.value = {};
  checkErrors.value = {};
  fleets.value = [{ key: 'zulu', name: 'Zulu', color: '#123456' }] as never;
  thisStation.value = 'here';
  ships.value = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      sent.push({ method, path, token: new Headers(init.headers).get('X-Admiral-Merge-Token'), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (path === '/api/v1/risk-acceptance') return jsonOf({ platform: world.platform, entries: world.entries });
      if (path === '/api/v1/risk-acceptance?fleet=zulu') return jsonOf({ platform: world.platform, entries: world.entries.filter((e) => e.fleet === 'zulu') });
      if (/^\/api\/v1\/fleets\/zulu\/risk-acceptance\/[^/]+\/[^/]+$/.test(path)) {
        if (method === 'DELETE') {
          const r = world.withdraw();
          if (r.ok) world.entries = world.entries.map((e) => (e.harness === 'copilot' && e.platform === 'darwin' ? riskEntry({ platform: e.platform }) : e));
          return r;
        }
        if (method === 'POST') {
          world.entries = world.entries.map((e) => (e.harness === 'copilot' && e.platform === 'darwin' ? accepted() : e));
          return jsonOf(accepted());
        }
      }
      if (path.endsWith('/harness-capabilities')) return jsonOf({ fleets: caps });
      return jsonOf({ fleets: [] });
    }),
  );
});
afterEach(() => {
  unmount();
  cleanup();
  ships.value = [];
  thisStation.value = '';
  fleets.value = [];
  vi.unstubAllGlobals();
});

const box = (name: string) => screen.getByRole('group', { name });
const rowOf = (name: string) => [...box(name).querySelectorAll('li')].find((li) => /accepted/i.test(li.textContent ?? '')) as HTMLElement | undefined;
const textOf = (li: HTMLElement) => {
  const c = li.cloneNode(true) as HTMLElement;
  c.querySelectorAll('button').forEach((b) => b.remove());
  return (c.textContent ?? '').replace(/\s+/g, ' ').trim();
};
const ready = async () => {
  render(<HarnessCapabilities fleet={fleet} />);
  await screen.findByRole('group', { name: 'Copilot' });
  await waitFor(() => expect(rowOf('Copilot')).toBeTruthy());
};
const deletes = () => sent.filter((s) => s.method === 'DELETE');
const posts = () => sent.filter((s) => s.method === 'POST');
const button = (scope: HTMLElement, name: string) => within(scope).queryByRole('button', { name });

test('an accepted Copilot entry reads the count, date, version and running ships, with Show and Withdraw and no Review and accept', async () => {
  ships.value = [ship({}), ship({ status: 'needs_you', station: 'here' })];
  await ready();
  const li = rowOf('Copilot')!;
  expect(textOf(li)).toBe(`5 risks accepted ${day(ACCEPTED_AT)} on Copilot 1.0.126 · 2 ships running`);
  expect(button(li, 'Show')).toBeTruthy();
  expect(button(li, 'Withdraw')).toBeTruthy();
  expect(button(li, 'Review and accept')).toBeNull();
  expect(within(box('Copilot')).getByRole('heading', { name: 'Accepted risks' })).toBeTruthy();
});

test('Show lists the accepted risks\' titles inline and the button then reads Hide', async () => {
  await ready();
  const li = rowOf('Copilot')!;
  for (const r of COPILOT_RISKS) expect(li.textContent).not.toContain(r.title);
  fireEvent.click(button(li, 'Show')!);
  for (const r of COPILOT_RISKS) expect(rowOf('Copilot')!.textContent).toContain(r.title);
  fireEvent.click(button(rowOf('Copilot')!, 'Hide')!);
  expect(rowOf('Copilot')!.textContent).not.toContain(COPILOT_RISKS[0].title);
});

test('only underway and needs-you ships of this station, fleet and harness count as running', async () => {
  ships.value = [
    ship({}),
    ship({ status: 'needs_you' }),
    ship({ status: 'moored' }),
    ship({ status: 'anchored' }),
    ship({ status: 'sailing_off' }),
    ship({ harness: 'codex' }),
    ship({ fleet: 'other' }),
    ship({ station: 'elsewhere' }),
  ];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toMatch(/· 2 ships running$/);
});

test('zero ships running drops the "ships running" part', async () => {
  await ready();
  const text = textOf(rowOf('Copilot')!);
  expect(text).toBe(`5 risks accepted ${day(ACCEPTED_AT)} on Copilot 1.0.126`);
  expect(text).not.toContain('running');
});

test('a not-accepted entry reads "Not accepted. Asks at the first launch on the Mac." with Review and accept only', async () => {
  world.entries = [riskEntry()];
  await ready();
  const li = rowOf('Copilot')!;
  expect(textOf(li)).toBe('Not accepted. Asks at the first launch on the Mac.');
  expect(button(li, 'Review and accept')).toBeTruthy();
  expect(button(li, 'Withdraw')).toBeNull();
  expect(button(li, 'Show')).toBeNull();
});

test('on a Windows station the row says Windows', async () => {
  world.platform = 'windows';
  world.entries = [accepted({ platform: 'darwin' }), riskEntry({ platform: 'windows' })];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toBe('Not accepted. Asks at the first launch on Windows.');
});

test('Review and accept opens the Accept sheet with an "Accept" button and no held-launch wording, and accepting refreshes the row to accepted', async () => {
  world.entries = [riskEntry()];
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Review and accept')!);
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  await within(dialog).findByRole('list');
  expect(within(dialog).getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Accept']);
  expect(dialog.textContent).not.toMatch(/held/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await waitFor(() => expect(textOf(rowOf('Copilot')!)).toBe(`5 risks accepted ${day(ACCEPTED_AT)} on Copilot 1.0.126`));
  expect(posts()).toEqual([{ method: 'POST', path: '/api/v1/fleets/zulu/risk-acceptance/copilot/darwin', token: 'fake-merge-token', body: { ids: ALL_IDS } }]);
  expect(button(rowOf('Copilot')!, 'Review and accept')).toBeNull();
});

test('Withdraw asks first: it names the running count and that they keep running, and sends nothing until confirmed', async () => {
  ships.value = [ship({}), ship({ status: 'needs_you' })];
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog', { name: 'Withdraw Copilot on the Mac?' });
  expect(dialog.textContent).toContain('2 Copilot ships are running under it on the Mac. They keep running.');
  expect(dialog.textContent).toContain('New launches and resumes on Copilot will ask you to accept again. Unattended launches go to your Inbox.');
  expect(dialog.textContent).not.toContain('crew boats');
  expect(within(dialog).getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Withdraw']);
  expect(deletes()).toEqual([]);
});

test('with no ships running the confirm says none are running', async () => {
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog', { name: 'Withdraw Copilot on the Mac?' });
  expect(dialog.textContent).toContain('No Copilot ships are running on the Mac.');
  expect(dialog.textContent).not.toContain('keep running');
});

test('confirming sends DELETE with the merge token, closes the sheet, and the row goes to not accepted', async () => {
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Withdraw' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(deletes()).toEqual([{ method: 'DELETE', path: '/api/v1/fleets/zulu/risk-acceptance/copilot/darwin', token: 'fake-merge-token', body: undefined }]);
  await waitFor(() => expect(textOf(rowOf('Copilot')!)).toBe('Not accepted. Asks at the first launch on the Mac.'));
});

test('Cancel closes the confirm and sends nothing', async () => {
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(deletes()).toEqual([]);
  expect(textOf(rowOf('Copilot')!)).toContain('risks accepted');
});

test.each([
  [403, "merging needs the shell's merge token"],
  [409, 'withdraw this on the station that runs the ship'],
])('a withdraw answered %i shows the server\'s error in the sheet, keeps it open and leaves the row accepted', async (status, error) => {
  world.withdraw = () => jsonOf({ error }, status);
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Withdraw' }));
  expect((await within(dialog).findByRole('alert')).textContent).toBe(error);
  expect(screen.getByRole('dialog')).toBeTruthy();
  expect(textOf(rowOf('Copilot')!)).toContain('risks accepted');
});

test('a network error on Withdraw shows its message in the sheet', async () => {
  world.withdraw = () => {
    throw new TypeError('Load failed');
  };
  await ready();
  fireEvent.click(button(rowOf('Copilot')!, 'Withdraw')!);
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Withdraw' }));
  expect((await within(dialog).findByRole('alert')).textContent).toBe('Load failed');
});

test('Codex gets its own row; Claude\'s box has no Accepted risks section', async () => {
  world.entries = [riskEntry({ harness: 'codex', risks: COPILOT_RISKS.slice(0, 2) }), accepted()];
  await ready();
  expect(textOf(rowOf('Codex')!)).toBe('Not accepted. Asks at the first launch on the Mac.');
  expect(within(box('Claude')).queryByRole('heading', { name: 'Accepted risks' })).toBeNull();
  expect(box('Claude').textContent).not.toMatch(/accepted/i);
});

test('a Windows entry on a Mac station shows no row', async () => {
  world.entries = [riskEntry({ platform: 'windows' }), accepted()];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toBe(`5 risks accepted ${day(ACCEPTED_AT)} on Copilot 1.0.126`);
  expect(within(box('Copilot')).getAllByRole('listitem').filter((li) => /accepted/i.test(li.textContent ?? ''))).toHaveLength(1);
  expect(box('Copilot').textContent).not.toContain('Windows');
});

test('a Linux station shows no Accepted risks section', async () => {
  world.platform = 'linux';
  world.entries = [accepted(), riskEntry({ platform: 'windows' })];
  let read!: () => void;
  const answered = new Promise<void>((resolve) => (read = resolve));
  const stub = globalThis.fetch;
  vi.stubGlobal('fetch', async (path: string, init?: RequestInit) => {
    const res = await stub(path, init);
    if (path !== '/api/v1/risk-acceptance') return res;
    const text = res.text.bind(res);
    res.text = async () => {
      const body = await text();
      read();
      return body;
    };
    return res;
  });
  render(<HarnessCapabilities fleet={fleet} />);
  await screen.findByRole('group', { name: 'Copilot' });
  await act(async () => {
    await answered;
  });
  expect(screen.queryByRole('heading', { name: 'Accepted risks' })).toBeNull();
});

test('a record that holds an id the list dropped counts only the current ids, and Show lists only their titles', async () => {
  const current = COPILOT_RISKS.filter((r) => r.id !== 'guard-unchecked');
  world.entries = [accepted({ risks: current })];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toBe(`4 risks accepted ${day(ACCEPTED_AT)} on Copilot 1.0.126`);
  fireEvent.click(button(rowOf('Copilot')!, 'Show')!);
  expect(rowOf('Copilot')!.textContent).not.toContain('The permission guard is not checked');
  expect(rowOf('Copilot')!.textContent).toContain('A role is only a label');
});

test('an empty recorded version leaves the version out, with no dangling "on Copilot ·"', async () => {
  world.entries = [accepted({ record: { ids: ALL_IDS, version: '', date: ACCEPTED_AT } })];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toBe(`5 risks accepted ${day(ACCEPTED_AT)} on Copilot`);
});

test('a record that no longer counts offers Review and accept', async () => {
  const older = ALL_IDS.slice(0, 4);
  world.entries = [riskEntry({ record: { ids: older, version: '1.0.120', date: ACCEPTED_AT }, counts: false, new: ['role-is-label'] })];
  await ready();
  expect(textOf(rowOf('Copilot')!)).toBe(`Not accepted: Admiral has found 1 more risk since ${day(ACCEPTED_AT)}. Asks at the next launch on the Mac.`);
  expect(button(rowOf('Copilot')!, 'Review and accept')).toBeTruthy();
});
