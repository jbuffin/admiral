import { render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { ChatPanel } from './ChatPanel';
import { fleets } from './fleets';
import { loc } from './router';
import type { Surface } from './surfaces';

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const alpha = { key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } } as unknown as Fleet;
const text = 'Calm Otter stalled and needs the engineer: 2 nudges did not get it going again.';

const start = { loc: loc.value, fleets: fleets.value };
beforeEach(() => {
  fleets.value = [alpha];
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
  vi.stubGlobal('fetch', async (url: string) =>
    url.endsWith('/session')
      ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', questions: [], messages: [{ id: 'stall-line-calm-otter-1', kind: 'stall', text, at: '2026-01-02T03:04:05Z' }] }))
      : new Response('{}'),
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  loc.value = start.loc;
  fleets.value = start.fleets;
});

test('a stalled ship’s give-up line shows as a notice, not as a divider', async () => {
  render(<ChatPanel surface={surface} title phone />);
  const notice = await screen.findByRole('note');
  expect(notice.textContent).toContain('Ship stalled');
  expect(notice.textContent).toContain(text);
  expect(screen.queryByRole('separator')).toBeNull();
});
