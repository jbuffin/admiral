// The warning a Copilot ship shows while its command sandbox is on.
import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { loc } from './router';
import { SandboxWarning } from './SandboxWarning';
import { Shell } from './Shell';
import { thisStation } from './shipAddress';
import { ships, shipsLoaded } from './shipsLink';
import { STUDIO, SELF, ship } from './testStations';

afterEach(() => {
  cleanup();
  ships.value = [];
  shipsLoaded.value = false;
  thisStation.value = '';
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const sandboxed = (platform: string, cause: 'saved' | 'policy') => ship(SELF, 's1', 'Nearby', { harness: 'copilot', sandbox: { platform, cause } });
const text = (s: Ship) => render(<SandboxWarning ship={s} />).container.textContent ?? '';

const WINDOWS = "Admiral can't see this ship's status while Copilot's sandbox is on.";
const MAC = "Admiral can't record this ship's permission answers while Copilot's sandbox is on. They catch up once it's off.";
const SAVED = '/sandbox disable session turns it off for this ship. /sandbox disable also turns it off for new sessions.';
const POLICY =
  "Your organization requires Copilot's sandbox. If it allows bypass, /sandbox disable session turns it off for this ship, and each new ship starts sandboxed again. If it doesn't, only an administrator can change it.";

test.each([
  ['windows', WINDOWS, MAC],
  ['darwin', MAC, WINDOWS],
])('a %s ship says what the sandbox costs there', (platform, shown, other) => {
  const got = text(sandboxed(platform, 'saved'));
  expect(got).toContain(shown);
  expect(got).not.toContain(other);
  expect(got).toContain('Commands in this ship then run without the sandbox.');
});

test.each([
  ['saved', SAVED, POLICY],
  ['policy', POLICY, SAVED],
] as const)('a sandbox that is on by %s gets that advice', (cause, shown, other) => {
  const got = text(sandboxed('darwin', cause));
  expect(got).toContain(shown);
  expect(got).not.toContain(other);
});

test('a ship without the sandbox shows nothing', () => {
  expect(text(sandboxed('darwin', 'saved'))).not.toBe('');
  cleanup();
  expect(text(ship(SELF, 's1', 'Nearby', { harness: 'copilot' }))).toBe('');
});

test.each([
  ['this station’s', SELF, '/api/v1/ships/s1/sandbox-off'],
  ['another station’s', STUDIO, `/api/v1/stations/${STUDIO}/ships/s1/sandbox-off`],
])('the button asks to turn the sandbox off for %s ship and shows a refusal', async (_, station, url) => {
  const sent: string[] = [];
  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    sent.push(`${init.method ?? 'GET'} ${path}`);
    return new Response(JSON.stringify({ error: 'ship s1 is waiting on a prompt: answer it first' }), { status: 409 });
  });
  thisStation.value = SELF;
  render(<SandboxWarning ship={{ ...sandboxed('darwin', 'saved'), station }} />);
  fireEvent.click(screen.getByRole('button', { name: 'Turn off sandbox for this ship' }));
  expect(await screen.findByText(/answer it first/)).toBeTruthy();
  expect(sent).toEqual([`POST ${url}`]);
});

test('a tap that worked says so until the warning goes', async () => {
  vi.stubGlobal('fetch', async () => new Response('{"sent":true}', { status: 200 }));
  thisStation.value = SELF;
  // A ship of its own: a button stays pending past the test that tapped it.
  const tapped = { ...sandboxed('darwin', 'saved'), session: 's-tapped' };
  const { rerender } = render(<SandboxWarning ship={tapped} />);
  fireEvent.click(screen.getByRole('button', { name: 'Turn off sandbox for this ship' }));
  expect((await screen.findByRole('status')).textContent).toBe("Sent. This warning clears after the ship's next command.");
  rerender(<SandboxWarning ship={{ ...tapped, sandbox: undefined }} />);
  rerender(<SandboxWarning ship={tapped} />);
  expect(screen.queryByRole('status')).toBeNull();
});

test('the ship’s page shows the warning', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  thisStation.value = SELF;
  ships.value = [sandboxed('windows', 'policy')];
  shipsLoaded.value = true;
  loc.value = { path: '/app/ships/s1', search: '' };
  const { container } = render(<Shell />);
  expect(container.textContent).toContain(WINDOWS);
});
