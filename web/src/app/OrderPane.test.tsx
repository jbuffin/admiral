import { fireEvent, render, within } from '@testing-library/preact';
import type { OrderRef } from './LaunchDialog';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Order, Source } from './api';
import { OrderPane } from './OrderPane';
import type { OrderRow, ViewGroup } from './ordersView';
import { thisStation } from './shipAddress';
import { ships } from './shipsLink';
import type { Ship } from './api';
import { hasPairedStation, loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations } from './testStations';

beforeEach(() => vi.stubGlobal('fetch', vi.fn(async () => new Response('{}'))));
afterEach(() => vi.unstubAllGlobals());

const pane = (excerpt: string) => {
  const order = { id: 'acme/api#7', title: 'Fix it', url: 'https://github.com/acme/api/pull/7', excerpt } as Order;
  const row = { key: 'gh:acme/api#7', source: 'gh', order, reason: '', state: '', needsYou: false, inView: true, launchable: false } as OrderRow;
  const { container } = render(<OrderPane row={row} sources={[]} now={Date.now()} heading={false} onLaunch={() => undefined} />);
  return container.querySelector('.odetail-excerpt') as HTMLElement;
};

test('the excerpt renders inline markdown', () => {
  const el = pane('Adds **bold** and `code` here');
  expect(el.querySelector('strong')?.textContent).toBe('bold');
  expect(el.querySelector('code')?.textContent).toBe('code');
  expect(el.textContent).toBe('Adds bold and code here');
});

test('the excerpt drops HTML comments and keeps raw HTML as text', () => {
  const el = pane('<!-- marker -->See <b>this</b> <details>');
  expect(el.querySelector('b')).toBeNull();
  expect(el.querySelector('details')).toBeNull();
  expect(el.textContent).toContain('<b>this</b>');
  expect(el.textContent).not.toContain('marker');
});

