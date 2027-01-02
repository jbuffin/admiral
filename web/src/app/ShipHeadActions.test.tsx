import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import type { Editors } from './OpenInVSCode';
import { loadStation, thisStation } from './shipAddress';
import { ShipHeadActions } from './ShipHeadActions';
import { offline } from './shipsLink';
import { loadStations } from './stations';
import { SELF, STUDIO, stubStations } from './testStations';

afterEach(async () => {
  // The station list outlives a test and test order is shuffled, so one that needs an update would gate a later test.
  stubStations({});
  await loadStations();
  offline.value = {};
  thisStation.value = '';
  vi.unstubAllGlobals();
});

// A session of its own per ship: a confirmed Stop leaves its pending spinner behind for a while, and it must not rename Stop ship in later tests.
let sessions = 0;
const ship = (over: Partial<Ship> = {}) => ({ session: `s-${++sessions}`, name: 'Zulu', status: 'underway', dir: '/Users/me/repo', crew: [], ...over }) as Ship;
const here: Editors = { local: true, vscode: { installed: true } };

function stub() {
  const posts: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init?: RequestInit) => {
    if (init?.method === 'POST') posts.push(path);
    return new Response('{}', { status: 200 });
  }));
  return posts;
}

const view = (s: Ship, o: { phone?: boolean; editors?: Editors | null; wake?: () => void; waking?: boolean } = {}) =>
  render(<ShipHeadActions ship={s} editors={o.editors === undefined ? here : o.editors} phone={o.phone ?? true} wake={o.wake ?? (() => {})} waking={o.waking ?? false} />);
const trigger = () => screen.getByRole('button', { name: 'More actions' });
const items = () => screen.getAllByRole('menuitem').map((i) => i.textContent?.trim());
const menu = () => {
  fireEvent.click(trigger());
  return screen.getByRole('menu', { name: 'More actions' });
};

test('on the phone a live ship has one More actions menu and no action buttons in the head', () => {
  view(ship());
  expect(trigger().getAttribute('aria-haspopup')).toBe('menu');
  expect(trigger().textContent).toContain('⋯');
  for (const name of ['Return to port', 'Hand to Commodore', 'Open in VS Code', 'Stop ship']) expect(screen.queryByRole('button', { name })).toBeNull();
  expect(screen.queryByRole('menu')).toBeNull();
});

test('the menu of a live ship lists Return to port, Hand to Commodore, Open in VS Code and Stop ship in that order', () => {
  view(ship());
  menu();
  expect(items()).toEqual(['Return to port', 'Hand to Commodore', 'Open in VS Code', 'Stop ship']);
});

test('a ship that carries PRs is not offered Return to port', () => {
  view(ship({ carries_prs: true }));
  menu();
  expect(items()).toEqual(['Hand to Commodore', 'Open in VS Code', 'Stop ship']);
});

test('an anchored ship is offered neither Return to port nor Hand to Commodore', () => {
  view(ship({ status: 'anchored' }));
  menu();
  expect(items()).toEqual(['Open in VS Code', 'Stop ship']);
});

test('a ship with no folder has no Open in VS Code item', () => {
  view(ship({ dir: '' }));
  menu();
  expect(items()).toEqual(['Return to port', 'Hand to Commodore', 'Stop ship']);
});

test('a moored ship offers Wake, Open in VS Code and Stop ship', () => {
  view(ship({ status: 'moored' }));
  menu();
  expect(items()).toEqual(['Wake', 'Open in VS Code', 'Stop ship']);
});

test('choosing Wake wakes the ship and closes the menu', () => {
  const wake = vi.fn();
  view(ship({ status: 'moored' }), { wake });
  menu();
  fireEvent.click(screen.getByRole('menuitem', { name: 'Wake' }));
  expect(wake).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole('menu')).toBeNull();
});

test('the trigger shows busy while the ship wakes', () => {
  view(ship({ status: 'moored' }), { waking: true });
  expect(trigger().getAttribute('aria-busy')).toBe('true');
});

