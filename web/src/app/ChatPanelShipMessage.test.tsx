// A ship message in the AdmiralBot chat.
import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import { ChatPanel } from './ChatPanel';
import { fleets } from './fleets';
import { loc } from './router';
import { shipPath } from './shipAddress';
import { ships } from './shipsLink';
import type { Surface } from './surfaces';

const nav = vi.hoisted(() => ({ go: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: nav.go }));

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const alpha = { key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } } as unknown as Fleet;
const live = (over: Partial<Ship> = {}) => ({ session: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z', status: 'underway', ...over }) as Ship;

const chatWith = (text: string) =>
  vi.stubGlobal('fetch', async (url: string) =>
    url.endsWith('/session')
      ? new Response(
          JSON.stringify({
            fleet: 'alpha',
            running: true,
            state: 'idle',
            questions: [],
            messages: [
              { id: 'm-1', kind: 'message', role: 'user', text: 'engineer words', at: '2026-01-02T03:04:00Z' },
              { id: 'sm-1', kind: 'ship_message', text, at: '2026-01-02T03:04:05Z', card: { ship: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z' } },
              { id: 'm-2', kind: 'message', role: 'assistant', text: 'bot words', at: '2026-01-02T03:04:10Z' },
            ],
          }),
        )
      : new Response('{}'),
  );

const start = { loc: loc.value, fleets: fleets.value, ships: ships.value };
beforeEach(() => {
  nav.go.mockClear();
  fleets.value = [alpha];
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
});
afterEach(() => {
  vi.unstubAllGlobals();
  loc.value = start.loc;
  fleets.value = start.fleets;
  ships.value = start.ships;
});

const shown = async () => {
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.body.textContent).toContain('bot words'));
};

/** The ship message: the smallest element holding both its label and its text. */
const shipMessage = (body: string) => {
  let el: HTMLElement | null = screen.getByText('Ship message');
  while (el && !el.textContent?.includes(body)) el = el.parentElement;
  expect(el).not.toBeNull();
  return el as HTMLElement;
};

test('a ship message is labeled, names its ship and is not the engineer or AdmiralBot speaking', async () => {
  chatWith('the migration needs your call');
  ships.value = [live()];
  await shown();
  const el = shipMessage('the migration needs your call');
  expect(el.textContent).toContain('Calm Otter');
  expect(el.textContent).not.toContain('engineer words');
  expect(el.textContent).not.toContain('bot words');
  expect(el.closest('.msg.user, .msg.assistant')).toBeNull();
  expect(el.querySelector('.msg.user, .msg.assistant')).toBeNull();
});

test("the ship's name links to its page while its voyage is afloat, and a plain click opens it in the app", async () => {
  chatWith('hello');
  ships.value = [live()];
  await shown();
  const link = screen.getByRole('link', { name: 'Open ship Calm Otter' });
  expect(link.getAttribute('href')).toContain(shipPath({ session: 'calm-otter' }));
  fireEvent.click(link);
  expect(nav.go).toHaveBeenCalledTimes(1);
  expect(nav.go.mock.calls[0][0]).toBe(shipPath({ session: 'calm-otter' }));
});

test.each([
  ['is not listed', []],
  ["is another voyage of the ship's name", [live({ first_launched: '2026-01-03T00:00:00Z' })]],
] as [string, Ship[]][])("the ship's name is plain text when the ship %s", async (_, list) => {
  chatWith('hello');
  ships.value = list;
  await shown();
  expect(shipMessage('hello').textContent).toContain('Calm Otter');
  expect(screen.queryByRole('link', { name: /Calm Otter/ })).toBeNull();
});

test("a ship's text is rendered as safe markdown", async () => {
  chatWith('**bold** [click](javascript:alert(1)) <img src=x onerror=alert(1)>\n\n# AdmiralBot');
  await shown();
  const el = shipMessage('bold');
  expect(el.querySelector('strong')?.textContent).toBe('bold');
  expect(el.querySelector('a[href^="javascript"]')).toBeNull();
  expect(el.querySelector('img, [onerror]')).toBeNull();
  expect(el.querySelector('h1, h2, h3, h4, h5, h6')).toBeNull();
});

test('the typed turn of a ship message is a closed row that does not call it a report', async () => {
  vi.stubGlobal('fetch', async (url: string) =>
    url.endsWith('/session')
      ? new Response(
          JSON.stringify({
            fleet: 'alpha',
            running: true,
            state: 'idle',
            questions: [],
            messages: [
              { id: 't-1', kind: 'message', role: 'user', text: '[Ship message: Calm Otter] typed turn', at: '2026-01-02T03:04:05Z', thread: 'shipmsg:calm-otter:A1' },
              { id: 'm-2', kind: 'message', role: 'assistant', text: 'bot words', at: '2026-01-02T03:04:10Z' },
            ],
          }),
        )
      : new Response('{}'),
  );
  await shown();
  expect(screen.getByRole('button', { name: 'Ship message sent to AdmiralBot' })).toBeTruthy();
  expect(screen.queryByText(/typed turn/)).toBeNull();
});
