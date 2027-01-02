// An underway campaign child names its ship and that ship's station, and opens the ship there.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, describe, expect, it, test, vi } from 'vitest';
import type { Ship } from './api';
import { CampaignPage } from './CampaignPage';
import { campaignList } from './campaignsLink';
import { fleets } from './fleets';
import { go } from './router';
import { loadStation, thisStation } from './shipAddress';
import { offline, ships } from './shipsLink';
import { loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations, UNKNOWN } from './testStations';

afterEach(async () => {
  cleanup();
  // The station list outlives a test; only an empty answer clears it.
  stubStations({});
  await loadStations();
  thisStation.value = '';
  ships.value = [];
  offline.value = {};
  fleets.value = [];
  campaignList.value = [];
  go('/app/campaigns', '');
  vi.unstubAllGlobals();
});

const issue = (number: number) => `https://github.com/acme/widgets/issues/${number}`;
const node = (number: number, title: string, extra: object = {}) => ({ number, title, url: issue(number), status: 'underway', repo: 'acme/widgets', mode: 'with-you', skill: { kind: 'none', name: '', args: '' }, default_mode: 'with-you', default_skill: { kind: 'none', name: '', args: '' }, overridden: false, labels: [], ...extra });
const child = (extra: object = {}) => node(21, 'Map the parser', extra);
const campaignOf = (children: object[]) => ({ id: 'camp-1', url: issue(20), fleet: 'zulu', work_repo: '', ended: false, last_read: '', read_error: '', progress: { closed: 0, total: children.length }, counts: {}, title: 'Widgets overhaul', number: 20, repo: 'https://github.com/acme/widgets', followed_at: '', ready_with_you: 0, ready_without_you: 0, reading: false, root: node(20, 'Widgets overhaul', { parent: true, status: 'ready', children }) });

const ZULU = { key: 'zulu', name: 'Westwind', color: '#336699', ink: '#ffffff' };
const launched = '2020-01-01T00:00:00Z';
const own = (session: string, name: string, extra: Partial<Ship> = {}) => ship(SELF, session, name, { launched, ...extra });
const studio = (session: string, name: string, extra: Partial<Ship> = {}) => ship(STUDIO, session, name, { launched, ...extra });

async function open(children: object[], list: Ship[], { paired = true, from }: { paired?: boolean; from?: string } = {}) {
  const campaign = campaignOf(children);
  const at = from ? `/stations/${from}` : '';
  stubStations(paired ? { [STUDIO]: { name: 'Studio', fleets: [ZULU] } } : {}, { [`/api/v1${at}/campaigns/camp-1`]: campaign, '/api/v1/campaigns': { campaigns: from ? [] : [campaign] } });
  await loadStation();
  await loadStations();
  fleets.value = [{ ...ZULU, docks: [{ harness: 'claude' }] } as never];
  ships.value = list;
  go('/app/campaigns/camp-1', `?fleet=${from ? `${from}:` : ''}zulu`);
  render(<CampaignPage id="camp-1" title />);
}

const row = (title = /Map the parser/) => screen.findByRole('button', { name: title });
const state = (el: HTMLElement) => el.querySelector('.ti-state')!.textContent!.trim();
const pills = (el: Element) => Array.from(el.querySelectorAll('.station-pill'));

