// Each surface of another station's fleet draws before, and without, that station's config.
import { render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { AWAY, boot, dock, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

const CONFIG = `/api/v1/stations/${STUDIO}/config`;
const switcher = () => document.querySelector('.switcher > button[aria-haspopup]') as HTMLElement;
const launch = () => screen.queryByRole('button', { name: 'Launch' });

async function show(path: string, setup: (server: ReturnType<typeof stubServer>) => void = () => {}) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  setup(server);
  const page = await boot(`${path}?fleet=${AWAY}`);
  const { Shell } = await import('./Shell');
  render(<Shell />);
  return { server, ...page };
}
const opened = async (server: ReturnType<typeof stubServer>) => {
  await vi.waitFor(() => expect(switcher().textContent).toContain('Far harbor'));
  await vi.waitFor(() => expect(server.count(`GET ${CONFIG}`)).toBeGreaterThan(0));
};

test.each([
  ['/app/ships', () => screen.getByRole('heading', { name: 'Ships' })],
  ['/app/chat', () => screen.getByRole('heading', { name: /AdmiralBot · Far harbor fleet/ })],
])('draws %s with no Launch when the config cannot be read', async (path, drawn) => {
  const page = await show(path);
  await opened(page.server);
  await vi.waitFor(() => expect(drawn()).toBeTruthy());
  expect(launch()).toBeNull();
});

test.each([
  ['/app/routines', () => screen.getByRole('heading', { name: 'Routines' })],
  ['/app/routines/standing-orders', () => screen.getByText(/Standing orders apply only to work/)],
  ['/app/crew', () => screen.getByRole('heading', { name: 'Crew' })],
])('draws %s before the config answers', async (path, drawn) => {
  const page = await show(path, (server) => void server.hold(CONFIG));
  await opened(page.server);
  await vi.waitFor(() => expect(drawn()).toBeTruthy());
  expect(page.router.loc.value.path).toBe(path);
});

test("offers Launch once the config answers with the fleet's docks", async () => {
  let answer = () => {};
  const page = await show('/app/ships', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    answer = server.hold(CONFIG);
  });
  await opened(page.server);
  expect(launch()).toBeNull();
  answer();
  await vi.waitFor(() => expect(launch()).toBeTruthy());
});
