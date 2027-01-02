import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { AnswerReviewSheet } from './AnswerReview';
import type { MooredPR, PRDetail, Ship } from './api';
import { FixSheet } from './Fix';
import { ReReviewSheet } from './ReReview';
import { loadStation, thisStation } from './shipAddress';
import { AnswerAll, PRTab } from './ShipPRs';
import { jsonOf, refused, riskEntry } from './riskFixtures';
import { offline } from './shipsLink';
import { loadStations } from './stations';
import { SELF, STUDIO, stubStations } from './testStations';

const TOKEN = 'fake-token-work-2';
beforeEach(() => {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = TOKEN;
  document.head.append(meta);
});
afterEach(async () => {
  // The station list outlives a test and test order is shuffled, so one that needs an update would gate a later test.
  stubStations({});
  await loadStations();
  offline.value = {};
  thisStation.value = '';
  document.querySelector('meta[name="admiral-merge-token"]')?.remove();
  vi.unstubAllGlobals();
});

const URL7 = 'https://github.com/acme/api/pull/7';
const behindPR: MooredPR = { url: URL7, state: 'OPEN', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE', conflicts: false, behind: true, merge_reasons: ['behind'] };
const ship = (session: string, pr: MooredPR): Ship => ({ session, name: 'Zulu', status: 'moored', no_resume: true, merge_method: 'squash', prs: [pr] }) as unknown as Ship;
const detail = (over: Partial<PRDetail> = {}): PRDetail =>
  ({ number: 7, url: URL7, title: 'Add the thing', body: '', state: 'OPEN', draft: false, head: 'thing', base: 'main', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE', merge_state: 'BEHIND', failing_checks: [], reviews: [], requested: [], threads: [], comments: [], stack: null, ...over }) as PRDetail;

function serve(d: PRDetail, update: () => Response = () => new Response('{"updated":true}', { status: 202 })) {
  const sent: { method: string; path: string; body: string; token: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const headers = new Headers(init.headers);
      sent.push({ method: init.method ?? 'GET', path, body: String(init.body ?? ''), token: headers.get('X-Admiral-Merge-Token') ?? '' });
      if (path.includes('/pr?url=')) return new Response(JSON.stringify(d));
      if (path.endsWith('/update-branch')) return update();
      return new Response('{}', { status: 202 });
    }),
  );
  return sent;
}
const posts = (sent: ReturnType<typeof serve>) => sent.filter((s) => s.method === 'POST');

test('a behind PR on a moored ship says why it cannot merge, and offers Update branch naming its base', async () => {
  serve(detail());
  render(<PRTab ship={ship('upd-offer', behindPR)} />);
  expect(await screen.findByText(/Behind main/)).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Update branch' })).toBeTruthy();
});

test('Update branch posts the PR and the merge token once, however often it is tapped', async () => {
  const sent = serve(detail());
  render(<PRTab ship={ship('upd-post', behindPR)} />);
  const button = await screen.findByRole('button', { name: 'Update branch' });
  fireEvent.click(button);
  fireEvent.click(button);
  await waitFor(() => expect(posts(sent).some((s) => s.path === '/api/v1/ships/upd-post/update-branch')).toBe(true));
  const updates = posts(sent).filter((s) => s.path.endsWith('/update-branch'));
  expect(updates).toHaveLength(1);
  expect(JSON.parse(updates[0].body)).toEqual({ pr: URL7 });
  expect(updates[0].token).toBe(TOKEN);
});

test('a branch update gh refuses shows its message in the tab', async () => {
  serve(detail(), () => new Response(JSON.stringify({ error: 'Head branch was modified. Review and try the update again.' }), { status: 502 }));
  render(<PRTab ship={ship('upd-fail', behindPR)} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Update branch' }));
  expect(await screen.findByText('Head branch was modified. Review and try the update again.')).toBeTruthy();
});

test('a layer of a GitHub stack gets no Update branch, since the stack is updated as a whole', async () => {
  serve(detail({ stack: { number: 3, size: 2, base: 'main', url: 'https://github.com/acme/api/pull/3', entries: [{ position: 1, number: 7, url: URL7, state: 'OPEN', head: 'thing' }] } as unknown as PRDetail['stack'] }));
  render(<PRTab ship={ship('upd-stack', behindPR)} />);
  await screen.findByText('Add the thing');
  expect(screen.queryByRole('button', { name: 'Update branch' })).toBeNull();
});

test('a ship with no resume text offers Fix PR for its conflict, shows the command and posts the fix', async () => {
  const sent = serve(detail({ mergeable: 'CONFLICTING', merge_state: 'DIRTY' }));
  const conflicting: MooredPR = { ...behindPR, behind: false, conflicts: true, mergeable: 'CONFLICTING', merge_reasons: ['conflicts'] };
  const command = `Admiral: rebase ${URL7}, which has a merge conflict.`;
  render(<PRTab ship={{ ...ship('fix-no-resume', conflicting), fix: { pr: URL7, command, problems: [{ pr: URL7, conflicts: true }] } }} />);

  fireEvent.click(await screen.findByRole('button', { name: 'Fix PR' }));
  const dialog = within(screen.getByRole('dialog', { name: 'Fix PR' }));
  expect(dialog.getByText(command)).toBeTruthy();
  fireEvent.click(dialog.getByRole('button', { name: 'Fix PR' }));

  await waitFor(() => expect(posts(sent).map((s) => s.path)).toEqual(['/api/v1/ships/fix-no-resume/fix']));
});

test('a PR that is not behind gets no Update branch', async () => {
  serve(detail({ merge_state: 'CLEAN' }));
  render(<PRTab ship={ship('upd-clean', { ...behindPR, behind: false, merge_reasons: ['checks_pending'] })} />);
  await screen.findByText('Add the thing');
  expect(screen.queryByRole('button', { name: 'Update branch' })).toBeNull();
  expect(screen.getByText(/Checks still running/)).toBeTruthy();
});

test('the up-to-date rule is named only when the server says the base requires it', async () => {
  serve(detail());
  const { unmount } = render(<PRTab ship={ship('upd-strict', behindPR)} />);
  expect(await screen.findByText(/requires branches to be up to date/)).toBeTruthy();
  unmount();

  serve(detail());
  render(<PRTab ship={ship('upd-loose', { ...behindPR, behind: false })} />);
  await screen.findByText(/Behind main/);
  expect(screen.queryByText(/requires branches to be up to date/)).toBeNull();
});

const autoSwitch = () => screen.getByRole('switch', { name: 'Auto-merge' }) as HTMLButtonElement;
// Each test's ship has its own PR URL: the tab remembers the last detail it read per URL.
const pullURL = (name: string) => `https://github.com/acme/${name}/pull/7`;
const readyPR = (name: string): MooredPR => ({ ...behindPR, url: pullURL(name), behind: false, merge_reasons: [] });
const shipWith = (session: string, over: Partial<Ship & { auto_merge: boolean }> = {}): Ship => ({ ...ship(session, readyPR(session)), auto_merge: false, ...over }) as Ship;
const puts = (sent: ReturnType<typeof serve>) => sent.filter((s) => s.method === 'PUT');

// The auto-merge PUT answers what `answer` returns; every other request goes to the usual stub.
function serveAuto(answer: () => Response | Promise<Response> = () => new Response('{"auto_merge":true}'), update?: () => Response | Promise<Response>) {
  const sent = serve(detail({ merge_state: update ? 'BEHIND' : 'CLEAN' }));
  const usual = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation(async (path, init) => {
    if (String(path).endsWith('/stack')) return new Response(JSON.stringify({ shape: 'independent', prs: [] }));
    const res = await usual(path, init);
    if (String(path).includes('/pr?url=')) return new Response(JSON.stringify({ ...(await res.json()), url: decodeURIComponent(String(path).split('/pr?url=')[1]) }));
    if (init?.method === 'PUT') return answer();
    return update && String(path).endsWith('/update-branch') ? update() : res;
  });
  return sent;
}

function held() {
  let release!: (r: Response) => void;
  const answer = new Promise<Response>((r) => (release = r));
  return { answer: () => answer, release };
}

test.each([
  ['a moored ship that was not launched in autopilot', { status: 'moored' }],
  ['an underway ship', { status: 'underway' }],
  ['a ship that finished its turn and waits on the engineer', { status: 'needs_you' }],
] as const)('%s with a PR has an Auto-merge switch, off', async (_, over) => {
  serveAuto();
  render(<PRTab ship={shipWith(`auto-on-${over.status}`, over)} />);
  expect(autoSwitch().getAttribute('aria-checked')).toBe('false');
});

test('the switch follows the ship auto_merge as each ships push brings it', () => {
  serveAuto();
  const view = render(<PRTab ship={shipWith('auto-reflect', { auto_merge: true })} />);
  expect(autoSwitch().getAttribute('aria-checked')).toBe('true');
  view.rerender(<PRTab ship={shipWith('auto-reflect', { auto_merge: false })} />);
  expect(autoSwitch().getAttribute('aria-checked')).toBe('false');
});

test('a review-only ship gets no Auto-merge switch', () => {
  serveAuto();
  const view = render(<PRTab ship={shipWith('auto-own')} />);
  expect(autoSwitch()).toBeTruthy();
  view.unmount();

  render(<PRTab ship={shipWith('auto-reviewing', { stack_ready: true, prs: [{ ...readyPR('auto-reviewing'), reviewing: true }] })} />);
  expect(screen.queryByRole('switch', { name: 'Auto-merge' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Merge' })).toBeNull();
});

test.each([
  ['on', false],
  ['off', true],
] as const)('a tap turns auto-merge %s with one PUT carrying the merge token', async (turn, was) => {
  const sent = serveAuto();
  render(<PRTab ship={shipWith(`auto-put-${turn}`, { auto_merge: was })} />);
  fireEvent.click(autoSwitch());
  await waitFor(() => expect(puts(sent)).toHaveLength(1));
  expect(puts(sent)[0].path).toBe(`/api/v1/ships/auto-put-${turn}/auto-merge`);
  expect(JSON.parse(puts(sent)[0].body)).toEqual({ on: !was });
  expect(puts(sent)[0].token).toBe(TOKEN);
});

test('the switch shows the saved answer without a ships push, until a push changes it', async () => {
  const sent = serveAuto(() => new Response(JSON.stringify({ auto_merge: true })));
  const view = render(<PRTab ship={shipWith('auto-answer')} />);
  fireEvent.click(autoSwitch());
  await waitFor(() => expect(autoSwitch().getAttribute('aria-checked')).toBe('true'));

  await waitFor(() => expect(autoSwitch().disabled).toBe(false));
  fireEvent.click(autoSwitch());
  await waitFor(() => expect(puts(sent)).toHaveLength(2));
  expect(JSON.parse(puts(sent)[1].body)).toEqual({ on: false });
  await waitFor(() => expect(autoSwitch().disabled).toBe(false));

  view.rerender(<PRTab ship={shipWith('auto-answer', { auto_merge: true })} />);
  view.rerender(<PRTab ship={shipWith('auto-answer', { auto_merge: false })} />);
  await waitFor(() => expect(autoSwitch().getAttribute('aria-checked')).toBe('false'));
});

test('while the switch request runs, the switch and Merge are locked and a second tap sends nothing', async () => {
  const put = held();
  const sent = serveAuto(put.answer);
  render(<PRTab ship={shipWith('auto-busy', { stack_ready: true })} />);
  const merge = () => screen.getByRole('button', { name: 'Merge' }) as HTMLButtonElement;
  expect(merge().disabled).toBe(false);

  fireEvent.click(autoSwitch());
  await waitFor(() => expect(autoSwitch().disabled).toBe(true));
  expect(merge().disabled).toBe(true);
  fireEvent.click(autoSwitch());
  expect(puts(sent)).toHaveLength(1);

  put.release(new Response('{"auto_merge":true}'));
  await waitFor(() => expect(autoSwitch().disabled).toBe(false));
  expect(merge().disabled).toBe(false);
});

test('the switch is locked while another PR action runs', async () => {
  const update = held();
  serveAuto(undefined, update.answer);
  render(<PRTab ship={shipWith('auto-locked', { prs: [{ ...behindPR, url: pullURL('auto-locked') }] })} />);
  const button = await screen.findByRole('button', { name: 'Update branch' });
  expect(autoSwitch().disabled).toBe(false);
  fireEvent.click(button);
  await waitFor(() => expect(autoSwitch().disabled).toBe(true));
  update.release(new Response('{"updated":true}', { status: 202 }));
  await waitFor(() => expect(autoSwitch().disabled).toBe(false));
});

test.each([
  ['a moored', 'moored'],
  ['an underway', 'underway'],
] as const)('a refused switch on %s ship shows why and stays as the ship has it', async (_, status) => {
  serveAuto(() => new Response(JSON.stringify({ error: 'this ship only reviews, so it has nothing to merge' }), { status: 409 }));
  render(<PRTab ship={shipWith(`auto-refused-${status}`, { status })} />);
  fireEvent.click(autoSwitch());
  expect(await screen.findByText('this ship only reviews, so it has nothing to merge')).toBeTruthy();
  expect(autoSwitch().getAttribute('aria-checked')).toBe('false');
  await waitFor(() => expect(autoSwitch().disabled).toBe(false));
});

test('the switch error belongs to the ship, so it stays when another PR sub-tab is picked', async () => {
  serveAuto(() => new Response(JSON.stringify({ error: 'could not save auto-merge' }), { status: 500 }));
  const first = readyPR('auto-subtabs');
  const second = { ...first, url: first.url.replace(/7$/, '8') };
  render(<PRTab ship={shipWith('auto-subtabs', { prs: [first, second] })} />);
  fireEvent.click(autoSwitch());
  await screen.findByText('could not save auto-merge');
  const other = screen.getByRole('tab', { selected: false });
  fireEvent.click(other);
  await waitFor(() => expect(other.getAttribute('aria-selected')).toBe('true'));
  expect(screen.getByText('could not save auto-merge')).toBeTruthy();
});

test('a ship with its own PR and one it reviews keeps the switch', () => {
  serveAuto();
  const own = readyPR('auto-mixed');
  render(<PRTab ship={shipWith('auto-mixed', { prs: [own, { ...own, url: own.url.replace(/7$/, '8'), reviewing: true }] })} />);
  expect(autoSwitch()).toBeTruthy();
});

test('a mixed ship merges its own PR from that sub-tab, and offers nothing on the reviewed one', async () => {
  const sent = serveAuto();
  const own = { ...readyPR('merge-mixed'), ready: true };
  const reviewed = { ...own, url: own.url.replace(/7$/, '8'), reviewing: true };
  render(<PRTab ship={shipWith('merge-mixed', { prs: [own, reviewed] })} />);
  await screen.findByRole('button', { name: 'Merge' });
  expect(screen.queryByRole('button', { name: "Don't follow reviews" })).toBeNull();

  const [mine, theirs] = screen.getAllByRole('tab');
  fireEvent.click(theirs!);
  await waitFor(() => expect(theirs!.getAttribute('aria-selected')).toBe('true'));
  expect(screen.queryByRole('button', { name: 'Merge' })).toBeNull();

  fireEvent.click(mine!);
  const merge = await screen.findByRole('button', { name: 'Merge' });

  fireEvent.click(merge);
  await waitFor(() => expect(posts(sent).filter((s) => s.path.endsWith('/merge'))).toHaveLength(1));
  const post = posts(sent).find((s) => s.path.endsWith('/merge'))!;
  expect(JSON.parse(post.body)).toEqual({ pr: own.url });
  expect(post.token).toBe(TOKEN);
});

test('a switch refused for an old merge token says to reload', async () => {
  serveAuto(() => new Response(JSON.stringify({ error: 'bad merge token' }), { status: 403 }));
  render(<PRTab ship={shipWith('auto-stale')} />);
  fireEvent.click(autoSwitch());
  expect(await screen.findByText('Admiral restarted, reload to change auto-merge')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy();
});

test("another station's ship whose PRs are stacked offers Stack on GitHub, and stacks through its station", async () => {
  const sent = serve(detail({ merge_state: 'CLEAN' }));
  const usual = vi.mocked(fetch).getMockImplementation()!;
  const chain = { shape: 'chained', prs: [pullURL('chain-a'), pullURL('chain-b')] };
  vi.mocked(fetch).mockImplementation(async (path, init) => {
    if (!String(path).endsWith('/stack')) return usual(path, init);
    sent.push({ method: init?.method ?? 'GET', path: String(path), body: String(init?.body ?? ''), token: new Headers(init?.headers).get('X-Admiral-Merge-Token') ?? '' });
    return new Response(JSON.stringify(init?.method === 'POST' ? { ...chain, shape: 'stacked', stack_number: 9 } : chain));
  });
  const prs = [readyPR('chain-a'), readyPR('chain-b')];
  render(<PRTab ship={{ ...ship('far-chain', prs[0]), station: STUDIO, prs }} />);
  const button = await screen.findByRole('button', { name: 'Stack on GitHub' });
  expect(button.getAttribute('aria-disabled')).not.toBe('true');
  fireEvent.click(button);
  fireEvent.click(within(await screen.findByRole('dialog', { name: 'Stack on GitHub' })).getByRole('button', { name: 'Stack on GitHub' }));
  await waitFor(() => expect(posts(sent).filter((s) => s.path.endsWith('/stack'))).toHaveLength(1));
  const post = posts(sent).find((s) => s.path.endsWith('/stack'))!;
  expect(post.path).toBe(`/api/v1/stations/${STUDIO}/ships/far-chain/stack`);
  expect(post.token).toBe(TOKEN);
  expect(screen.queryByText(/^Only on .+ itself$/)).toBeNull();
});

test('Answer all reviews refused for unaccepted risks opens the Accept sheet', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      if (init.method === 'GET' && /\/risk-acceptance(\?|$)/.test(path)) return jsonOf({ platform: 'darwin', entries: [riskEntry()] });
      if (path.endsWith('/answer-review')) return refused();
      throw new Error(`unstubbed ${path}`);
    }),
  );
  render(<AnswerAll ship={ship('answer-all-risk', behindPR)} stackUrl="https://github.com/acme/api/stack/4" command="/commodore x" locked={false} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Answer all reviews' }));
  fireEvent.click(within(screen.getByRole('dialog', { name: 'Answer all reviews' })).getByRole('button', { name: 'Answer all reviews' }));
  expect(await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" })).toBeTruthy();
});

const NO_WINDOWS = "This Commodore doesn't run on Windows yet";

test("Answer all reviews is disabled with the reason where Commodore can't run, and opens nothing", () => {
  render(<AnswerAll ship={{ ...ship('answer-all-windows', behindPR), commodore_reason: NO_WINDOWS }} stackUrl="https://github.com/acme/api/stack/4" command="/commodore x" locked={false} onBusy={() => undefined} />);

  const button = screen.getByRole('button', { name: 'Answer all reviews' });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(button);
  expect(screen.getByRole('tooltip').textContent).toBe(NO_WINDOWS);
  expect(screen.queryByRole('dialog')).toBeNull();
});

test("Fix PR is disabled with the reason where Commodore can't run, and opens nothing", async () => {
  const sent = serve(detail({ mergeable: 'CONFLICTING', merge_state: 'DIRTY' }));
  const conflicting: MooredPR = { ...behindPR, behind: false, conflicts: true, mergeable: 'CONFLICTING', merge_reasons: ['conflicts'] };
  render(<PRTab ship={{ ...ship('fix-windows', conflicting), commodore_reason: NO_WINDOWS, fix: { pr: URL7, command: '/commodore resume run-7', problems: [{ pr: URL7, conflicts: true }] } }} />);

  const button = await screen.findByRole('button', { name: 'Fix PR' });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(button);
  expect(screen.getByRole('tooltip').textContent).toBe(NO_WINDOWS);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(posts(sent)).toEqual([]);
});

const SAID = { offline: 'Studio is offline', 'needs an update': 'Studio needs an update for this' } as const;
type Gone = keyof typeof SAID;

// The stations load before serve() replaces fetch; offline is flipped once the tab has read its PRs.
async function stationIs(state: Gone | 'reachable') {
  stubStations({ [STUDIO]: { name: 'Studio', missing: state === 'needs an update' ? ['fleet-relay'] : [] } });
  await loadStation();
  await loadStations();
}
const goOffline = () => act(() => void (offline.value = { [STUDIO]: {} }));

interface Far {
  ship: Partial<Ship>;
  detail?: (url: string) => Partial<PRDetail>;
  shape?: string;
}
const prURL = (s: string, n: number) => `https://github.com/acme/${s}/pull/${n}`;
const stackURL = (s: string) => `https://github.com/acme/${s}/stack/4`;
const carried = (s: string, n: number, over: Partial<MooredPR> = {}): MooredPR => ({ ...behindPR, url: prURL(s, n), behind: false, merge_reasons: [], ...over });
const two = (s: string, over: Partial<MooredPR> = {}) => [carried(s, 1, over), carried(s, 2, over)];
const feedback = { feedback: 2, answer: '/commodore answer' };
const responded = { reviewing: true, responded: true, author: 'ann' };
const stackOf = (s: string) =>
  ({ number: 4, size: 2, base: 'main', url: stackURL(s), entries: [1, 2].map((n) => ({ position: n, number: n, url: prURL(s, n), state: 'OPEN', head: `h${n}` })) }) as unknown as PRDetail['stack'];

// Each PR tab action that sends something, and the ship that offers it.
const FAR: Record<string, (s: string) => Far> = {
  'Answer review': (s) => ({ ship: { prs: [carried(s, 1, feedback)] } }),
  'Answer all reviews': (s) => ({ ship: { prs: two(s, feedback) }, detail: () => ({ stack: stackOf(s), answer_all: '/commodore all' }) as Partial<PRDetail>, shape: 'stacked' }),
  Moor: (s) => ({ ship: { status: 'underway', prs: [carried(s, 1)] } }),
  'Re-review': (s) => ({ ship: { url: prURL(s, 1), prs: [carried(s, 1, responded)] } }),
  'Re-review stack': (s) => ({ ship: { url: stackURL(s), prs: two(s, responded) }, shape: 'stacked' }),
  'Fix PR': (s) => ({ ship: { prs: [carried(s, 1, { conflicts: true })], fix: { pr: prURL(s, 1), command: '/commodore fix', problems: [{ pr: prURL(s, 1), conflicts: true }] } } }),
  'Stack on GitHub': (s) => ({ ship: { prs: two(s) }, shape: 'chained' }),
  'Mark ready for review': (s) => ({ ship: { prs: [carried(s, 1)] }, detail: () => ({ draft: true }) }),
  'Mark all ready for review': (s) => ({ ship: { prs: two(s) }, detail: () => ({ draft: true }), shape: 'independent' }),
  'Refresh now': (s) => ({ ship: { prs: [carried(s, 1)] } }),
  'Re-request review from ann': (s) => ({
    ship: { prs: [carried(s, 1)] },
    detail: () => ({ author: { login: 'me', bot: false }, reviews: [{ author: { login: 'ann', bot: false }, state: 'COMMENTED' }] }) as unknown as Partial<PRDetail>,
  }),
  Merge: (s) => ({ ship: { stack_ready: true, prs: [carried(s, 1)] } }),
  'Update branch': (s) => ({ ship: { prs: [carried(s, 1, { behind: true, merge_reasons: ['behind'] })] } }),
  "Don't follow reviews": (s) => ({ ship: { status: 'moored', prs: [carried(s, 1)] } }),
};
const SHEETS = ['Answer review', 'Answer all reviews', 'Moor', 'Re-review', 'Re-review stack', 'Fix PR', 'Stack on GitHub', 'Mark ready for review', 'Mark all ready for review'];

function farTab(action: string, session: string, station: string) {
  const far = FAR[action]!(session);
  const sent = serve(detail());
  const usual = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation(async (path, init) => {
    const res = await usual(path, init);
    if (String(path).endsWith('/stack') && (init?.method ?? 'GET') === 'GET') return new Response(JSON.stringify({ shape: far.shape ?? 'independent', stack_number: 4, prs: (far.ship.prs ?? []).map((p) => p.url) }));
    if (!String(path).includes('/pr?url=')) return res;
    const url = decodeURIComponent(String(path).split('/pr?url=')[1]!);
    return new Response(JSON.stringify(detail({ url, number: Number(url.split('/').pop()), merge_state: 'CLEAN', author: { login: 'me', bot: false }, ...far.detail?.(url) } as Partial<PRDetail>)));
  });
  render(<PRTab ship={{ ...ship(session, carried(session, 1)), station, ...far.ship } as Ship} />);
  return sent;
}
const slug = (text: string) => text.toLowerCase().replace(/[^a-z]+/g, '-');

test.each(Object.keys(FAR).flatMap((action) => (['offline', 'needs an update'] as const).map((state) => ({ action, state }))))(
  "the PR tab's $action is off and says why while the ship's station is $state",
  async ({ action, state }) => {
    await stationIs(state === 'offline' ? 'reachable' : state);
    const sent = farTab(action, `off-${slug(action)}-${slug(state)}`, STUDIO);
    await screen.findByRole('button', { name: action });
    if (state === 'offline') await goOffline();

    // Going offline can re-create the button, so it is looked up after.
    const button = screen.getByRole('button', { name: action });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(button);
    expect(screen.getByRole('tooltip').textContent).toBe(SAID[state]);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(posts(sent)).toEqual([]);
  },
);

test.each(Object.keys(FAR).flatMap((action) => (['this station', 'a reachable, current station'] as const).map((state) => ({ action, state }))))(
  "the PR tab's $action stays on for a ship of $state",
  async ({ action, state }) => {
    await stationIs('reachable');
    if (state === 'this station') offline.value = { [STUDIO]: {} };
    farTab(action, `on-${slug(action)}-${slug(state)}`, state === 'this station' ? SELF : STUDIO);
    const button = (await screen.findByRole('button', { name: action })) as HTMLButtonElement;
    expect(button.getAttribute('aria-disabled')).not.toBe('true');
    expect(button.disabled).toBe(false);
  },
);

test.each(SHEETS)("the PR tab's %s sheet left open cannot be confirmed until the station returns, and Cancel works", async (action) => {
  await stationIs('reachable');
  const sent = farTab(action, `sheet-${slug(action)}`, STUDIO);
  fireEvent.click(await screen.findByRole('button', { name: action }));
  screen.getByRole('dialog', { name: action });
  await goOffline();

  const dialog = within(screen.getByRole('dialog', { name: action }));
  const confirm = dialog.getByRole('button', { name: action });
  expect(confirm.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(confirm);
  expect(dialog.getByRole('tooltip').textContent).toBe(SAID.offline);
  expect(posts(sent)).toEqual([]);

  await act(() => void (offline.value = {}));
  expect(dialog.getByRole('button', { name: action }).getAttribute('aria-disabled')).not.toBe('true');
  await goOffline();
  const cancel = dialog.getByRole('button', { name: 'Cancel' });
  expect(cancel.getAttribute('aria-disabled')).not.toBe('true');
  fireEvent.click(cancel);
  expect(screen.queryByRole('dialog')).toBeNull();
});

test.each(['offline', 'needs an update'] as const)("the PR tab's Auto-merge switch is off while the ship's station is %s", async (state) => {
  await stationIs(state === 'offline' ? 'reachable' : state);
  const sent = serveAuto();
  render(<PRTab ship={{ ...shipWith(`auto-${slug(state)}`), station: STUDIO }} />);
  if (state === 'offline') await goOffline();

  fireEvent.click(autoSwitch());
  expect(autoSwitch().disabled || autoSwitch().getAttribute('aria-disabled') === 'true').toBe(true);
  expect(puts(sent)).toEqual([]);
});

// Orders opens these sheets with no PR tab around them, so each has to gate itself.
test.each([
  ['Fix PR', (s: Ship) => <FixSheet ship={s} onClose={() => undefined} onBusy={() => undefined} />],
  ['Re-review', (s: Ship) => <ReReviewSheet ship={s} sendUrl={URL7} onClose={() => undefined} />],
  ['Answer review', (s: Ship) => <AnswerReviewSheet ship={s} pr={s.prs![0]} onClose={() => undefined} onBusy={() => undefined} />],
] as const)('the %s sheet opened from Orders cannot be confirmed while the station is offline', async (label, sheet) => {
  await stationIs('reachable');
  const sent = serve(detail());
  offline.value = { [STUDIO]: {} };
  render(sheet({ ...ship(`orders-${slug(label)}`, behindPR), station: STUDIO, ...FAR[label]!(`orders-${slug(label)}`).ship } as Ship));

  const confirm = screen.getByRole('button', { name: label });
  expect(confirm.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(confirm);
  expect(screen.getByRole('tooltip').textContent).toBe(SAID.offline);
  expect(posts(sent)).toEqual([]);
});
