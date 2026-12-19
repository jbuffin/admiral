import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { UpdateBadge } from './UpdateBadge';

const available = {
  current_version: '0.9.1',
  latest_version: '0.9.2',
  update_available: true,
  checked_at: '2026-11-17T09:00:00Z',
  enabled: true,
  install_method: 'homebrew',
  upgrade_commands: [
    { label: 'Upgrade with Homebrew', command: 'brew upgrade admiral' },
    { label: 'Restart the service', command: 'launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral' },
  ],
  restart_note: 'If Admiral did not start as a service, restart it the way you started it.',
  executable_path: '/opt/homebrew/Cellar/admiral/0.9.1/bin/admiral',
  release_url: 'https://github.com/jbuffin/admiral/releases/tag/v0.9.2',
};

let answer: () => Response;
const fetchMock = vi.fn(async (_path: string, _init?: RequestInit) => answer());
const asked = () => fetchMock.mock.calls.filter(([p]) => String(p).endsWith('/api/v1/update'));
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  fetchMock.mockReset();
  fetchMock.mockImplementation(async () => answer());
  answer = () => json(available);
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="admiral-merge-token"]').forEach((m) => m.remove());
});

// A badge that is absent must have looked first, or a component that never asks would pass.
async function settled() {
  await waitFor(() => expect(asked().length).toBeGreaterThan(0));
  await new Promise((r) => setTimeout(r, 20));
}

test('shows an Update available button when the server says an update is available', async () => {
  render(<UpdateBadge />);
  expect(await screen.findByRole('button', { name: /update available/i })).toBeTruthy();
});

test.each([
  ['no newer release', { ...available, update_available: false }],
  ['the check is off', { ...available, update_available: false, enabled: false, latest_version: null, checked_at: null }],
  ['no check has run yet', { ...available, update_available: false, latest_version: null, checked_at: null }],
])('shows nothing when %s', async (_name, body) => {
  answer = () => json(body);
  render(<UpdateBadge />);
  await settled();
  expect(screen.queryByRole('button', { name: /update/i })).toBeNull();
});

test('shows nothing when the server cannot answer', async () => {
  answer = () => json({ error: 'no' }, 500);
  render(<UpdateBadge />);
  await settled();
  expect(screen.queryByRole('button', { name: /update/i })).toBeNull();
});

