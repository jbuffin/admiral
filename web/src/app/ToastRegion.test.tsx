import { act, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';

const h = vi.hoisted(() => ({ listener: null as null | ((m: { type: string; [k: string]: unknown }) => void), go: vi.fn(), chime: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: h.go }));
vi.mock('../chime', async (orig) => ({ ...(await orig<typeof import('../chime')>()), chime: h.chime }));
vi.mock('./shipsLink', async (orig) => ({
  ...(await orig<typeof import('./shipsLink')>()),
  onShipsMessage: (fn: typeof h.listener) => {
    h.listener = fn;
    return () => (h.listener = null);
  },
}));

import { muted } from '../chime';
import { ToastRegion } from './ToastRegion';
import { ships } from './shipsLink';

const HOSTILE = '<img src=x onerror="window.__xss=1"> <script>window.__xss=1</script>';
const alert = (over: Record<string, unknown> = {}) => ({ type: 'alert', name: 'Mizzen', line: 'wants to run Bash', tag: 'needs-you:s1', session: 's1', fleet: 'zulu', ...over });
// Through JSON, as off the socket, so a field left undefined is absent.
const send = (m: Record<string, unknown>) => act(() => h.listener!(JSON.parse(JSON.stringify(m)) as { type: string }));
let n = 0;

beforeEach(() => {
  h.go.mockClear();
  h.chime.mockClear();
  muted.value = false;
  ships.value = [{ session: 's1', status: 'needs_you' } as Ship];
  // The queue is module-level, so every test uses its own tag and dismisses what it opened.
  n++;
});

afterEach(() => {
  for (const b of screen.queryAllByRole('button', { name: 'Dismiss' })) fireEvent.click(b);
});

const arrive = async (over: Record<string, unknown> = {}) => {
  render(<ToastRegion />);
  send(alert({ tag: `t${n}`, ...over }));
  return screen.findByRole('button', { name: new RegExp(String(over.name ?? 'Mizzen')) });
};

test('a ship that starts waiting brings a toast naming it with its line, and a tap opens its Peek in its fleet and clears the toast', async () => {
  const toast = await arrive();
  expect(toast.textContent).toContain('wants to run Bash');
  expect(h.chime).toHaveBeenCalledTimes(1);
  fireEvent.click(toast);
  expect(h.go).toHaveBeenCalledWith('/app/inbox/s1', '?fleet=zulu');
  expect(screen.queryByRole('button', { name: /Mizzen/ })).toBeNull();
});

test('a toast for an entry that is gone lands on the Inbox, not a Peek that is empty', async () => {
  ships.value = [];
  fireEvent.click(await arrive());
  expect(h.go).toHaveBeenCalledWith('/app/inbox', '?fleet=zulu');
});

test.each([
  ['AdmiralBot’s reply', { target: 'chat', message: 'm1' }, '/app/chat/zulu/message/m1'],
  ['a routine run', { target: 'routine', routine: 'r1' }, '/app/routines/r1'],
])('a tap on a toast for %s, which names no ship, opens it', async (_, over, path) => {
  fireEvent.click(await arrive({ session: undefined, ...over }));
  expect(h.go).toHaveBeenCalledWith(path, '?fleet=zulu');
});

test('markup in a toast shows as text and nothing in it runs, and Dismiss removes it without going anywhere', async () => {
  const toast = await arrive({ name: 'Hostile', line: HOSTILE });
  expect(toast.textContent).toContain(HOSTILE);
  expect(document.querySelector('img, script')).toBeNull();
  expect((window as unknown as { __xss?: number }).__xss).toBeUndefined();
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  expect(screen.getByRole('status').textContent).not.toContain(HOSTILE);
  expect(h.go).not.toHaveBeenCalled();
});

test('a muted engineer still gets the toast, with no chime, and a message that is not an alert brings nothing', async () => {
  muted.value = true;
  await arrive({ name: 'Quiet' });
  expect(h.chime).not.toHaveBeenCalled();
  send({ type: 'ships', ships: [] });
  expect(screen.getAllByRole('button', { name: /Quiet|Dismiss/ })).toHaveLength(2);
});

const fromAnotherPage = (value: string | null) =>
  act(() => {
    if (value === null) localStorage.clear();
    else localStorage.setItem('admiral.muted', value);
    window.dispatchEvent(new StorageEvent('storage', { key: value === null ? null : 'admiral.muted', newValue: value, storageArea: localStorage }));
  });

test('another page muting the sound silences the next alert, and unmuting brings the chime back', async () => {
  localStorage.clear();
  render(<ToastRegion />);
  fromAnotherPage('1');
  expect(muted.value).toBe(true);
  send(alert({ tag: `m${n}` }));
  expect(h.chime).not.toHaveBeenCalled();
  fromAnotherPage('0');
  expect(muted.value).toBe(false);
  send(alert({ tag: `u${n}`, session: 's1' }));
  expect(h.chime).toHaveBeenCalledTimes(1);
  localStorage.clear();
});

test('another page clearing storage returns the sound to on', () => {
  localStorage.setItem('admiral.muted', '1');
  muted.value = true;
  render(<ToastRegion />);
  fromAnotherPage(null);
  expect(muted.value).toBe(false);
});

test('a change to another key, or in session storage, leaves the sound alone', () => {
  render(<ToastRegion />);
  act(() => {
    localStorage.setItem('admiral.muted', '1');
    window.dispatchEvent(new StorageEvent('storage', { key: 'admiral.other', newValue: '1', storageArea: localStorage }));
    window.dispatchEvent(new StorageEvent('storage', { key: 'admiral.muted', newValue: '1', storageArea: sessionStorage }));
  });
  expect(muted.value).toBe(false);
  localStorage.clear();
});

test('following another page writes nothing back', () => {
  render(<ToastRegion />);
  localStorage.setItem('admiral.muted', '1');
  const set = vi.spyOn(Storage.prototype, 'setItem');
  act(() => {
    window.dispatchEvent(new StorageEvent('storage', { key: 'admiral.muted', newValue: '1', storageArea: localStorage }));
  });
  expect(muted.value).toBe(true);
  expect(set).not.toHaveBeenCalled();
  set.mockRestore();
  localStorage.clear();
});
