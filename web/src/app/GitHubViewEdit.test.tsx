import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { GitHubPage } from './GitHubPage';
import { sources } from './shipsLink';

const VIEWS = [
  { id: 'for-you', builtin: true, hidden: false },
  { id: 'my-prs', builtin: true, hidden: false },
  { id: 'bugs', title: 'Bugs', query: 'is:open is:issue assignee:@me label:"bug"' },
  { id: 'docs', title: 'Docs', query: 'repo:acme/widgets is:open', hidden: true },
];

let saves: { views: Record<string, unknown>[] }[] = [];

beforeEach(() => {
  saves = [];
  sources.value = [{ key: 'gh', fleet: 'work', plugin: 'github', views: [], connection: { state: 'connected', login: 'octo', checked_at: '2026-12-17T00:00:00Z', fix: [] } } as never];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
      if (url.endsWith('/settings')) return json({ name: 'GitHub', settings: { views: structuredClone(VIEWS) } });
      if (url.endsWith('/repos')) return json({ repos: [], owners: [], default: false, warnings: [] });
      if (url.endsWith('/search-count')) return json({ count: 2 });
      if (init?.method === 'PUT') {
        saves.push(JSON.parse(String(init.body)).settings);
        return json({ key: 'gh' });
      }
      return new Promise(() => {});
    }),
  );
});
// Unmounting first clears the card's count timer, so no count reaches the real fetch after the stub is gone.
afterEach(() => {
  cleanup();
  sources.value = [];
  vi.unstubAllGlobals();
});

async function openEdit(title: string) {
  render(<GitHubPage fleet={{ key: 'work', name: 'Work' } as never} />);
  const button = await screen.findByRole('button', { name: `Edit view ${title}` });
  fireEvent.click(button);
  return { button, card: screen.getByRole('region', { name: `Edit ${title}` }) };
}

const nameField = (card: HTMLElement) => within(card).getByRole('textbox', { name: 'Name' }) as HTMLInputElement;

it('offers Edit on each custom view and none on a built-in', async () => {
  render(<GitHubPage fleet={{ key: 'work', name: 'Work' } as never} />);
  await screen.findByRole('button', { name: 'Edit view Bugs' });
  expect(screen.getByRole('button', { name: 'Edit view Docs' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^Edit view (For you|My PRs)$/ })).toBeNull();
});

it('opens with the view filled in and saves the change in place under the same id', async () => {
  const { card } = await openEdit('Bugs');
  expect(nameField(card).value).toBe('Bugs');
  expect(within(card).getByRole('button', { name: 'Issues' }).getAttribute('aria-pressed')).toBe('true');
  expect(within(card).getByRole('button', { name: 'Assignee' }).getAttribute('aria-pressed')).toBe('true');
  expect(within(card).getByRole('group', { name: 'Search' }).textContent).toContain('is:open is:issue assignee:@me label:"bug"');

  fireEvent.input(nameField(card), { target: { value: 'Defects' } });
  fireEvent.click(within(card).getByRole('button', { name: 'Mentioned' }));
  fireEvent.click(within(card).getByRole('button', { name: 'Save view' }));

  await waitFor(() => expect(screen.queryByRole('region', { name: 'Edit Bugs' })).toBeNull());
  expect(saves).toHaveLength(1);
  const views = saves[0].views;
  expect(views).toHaveLength(VIEWS.length);
  expect(views[2]).toEqual({ id: 'bugs', title: 'Defects', query: 'is:open is:issue mentions:@me label:"bug"' });
  // The rest of the list, the other custom view's id and hidden included, goes back as it was.
  expect(views[3]).toEqual({ id: 'docs', title: 'Docs', query: 'repo:acme/widgets is:open', hidden: true });
  expect(await screen.findByRole('button', { name: 'Edit view Defects' })).toBeTruthy();
});

it('opens a search the controls cannot make as typed, and keeps it when only the name changes', async () => {
  const { card } = await openEdit('Docs');
  expect((within(card).getByRole('textbox', { name: 'GitHub search' }) as HTMLInputElement).value).toBe('repo:acme/widgets is:open');
  fireEvent.input(nameField(card), { target: { value: 'Widgets' } });
  fireEvent.click(within(card).getByRole('button', { name: 'Save view' }));
  await waitFor(() => expect(saves).toHaveLength(1));
  expect(saves[0].views[3]).toEqual({ id: 'docs', title: 'Widgets', query: 'repo:acme/widgets is:open', hidden: true });
});

it('checks the edit as New view does: no save without a name or a search', async () => {
  const { card } = await openEdit('Bugs');
  const save = within(card).getByRole('button', { name: 'Save view' }) as HTMLButtonElement;
  fireEvent.input(nameField(card), { target: { value: '  ' } });
  expect(save.disabled).toBe(true);
  fireEvent.input(nameField(card), { target: { value: 'Bugs' } });
  fireEvent.input(within(card).getByRole('textbox', { name: 'GitHub search' }), { target: { value: ' ' } });
  expect(save.disabled).toBe(true);
  fireEvent.click(save);
  expect(saves).toHaveLength(0);
});

it('cancels without saving or changing the view, and gives focus back to its Edit button', async () => {
  const { button, card } = await openEdit('Bugs');
  fireEvent.input(nameField(card), { target: { value: 'Defects' } });
  fireEvent.click(within(card).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('region', { name: 'Edit Bugs' })).toBeNull();
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit view Bugs' })));
  expect(button.isConnected).toBe(true);
  expect(screen.queryByRole('button', { name: 'Edit view Defects' })).toBeNull();
  expect(saves).toHaveLength(0);
});
