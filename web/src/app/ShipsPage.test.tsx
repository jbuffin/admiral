// The station's ship limits page in Preferences.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fleets } from './fleets';
import { Preferences } from './Preferences';
import { ShipsPage } from './ShipsPage';

let saved: unknown[];
let refuse: string;

beforeEach(() => {
  saved = [];
  refuse = '';
  fleets.value = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const route = new URL(path, 'http://admiral.test').pathname.replace('/api/v1', '').replace('/api', '');
      if (route !== '/ships-settings') return new Response('{}');
      if (init.method !== 'PUT') return new Response(JSON.stringify({ max_ships: 150, campaign_max_ships: 7 }));
      if (refuse) return new Response(JSON.stringify({ error: refuse }), { status: 409 });
      saved.push(JSON.parse(String(init.body)));
      return new Response(String(init.body));
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const field = (name: RegExp) => screen.findByLabelText(name) as Promise<HTMLInputElement>;

test('Preferences lists Ships under all fleets', () => {
  render(<Preferences phone={false} />);
  const global = screen.getByRole('group', { name: 'Admiral · all fleets' });
  expect(within(global).getByRole('link', { name: 'Ships' })).toBeTruthy();
});

test('the page shows both limits and saves them together', async () => {
  render(<ShipsPage />);
  const autopilot = await field(/Autopilot ships at once/);
  const perCampaign = await field(/Ships per campaign/);
  await waitFor(() => expect(autopilot.value).toBe('150'));
  expect(perCampaign.value).toBe('7');
  fireEvent.input(perCampaign, { target: { value: '9' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(saved).toEqual([{ max_ships: 150, campaign_max_ships: 9 }]));
});

test("the page shows the server's refusal", async () => {
  refuse = 'config.json changed while saving; try again';
  render(<ShipsPage />);
  const perCampaign = await field(/Ships per campaign/);
  fireEvent.input(perCampaign, { target: { value: '9' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect((await screen.findByRole('alert')).textContent).toContain(refuse);
});
