// What covers the shell keeps the Inbox from counting as viewed.
import { batch } from '@preact/signals';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { loc } from './router';
import { signedOut } from './session';
import { ShellOverlays } from './ShellOverlays';
import { servedAttention, servedBadge, shipsLink } from './shipsLink';

let posts: string[];
const VIEWED = 'POST /api/v1/inbox/viewed';

beforeEach(() => {
  localStorage.clear();
  posts = [];
  signedOut.value = false;
  shipsLink.value = 'open';
  loc.value = { path: '/app/ships', search: '' };
  batch(() => {
    servedAttention.value = 2;
    servedBadge.value = 2;
  });
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    posts.push(`${init?.method} ${url}`);
    return new Response(null, { status: 204 });
  });
});
afterEach(() => {
  cleanup();
  servedAttention.value = null;
  servedBadge.value = null;
  shipsLink.value = 'connecting';
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const openInbox = () => act(() => void (loc.value = { path: '/app/inbox', search: '' }));

test('opening the Inbox with nothing over it posts viewed', async () => {
  render(<ShellOverlays />);
  expect(posts).toEqual([]);
  await openInbox();
  expect(posts).toEqual([VIEWED]);
});

test.each(['signed-out', 'unreachable'] as const)('posts nothing while the %s screen covers the Inbox', async (link) => {
  shipsLink.value = link;
  render(<ShellOverlays />);
  await openInbox();
  expect(posts).toEqual([]);
  await act(() => void (shipsLink.value = 'open'));
  expect(posts).toEqual([VIEWED]);
});

test('posts nothing while the install sheet covers the Inbox', async () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15');
  vi.spyOn(navigator, 'maxTouchPoints', 'get').mockReturnValue(5);
  Object.defineProperty(navigator, 'standalone', { value: false, configurable: true });
  render(<ShellOverlays />);
  await openInbox();
  expect(posts).toEqual([]);
  await act(() => void fireEvent.click(screen.getByRole('button', { name: 'Got it' })));
  expect(posts).toEqual([VIEWED]);
});