const PR_URL = 'https://github.com/acme/api/pull/7';
const actor = (login: string) => ({ login, bot: false });
const detail = (over: Record<string, unknown> = {}) => ({
  number: 7, url: PR_URL, title: 'Fix it', body: '', state: 'OPEN', draft: false, head: 'h', base: 'main', review: 'CHANGES_REQUESTED', checks: 'FAILURE', mergeable: 'CONFLICTING', merge_state: 'DIRTY',
  failing_checks: [{ name: 'lint-zeta', url: 'https://github.com/acme/api/actions/runs/1' }],
  author: actor('author-x'),
  reviews: [
    { author: actor('alice-approver'), state: 'APPROVED' },
    { author: actor('bob-blocker'), state: 'CHANGES_REQUESTED' },
    { author: actor('carol-commenter'), state: 'COMMENTED' },
  ],
  requested: [actor('dave-waiting')], threads: [], comments: [], stack: null, ...over,
});
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
const calls = () => (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls.map((c) => String(c[0]));
const ghSources = [{ key: 'gh', plugin: 'github', views: [] }] as unknown as Source[];

const prPane = (over: Partial<OrderRow> = {}, sources: Source[] = ghSources, order: Partial<Order> = {}, onLaunch: (ref: OrderRef) => void = () => undefined) => {
  const o = { id: 'acme/api#7', title: 'Fix it', url: PR_URL, pr: { state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false }, ...order } as Order;
  const row = { key: 'gh:acme/api#7', source: 'gh', order: o, reason: '', state: '', needsYou: false, inView: true, launchable: true, ...over } as OrderRow;
  return render(<OrderPane row={row} sources={sources} now={Date.now()} heading={false} onLaunch={onLaunch} />);
};
const serve = (res: () => Response) => vi.stubGlobal('fetch', vi.fn(async () => res()));

test('a PR row shows each reviewer with a verdict and a requested reviewer as Waiting', async () => {
  serve(() => json(200, detail()));
  const { findByText, container } = prPane();
  await findByText('alice-approver');
  const li = (name: string) => [...container.querySelectorAll('li')].find((l) => l.textContent?.includes(name))?.textContent ?? '';
  expect(li('alice-approver')).toContain('Approved');
  expect(li('bob-blocker')).toContain('Changes requested');
  expect(li('carol-commenter')).toContain('Commented');
  expect(li('dave-waiting')).toContain('Waiting');
});

test('a PR row shows the review decision', async () => {
  serve(() => json(200, detail({ review: 'REVIEW_REQUIRED' })));
  const { findByText } = prPane();
  await findByText('Review required');
});

test('a PR row with no decision and no reviews, even with a requested reviewer, says it has not been reviewed yet', async () => {
  serve(() => json(200, detail({ review: '', reviews: [] })));
  const { findByText } = prPane();
  await findByText('Not reviewed yet');
});

test('a PR row shows the failing check, merge conflicts and draft state', async () => {
  serve(() => json(200, detail({ draft: true })));
  const { findByText } = prPane();
  await findByText('lint-zeta');
  await findByText('Merge conflicts');
  await findByText('Draft');
});

test('a ready PR shows neither Draft nor Merge conflicts', async () => {
  serve(() => json(200, detail({ draft: false, mergeable: 'MERGEABLE', failing_checks: [], checks: 'SUCCESS' })));
  const { findByText, queryByText } = prPane();
  await findByText('All checks passed');
  expect(queryByText('Draft')).toBeNull();
  expect(queryByText('Merge conflicts')).toBeNull();
});

test('the flyout reads the PR through its source', async () => {
  serve(() => json(200, detail()));
  const { findByText } = prPane();
  await findByText('alice-approver');
  expect(calls().filter((u) => u.includes('/sources/gh/pr?url='))).toEqual([expect.stringContaining(`/sources/gh/pr?url=${encodeURIComponent(PR_URL)}`)]);
});

test("the flyout reads another station's PR through that station's source", async () => {
  serve(() => json(200, detail()));
  const station = '0123456789abcdef0123456789abcdef';
  const { findByText } = prPane({}, [{ ...ghSources[0], station }]);
  await findByText('alice-approver');
  expect(calls().filter((u) => u.includes('/pr?url='))).toEqual([expect.stringContaining(`/api/v1/stations/${station}/sources/gh/pr?url=`)]);
});

test('the flyout says it is loading before the reply', async () => {
  let release: (r: Response) => void = () => undefined;
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((r) => (release = r))));
  const { findByText, queryByText } = prPane();
  await findByText('Loading review status…');
  release(json(200, detail()));
  await findByText('alice-approver');
  expect(queryByText('Loading review status…')).toBeNull();
});

test('a failed read shows its message and leaves the flyout working', async () => {
  serve(() => json(502, { error: 'github is sulking' }));
  const { findByText } = prPane();
  await findByText('github is sulking');
  await findByText('Launch ship');
});

test('an issue row makes no PR request', async () => {
  const { findByText, queryByText } = prPane({}, ghSources, { url: 'https://github.com/acme/api/issues/7', pr: undefined });
  await findByText('Launch ship');
  expect(queryByText('Loading review status…')).toBeNull();
  expect(calls().filter((u) => u.includes('/pr?url='))).toEqual([]);
});

test('a stack row makes no PR request', async () => {
  const { findByText, queryByText } = prPane({ stackRow: true });
  await findByText('Launch ship');
  expect(queryByText('Loading review status…')).toBeNull();
  expect(calls().filter((u) => u.includes('/pr?url='))).toEqual([]);
});

test('a PR row on a source that is not GitHub makes no PR request', async () => {
  const { findByText, queryByText } = prPane({}, [{ key: 'gh', plugin: 'other', views: [] }] as unknown as Source[]);
  await findByText('Launch ship');
  expect(queryByText('Loading review status…')).toBeNull();
  expect(calls().filter((u) => u.includes('/pr?url='))).toEqual([]);
});

