import { render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { GitHubPage } from './GitHubPage';
import { setPlatform } from './platform';
import { sources } from './shipsLink';

const show = (state: string, fix: string[]) => {
  sources.value = [{ key: 'gh', fleet: 'work', plugin: 'github', views: [], connection: { state, fix, checked_at: '2026-12-17T00:00:00Z' } } as never];
  render(<GitHubPage fleet={{ key: 'work', name: 'Work' } as never} />);
};

beforeEach(() => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
      if (url.endsWith('/settings')) return json({ name: 'GitHub', settings: { views: [] } });
      if (url.endsWith('/repos')) return json({ repos: [], owners: [], default: false, warnings: [] });
      return new Promise(() => {});
    }),
  );
});
afterEach(() => {
  sources.value = [];
  vi.unstubAllGlobals();
});

it('names the Mac and its brew command when gh is missing on a Mac', async () => {
  setPlatform('darwin');
  show('gh_missing', ['brew install gh', 'gh auth login']);
  await screen.findByText(/Run this in a terminal on the Mac/);
  expect(screen.getByText('brew install gh')).toBeTruthy();
  expect(screen.queryByText(/cli\.github\.com/)).toBeNull();
});

it('names the computer and points at the install docs when gh is missing on Linux', async () => {
  setPlatform('linux');
  show('gh_missing', ['gh auth login']);
  await screen.findByText(/Run this in a terminal on the computer/);
  expect(screen.getByText(/cli\.github\.com/)).toBeTruthy();
  expect(screen.queryByText(/brew install/)).toBeNull();
});

it('points at the install docs when gh is signed out on Linux, as before', async () => {
  setPlatform('linux');
  show('signed_out', ['gh auth login']);
  await screen.findByText(/No gh yet/);
  expect(screen.getByText(/cli\.github\.com/)).toBeTruthy();
});