test('choosing Stop ship closes the menu and asks first, and nothing is stopped until it is confirmed', async () => {
  const posts = stub();
  const s = ship();
  view(s);
  menu();
  fireEvent.click(screen.getByRole('menuitem', { name: 'Stop ship' }));
  const dialog = await screen.findByRole('dialog', { name: 'Stop ship' });
  expect(screen.queryByRole('menu')).toBeNull();
  expect(dialog.textContent).toContain('Stop Zulu? Its harness and crew end now.');
  expect(posts).toEqual([]);

  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(posts).toEqual([]);

  menu();
  fireEvent.click(screen.getByRole('menuitem', { name: 'Stop ship' }));
  fireEvent.click(within(await screen.findByRole('dialog', { name: 'Stop ship' })).getByRole('button', { name: 'Stop ship' }));
  await waitFor(() => expect(posts).toEqual([`/api/v1/ships/${s.session}/stop`]));
});

test('choosing Hand to Commodore closes the menu and opens its confirmation', async () => {
  const posts = stub();
  view(ship());
  menu();
  fireEvent.click(screen.getByRole('menuitem', { name: 'Hand to Commodore' }));
  expect(await screen.findByRole('dialog', { name: 'Hand to Commodore' })).toBeTruthy();
  expect(screen.queryByRole('menu')).toBeNull();
  expect(posts).toEqual([]);
});

test('a refused Hand to Commodore is a disabled item, and tapping it shows the reason as a tooltip and keeps the menu open', () => {
  const posts = stub();
  const reason = 'Commodore is not set up on this Mac.';
  view(ship({ hand_refusal: reason }));
  menu();
  const item = screen.getByRole('menuitem', { name: 'Hand to Commodore' });
  expect(item.getAttribute('aria-disabled')).toBe('true');
  expect(screen.queryByRole('tooltip')).toBeNull();

  fireEvent.click(item);
  const tip = screen.getByRole('tooltip');
  expect(tip.textContent).toBe(reason);
  expect(item.getAttribute('aria-describedby')).toBe(tip.id);
  expect(screen.getByRole('menu')).toBeTruthy();
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(posts).toEqual([]);
});

test('an enabled Open in VS Code item links to the ship folder', () => {
  view(ship());
  menu();
  expect(screen.getByRole('menuitem', { name: 'Open in VS Code' }).getAttribute('href')).toBe('vscode://file/Users/me/repo/');
});

test('off the phone the actions stay buttons with no More actions menu', () => {
  view(ship(), { phone: false, editors: null });
  expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
  for (const name of ['Return to port', 'Hand to Commodore', 'Open in VS Code', 'Stop ship']) expect(screen.getByRole('button', { name })).toBeTruthy();
});

test('off the phone a moored ship shows Wake, Open in VS Code and Stop ship as buttons', () => {
  view(ship({ status: 'moored' }), { phone: false, editors: null });
  for (const name of ['Wake', 'Open in VS Code', 'Stop ship']) expect(screen.getByRole('button', { name })).toBeTruthy();
});

