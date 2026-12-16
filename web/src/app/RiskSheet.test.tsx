import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fleets } from './fleets';
import { RiskSheet } from './RiskSheet';
import { ALL_IDS, COPILOT_RISKS, jsonOf, putMergeToken, riskEntry } from './riskFixtures';

// The Accept sheet's own behavior: copy, the list, a list that grew, a failed accept and a fleet this station can't accept for.
let unmount: () => void;
beforeEach(() => {
  unmount = putMergeToken();
  fleets.value = [{ key: 'zulu', name: 'Zulu', color: '#123456' }] as never;
});
afterEach(() => {
  unmount();
  fleets.value = [];
  cleanup();
  vi.unstubAllGlobals();
});

interface Sent {
  method: string;
  path: string;
  token: string | null;
  body: unknown;
}

function serve(opts: { lists?: unknown[]; platform?: string; accept?: () => Response | Promise<Response> } = {}) {
  const sent: Sent[] = [];
  const lists = [...(opts.lists ?? [[riskEntry()]])];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      sent.push({ method, path, token: new Headers(init.headers).get('X-Admiral-Merge-Token'), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (method === 'GET' && /\/risk-acceptance(\?|$)/.test(path)) return jsonOf({ platform: opts.platform ?? 'darwin', entries: lists.length > 1 ? lists.shift() : lists[0] });
      if (method === 'POST' && /\/fleets\/zulu\/risk-acceptance\/[^/]+\/[^/]+$/.test(path)) return (opts.accept ?? (() => jsonOf(riskEntry({ record: { ids: ALL_IDS, version: '1.0.126', date: '2026-12-15T10:00:00Z' }, counts: true }))))();
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
  return sent;
}
const accepts = (sent: Sent[]) => sent.filter((s) => s.method === 'POST');

const open = (over: Partial<Parameters<typeof RiskSheet>[0]> = {}) => {
  const props = { refusal: { fleet: 'zulu', harness: 'copilot', platform: 'darwin' }, what: 'Tighten the api limits', onAccepted: vi.fn(), onClose: vi.fn(), ...over };
  return { ...props, ...render(<RiskSheet {...props} />) };
};
const accept = () => screen.getByRole('button', { name: /^Accept/ });

test('a first launch asks "Accept Copilot\'s risks on the Mac?", names the fleet, version and OS, and numbers the server\'s risks', async () => {
  serve();
  open();
  expect(await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" })).toBeTruthy();
  expect(screen.getByText('Zulu fleet · Copilot 1.0.126 · macOS')).toBeTruthy();
  const items = screen.getAllByRole('listitem');
  expect(items).toHaveLength(COPILOT_RISKS.length);
  COPILOT_RISKS.forEach((r, i) => expect(items[i].textContent).toContain(r.title));
  expect(screen.getByRole('list').tagName).toBe('OL');
  expect(screen.getByText(/Tighten the api limits/)).toBeTruthy();
  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Accept and launch']);
});

test('the wording renders as markdown through the shared renderer, never as raw text', async () => {
  serve();
  open();
  await screen.findByRole('list');
  expect(screen.getByRole('dialog').querySelector('strong')?.textContent).toBe('guard hook');
  expect(screen.getByRole('dialog').textContent).not.toContain('**');
});

test('on Windows the title and the line say Windows, and an empty version is left out of the line', async () => {
  serve({ lists: [[riskEntry({ platform: 'windows', version: '' })]], platform: 'windows' });
  open({ refusal: { fleet: 'zulu', harness: 'copilot', platform: 'windows' } });
  expect(await screen.findByRole('dialog', { name: "Accept Copilot's risks on Windows?" })).toBeTruthy();
  expect(screen.getByText('Zulu fleet · Copilot · Windows')).toBeTruthy();
});

test('Accept records every current id with the merge token, then does the held action once', async () => {
  const sent = serve();
  const { onAccepted, onClose } = open();
  await screen.findByRole('list');
  fireEvent.click(accept());
  await waitFor(() => expect(onAccepted).toHaveBeenCalledTimes(1));
  expect(accepts(sent)).toEqual([{ method: 'POST', path: '/api/v1/fleets/zulu/risk-acceptance/copilot/darwin', token: 'fake-merge-token', body: { ids: ALL_IDS } }]);
  expect(onClose).not.toHaveBeenCalled();
});

test('Cancel records nothing and does nothing', async () => {
  const sent = serve();
  const { onAccepted, onClose } = open();
  await screen.findByRole('list');
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(onClose).toHaveBeenCalledTimes(1);
  expect(onAccepted).not.toHaveBeenCalled();
  expect(accepts(sent)).toEqual([]);
});

test('a list that grew asks again with only the new risk, marked New, and folds the rest under the date', async () => {
  const older = ALL_IDS.filter((id) => id !== 'role-is-label');
  serve({ lists: [[riskEntry({ record: { ids: older, version: '1.0.120', date: '2026-12-01T09:00:00Z' }, new: ['role-is-label'] })]] });
  const { onAccepted } = open();
  expect(await screen.findByRole('dialog', { name: 'Copilot on the Mac has a new risk' })).toBeTruthy();
  const shown = screen.getAllByRole('listitem').filter((li) => !li.closest('details'));
  expect(shown).toHaveLength(1);
  expect(shown[0].textContent).toContain('A role is only a label');
  expect(within(shown[0]).getByText('New')).toBeTruthy();
  const folded = screen.getByText(/^4 you already accepted on \w+ \d+$/).closest('details')!;
  expect(folded.textContent).toContain('The permission guard is not checked');
  expect(folded.textContent).not.toContain('A role is only a label');
  expect(folded.textContent).toMatch(/Dec 1(?!\d)/);

  fireEvent.click(accept());
  await waitFor(() => expect(onAccepted).toHaveBeenCalled());
});

test('two new risks say "new risks" and a list that grew posts every current id, old and new', async () => {
  const sent = serve({ lists: [[riskEntry({ record: { ids: ALL_IDS.slice(0, 3), version: '1.0.120', date: '2026-12-01T09:00:00Z' }, new: ALL_IDS.slice(3) })]] });
  open();
  expect(await screen.findByRole('dialog', { name: 'Copilot on the Mac has new risks' })).toBeTruthy();
  fireEvent.click(accept());
  await waitFor(() => expect(accepts(sent)).toHaveLength(1));
  expect(accepts(sent)[0].body).toEqual({ ids: ALL_IDS });
});

test.each([
  [401, 'Sign in again.'],
  [403, 'accepted and withdrawn only in this Admiral\'s own page'],
  [404, 'no such fleet'],
  [409, 'accept this on the station that runs the ship'],
])('an accept answered %i shows the server\'s error in the sheet and does nothing else', async (status, error) => {
  const sent = serve({ accept: () => jsonOf({ error }, status) });
  const { onAccepted, onClose } = open();
  await screen.findByRole('list');
  fireEvent.click(accept());
  expect((await screen.findByRole('alert')).textContent).toBe(error);
  expect(onAccepted).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(accepts(sent)).toHaveLength(1);
});

test('a network error on Accept shows its message and does nothing else', async () => {
  const sent = serve({
    accept: () => {
      throw new TypeError('Load failed');
    },
  });
  const { onAccepted } = open();
  await screen.findByRole('list');
  fireEvent.click(accept());
  expect((await screen.findByRole('alert')).textContent).toBe('Load failed');
  expect(onAccepted).not.toHaveBeenCalled();
  expect(accepts(sent)).toHaveLength(1);
});

test('a 400 because the list changed under the sheet refetches and shows the new list, with nothing launched', async () => {
  const grown = riskEntry({ risks: [...COPILOT_RISKS, { id: 'sixth', title: 'A sixth risk', wording: 'New in this release.' }], new: ['sixth'], record: { ids: ALL_IDS, version: '1.0.120', date: '2026-12-01T09:00:00Z' } });
  const sent = serve({ lists: [[riskEntry()], [grown]], accept: () => jsonOf({ error: 'the list changed' }, 400) });
  const { onAccepted } = open();
  await screen.findByRole('list');
  fireEvent.click(accept());
  expect((await screen.findByRole('alert')).textContent).toBe('the list changed');
  expect(await screen.findByText('A sixth risk')).toBeTruthy();
  expect(sent.filter((s) => s.method === 'GET')).toHaveLength(2);
  expect(onAccepted).not.toHaveBeenCalled();
});

test('a fleet on another station shows the list read-only, says where to accept it, and has no Accept button', async () => {
  const sent = serve({ lists: [[riskEntry({ fleet: 'other', record: { ids: ALL_IDS.slice(0, 3), version: '1.0.120', date: '2026-12-01T09:00:00Z' }, new: ALL_IDS.slice(3) })]] });
  open({ refusal: { fleet: 'studio-work', harness: 'copilot', platform: 'darwin' }, stationName: 'Studio' });
  await screen.findByRole('list');
  expect(screen.queryByText('New')).toBeNull();
  expect(screen.queryByText(/you already accepted/)).toBeNull();
  expect(screen.getAllByRole('listitem')).toHaveLength(COPILOT_RISKS.length);
  expect(screen.getByText("Accept these on Studio's own Admiral page")).toBeTruthy();
  expect(screen.queryByRole('button', { name: /accept/i })).toBeNull();
  expect(accepts(sent)).toEqual([]);
});

test('a remote fleet with no local entry for that harness and platform says there is no risk list', async () => {
  serve({ lists: [[riskEntry({ harness: 'codex' })]] });
  open({ refusal: { fleet: 'studio-work', harness: 'copilot', platform: 'darwin' }, stationName: 'Studio' });
  expect(await screen.findByText(/no risk list for Copilot/)).toBeTruthy();
});

test('a refusal for another platform than this station\'s is read-only too', async () => {
  serve({ lists: [[riskEntry({ platform: 'windows' })]], platform: 'darwin' });
  open({ refusal: { fleet: 'zulu', harness: 'copilot', platform: 'windows' } });
  await screen.findByRole('list');
  expect(screen.queryByRole('button', { name: /accept/i })).toBeNull();
  expect(screen.getByText(/Admiral page/)).toBeTruthy();
});

test('the sheet scrolls inside the viewport and keeps its buttons touchable', async () => {
  serve();
  open();
  await screen.findByRole('list');
  const dialog = screen.getByRole('dialog');
  expect(dialog.closest('.backdrop')?.className).toContain('launch-backdrop');
  expect(dialog.closest('.backdrop')?.className).toContain('stop-backdrop');
  expect(dialog.className).toContain('wide');
  expect(dialog.querySelector('.launch-foot')).toBeTruthy();
});

test('opened from Settings the button reads "Accept", the lead is the first-time one with no held launch, and Accept records then calls onAccepted', async () => {
  const sent = serve();
  const { onAccepted } = open({ from: 'settings', what: undefined });
  await screen.findByRole('list');
  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Accept']);
  const text = screen.getByRole('dialog').textContent ?? '';
  expect(text).toContain('Copilot is less safe than Claude');
  expect(text).not.toMatch(/held|Held/);
  expect(text).not.toContain('Accept and launch');
  fireEvent.click(accept());
  await waitFor(() => expect(onAccepted).toHaveBeenCalledTimes(1));
  expect(accepts(sent)).toHaveLength(1);
  expect(screen.queryByText(/held launch runs/)).toBeNull();
});

test('an Inbox item that names nothing held or waiting is a refused crew boat: the lead says nothing relaunches and the button reads "Accept"', async () => {
  const sent = serve();
  const { onAccepted } = open({ what: 'a crew boat', inbox: { at: '2026-12-15T12:00:00Z' } });
  await screen.findByRole('list');
  const lead = screen.getByRole('dialog').querySelector('.hr-lead')?.textContent ?? '';
  expect(lead).toMatch(/^A crew boat was refused, not held, on Dec 15(?!\d)/);
  expect(lead).toContain("nobody has accepted Copilot's risks on the Mac in this fleet");
  expect(lead).toContain("Accepting lets the next crew boat launch. It doesn't relaunch this one.");
  expect(lead).not.toContain('can go ahead');
  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Accept']);
  fireEvent.click(accept());
  await waitFor(() => expect(onAccepted).toHaveBeenCalledTimes(1));
  expect(accepts(sent)[0].body).toEqual({ ids: ALL_IDS });
});
