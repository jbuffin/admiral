// The Inbox tab carries the count the browser tab's dot shows, and shows none when there is no dot.
import { cleanup, render, screen } from '@testing-library/preact';
import { afterEach, expect, onTestFinished, test, vi } from 'vitest';
import { boot, socket, stopAll, stubServer } from './testRemoteFleets';

const timers = vi.spyOn(globalThis, 'setInterval');
afterEach(() => {
  cleanup();
  for (const r of timers.mock.results) clearInterval(r.value as ReturnType<typeof setInterval>);
  timers.mockClear();
  stopAll();
});

// Compiled while the file is collected, so no test's time limit pays for the first import on a loaded machine.
await import('./Shell');

test.each([
  ['desktop', false],
  ['phone', true],
])('the Inbox tab shows the dot’s count as items arrive and are answered, and none once the dot clears (%s)', async (_, phone) => {
  vi.stubGlobal('matchMedia', () => ({ matches: phone, addEventListener() {}, removeEventListener() {} }));
  const icon = document.createElement('link');
  icon.rel = 'icon';
  icon.href = '/favicon.svg';
  document.head.append(icon);
  onTestFinished(() => icon.remove());
  stubServer();
  await boot('/app/ships');
  const { Shell } = await import('./Shell');
  render(<Shell />);
  const inbox = () => screen.getByRole('link', { name: /^Inbox/ });
  const count = () => inbox().querySelector('.nav-count.needs')?.textContent ?? null;
  const dot = () => icon.href.startsWith('data:');
  await vi.waitFor(() => expect(inbox()).toBeTruthy());
  expect(count()).toBeNull();

  socket().receive({ type: 'attention', count: 2, badge: 2 });
  await vi.waitFor(() => expect(count()).toBe('2'));
  expect(dot()).toBe(true);

  socket().receive({ type: 'attention', count: 3, badge: 3 });
  await vi.waitFor(() => expect(count()).toBe('3'));

  // Two of the three were viewed: the dot and the tab both count the one still new.
  socket().receive({ type: 'attention', count: 3, badge: 1 });
  await vi.waitFor(() => expect(count()).toBe('1'));
  expect(dot()).toBe(true);

  socket().receive({ type: 'attention', count: 0, badge: 0 });
  await vi.waitFor(() => expect(count()).toBeNull());
  expect(dot()).toBe(false);

  // A server that serves no badge drives the dot from its count, and so does the tab.
  socket().receive({ type: 'attention', count: 4 });
  await vi.waitFor(() => expect(count()).toBe('4'));
  expect(dot()).toBe(true);
});
