// The campaign page's control for how many of its ships run at once.
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Campaign } from './campaign';
import { CampaignPage } from './CampaignPage';
import { fleets } from './fleets';
import { ships } from './shipsLink';

const base: Campaign = {
  id: 'camp-1',
  url: 'https://github.com/acme/widgets/issues/20',
  fleet: 'zulu',
  work_repo: '',
  ended: false,
  last_read: '',
  read_error: '',
  progress: { closed: 0, total: 0 },
  counts: {},
  title: 'Widgets overhaul',
  number: 20,
  repo: 'https://github.com/acme/widgets',
  followed_at: '',
  ready_with_you: 0,
  ready_without_you: 0,
  reading: false,
  max_ships: null,
  max_ships_default: 3,
};

let served: Campaign;
let puts: unknown[];

beforeEach(() => {
  served = base;
  puts = [];
  fleets.value = [];
  ships.value = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      if (path.endsWith('/campaigns/camp-1/max-ships') && init.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        puts.push(body);
        served = { ...served, max_ships: body.max_ships };
      }
      return new Response(JSON.stringify(served));
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const open = async () => {
  render(<CampaignPage id="camp-1" title />);
  await screen.findByRole('heading', { name: 'Widgets overhaul' });
};

const own = () => screen.getByLabelText(/Ships per campaign/) as HTMLInputElement;
const useDefault = () => screen.getByRole('button', { name: /Use default \(3\)/ });

test('a campaign with no maximum of its own shows the default', async () => {
  await open();
  expect(useDefault()).toBeTruthy();
  expect(own().value).toBe('');
});

test("a campaign's own maximum is saved", async () => {
  await open();
  fireEvent.input(own(), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save ships per campaign' }));
  await waitFor(() => expect(puts).toEqual([{ max_ships: 5 }]));
});

test('clearing a maximum goes back to the default', async () => {
  served = { ...base, max_ships: 5 };
  await open();
  expect(own().value).toBe('5');
  fireEvent.click(useDefault());
  await waitFor(() => expect(puts).toEqual([{ max_ships: null }]));
  await waitFor(() => expect(own().value).toBe(''));
});
