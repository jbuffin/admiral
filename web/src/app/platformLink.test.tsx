import { render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import { checkBuild } from './buildCheck';
import { setPlatform } from './platform';
import { Unreachable } from './Unreachable';

afterEach(() => {
  vi.unstubAllGlobals();
  setPlatform('darwin');
});

test('a version answer from a Linux server renames the machine on a page already showing', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ version: 'dev', commit: 'abc', platform: 'linux' }), { status: 200 })));
  render(<Unreachable />);
  expect(screen.getByRole('alert').textContent).toContain("Can't reach your Mac");
  await checkBuild();
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain("Can't reach your computer"));
});
