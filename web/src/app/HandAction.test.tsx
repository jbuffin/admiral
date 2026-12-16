// A hand refused as risk_unaccepted opens the Accept sheet and is sent once more after Accept.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { HandToCommodore } from './HandAction';
import { ALL_IDS, jsonOf, putMergeToken, refused, riskEntry } from './riskFixtures';

let off: () => void;
beforeEach(() => {
  off = putMergeToken();
});
afterEach(() => {
  off();
  cleanup();
  vi.unstubAllGlobals();
});

test('the refusal opens the sheet, and Accept sends the hand once more and closes it', async () => {
  const posts: { path: string; body: unknown }[] = [];
  let tries = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      if (method === 'GET' && /\/risk-acceptance(\?|$)/.test(path)) return jsonOf({ platform: 'darwin', entries: [riskEntry({ harness: 'codex' })] });
      posts.push({ path: path.replace('/api/v1', ''), body: init.body ? JSON.parse(init.body as string) : undefined });
      if (path.endsWith('/commodore')) return ++tries === 1 ? refused({ harness: 'codex', error: 'Nobody has accepted Codex\'s risks on this Mac in this fleet.' }) : jsonOf({ handing: true }, 202);
      if (path.endsWith('/risk-acceptance/codex/darwin')) return jsonOf(riskEntry({ harness: 'codex', counts: true }));
      throw new Error(`unstubbed ${method} ${path}`);
    }),
  );
  render(<HandToCommodore ship={{ session: 'r1', name: 'Zulu', fleet: 'zulu', harness: 'codex', status: 'needs_you' } as Ship} />);
  fireEvent.click(screen.getByRole('button', { name: 'Hand to Commodore' }));
  const hand = screen.getByRole('dialog', { name: 'Hand to Commodore' });
  fireEvent.click(within(hand).getByRole('button', { name: 'Hand to Commodore' }));
  const risks = await screen.findByRole('dialog', { name: "Accept Codex's risks on the Mac?" });
  fireEvent.click(within(risks).getByRole('button', { name: /^Accept/ }));
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Hand to Commodore' })).toBeNull());
  expect(posts.map((p) => p.path)).toEqual(['/ships/r1/commodore', '/fleets/zulu/risk-acceptance/codex/darwin', '/ships/r1/commodore']);
  expect(posts[1].body).toEqual({ ids: ALL_IDS });
  expect(posts[2].body).toEqual({ kind: 'issue' });
});
