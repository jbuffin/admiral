import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, FleetCapabilities } from './api';
import { capabilities, capabilitiesFailed, capabilitiesLoaded } from './capabilities';
import { fleets } from './fleets';
import { StandingOrdersPage } from './StandingOrdersPage';
import { AWAY, boot, byHand, fleet, GONE, OFFLINE_LINE, stopAll, STUDIO, stubServer } from './testRemoteFleets';

const zulu = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude' }], limits: {}, sentences: [] } as unknown as Fleet;
const alpha = { key: 'alpha', name: 'Home', docks: [{ harness: 'claude' }], limits: {}, sentences: [] } as unknown as Fleet;
const judging = { key: 'zulu', name: 'Zulu', judge: { harness: 'claude', lookout_model: 'haiku', strong_model: 'opus' }, harnesses: [] } as unknown as FleetCapabilities;
const judgeless = { key: 'zulu', name: 'Zulu', judge: { harness: null, reason: 'No harness is proven for judge calls' }, harnesses: [{ harness: 'claude', version: '', detected_at: null, features: [] }] } as unknown as FleetCapabilities;

interface Orders {
  checks: string[];
  guidance: string;
  preset: string;
  sentences: { field: string; sentence: string }[];
  overridden: string[];
}
interface Call {
  method: string;
  path: string;
  body?: Record<string, any>;
}

const WALL = { field: 'ceilings.wall', sentence: 'A ship stops after 1,440 minutes.' };
const SENTENCES = [{ field: 'rates.concurrent', sentence: 'At most 3 ships run at once.' }, { field: '', sentence: 'Nothing merges without a review.' }];

let orders: Orders;
let cap: FleetCapabilities;
let calls: Call[];
let ordersFailures: number;
let draft: unknown;
let copied: unknown;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  orders = { checks: [], guidance: '', preset: 'work', sentences: SENTENCES, overridden: [] };
  cap = judging;
  calls = [];
  ordersFailures = 0;
  draft = undefined;
  copied = undefined;
  capabilities.value = {};
  capabilitiesLoaded.value = {};
  capabilitiesFailed.value = {};
  fleets.value = [zulu, alpha];
  history.replaceState(null, '', '/app/routines/standing-orders?fleet=zulu');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, any>) : undefined;
      if (path.endsWith('/harness-capabilities')) return json({ fleets: [cap] });
      if (method === 'GET' && path.endsWith('/fleets')) return json({ fleets: [zulu, alpha] });
      if (method === 'GET' && path.endsWith('/standing-orders')) return json(orders);
      calls.push({ method, path, body });
      if (path.endsWith('/standing-orders/draft')) return json(draft);
      if (path.endsWith('/standing-orders/copy')) return json(copied);
      if (method === 'PUT' && path.endsWith('/standing-orders')) {
        if (ordersFailures > 0) {
          ordersFailures--;
          return json({ error: 'disk full' }, 500);
        }
        orders = { ...orders, ...body };
        return json(orders);
      }
      if (method === 'PUT') return json({ fleets: [zulu, alpha] });
      return json({});
    }),
  );
});
afterEach(() => {
  vi.useRealTimers();
  stopAll();
});

const render_ = () => render(<StandingOrdersPage fleet={zulu} title />);
const puts = (suffix: string) => calls.filter((c) => c.method === 'PUT' && c.path.endsWith(suffix));
const mixed = (loosens: string[]) => ({
  draft: { limits: { ceilings: { wall: 1440 } }, checks: ['Ask before changing CI.'], guidance: 'Keep commits small and focused.' },
  sentences: [WALL],
  changes: [WALL],
  loosens,
  problems: [],
});
const draftIt = async () => {
  fireEvent.input(await screen.findByRole('textbox', { name: 'New standing order' }), { target: { value: 'Stop ships after a day. Ask before changing CI. Keep commits small and focused.' } });
  fireEvent.click(screen.getByRole('button', { name: 'Draft' }));
  await screen.findByRole('textbox', { name: 'Drafted Check 1' });
};
const settled = (button: HTMLElement) => waitFor(() => expect(button.getAttribute('aria-busy')).not.toBe('true'));