async function sheet() {
  fireEvent.click(await row());
  const dialog = await screen.findByRole('dialog', { name: /Map the parser/ });
  return {
    line: within(dialog).getByText(/acme\/widgets#21 ·/),
    bridge: () => within(dialog).queryByRole('link', { name: 'Open bridge' })?.getAttribute('href') ?? null,
  };
}

test('an underway child shows its ship’s station', async () => {
  await open([child()], [own('s-1', 'Nearby', { source: 'campaign', url: issue(21) })]);
  const el = await row();
  await waitFor(() => expect(state(el)).toMatch(/^Underway · Nearby\s*MacBook Pro\s*· \d+h \d+m$/));
  expect(pills(el)).toHaveLength(1);
});

test('a child just launched here shows its station before the campaign is read again', async () => {
  await open([child({ status: 'ready' })], [own('s-1', 'Nearby', { source: 'campaign', url: issue(21) })]);
  const el = await row();
  await waitFor(() => expect(state(el)).toMatch(/^Underway · Nearby\s*MacBook Pro\s*· \d+h \d+m$/));
  expect(pills(el)).toHaveLength(1);
});

test('the row and the sheet name the ship that holds a child whose named ship left', async () => {
  await open([child({ ship: 'Heron' })], [own('s-2', 'Wren', { source: 'campaign', url: issue(21) })]);
  const el = await row();
  await waitFor(() => expect(state(el)).toMatch(/^Underway · Wren\s*MacBook Pro\s*· \d+h \d+m$/));
  const { line, bridge } = await sheet();
  expect(line.textContent).toMatch(/· Underway · Wren\s*MacBook Pro$/);
  expect(bridge()).toBe('/app/ships/s-2?fleet=zulu');
});

// The same name on both stations: only the station says which ship holds the child.
const namesakes = () => [own('local-heron', 'Heron'), studio('s-7', 'Heron')];
const held = (extra: object = {}) => child({ ship: 'Heron', ship_station: 'Studio', ship_station_id: STUDIO, ...extra });

describe('a child another station’s ship holds', () => {
  it('shows the ship and its station pill in the row, and keeps the text of a station it cannot place', async () => {
    const older = node(22, 'Lex the tokens', { ship: 'Heron', ship_station: 'Studio' });
    const unlisted = node(23, 'Print the tree', { ship: 'Tern', ship_station: 'Cove', ship_station_id: UNKNOWN });
    await open([held(), older, unlisted], namesakes());
    const el = await row();
    expect(state(el)).toMatch(/^Underway · Heron\s*Studio\s*· \d+h \d+m$/);
    expect(pills(el)).toHaveLength(1);
    const plain = await row(/Lex the tokens/);
    expect(state(plain)).toBe('Underway · Heron on Studio');
    expect(pills(plain)).toHaveLength(0);
    expect(state(await row(/Print the tree/))).toContain('on Cove');
  });

  it('shows the pill in the sheet and opens that station’s ship, not this one’s namesake', async () => {
    await open([held()], namesakes());
    const { line, bridge } = await sheet();
    expect(line.textContent).toMatch(/· Underway · Heron\s*Studio(\s*·[^·]*)?$/);
    expect(pills(line)).toHaveLength(1);
    const href = new URL(bridge() ?? '', 'http://admiral.test');
    expect(href.pathname).toBe(`/app/stations/${STUDIO}/ships/s-7`);
    expect(href.searchParams.get('fleet')).toBe(`${STUDIO}:zulu`);
  });

  it('says the station is offline, in the row and in the sheet', async () => {
    offline.value = { [STUDIO]: { reason: 'asleep' } };
    await open([held()], namesakes());
    const el = await row();
    expect(state(el)).toMatch(/^Underway · Heron\s*Studio\s*offline/);
    expect(pills(el)[0].classList.contains('offline')).toBe(true);
    const { line } = await sheet();
    expect(pills(line)[0]?.textContent).toContain('offline');
  });

  it('keeps the Lost wording for a lost ship, with no clock', async () => {
    await open([held({ ship_lost: true })], namesakes());
    const el = await row();
    expect(state(el)).toMatch(/^Lost · Heron\s*Studio$/);
    expect(pills(el)).toHaveLength(1);
    const { line } = await sheet();
    expect(line.textContent).toMatch(/· Lost · Heron\s*Studio$/);
    expect(pills(line)).toHaveLength(1);
  });

  it('shows the pill with no clock or Open bridge for a ship the list does not have', async () => {
    await open([held()], [own('local-heron', 'Heron')]);
    const el = await row();
    expect(state(el)).toMatch(/^Underway · Heron\s*Studio$/);
    expect(pills(el)).toHaveLength(1);
    const { line, bridge } = await sheet();
    expect(pills(line)).toHaveLength(1);
    expect(bridge()).toBeNull();
  });
});

it.each([
  ['its name', 'Nearby', 'Nearby'],
  // A ship with no name is known by its session.
  ['its session', 'orders-9', ''],
])('shows the station of a ship launched from Orders, known by %s', async (_, held, name) => {
  await open([child({ ship: held })], [own('orders-9', name, { source: 'orders' })]);
  const el = await row();
  expect(state(el)).toMatch(new RegExp(`^Underway · ${held}\\s*MacBook Pro\\s*· \\d+h \\d+m$`));
  expect(pills(el)).toHaveLength(1);
  const { line } = await sheet();
  expect(line.textContent).toMatch(new RegExp(`· Underway · ${held}\\s*MacBook Pro(\\s*·[^·]*)?$`));
  expect(pills(line)).toHaveLength(1);
});

describe('a campaign read from another station', () => {
  it('takes a child with no station as that station’s ship, not this station’s namesake', async () => {
    await open([child({ ship: 'Faraway' })], [own('s-1', 'Faraway'), studio('s-2', 'Faraway')], { from: STUDIO });
    const el = await row();
    expect(state(el)).toMatch(/^Underway · Faraway\s*Studio\s*· \d+h \d+m$/);
    const { bridge } = await sheet();
    expect(bridge()).toMatch(new RegExp(`^/app/stations/${STUDIO}/ships/s-2\\?`));
  });

  it('shows and opens a ship of this station that holds one of its children', async () => {
    await open([child({ ship: 'Nearby', ship_station: 'MacBook Pro', ship_station_id: SELF })], [own('s-1', 'Nearby')], { from: STUDIO });
    const el = await row();
    expect(state(el)).toMatch(/^Underway · Nearby\s*MacBook Pro\s*· \d+h \d+m$/);
    expect(pills(el)).toHaveLength(1);
    const { bridge } = await sheet();
    expect(bridge()).toMatch(/^\/app\/ships\/s-1(\?|$)/);
  });
});

test('one station shows no pill', async () => {
  await open([child({ ship: 'Nearby' })], [own('s-1', 'Nearby', { source: 'campaign', url: issue(21) })], { paired: false });
  const el = await row();
  expect(state(el)).toMatch(/^Underway · Nearby · \d+h \d+m$/);
  expect(pills(el)).toHaveLength(0);
});

test('a child underway only by another station’s PR shows no pill', async () => {
  await open([child()], [own('orders-9', '', { source: 'orders' })]);
  const el = await row();
  expect(state(el)).toMatch(/^Underway ·\s*$/);
  expect(pills(el)).toHaveLength(0);
  const { line, bridge } = await sheet();
  expect(pills(line)).toHaveLength(0);
  expect(bridge()).toBeNull();
});
