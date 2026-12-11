import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { MarkdownView } from './MarkdownView';

const nav = vi.hoisted(() => ({ go: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: nav.go }));

const writeText = vi.fn(async (_text: string) => {});

beforeEach(() => {
  nav.go.mockClear();
  writeText.mockReset();
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
});
afterEach(() => {
  vi.useRealTimers();
  document.getSelection()?.removeAllRanges();
});

const copied = () => screen.queryAllByRole('status').some((s) => /copied/i.test(s.textContent ?? ''));
const flush = () => act(async () => {});

test('a highlighted multi-line block has a Copy code button that copies the code exactly as written', async () => {
  render(<MarkdownView src={'```go\nif a < b && c {\n\trun()\n}\n```'} />);
  fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['if a < b && c {\n\trun()\n}']]));
});

test('a one-line block has a Copy code button that copies its line', async () => {
  render(<MarkdownView src={'```\nmake check\n```'} />);
  fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['make check']]));
});

test('after a copy the button says Copied and changes its icon, then goes back', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  render(<MarkdownView src={'```\nmake check\n```'} />);
  const button = screen.getByRole('button', { name: 'Copy code' });
  const before = button.outerHTML;
  fireEvent.click(button);
  await flush();
  expect(copied()).toBe(true);
  expect(button.outerHTML).not.toBe(before);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_000);
  });
  expect(copied()).toBe(false);
  expect(button.outerHTML).toBe(before);
});

test('a heading holding inline code keeps its own name', () => {
  render(<MarkdownView src={'### `make check` fails'} />);
  expect(screen.getByRole('heading', { name: 'make check fails' })).toBeTruthy();
});

test('a second copy while Copied still shows changes the status text, so it is announced again', async () => {
  render(<MarkdownView src={'```\nmake check\n```'} />);
  const copy = async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
    await flush();
    return screen.getByRole('status').textContent;
  };
  const first = await copy();
  const second = await copy();
  expect(second).not.toBe(first);
  expect(second).toMatch(/copied/i);
});

test('a refused copy clears the check and Copied left by the one before', async () => {
  writeText.mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error('denied'));
  render(<MarkdownView src={'```\none\n```\n\n```\ntwo\n```'} />);
  const [one, two] = screen.getAllByRole('button', { name: 'Copy code' });
  const before = one.outerHTML;
  fireEvent.click(one);
  await flush();
  expect(copied()).toBe(true);
  fireEvent.click(two);
  await waitFor(() => expect(document.getSelection()?.toString().trim()).toBe('two'));
  expect(one.outerHTML).toBe(before);
  expect(copied()).toBe(false);
});

test('a refused clipboard selects the code instead', async () => {
  writeText.mockRejectedValue(new Error('denied'));
  render(<MarkdownView src={'Run:\n\n    make check\n    make e2e\n'} />);
  fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
  await waitFor(() => expect(document.getSelection()?.toString().replace(/\n$/, '')).toBe('make check\nmake e2e'));
  expect(copied()).toBe(false);
});

test('clicking inline code copies its exact text', async () => {
  render(<MarkdownView src={'Run `a < b && c` now'} />);
  fireEvent.click(screen.getByText('a < b && c'));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['a < b && c']]));
});

test('inline code is a focusable button that Enter and Space copy', async () => {
  render(<MarkdownView src={'Run `make check` now'} />);
  const code = screen.getByRole('button', { name: 'make check' });
  expect(code.getAttribute('aria-description')).toBe('Copy');
  expect(code.textContent).toBe('make check');
  expect(code.tabIndex).toBe(0);
  const press = (key: string) => {
    fireEvent.keyDown(code, { key });
    fireEvent.keyUp(code, { key });
  };
  press('Enter');
  await flush();
  expect(writeText.mock.calls).toEqual([['make check']]);
  press(' ');
  await waitFor(() => expect(writeText.mock.calls).toEqual([['make check'], ['make check']]));
});

test('inline code inside a link does not copy', async () => {
  render(<MarkdownView src={'`outside` and [`inside`](https://example.com/docs)'} />);
  const link = screen.getByRole('link', { name: 'inside' });
  expect(link.querySelector('[role="button"], [tabindex], [aria-description], button')).toBeNull();
  fireEvent.click(screen.getByText('inside'));
  await flush();
  expect(writeText).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('outside'));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['outside']]));
});

test('a link into the app opens in the same window through the app, as an Open ship button does', () => {
  render(<MarkdownView src="[Saltpaw](/app/ships/saltpaw?fleet=harbor) and [the Inbox](/app/inbox/t1#top)" />);
  const ship = screen.getByRole('link', { name: 'Saltpaw' });
  expect(ship.getAttribute('target')).toBeNull();
  expect(fireEvent.click(ship)).toBe(false);
  fireEvent.click(screen.getByRole('link', { name: 'the Inbox' }));
  expect(nav.go.mock.calls).toEqual([
    ['/app/ships/saltpaw', '?fleet=harbor'],
    ['/app/inbox/t1', '#top'],
  ]);
});

test('a modifier-click on a link into the app is left to the browser', () => {
  render(<MarkdownView src="[Saltpaw](/app/ships/saltpaw)" />);
  const ship = screen.getByRole('link', { name: 'Saltpaw' });
  for (const mod of ['metaKey', 'ctrlKey', 'shiftKey', 'altKey']) expect(fireEvent.click(ship, { [mod]: true })).toBe(true);
  expect(nav.go).not.toHaveBeenCalled();
});

test('an external link keeps opening in a new tab and is not routed in the app', () => {
  render(<MarkdownView src="[the PR](https://github.com/acme/api/pull/7)" />);
  const pr = screen.getByRole('link', { name: 'the PR' });
  expect(pr.getAttribute('target')).toBe('_blank');
  expect(pr.getAttribute('rel')).toBe('noopener noreferrer');
  fireEvent.click(pr);
  expect(nav.go).not.toHaveBeenCalled();
});