test("a stack lists this station's ship and another station's ship that share a session", () => {
  const layer = (n: number) => ({ id: `acme/api#${n}`, title: `Layer ${n}`, url: `https://github.com/acme/api/pull/${n}` }) as Order;
  const rowOf = (order: Order, stackRow: boolean) => ({ key: `gh:${order.id}`, source: 'gh', order, reason: '', state: '', needsYou: false, inView: true, launchable: true, stackRow }) as OrderRow;
  const held = (n: number, over: Partial<Ship>) => ({ session: 'saltpaw', name: 'saltpaw', status: 'underway', url: layer(n).url, launched: '2026-12-01T10:00:00Z', ...over }) as Ship;
  thisStation.value = SELF;
  ships.value = [held(7, {}), held(8, { station: STUDIO, order_station: SELF })];
  try {
    const group = { row: rowOf(layer(7), true), children: [rowOf(layer(8), false)] } as unknown as ViewGroup;
    const { getByRole } = render(<OrderPane row={group.row} group={group} sources={[]} now={Date.now()} heading={false} onLaunch={() => undefined} />);
    expect(within(getByRole('list', { name: 'Ships on this stack' })).getAllByRole('listitem')).toHaveLength(2);
  } finally {
    ships.value = [];
    thisStation.value = '';
  }
});

describe('the ships on an order', () => {
  afterEach(async () => {
    thisStation.value = '';
    ships.value = [];
    // The paired stations outlive a test, so unpair for the next one.
    stubStations({});
    await loadStations();
  });

  async function entry(name: string, on: Ship, onLaunch?: (ref: OrderRef) => void) {
    stubStations();
    await loadStations();
    expect(hasPairedStation()).toBe(true);
    thisStation.value = SELF;
    ships.value = [on];
    const view = prPane({}, [], {}, onLaunch);
    const link = within(view.getByRole('list', { name: 'Ships on this order' })).getByRole('link', { name: new RegExp(`^${name}`) });
    return { view, link, li: link.closest('li')! };
  }
  const readyToMerge = { url: PR_URL, status: 'moored', stack_ready: true, merge_method: 'squash' } as const;

  test("lists this station's ship with no station pill", async () => {
    const { li } = await entry('Nearby', ship(SELF, 's-1', 'Nearby', { url: PR_URL }));
    expect(li.querySelector('.station-pill')).toBeNull();
  });

  test("lists another station's own ship with its station, linked there, with no Merge", async () => {
    const { view, link, li } = await entry('Faraway', ship(STUDIO, 'r-1', 'Faraway', readyToMerge));
    expect(li.querySelector('.station-pill')!.textContent).toContain('Studio');
    expect(link.getAttribute('href')).toBe(`/app/stations/${STUDIO}/ships/r-1`);
    expect(view.queryByRole('button', { name: /merge/i })).toBeNull();
  });

  test.each([
    ["only another station's own ship", false, STUDIO],
    ["this station's ship", true, SELF],
  ])('Launch with %s on the order skips the claim confirm: %s', async (_who, skips, station) => {
    const onLaunch = vi.fn<(ref: OrderRef) => void>();
    const { view } = await entry('Holder', ship(station, 's-1', 'Holder', { url: PR_URL }), onLaunch);
    fireEvent.click(view.getByRole('button', { name: 'Launch another ship' }));
    expect(!!onLaunch.mock.calls[0]![0].anyway).toBe(skips);
  });

  test("Launch on a stack with only another station's own ship keeps the claim confirm", () => {
    const layer = (n: number) => ({ id: `acme/api#${n}`, title: `Layer ${n}`, url: `https://github.com/acme/api/pull/${n}` }) as Order;
    const rowOf = (order: Order, stackRow: boolean) => ({ key: `gh:${order.id}`, source: 'gh', order, reason: '', state: '', needsYou: false, inView: true, launchable: true, stackRow }) as OrderRow;
    thisStation.value = SELF;
    ships.value = [ship(STUDIO, 'r-1', 'Faraway', { url: layer(8).url })];
    const group = { row: rowOf(layer(7), true), children: [rowOf(layer(8), false)] } as unknown as ViewGroup;
    const onLaunch = vi.fn<(ref: OrderRef) => void>();
    const view = render(<OrderPane row={group.row} group={group} sources={[]} now={Date.now()} heading={false} onLaunch={onLaunch} />);
    fireEvent.click(view.getByRole('button', { name: 'Launch another ship' }));
    expect(onLaunch.mock.calls[0]![0].anyway).toBeFalsy();
  });
});
