import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, onTestFinished, test, vi } from 'vitest';
import type { FixOffer, MooredPR, Ship } from './api';
import { AnswerReviewSheet } from './AnswerReview';
import { FixSheet } from './Fix';
import { ReReviewSheet } from './ReReview';
import { thisStation } from './shipAddress';
import { SELF, STUDIO } from './testStations';
import { ALL_IDS, jsonOf, putMergeToken, refused, riskEntry } from './riskFixtures';

// Each resume route answering risk_unaccepted opens the same Accept sheet and sends its request once more after Accept.
let off: () => void;
beforeEach(() => {
  off = putMergeToken();
});
afterEach(() => {
  off();
  cleanup();
  vi.unstubAllGlobals();
});

const PR = 'https://github.com/acme/api/pull/7';
const pr = { url: PR, state: 'OPEN', review: 'CHANGES_REQUESTED', checks: '', mergeable: '', conflicts: false, feedback: 1, answer: `resume feedback round 1 on ${PR}` } as MooredPR;
const fix: FixOffer = { pr: PR, command: `resume feedback round 1 on ${PR}`, problems: [{ pr: PR, conflicts: true }] };

// The path of every POST in order; the first answer to the resume route is the refusal.
function serve(route: string) {
  const posts: { path: string; body: unknown }[] = [];
  let tries = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      if (method === 'GET' && /\/risk-acceptance(\?|$)/.test(path)) return jsonOf({ platform: 'darwin', entries: [riskEntry()] });
      posts.push({ path: path.replace('/api/v1', ''), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (path.endsWith(route)) return ++tries === 1 ? refused() : jsonOf({}, 201);
      if (path.endsWith('/risk-acceptance/copilot/darwin')) return jsonOf(riskEntry({ counts: true }));
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
  return posts;
}

async function acceptSheet() {
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  fireEvent.click(within(dialog).getByRole('button', { name: /^Accept/ }));
}

test('Answer review: the refusal opens the sheet, and Accept sends the answer once more and closes', async () => {
  const posts = serve('/answer-review');
  const onClose = vi.fn();
  render(<AnswerReviewSheet ship={{ session: 'r1', name: 'Zulu', prs: [pr] } as Ship} pr={pr} onClose={onClose} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Answer review' }));
  await acceptSheet();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts.map((p) => p.path)).toEqual(['/ships/r1/answer-review', '/fleets/zulu/risk-acceptance/copilot/darwin', '/ships/r1/answer-review']);
  expect(posts[1].body).toEqual({ ids: ALL_IDS });
  expect(posts[2].body).toEqual({ pr: PR });
});

test('Re-review: the refusal opens the sheet, and Accept sends the re-review once more and closes', async () => {
  const posts = serve('/rereview');
  const onClose = vi.fn();
  render(<ReReviewSheet ship={{ session: 'r2', name: 'Zulu', prs: [pr] } as Ship} sendUrl={PR} onClose={onClose} />);
  fireEvent.click(screen.getByRole('button', { name: /^Re-review/ }));
  await acceptSheet();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts.map((p) => p.path)).toEqual(['/ships/r2/rereview', '/fleets/zulu/risk-acceptance/copilot/darwin', '/ships/r2/rereview']);
  expect(posts[2].body).toEqual({ url: PR });
});

test('Fix: the refusal opens the sheet, and Accept sends the fix once more and closes', async () => {
  const posts = serve('/fix');
  const onClose = vi.fn();
  render(<FixSheet ship={{ session: 'r3', name: 'Zulu', fix } as Ship} onClose={onClose} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Fix PR' }));
  await acceptSheet();
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(posts.map((p) => p.path)).toEqual(['/ships/r3/fix', '/fleets/zulu/risk-acceptance/copilot/darwin', '/ships/r3/fix']);
});

test('a resume refused again after Accept shows that error and is not sent a third time', async () => {
  const posts: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      if (init.method === 'GET') return jsonOf({ platform: 'darwin', entries: [riskEntry()] });
      posts.push(path.replace('/api/v1', ''));
      if (path.endsWith('/risk-acceptance/copilot/darwin')) return jsonOf(riskEntry({ counts: true }));
      return posts.length === 1 ? refused() : jsonOf({ error: 'the ship is no longer moored' }, 409);
    }),
  );
  const onClose = vi.fn();
  render(<FixSheet ship={{ session: 'r4', name: 'Zulu', fix } as Ship} onClose={onClose} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Fix PR' }));
  await acceptSheet();
  await waitFor(() => expect(screen.getByText('the ship is no longer moored')).toBeTruthy());
  expect(posts).toEqual(['/ships/r4/fix', '/fleets/zulu/risk-acceptance/copilot/darwin', '/ships/r4/fix']);
  expect(onClose).not.toHaveBeenCalled();
});

test('a resume refused on another station shows the list read-only and records nothing here', async () => {
  const posts = serve('/fix');
  thisStation.value = SELF;
  onTestFinished(() => void (thisStation.value = ''));
  render(<FixSheet ship={{ session: 'r5', name: 'Zulu', station: STUDIO, fix } as Ship} onClose={vi.fn()} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Fix PR' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  expect(within(dialog).getByText(/own Admiral page/)).toBeTruthy();
  expect(within(dialog).queryByRole('button', { name: /^Accept/ })).toBeNull();
  expect(posts).toHaveLength(1);
});

test('a ship that carries a station ID before this station\'s loads is treated as local and can accept', async () => {
  const posts = serve('/fix');
  thisStation.value = '';
  render(<FixSheet ship={{ session: 'r6', name: 'Zulu', station: SELF, fix } as Ship} onClose={vi.fn()} onBusy={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Fix PR' }));
  const dialog = await screen.findByRole('dialog', { name: "Accept Copilot's risks on the Mac?" });
  expect(within(dialog).getByRole('button', { name: /^Accept/ })).toBeTruthy();
  expect(posts).toHaveLength(1);
});