test('while the ship wakes its Wake item is disabled and does nothing', () => {
  const wake = vi.fn();
  view(ship({ status: 'moored' }), { wake, waking: true });
  menu();
  const item = screen.getByRole('menuitem', { name: 'Wake' });
  expect(item.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(item);
  expect(wake).not.toHaveBeenCalled();
});

test('while the ship is handed to Commodore the Hand item is disabled and opens nothing', () => {
  view(ship({ handing: true }));
  menu();
  const item = screen.getByRole('menuitem', { name: 'Hand to Commodore' });
  expect(item.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(item);
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('while the ship returns to port its Return item is disabled and opens nothing', () => {
  view(ship({ returning: true }));
  menu();
  const item = screen.getByRole('menuitem', { name: 'Return to port' });
  expect(item.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(item);
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('the menu owns only its items: a tooltip sits beside its item in a presentation wrapper', async () => {
  view(ship(), { editors: { local: false, vscode: { installed: true } } });
  menu();
  const item = await screen.findByRole('menuitem', { name: 'Open in VS Code' });
  await waitFor(() => expect(item.getAttribute('aria-disabled')).toBe('true'));
  fireEvent.click(item);
  const tip = screen.getByRole('tooltip');
  expect(tip.parentElement?.getAttribute('role')).toBe('none');
  expect(tip.parentElement?.parentElement?.getAttribute('role')).toBe('menu');
});

const NO_WINDOWS = "This Commodore doesn't run on Windows yet";

test.each([
  ['off the phone', false],
  ['on the phone', true],
])("%s, Wake on a moored ship whose Commodore can't run is disabled with the reason", (_, phone) => {
  const wake = vi.fn();
  view(ship({ status: 'moored', commodore_reason: NO_WINDOWS }), { phone, wake });
  if (phone) menu();

  const button = screen.getByRole(phone ? 'menuitem' : 'button', { name: 'Wake' });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(button);
  expect(screen.getByRole('tooltip').textContent).toBe(NO_WINDOWS);
  expect(wake).not.toHaveBeenCalled();
});

type State = 'offline' | 'needs an update' | 'reachable';
const SAID = { offline: 'Studio is offline', 'needs an update': 'Studio needs an update for this' };

// The stations load before stub() replaces fetch.
async function stationIs(state: State) {
  stubStations({ [STUDIO]: { name: 'Studio', missing: state === 'needs an update' ? ['fleet-relay'] : [] } });
  await loadStation();
  await loadStations();
  offline.value = state === 'offline' ? { [STUDIO]: {} } : {};
}

const ACTIONS: [string, Partial<Ship>][] = [
  ['Stop ship', {}],
  ['Return to port', {}],
  ['Hand to Commodore', {}],
  ['Wake', { status: 'moored' }],
  ['Resume', { status: 'lost', recover: 'resume' }],
  ['Relaunch fresh', { status: 'lost', recover: 'fresh' }],
  ['Dismiss', { status: 'lost', recover: 'resume' }],
];
const PLACES = [
  ['its button', false],
  ['its menu item', true],
] as const;
const rows = <S,>(states: S[]) => ACTIONS.flatMap(([name, over]) => PLACES.flatMap(([place, phone]) => states.map((state) => ({ name, over, place, phone, state }))));
const control = (name: string, phone: boolean) => {
  if (phone) menu();
  return screen.getByRole(phone ? 'menuitem' : 'button', { name });
};

test.each(rows<'offline' | 'needs an update'>(['offline', 'needs an update']))('$name as $place is off and says why while the ship\'s station is $state',async ({ name, over, phone, state }) => {
  await stationIs(state);
  const posts = stub();
  const wake = vi.fn();
  view(ship({ station: STUDIO, ...over }), { phone, wake });

  const action = control(name, phone);
  expect(action.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(action);
  expect(screen.getByRole('tooltip').textContent).toBe(SAID[state]);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(wake).not.toHaveBeenCalled();
  expect(posts).toEqual([]);
});

test.each(rows(['this station', 'a reachable, current station']))('$name as $place stays on for a ship of $state',async ({ name, over, phone, state }) => {
  await stationIs(state === 'this station' ? 'offline' : 'reachable');
  view(ship({ station: state === 'this station' ? SELF : STUDIO, ...over }), { phone });
  expect(control(name, phone).getAttribute('aria-disabled')).toBeNull();
});

test.each<[string, Partial<Ship>, string, string[]]>([
  ['Stop ship', {}, 'Stop ship', ['Stop ship']],
  ['Stop ship', { open_prs: ['https://github.com/acme/api/pull/7'] }, 'Stop ship', ['Stop for good', 'Moor']],
  ['Return to port', {}, 'Return to port', ['Return to port']],
  ['Hand to Commodore', {}, 'Hand to Commodore', ['Hand to Commodore']],
  ['Dismiss', { status: 'lost', recover: 'resume' }, 'Dismiss', ['Dismiss']],
  ['Relaunch fresh', { status: 'lost', recover: 'fresh' }, 'Relaunch fresh', ['Relaunch fresh']],
])('a %s confirmation %o left open cannot be confirmed until the station returns', async (opener, over, label, confirms) => {
  await stationIs('reachable');
  const posts = stub();
  view(ship({ station: STUDIO, ...over }), { phone: false });
  fireEvent.click(screen.getByRole('button', { name: opener }));
  const dialog = await screen.findByRole('dialog', { name: label });
  const buttons = () => confirms.map((name) => within(dialog).getByRole('button', { name }));

  await act(() => void (offline.value = { [STUDIO]: {} }));
  for (const button of buttons()) {
    expect(button.getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(button);
  }
  expect(posts).toEqual([]);

  await act(() => void (offline.value = {}));
  for (const button of buttons()) expect(button.getAttribute('aria-disabled')).toBeNull();

  await act(() => void (offline.value = { [STUDIO]: {} }));
  const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
  expect(cancel.getAttribute('aria-disabled')).toBeNull();
  fireEvent.click(cancel);
  expect(screen.queryByRole('dialog')).toBeNull();
});
