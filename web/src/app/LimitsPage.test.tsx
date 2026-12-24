import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, FleetCapabilities } from './api';
import { capabilities, capabilitiesFailed, capabilitiesLoaded } from './capabilities';
import { thisStation } from './shipAddress';
import { fleets } from './fleets';
import { LimitsPage } from './LimitsPage';
import { setPlatform } from './platform';

const limits = {
  sender_allowlist: [],
  quiet_hours: [],
  repo_allowlist: [],
  wall_clock_minutes: 60,
  quota_hold_percent: 90,
  skip: { labels: [], senders: [], dedupe_keys: [] },
  rates: { launches_per_hour: 2, launches_per_sender_per_day: 1, concurrent: 2 },
  ceilings: { t1: { level: 'A5', asks_first: true }, t2: { level: 'A1' }, t3: { level: 'A0' }, fleet: { level: 'A5' } },
};

const fleet = { key: 'zulu', name: 'Westwind', preset: 'work', limits, sentences: [], overridden: [] } as unknown as Fleet;

let puts: Record<string, unknown>[];
let caps: FleetCapabilities[];
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  puts = [];
  caps = [];
  capabilities.value = {};
  capabilitiesLoaded.value = {};
  capabilitiesFailed.value = {};
  fleets.value = [fleet];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        puts.push(JSON.parse(String(init.body)) as Record<string, unknown>);
        return json({ fleets: [fleet] });
      }
      if (path.endsWith('/harness-capabilities')) return json({ fleets: caps });
      return json({ routines: [] });
    }),
  );
});
afterEach(() => {
  thisStation.value = '';
  cleanup();
  vi.unstubAllGlobals();
});

const INTRO =
  'These Limits apply to ships that routines start from outside events, such as a new GitHub issue or comment. Ships you start by hand or from chat, campaign commitments and review wakes are not counted or held by them, except by the quota hold at the bottom.';

const SECTIONS: { heading: string; note?: string; rows: [label: string, description: string][] }[] = [
  {
    heading: 'Trust ceilings',
    note: 'Each event gets a tier from who sent it. Its ceiling is the most Admiral will do for it.',
    rows: [
      ['You (T1)', 'An event on the GitHub source from your own GitHub login.'],
      ['Allowed senders (T2)', 'An event from someone on the Allowed senders list.'],
      ['Everyone else (T3)', 'An event from anyone else. Never more than A1, a proposal.'],
      ['Any sender', 'The most this fleet does for any event, whatever its tier.'],
    ],
  },
  {
    heading: 'Which events count',
    rows: [
      ['Allowed senders', 'Logins whose events count as T2. One per row.'],
      ['Repos', 'Exact owner/name. An event in any other repo is skipped. Empty means any repo. A new entry must be a repo under the search roots.'],
      ['Skipped labels', 'An event with one of these labels is skipped.'],
      ['Skipped senders', 'An event from one of these senders is skipped. Mute rules add rows here.'],
      ['Skipped keys', 'An event with one of these dedupe keys is skipped. Mute rules add rows here.'],
    ],
  },
  {
    heading: 'Event ships',
    rows: [
      ['Routine launches an hour', 'Every routine launch in the last hour counts, scheduled ones included. Past it, new events become proposals; scheduled runs still run. 1 to 1000.'],
      ['Event ships per sender a day', 'Counted per sender since midnight. Past it, that sender’s events become proposals. 1 to 1000.'],
      ['Event ships at once', 'Event ships still running, not counting accepted proposals. Past it, new events become proposals. The station’s Autopilot ships at once is a separate cap. 1 to 100.'],
      ['Event ship time limit, minutes', 'An event ship still running after this long is stopped. Accepted proposals and other ships are not. 1 to 1440.'],
    ],
  },
  {
    heading: 'Quiet hours',
    rows: [['Quiet hours', 'In this Mac’s time zone. An event inside a window becomes a proposal. Scheduled runs still run.']],
  },
  {
    heading: 'Plan usage',
    rows: [
      [
        'Quota hold, percent',
        'While any plan window of the harness login is at this share or more, unattended work holds: event and scheduled runs become proposals, and commitments and review wakes wait. Hand and chat launches never wait. 1 to 100.',
      ],
    ],
  },
];