test('the tab names the fleet and judge, shows each Limit as the sentence the server wrote, and links the ones that have a field to the Limits page', async () => {
  orders.overridden = ['rates.concurrent'];
  render_();
  const limits = await screen.findByRole('region', { name: 'Limits' });
  expect(screen.getByText('Zulu fleet only')).toBeTruthy();
  await screen.findByText(/Judge calls: Claude/);
  const link = within(limits).getByRole('link', { name: 'At most 3 ships run at once.' });
  expect(link.getAttribute('href')).toContain('/preferences/zulu/limits');
  expect(link.getAttribute('href')).toContain('field=rates.concurrent');
  expect(within(limits).getByText('Nothing merges without a review.')).toBeTruthy();
  expect(within(limits).queryByRole('link', { name: 'Nothing merges without a review.' })).toBeNull();
  expect(within(limits).getByText(/Changed from the preset/)).toBeTruthy();
  expect(limits.textContent).toContain('Work preset');
  fireEvent.click(link);
  expect(location.pathname).toBe('/app/preferences/zulu/limits');
  expect(location.search).toContain('field=rates.concurrent');
});

test('a fleet whose station needs an update says why, and what was typed can no longer be saved', async () => {
  const page = render_();
  const guidance = await screen.findByRole('textbox', { name: 'Guidance' });
  fireEvent.input(guidance, { target: { value: 'Prefer small PRs.' } });
  const save = within(screen.getByRole('region', { name: 'Guidance' })).getByRole('button', { name: 'Save' }) as HTMLButtonElement;
  // A Save from another test keeps this key busy, and a busy button is never marked disabled.
  await settled(save);
  await waitFor(() => expect(save.disabled).toBe(false));
  expect(screen.getByRole('button', { name: 'Copy to another fleet' })).toBeTruthy();

  page.rerender(<StandingOrdersPage fleet={{ ...zulu, unavailable: 'Studio needs an update for this' }} title />);
  expect(screen.getByText('Studio needs an update for this')).toBeTruthy();
  expect(save.disabled).toBe(true);
  expect((guidance as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.queryByRole('textbox', { name: 'New standing order' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Copy to another fleet' })).toBeNull();

  page.rerender(<StandingOrdersPage fleet={zulu} title />);
  await waitFor(() => expect(save.disabled).toBe(false));
  expect((guidance as HTMLTextAreaElement).value).toBe('Prefer small PRs.');
});

test('a Check is added and Guidance saved, each sending only its own key, and the fields show what the server stored', async () => {
  render_();
  const checks = await screen.findByRole('region', { name: 'Checks' });
  fireEvent.input(within(checks).getByRole('textbox', { name: 'New Check' }), { target: { value: 'Run make check before any PR.' } });
  fireEvent.click(within(checks).getByRole('button', { name: 'Add' }));
  await waitFor(() => expect(puts('/standing-orders').map((c) => c.body)).toEqual([{ checks: ['Run make check before any PR.'] }]));
  await waitFor(() => expect((within(checks).getByRole('textbox', { name: 'Check 1' }) as HTMLInputElement).value).toBe('Run make check before any PR.'));
  const guidance = screen.getByRole('region', { name: 'Guidance' });
  const save = within(guidance).getByRole('button', { name: 'Save' }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  fireEvent.input(within(guidance).getByRole('textbox', { name: 'Guidance' }), { target: { value: 'Prefer small PRs.' } });
  await waitFor(() => expect(save.disabled).toBe(false));
  fireEvent.click(save);
  await waitFor(() => expect(puts('/standing-orders').map((c) => c.body)).toEqual([{ checks: ['Run make check before any PR.'] }, { guidance: 'Prefer small PRs.' }]));
  expect(orders).toMatchObject({ checks: ['Run make check before any PR.'], guidance: 'Prefer small PRs.' });
  expect((within(checks).getByRole('textbox', { name: 'Check 1' }) as HTMLInputElement).value).toBe('Run make check before any PR.');
});

test('a filed draft shows the loosened Limit, the Check and the Guidance; Confirm arms first and a tap inside the double-tap window only arms', async () => {
  orders = { ...orders, checks: ['Run make check before any PR.'], guidance: 'Prefer small PRs.' };
  draft = mixed(['ceilings.wall']);
  vi.useFakeTimers({ toFake: ['Date'] });
  render_();
  await draftIt();
  const review = screen.getByRole('region', { name: 'Draft review' });
  expect(within(review).getAllByText(/1,440 minutes/).length).toBeGreaterThan(0);
  expect(within(review).getByRole('group', { name: 'Loosening' }).textContent).toMatch(/loosen/i);
  expect(within(review).getByRole('link', { name: 'open the Limits page' }).getAttribute('href')).toContain('/preferences/zulu/limits');
  expect((within(review).getByRole('textbox', { name: 'Drafted Check 1' }) as HTMLInputElement).value).toBe('Ask before changing CI.');
  expect((within(review).getByRole('textbox', { name: 'Drafted Guidance' }) as HTMLTextAreaElement).value).toBe('Keep commits small and focused.');
  fireEvent.input(within(review).getByRole('textbox', { name: 'Drafted Check 1' }), { target: { value: 'Ask before changing CI or releases.' } });

  const first = within(review).getByRole('button', { name: 'Confirm' });
  await settled(first);
  fireEvent.click(first);
  const armed = await within(review).findByRole('button', { name: /^Confirm, loosening 1 Limit/ });
  expect(calls.filter((c) => c.method === 'PUT')).toEqual([]);
  vi.setSystemTime(Date.now() + 399);
  fireEvent.click(armed);
  await Promise.resolve();
  expect(calls.filter((c) => c.method === 'PUT')).toEqual([]);

  vi.setSystemTime(Date.now() + 2);
  fireEvent.click(armed);
  await waitFor(() => expect(puts('/standing-orders')).toHaveLength(1));
  expect(puts('/fleets/zulu').map((c) => c.body)).toEqual([{ limits: { ceilings: { wall: 1440 } } }]);
  expect(puts('/standing-orders')[0]!.body).toEqual({ checks: ['Run make check before any PR.', 'Ask before changing CI or releases.'], guidance: 'Prefer small PRs.\n\nKeep commits small and focused.' });
  await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Drafted Check 1' })).toBeNull());
  expect((screen.getByRole('textbox', { name: 'Check 2' }) as HTMLInputElement).value).toBe('Ask before changing CI or releases.');
  expect((screen.getByRole('textbox', { name: 'Guidance' }) as HTMLTextAreaElement).value).toBe('Prefer small PRs.\n\nKeep commits small and focused.');
});

test('an orders save that fails after the Limits were stored says so, and the retry sends only the orders', async () => {
  orders = { ...orders, checks: ['Run make check before any PR.'] };
  draft = mixed(['ceilings.wall']);
  ordersFailures = 1;
  vi.useFakeTimers({ toFake: ['Date'] });
  render_();
  await draftIt();
  const review = screen.getByRole('region', { name: 'Draft review' });
  const first = within(review).getByRole('button', { name: 'Confirm' });
  await settled(first);
  fireEvent.click(first);
  const armed = await within(review).findByRole('button', { name: /^Confirm, loosening 1 Limit/ });
  vi.setSystemTime(Date.now() + 500);
  fireEvent.click(armed);
  await within(review).findByText(/The Limits were saved, but the Checks and Guidance weren't: disk full/);
  expect(puts('/fleets/zulu')).toHaveLength(1);
  expect(orders.checks).toEqual(['Run make check before any PR.']);

  const retry = within(review).getByRole('button', { name: 'Confirm' });
  await settled(retry);
  fireEvent.click(retry);
  await waitFor(() => expect(orders.checks).toEqual(['Run make check before any PR.', 'Ask before changing CI.']));
  expect(puts('/fleets/zulu')).toHaveLength(1);
  expect(orders.guidance).toBe('Keep commits small and focused.');
  await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Drafted Check 1' })).toBeNull());
});

test('Copy to another fleet confirms in place, posts the target, and the notice names the fleet and each Limit it loosens with that fleet’s sentence', async () => {
  copied = { ...orders, preset: 'home', checks: ['Ask before touching CI.'], sentences: [{ field: 'ceilings.t3', sentence: 'Tier 3 ships may spend up to 40 minutes.' }], loosens: ['ceilings.t3'] };
  render_();
  fireEvent.click(await screen.findByRole('button', { name: 'Copy to another fleet' }));
  expect((screen.getByRole('combobox', { name: 'Copy to' }) as HTMLSelectElement).value).toBe('alpha');
  fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
  const confirm = screen.getByRole('group', { name: 'Copy to Home' });
  expect(confirm.textContent).toMatch(/replaces/);
  expect(confirm.textContent).toMatch(/Checks/);
  expect(calls.filter((c) => c.method === 'POST')).toEqual([]);
  fireEvent.click(within(confirm).getByRole('button', { name: /^Replace/ }));
  const notice = await screen.findByRole('status');
  expect(calls.filter((c) => c.method === 'POST').map((c) => [c.path, c.body])).toEqual([['/api/v1/fleets/zulu/standing-orders/copy', { to: 'alpha' }]]);
  expect(notice.textContent).toContain('Copied to Home');
  expect(notice.textContent).toContain('Tier 3 ships may spend up to 40 minutes.');
});

test('with no proven judge the tab says so, lists what stays off, re-runs the probe, and files text through a plain form that keeps unsaved edits', async () => {
  cap = judgeless;
  orders = { ...orders, checks: ['Never touch the payments-api migrations folder.'] };
  render_();
  await screen.findByText(/Judge calls: off/);
  const off = await screen.findByRole('region', { name: 'Needs the judge' });
  for (const feature of [/Lookout/, /reviewer/, /drafter/, /advisor/]) expect(within(off).getAllByText(feature).length).toBeGreaterThan(0);
  fireEvent.click(within(off).getAllByRole('button', { name: /Check again/ })[0]!);
  await waitFor(() => expect(calls.find((c) => c.path.endsWith('/harness-capabilities/check'))?.body).toMatchObject({ fleet: 'zulu' }));

  expect(screen.queryByRole('button', { name: 'Draft' })).toBeNull();
  const plain = await screen.findByRole('form', { name: 'New standing order' });
  expect(plain.textContent).toContain('Drafting is off');
  const first = screen.getByRole('textbox', { name: 'Check 1' }) as HTMLInputElement;
  fireEvent.input(first, { target: { value: 'Never touch the payments-api folder.' } });
  fireEvent.input(within(plain).getByRole('textbox', { name: 'New standing order' }), { target: { value: 'Ask before changing CI.' } });
  fireEvent.click(within(plain).getByRole('radio', { name: 'Check' }));
  fireEvent.click(within(plain).getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(puts('/standing-orders').map((c) => c.body)).toEqual([{ checks: ['Never touch the payments-api migrations folder.', 'Ask before changing CI.'] }]));
  await waitFor(() => expect((screen.getByRole('textbox', { name: 'Check 2' }) as HTMLInputElement).value).toBe('Ask before changing CI.'));
  expect((screen.getByRole('textbox', { name: 'Check 1' }) as HTMLInputElement).value).toBe('Never touch the payments-api folder.');
  fireEvent.click(screen.getByRole('button', { name: 'Save Checks' }));
  await waitFor(() => expect(puts('/standing-orders')[1]?.body).toEqual({ checks: ['Never touch the payments-api folder.', 'Ask before changing CI.'] }));
});

const FAR = `/api/v1/stations/${STUDIO}/fleets/zulu/standing-orders`;
const HELD = 'Studio is offline';

/** Studio's Zulu standing orders, opened as the shown fleet's, with the server stubbed. */
async function far(gone = false, before: (server: ReturnType<typeof stubServer>) => void = () => {}) {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor'), fleet('yankee', 'Far reef')];
  server.answers[FAR] = { checks: ['Run the tests'], guidance: 'Keep it small.' };
  const page = await boot(`/app/routines/standing-orders?fleet=${AWAY}`, { offline: gone ? GONE : undefined });
  await vi.waitFor(() => expect(page.fleets.activeFleetAddress.value?.station).toBe(STUDIO));
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  before(server);
  const { StandingOrdersPage: Page } = await import('./StandingOrdersPage');
  await act(async () => {
    render(<Page fleet={{ ...fleet('zulu', 'Far harbor'), station: STUDIO } as never} title />);
  });
  const lose = () => act(async () => void (page.link.offline.value = GONE));
  const find = () => act(async () => void (page.link.offline.value = {}));
  const asked = () => server.sent.filter((r) => r.includes(STUDIO) && /standing-orders|capabilit/.test(r));
  return { server, lose, find, asked };
}

const box = (name: string) => screen.findByRole<HTMLInputElement>('textbox', { name });
const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name });
const off = (el: HTMLButtonElement) => el.disabled || el.getAttribute('aria-disabled') === 'true';

test("an offline station's standing orders say it is offline and ask it for nothing, then load once it returns", async () => {
  const page = await far(true);
  expect(screen.getByRole('heading', { name: 'Routines' })).toBeTruthy();
  expect(document.body.textContent).toContain(OFFLINE_LINE);
  expect(screen.queryByText('Loading…')).toBeNull();
  expect(page.asked()).toEqual([]);

  await page.find();
  expect((await box('Check 1')).value).toBe('Run the tests');
  expect(document.body.textContent).not.toContain(OFFLINE_LINE);
  expect(page.server.count(`GET ${FAR}`)).toBe(1);
  expect(page.asked().some((r) => r.includes('capabilit'))).toBe(true);
});

test('an edit stays on screen and typeable while the station is offline, nothing can be sent, and it saves on return', async () => {
  const page = await far();
  fireEvent.input(await box('Check 1'), { target: { value: 'Run every test' } });
  fireEvent.input(await box('Guidance'), { target: { value: 'Prefer small PRs.' } });
  fireEvent.input(await box('New Check'), { target: { value: 'Ask before changing CI.' } });
  fireEvent.input(await box('New standing order'), { target: { value: 'Stop after a day.' } });
  fireEvent.click(button('Copy to another fleet'));
  fireEvent.click(button('Copy'));

  await page.lose();

  expect(document.body.textContent).toContain(OFFLINE_LINE);
  for (const name of ['Save Checks', 'Remove Check 1', 'Add', 'Save', 'Draft', 'Replace Far reef’s']) {
    expect(off(button(name)), name).toBe(true);
    fireEvent.click(button(name));
  }
  expect(screen.getAllByRole('tooltip').map((t) => t.textContent)).toContain(HELD);
  expect(off(button('Cancel'))).toBe(false);
  for (const [name, value] of [['Check 1', 'Run every test'], ['Guidance', 'Prefer small PRs.']] as const) {
    const field = await box(name);
    expect(field.disabled, name).toBe(false);
    expect(field.value).toBe(value);
    fireEvent.input(field, { target: { value: `${value} Still.` } });
    expect((await box(name)).value).toBe(`${value} Still.`);
  }
  expect(page.server.sent.filter((r) => r.startsWith('PUT ') || r.startsWith('POST '))).toEqual([]);

  await page.find();

  expect((await box('Guidance')).value).toBe('Prefer small PRs. Still.');
  expect(off(button('Save'))).toBe(false);
  fireEvent.click(button('Save'));
  await vi.waitFor(() => expect(page.server.count(`PUT ${FAR}`)).toBe(1));
  expect(page.server.count(`GET ${FAR}`)).toBe(1);
});

test('an answer to a load sent before the station dropped leaves the newer load and the draft alone', async () => {
  let release = () => {};
  let first: Promise<Response> | undefined;
  const page = await far(false, (server) => {
    release = server.hold(FAR);
    const inner = globalThis.fetch;
    vi.stubGlobal('fetch', (input: string, init?: RequestInit) => {
      const answer = inner(input, init);
      // Copied before the page reads it, so the test can tell when the late body has been read.
      if (String(input).endsWith('/standing-orders')) first ??= answer.then((r) => r.clone());
      return answer;
    });
  });
  await vi.waitFor(() => expect(page.server.count(`GET ${FAR}`)).toBe(1));
  await page.lose();
  delete page.server.holds[FAR];
  page.server.answers[FAR] = { checks: ['The newer check'], guidance: 'Newer.' };
  await page.find();
  await vi.waitFor(async () => expect((await box('Guidance')).value).toBe('Newer.'));
  fireEvent.input(await box('Guidance'), { target: { value: 'My draft.' } });

  page.server.answers[FAR] = { checks: ['The older check'], guidance: 'Older.' };
  await act(async () => {
    release();
    await (await first)!.json();
  });

  expect((await box('Check 1')).value).toBe('The newer check');
  expect((await box('Guidance')).value).toBe('My draft.');
});

const filedDraft = { draft: { checks: ['Filed check.'], guidance: null, limits: null }, changes: [], loosens: [], problems: [], sentences: [] };

/** Files one Check on Studio and stops once the PUT is sent, with that PUT still to be answered. */
async function filing() {
  const page = await far();
  const drafting = byHand(page.server, 'POST', `${FAR}/draft`);
  const put = byHand(page.server, 'PUT', FAR);
  fireEvent.input(await box('New standing order'), { target: { value: 'File it.' } });
  fireEvent.click(button('Draft'));
  await act(() => drafting.answer(200, filedDraft));
  fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
  await vi.waitFor(() => expect(put.asked()).toBe(1));
  return { ...page, put };
}

const addCheck = async (text: string) => {
  fireEvent.input(await box('New Check'), { target: { value: text } });
  fireEvent.click(button('Add'));
};

test.each([
  ['with no unsaved edits', 'Run the tests'],
  ['with an unsaved edit to Checks', 'Run every test'],
])('a Check filed just before the station dropped is not lost by the next save, %s', async (_, first) => {
  const page = await filing();
  if (first !== 'Run the tests') fireEvent.input(await box('Check 1'), { target: { value: first } });
  page.server.hold(FAR);
  await act(() => page.put.answer(200, {}));
  await vi.waitFor(() => expect(page.server.count(`GET ${FAR}`)).toBe(3));
  await page.lose();
  await page.find();
  await vi.waitFor(() => expect(page.server.count(`GET ${FAR}`)).toBe(4));

  await addCheck('Another.');

  await vi.waitFor(() => expect(page.put.bodies[1]).toEqual({ checks: [first, 'Filed check.', 'Another.'] }));
});

test('the load owed on return leaves what was typed meanwhile, and shows what the station holds elsewhere', async () => {
  const page = await filing();
  const lost = page.server.hold(FAR);
  await act(() => page.put.answer(200, {}));
  await vi.waitFor(() => expect(page.server.count(`GET ${FAR}`)).toBe(3));
  await page.lose();
  lost();
  page.server.answers[FAR] = { checks: ['Run the tests', 'Filed check.', 'Added elsewhere.'], guidance: 'Changed elsewhere.' };
  const release = page.server.hold(FAR);
  await page.find();
  await vi.waitFor(() => expect(page.server.count(`GET ${FAR}`)).toBe(4));
  fireEvent.input(await box('Guidance'), { target: { value: 'Typed during the load.' } });

  await act(async () => release());

  expect((await box('Check 3')).value).toBe('Added elsewhere.');
  expect((await box('Guidance')).value).toBe('Typed during the load.');
});

test('a load that failed before the station dropped is asked again on return, and its error goes', async () => {
  const page = await filing();
  const get = byHand(page.server, 'GET', FAR);
  await act(() => page.put.answer(200, {}));
  await act(() => get.answer(500, { error: 'the orders file is busy' }));
  expect((await screen.findByRole('alert')).textContent).toBe('the orders file is busy');
  await page.lose();
  await page.find();

  await act(() => get.answer(200, { checks: ['Run the tests', 'Filed check.'], guidance: 'Keep it small.' }));

  await vi.waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  expect((await box('Check 2')).value).toBe('Filed check.');
});

const WALL_SENTENCE = 'A ship stops after 60 minutes.';

test('the offline page gives the reason once, not again under Limits', async () => {
  const page = await far(false, (server) => {
    server.answers[FAR] = { checks: [], guidance: '', sentences: [{ field: 'ceilings.wall', sentence: WALL_SENTENCE }] };
  });
  await screen.findByRole('link', { name: WALL_SENTENCE });

  await page.lose();

  expect(off(button(WALL_SENTENCE))).toBe(true);
  expect(document.body.textContent).toContain(OFFLINE_LINE);
  expect(screen.queryByText(HELD)).toBeNull();
});

test('a drafted Limit can be removed while the station is offline, since nothing is sent', async () => {
  const page = await far();
  const drafting = byHand(page.server, 'POST', `${FAR}/draft`);
  fireEvent.input(await box('New standing order'), { target: { value: 'Stop after an hour.' } });
  fireEvent.click(button('Draft'));
  await act(() => drafting.answer(200, { ...filedDraft, draft: { checks: [], guidance: null, limits: { ceilings: { wall: 60 } } }, changes: [{ field: 'ceilings.wall', sentence: WALL_SENTENCE }] }));
  await screen.findByRole('button', { name: `Remove change: ${WALL_SENTENCE}` });
  await page.lose();

  fireEvent.click(button(`Remove change: ${WALL_SENTENCE}`));

  await vi.waitFor(() => expect(screen.queryByRole('button', { name: `Remove change: ${WALL_SENTENCE}` })).toBeNull());
});