test('tapping the badge opens a dialog with the versions, the upgrade commands, where Admiral runs and the release link', async () => {
  render(<UpdateBadge />);
  fireEvent.click(await screen.findByRole('button', { name: /update available/i }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).toContain('0.9.1');
  expect(dialog.textContent).toContain('0.9.2');
  expect(dialog.textContent).toContain('brew upgrade admiral');
  expect(dialog.textContent).toContain('launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral');
  expect(dialog.textContent).toContain('/opt/homebrew/Cellar/admiral/0.9.1/bin/admiral');
  expect(dialog.textContent).toContain('restart it the way you started it');
  const link = screen.getByRole('link', { name: /release/i }) as HTMLAnchorElement;
  expect(link.getAttribute('href')).toBe('https://github.com/jbuffin/admiral/releases/tag/v0.9.2');
});

test('the commands show in order, each as text', async () => {
  render(<UpdateBadge />);
  fireEvent.click(await screen.findByRole('button', { name: /update available/i }));
  const dialog = await screen.findByRole('dialog');
  const text = dialog.textContent ?? '';
  expect(text.indexOf('brew upgrade admiral')).toBeGreaterThan(-1);
  expect(text.indexOf('brew upgrade admiral')).toBeLessThan(text.indexOf('launchctl kickstart'));
});

test('each upgrade command has a copy icon button that copies it', async () => {
  const writeText = vi.fn(async (_text: string) => {});
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
  render(<UpdateBadge />);
  fireEvent.click(await screen.findByRole('button', { name: /update available/i }));
  const command = within(await screen.findByRole('group', { name: 'brew upgrade admiral' }));
  const copy = command.getByRole('button', { name: 'Copy' });
  expect(copy.querySelector('svg')).not.toBeNull();
  expect(copy.textContent).not.toContain('Copy');
  fireEvent.click(copy);
  await waitFor(() => expect(writeText.mock.calls).toEqual([['brew upgrade admiral']]));
});

test('a command is shown as plain text, never as markup', async () => {
  answer = () => json({ ...available, upgrade_commands: [{ label: 'Upgrade', command: '<img src=x onerror=alert(1)> && echo hi' }] });
  render(<UpdateBadge />);
  fireEvent.click(await screen.findByRole('button', { name: /update available/i }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).toContain('<img src=x onerror=alert(1)> && echo hi');
  expect(dialog.querySelector('img')).toBeNull();
});

test('Escape closes the dialog and leaves the badge', async () => {
  render(<UpdateBadge />);
  fireEvent.click(await screen.findByRole('button', { name: /update available/i }));
  fireEvent.keyDown(await screen.findByRole('dialog'), { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(screen.getByRole('button', { name: /update available/i })).toBeTruthy();
});

const unchecked = { ...available, update_available: false, latest_version: null, checked_at: null };

async function withClock(body: () => Promise<void>) {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
  try {
    await body();
  } finally {
    vi.useRealTimers();
  }
}

test('asks again soon while no check has landed, and shows the badge once one has', () =>
  withClock(async () => {
    answer = () => json(unchecked);
    render(<UpdateBadge />);
    await vi.advanceTimersByTimeAsync(0);
    expect(asked().length).toBe(1);
    expect(screen.queryByRole('button', { name: /update available/i })).toBeNull();
    answer = () => json(available);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(screen.getByRole('button', { name: /update available/i })).toBeTruthy();
  }));

test('does not ask the server again right after the first answer', () =>
  withClock(async () => {
    answer = () => json(unchecked);
    render(<UpdateBadge />);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(asked().length).toBe(1);
  }));

test.each([
  ['no check ever lands', () => json(unchecked)],
  ['the server cannot answer', () => json({ error: 'no' }, 500)],
])('stops asking every 5 seconds after about 2 minutes when %s, then asks every 5 minutes', (_name, reply) =>
  withClock(async () => {
    answer = reply;
    render(<UpdateBadge />);
    await vi.advanceTimersByTimeAsync(130_000);
    const n = asked().length;
    expect(n).toBeGreaterThan(10);
    expect(n).toBeLessThan(40);
    await vi.advanceTimersByTimeAsync(4 * 60_000);
    expect(asked().length).toBe(n);
    await vi.advanceTimersByTimeAsync(60_000 + 5_000);
    expect(asked().length).toBe(n + 1);
  }));

test('asks every 5 minutes, not every 5 seconds, once a check has landed', () =>
  withClock(async () => {
    render(<UpdateBadge />);
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(4 * 60_000);
    expect(asked().length).toBe(1);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(asked().length).toBe(2);
  }));

test('asks every 5 minutes when the check is off', () =>
  withClock(async () => {
    answer = () => json({ ...unchecked, enabled: false });
    render(<UpdateBadge />);
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(4 * 60_000);
    expect(asked().length).toBe(1);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(asked().length).toBe(2);
  }));

// --- Update and Restart Admiral: the sheet drives the server's upgrade job ---

const UPGRADE = '/api/v1/update/upgrade';
const RESTART = '/api/v1/update/restart';
const idle = { state: 'idle' };
const running = { state: 'running' };
const succeeded = { state: 'succeeded' };

// What the server answers to each call; a test sets only the ones it cares about.
let upgradeStatus: () => Response;
let startUpgrade: () => Response;
let restart: () => Response;

const posts = (path: string) => fetchMock.mock.calls.filter(([p, init]) => String(p) === path && init?.method === 'POST');
const reads = (path: string) => fetchMock.mock.calls.filter(([p, init]) => String(p) === path && (init?.method ?? 'GET') === 'GET');

beforeEach(() => {
  upgradeStatus = () => json(idle);
  startUpgrade = () => json(running, 202);
  restart = () => json({}, 202);
  fetchMock.mockImplementation(async (path, init) => {
    const method = init?.method ?? 'GET';
    if (path === UPGRADE) return method === 'POST' ? startUpgrade() : upgradeStatus();
    if (path === RESTART) return restart();
    return answer();
  });
});

async function openSheet(props: Parameters<typeof UpdateBadge>[0] = {}) {
  render(<UpdateBadge {...props} />);
  await vi.advanceTimersByTimeAsync(0);
  fireEvent.click(screen.getByRole('button', { name: /update available/i }));
  await vi.advanceTimersByTimeAsync(0);
  return screen.getByRole('dialog');
}

// Steps fake time one second at a time until what the test waits for shows, so no wait is a real one.
async function until(done: () => boolean) {
  for (let i = 0; i < 120 && !done(); i++) await vi.advanceTimersByTimeAsync(1_000);
  expect(done()).toBe(true);
}

const updateButton = () => screen.queryByRole('button', { name: 'Update' }) as HTMLButtonElement | null;
// A missing button fails here by name instead of as a null deep inside fireEvent.
function present(button: HTMLButtonElement | null, name: string): HTMLButtonElement {
  if (!button) throw new Error(`the sheet has no "${name}" button`);
  return button;
}
const restartButton = () => screen.queryByRole('button', { name: 'Restart Admiral' }) as HTMLButtonElement | null;

test('opening the sheet reads the upgrade status and starts nothing', () =>
  withClock(async () => {
    const dialog = await openSheet();
    expect(posts(UPGRADE)).toHaveLength(0);
    expect(posts(RESTART)).toHaveLength(0);
    expect(reads(UPGRADE).length).toBeGreaterThan(0);
    expect(within(dialog).getByRole('button', { name: 'Update' }).hasAttribute('disabled')).toBe(false);
    expect(restartButton()).toBeNull();
  }));

test('a Homebrew install keeps today\'s steps beside the Update button', () =>
  withClock(async () => {
    const dialog = await openSheet();
    expect(updateButton()).not.toBeNull();
    expect(dialog.textContent).toContain('brew upgrade admiral');
    expect(dialog.textContent).toContain('restart it the way you started it');
  }));

test('Update sends one POST with the shell token and shows the upgrade is running', () =>
  withClock(async () => {
    const meta = document.createElement('meta');
    meta.name = 'admiral-merge-token';
    meta.content = 'tok-123';
    document.head.append(meta);
    upgradeStatus = () => json(posts(UPGRADE).length ? running : idle);
    await openSheet();
    fireEvent.click(present(updateButton(), 'Update'));
    await vi.advanceTimersByTimeAsync(0);
    const sent = posts(UPGRADE);
    expect(sent).toHaveLength(1);
    expect((sent[0][1]?.headers as Record<string, string>)['X-Admiral-Merge-Token']).toBe('tok-123');
    expect(screen.getByText(/upgrading/i)).toBeTruthy();
    expect(updateButton()?.hasAttribute('disabled') ?? true).toBe(true);
    expect(restartButton()).toBeNull();
  }));

test('a sheet opened while an upgrade runs shows progress and cannot start another', () =>
  withClock(async () => {
    upgradeStatus = () => json(running);
    await openSheet();
    expect(screen.getByText(/upgrading/i)).toBeTruthy();
    expect(updateButton()?.hasAttribute('disabled') ?? true).toBe(true);
    expect(posts(UPGRADE)).toHaveLength(0);
  }));

test('when the upgrade finishes the sheet offers Restart Admiral and drops Update', () =>
  withClock(async () => {
    let polls = 0;
    upgradeStatus = () => json(++polls < 3 ? running : succeeded);
    await openSheet();
    fireEvent.click(present(updateButton(), 'Update'));
    await until(() => restartButton() !== null);
    expect(updateButton()).toBeNull();
    expect(screen.queryByText(/upgrading/i)).toBeNull();
  }));

test('a sheet opened after an upgrade succeeded offers Restart Admiral at once', () =>
  withClock(async () => {
    upgradeStatus = () => json(succeeded);
    await openSheet();
    expect(restartButton()).not.toBeNull();
    expect(updateButton()).toBeNull();
  }));

test('a failed upgrade shows why and the tail of brew\'s output, and Update tries again', () =>
  withClock(async () => {
    const failed = { state: 'failed', kind: 'upgrade_failed', error: 'The upgrade failed.', output: 'line 1\nError: disk full' };
    upgradeStatus = () => json(failed);
    const dialog = await openSheet();
    expect(dialog.textContent).toContain('The upgrade failed.');
    expect(dialog.textContent).toContain('Error: disk full');
    expect(restartButton()).toBeNull();
    expect(updateButton()?.hasAttribute('disabled')).toBe(false);
    fireEvent.click(present(updateButton(), 'Update'));
    await vi.advanceTimersByTimeAsync(0);
    expect(posts(UPGRADE)).toHaveLength(1);
  }));

test('a start the server refuses shows its reason and keeps the Update button', () =>
  withClock(async () => {
    // The server accepts the start; the job then finds no brew.
    const missing = { state: 'failed', kind: 'brew_missing', error: "Homebrew wasn't found on this machine." };
    upgradeStatus = () => json(posts(UPGRADE).length ? missing : idle);
    const dialog = await openSheet();
    fireEvent.click(present(updateButton(), 'Update'));
    await until(() => (dialog.textContent ?? '').includes("Homebrew wasn't found"));
    expect(updateButton()?.hasAttribute('disabled')).toBe(false);
  }));

test('Restart Admiral sends one POST with the shell token, and the page reloads only once the new version answers', () =>
  withClock(async () => {
    const meta = document.createElement('meta');
    meta.name = 'admiral-merge-token';
    meta.content = 'tok-456';
    document.head.append(meta);
    upgradeStatus = () => json(succeeded);
    const reload = vi.fn();
    await openSheet({ reload });
    fireEvent.click(present(restartButton(), 'Restart Admiral'));
    await vi.advanceTimersByTimeAsync(0);
    const sent = posts(RESTART);
    expect(sent).toHaveLength(1);
    expect((sent[0][1]?.headers as Record<string, string>)['X-Admiral-Merge-Token']).toBe('tok-456');
    // The old Admiral still answers, then nothing answers, and neither is a reason to reload.
    await vi.advanceTimersByTimeAsync(10_000);
    answer = () => {
      throw new TypeError('Failed to fetch');
    };
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reload).not.toHaveBeenCalled();
    answer = () => json({ ...available, current_version: '0.9.2', update_available: false });
    await until(() => reload.mock.calls.length > 0);
    expect(reload).toHaveBeenCalledTimes(1);
  }));

// A quick restart can finish between two reads: the new Admiral answers with the same version, and no upgrade job.
test('a restart that never shows Admiral going down still ends in a reload', () =>
  withClock(async () => {
    upgradeStatus = () => json(posts(RESTART).length ? idle : succeeded);
    const reload = vi.fn();
    await openSheet({ reload });
    fireEvent.click(present(restartButton(), 'Restart Admiral'));
    await until(() => reload.mock.calls.length > 0);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(reload).toHaveBeenCalledTimes(1);
  }));

test('an upgrade that installed nothing newer says so, shows brew\'s output and offers Update again', () =>
  withClock(async () => {
    upgradeStatus = () =>
      json({ state: 'failed', kind: 'not_newer', error: "Homebrew didn't install a newer Admiral. Its tap may not have the new release yet.", output: 'Warning: admiral 0.9.1 already installed' });
    const dialog = await openSheet();
    expect(screen.getByRole('alert').textContent).toContain("didn't install a newer Admiral");
    expect(dialog.textContent).toContain('already installed');
    expect(updateButton()?.hasAttribute('disabled')).toBe(false);
    expect(restartButton()).toBeNull();
  }));

test('a long failed log shows its end, where the error is', () =>
  withClock(async () => {
    // jsdom lays nothing out, so every element is given a height to scroll through.
    const height = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(440);
    try {
      upgradeStatus = () => json({ state: 'failed', kind: 'upgrade_failed', error: 'The upgrade failed.', output: 'line 1\nError: disk full' });
      const dialog = await openSheet();
      expect(dialog.querySelector('pre')?.scrollTop).toBe(440);
    } finally {
      height.mockRestore();
    }
  }));

test('once the upgrade has succeeded the sheet drops the manual steps', () =>
  withClock(async () => {
    upgradeStatus = () => json(succeeded);
    const dialog = await openSheet();
    expect(dialog.textContent).toContain('The upgrade finished');
    expect(dialog.textContent).not.toContain('Upgrade with these steps');
    expect(dialog.textContent).not.toContain('brew upgrade admiral');
    expect(dialog.textContent).not.toContain('restart it the way you started it');
  }));

test('a restart the server refuses shows why, does not reload, and keeps Restart Admiral', () =>
  withClock(async () => {
    upgradeStatus = () => json(succeeded);
    restart = () => json({ error: 'The new Admiral did not start, so this one is still running.', kind: 'restart_failed' }, 500);
    const reload = vi.fn();
    const dialog = await openSheet({ reload });
    fireEvent.click(present(restartButton(), 'Restart Admiral'));
    await until(() => (dialog.textContent ?? '').includes('this one is still running'));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(reload).not.toHaveBeenCalled();
    expect(restartButton()?.hasAttribute('disabled')).toBe(false);
  }));

test.each([
  ['script', { ...available, install_method: 'script' }],
  ['source', { ...available, install_method: 'source' }],
])('a %s install shows today\'s notice and no Update or Restart button', (_name, body) =>
  withClock(async () => {
    answer = () => json(body);
    const dialog = await openSheet();
    expect(dialog.textContent).toContain('brew upgrade admiral');
    expect(dialog.textContent).toContain('restart it the way you started it');
    expect(updateButton()).toBeNull();
    expect(restartButton()).toBeNull();
    expect(posts(UPGRADE)).toHaveLength(0);
  }));