const textOf = (s: string) => s.replace(/[’']/g, '’');
const same = (want: string) => (_: string, el: Element | null) => !!el && el.children.length === 0 && textOf(el.textContent ?? '') === textOf(want);

test('the intro says which ships the Limits count and hold', async () => {
  render(<LimitsPage fleet={fleet} />);
  expect(await screen.findByText(same(INTRO))).toBeTruthy();
});

for (const section of SECTIONS) {
  test(`${section.heading} shows each setting's label and description under its heading`, async () => {
    render(<LimitsPage fleet={fleet} />);
    const heading = await screen.findByRole('heading', { name: section.heading });
    const box = heading.nextElementSibling as HTMLElement;
    if (section.note) expect(within(box.parentElement as HTMLElement).getByText(same(section.note))).toBeTruthy();
    for (const [label, description] of section.rows) {
      const row = within(box).getByRole('group', { name: label });
      expect(within(row).getByText(same(description)), `${label} description`).toBeTruthy();
    }
  });
}

test('the page holds exactly the settings the sections list, no more', async () => {
  render(<LimitsPage fleet={fleet} />);
  await screen.findByRole('heading', { name: 'Trust ceilings' });
  const want = SECTIONS.flatMap((s) => s.rows.map(([label]) => label));
  const got = [...document.querySelectorAll('.limit-row > .t > .label')].map((el) => el.textContent);
  expect(got).toEqual(want);
});

test('editing one number and saving sends only that change', async () => {
  render(<LimitsPage fleet={fleet} />);
  await screen.findByRole('heading', { name: 'Event ships' });
  fireEvent.input(screen.getByRole('textbox', { name: 'Event ships at once' }), { target: { value: '3' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(puts).toEqual([{ limits: { rates: { concurrent: 3 } } }]));
});

test('on Linux the quiet hours are in this computer’s time zone', async () => {
  setPlatform('linux');
  render(<LimitsPage fleet={fleet} />);
  expect(await screen.findByText(same('In this computer’s time zone. An event inside a window becomes a proposal. Scheduled runs still run.'))).toBeTruthy();
});

const zulu = (over: Partial<FleetCapabilities>): FleetCapabilities => ({ key: 'zulu', name: 'Westwind', harnesses: [], restricted: false, ...over });
const ceiling = (name: string) => screen.getByRole('combobox', { name: `${name} ceiling` }) as HTMLSelectElement;
const restrictedShipOption = (name: string) => within(ceiling(name)).getByRole('option', { name: 'A3 Restricted ship' }) as HTMLOptionElement;
const CEILINGS_WITH_A3 = ['You (T1)', 'Allowed senders (T2)', 'Any sender'];

test("another station's fleet that says it can never run restricted ships disables A3 on every ceiling and shows its reason", async () => {
  const station = 'fedcba9876543210fedcba9876543210';
  const reason = 'Claude Code has no sandbox on Windows, so this station runs no restricted ships.';
  thisStation.value = '0123456789abcdef0123456789abcdef';
  const answer = fetch;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (!path.endsWith('/harness-capabilities')) return answer(path, init);
      return json({ fleets: [zulu(path.includes(station) ? { restricted_reason: reason } : { restricted: true })] });
    }),
  );
  const { ceilings } = fleet.limits as { ceilings: object };
  const away = { ...fleet, station, limits: { ...fleet.limits, ceilings: { ...ceilings, t1: { level: 'A3', restricted: 'draft_fix' } } } } as unknown as Fleet;
  render(<LimitsPage fleet={away} />);

  expect((await screen.findAllByText(reason, { exact: false })).length).toBeGreaterThan(0);
  for (const name of CEILINGS_WITH_A3) expect(restrictedShipOption(name).disabled, name).toBe(true);
  // A stored A3 stays on screen; only choosing it is closed off.
  expect(ceiling('You (T1)').value).toBe('A3');
  expect((within(ceiling('You (T1)')).getByRole('option', { name: /^A5 / }) as HTMLOptionElement).disabled).toBe(false);
  // Probing again cannot change what the platform lacks.
  expect(screen.queryByRole('button', { name: /Check again/ })).toBeNull();
});

test('a station that gives no platform reason, as an older one does, offers A3 as before', () => {
  for (const restricted of [false, undefined]) {
    caps = [zulu({ restricted })];
    capabilities.value = { '': caps };
    render(<LimitsPage fleet={fleet} />);
    for (const name of CEILINGS_WITH_A3) expect(restrictedShipOption(name).disabled, name).toBe(false);
    cleanup();
  }
});
