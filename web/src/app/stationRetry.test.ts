// A failed first read of this station's ID is made again, so its ships become local.
import { afterEach, expect, it, vi } from 'vitest';
import { isLocal, thisStation } from './shipAddress';
import { watchStation } from './stations';
import { SELF } from './testStations';

// router.ts reads the page's location when it loads.
vi.hoisted(() => {
  vi.stubGlobal('location', { pathname: '/app/inbox', search: '' });
  vi.stubGlobal('addEventListener', () => {});
});

afterEach(() => {
  thisStation.value = '';
});

it('reads the station again on the next socket open after a failed read', async () => {
  let reads = 0;
  vi.stubGlobal('fetch', async () => (++reads === 1 ? new Response('{}', { status: 500 }) : new Response(JSON.stringify({ station: { id: SELF } }))));
  let open = () => {};
  watchStation((fn) => ((open = fn), () => {}));
  await vi.waitFor(() => expect(reads).toBe(1));
  expect(isLocal({ station: SELF })).toBe(false);
  open();
  await vi.waitFor(() => expect(isLocal({ station: SELF })).toBe(true));
});
