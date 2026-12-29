import { act, cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { SessionHost } from './api';
import { SessionHostBanner } from './SessionHostBanner';
import { sessionHost } from './shipsLink';

const outdated = (ships: number): SessionHost => ({ state: 'outdated', version: '0.9.0', ships });
const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }), { detail: 1 });
const open = () => press('Restart session host');
const confirm = () => fireEvent.click(screen.getAllByRole('button', { name: 'Restart session host' }).at(-1)!, { detail: 1 });
const dialog = () => screen.getByRole('dialog').textContent;

afterEach(() => {
  cleanup();
  sessionHost.value = null;
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

test('the restart is offered only for an outdated session host', () => {
  for (const host of [null, { state: 'ok', ships: 2 }, { state: 'down', ships: 2 }] as (SessionHost | null)[]) {
    sessionHost.value = host;
    render(<SessionHostBanner />);
    expect(screen.queryByRole('button')).toBeNull();
    cleanup();
  }
  sessionHost.value = outdated(2);
  render(<SessionHostBanner />);
  const said = screen.getByRole('status').textContent;
  expect(said).toContain('Admiral was updated');
  expect(said).toContain('older version (0.9.0)');
  expect(said).toContain('Nothing new can start until you restart it');
  expect(said).toContain('2 ships are running');
});

test.each([
  [0, 'No ships are running', 'A running chat, crew boat or setup terminal ends.'],
  [1, '1 ship is running', '1 ship will end and then show as lost. Most lost ships can be resumed.'],
  [3, '3 ships are running', '3 ships will end and then show as lost. Most can be resumed.'],
])('the confirmation says what ends with %i ships', (ships, banner, sheet) => {
  sessionHost.value = outdated(ships);
  render(<SessionHostBanner />);
  expect(screen.getByRole('status').textContent).toContain(banner);
  open();
  expect(dialog()).toContain(sheet);
  expect(dialog()).toContain('chat, crew boat or setup terminal');
  if (!ships) expect(dialog()).not.toContain('lost');
});

test('cancel sends nothing', () => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  sessionHost.value = outdated(1);
  render(<SessionHostBanner />);
  open();
  press('Cancel');
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

test('confirming posts the restart with the page token, holds the button, and a failure can be tried again', async () => {
  vi.useFakeTimers();
  // Past the shortest time a spinner stays up.
  const settled = () => vi.advanceTimersByTimeAsync(1_000);
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = 'fake-token-page';
  document.head.append(meta);
  let answer!: (r: Response) => void;
  const fetch = vi.fn(() => new Promise<Response>((resolve) => (answer = resolve)));
  vi.stubGlobal('fetch', fetch);
  sessionHost.value = outdated(1);
  render(<SessionHostBanner />);
  open();
  confirm();

  expect(screen.queryByRole('dialog')).toBeNull();
  expect(fetch).toHaveBeenCalledWith('/api/v1/session-host/restart', expect.objectContaining({ method: 'POST', headers: { 'X-Admiral-Merge-Token': 'fake-token-page' } }));
  const button = screen.getByRole('button', { name: 'Restart session host' });
  expect(button.getAttribute('aria-busy')).toBe('true');

  answer(new Response(JSON.stringify({ error: 'End it in Task Manager.' }), { status: 500 }));
  await settled();
  expect(screen.getByRole('alert').textContent).toBe('End it in Task Manager.');
  expect(button.getAttribute('aria-busy')).toBeNull();

  open();
  confirm();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole('alert')).toBeNull();
  answer(new Response(null, { status: 204 }));
  await settled();
  expect(button.getAttribute('aria-busy')).toBeNull();
  // The banner goes when the server says so, not on the click.
  expect(screen.getByRole('status')).toBeTruthy();
  meta.remove();
});

test('an open confirmation and an old failure are gone once the host was no longer outdated', async () => {
  vi.useFakeTimers();
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'End it in Task Manager.' }), { status: 500 })));
  const hostIs = (host: SessionHost) => act(() => void (sessionHost.value = host));
  sessionHost.value = outdated(1);
  render(<SessionHostBanner />);
  open();
  confirm();
  await act(async () => void (await vi.advanceTimersByTimeAsync(1_000)));
  expect(screen.getByRole('alert')).toBeTruthy();
  open();

  await hostIs({ state: 'ok', ships: 0 });
  await hostIs(outdated(1));

  expect(screen.queryByRole('dialog')).toBeNull();
  expect(screen.queryByRole('alert')).toBeNull();
});

test.each([
  ['a fleet', { fleet: 'quasar', ships: 2 }, /quasar/i],
  ['the station', { ships: 1 }, /station/i],
])('%s tmux server that stopped answering is told of, with nothing to press', (_who, server, named) => {
  sessionHost.value = { state: 'not_answering', ships: server.ships, not_answering: [server] };
  render(<SessionHostBanner />);
  const said = screen.getByRole('status').textContent;
  expect(said).toMatch(named);
  expect(said).toContain('tmux server');
  expect(said).toContain('stopped answering');
  expect(said).toContain('kept');
  expect(said).toContain('may still be running');
  expect(said).toContain('reconnects');
  expect(said).not.toContain('lost');
  expect(screen.queryByRole('button')).toBeNull();
});
