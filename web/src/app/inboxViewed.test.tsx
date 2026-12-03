// When the client tells the server the Inbox was viewed.
import { batch, signal } from '@preact/signals';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { watchInboxViewed } from './inboxViewed';
import { modulePath } from './modules';
import { loc } from './router';
import { peekPath } from './shipAddress';
import { servedAttention, servedBadge } from './shipsLink';

let posts: string[];
let visibility: DocumentVisibilityState;
const overlay = signal(false);
let stop: (() => void) | undefined;

beforeEach(() => {
  vi.useFakeTimers();
  posts = [];
  visibility = 'visible';
  overlay.value = false;
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    posts.push(`${init?.method} ${url}`);
    return new Response(null, { status: 204 });
  });
});
afterEach(() => {
  stop?.();
  stop = undefined;
  servedAttention.value = null;
  servedBadge.value = null;
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const at = (path: string) => (loc.value = { path, search: '' });
// One message sets both, so no reader sees the count without its badge.
const serve = (badge: number) =>
  batch(() => {
    servedAttention.value = 3;
    servedBadge.value = badge;
  });
const show = (state: DocumentVisibilityState) => {
  visibility = state;
  document.dispatchEvent(new Event('visibilitychange'));
};
const watch = () => (stop = watchInboxViewed(overlay));
const VIEWED = 'POST /api/v1/inbox/viewed';
// Runs out anything deferred, so a late post can't slip past a look.
const settle = () => vi.advanceTimersByTimeAsync(1000);
const posted = async (...want: string[]) => {
  await settle();
  expect(posts).toEqual(want);
};

test('posts when the Inbox is on screen with something new', async () => {
  at('/app/inbox');
  serve(2);
  watch();
  await posted(VIEWED);
});

test.each([
  ['the Ships surface', '/app/ships'],
  ['a ship view', '/app/ships/s1'],
  ['a module page', modulePath('linear')],
])('posts nothing on %s, then posts when the Inbox opens', async (_, path) => {
  at(path);
  serve(2);
  watch();
  serve(3);
  await posted();
  at('/app/inbox');
  await posted(VIEWED);
});

test('counts an open Peek as viewing the Inbox', async () => {
  at(peekPath({ session: 's1', item: 'q-1' }));
  serve(1);
  watch();
  await posted(VIEWED);
});

test('posts nothing while the page is hidden, then posts when it becomes visible', async () => {
  at('/app/inbox');
  visibility = 'hidden';
  serve(1);
  watch();
  serve(2);
  await posted();
  show('visible');
  await posted(VIEWED);
});

test('posts nothing under an overlay, then posts when it closes', async () => {
  at('/app/inbox');
  overlay.value = true;
  serve(1);
  watch();
  serve(2);
  await posted();
  overlay.value = false;
  await posted(VIEWED);
});

test('posts nothing at a badge of zero, and posts each time something new arrives while viewing', async () => {
  at('/app/inbox');
  serve(0);
  watch();
  show('hidden');
  show('visible');
  await posted();
  serve(1);
  await posted(VIEWED);
  serve(0);
  serve(1);
  await posted(VIEWED, VIEWED);
});
