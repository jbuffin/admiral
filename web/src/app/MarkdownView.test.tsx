import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { MarkdownView } from './MarkdownView';

const writeText = vi.fn(async (_text: string) => {});

beforeEach(() => {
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
  const code = screen.getByRole('button', { name: /copy/i });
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
  expect(link.querySelector('[role="button"], [tabindex], [aria-label], button')).toBeNull();
  fireEvent.click(screen.getByText('inside'));
  await flush();
  expect(writeText).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('outside'));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['outside']]));
});

test('inline code in a restricted inline description with copy off does not copy, and its button still acts', async () => {
  const pick = vi.fn();
  render(
    <>
      <button type="button" onClick={pick}>
        <MarkdownView src="Use `pnpm`" variant="inline" copy={false} />
      </button>
      <MarkdownView src="Or `npm`" />
    </>,
  );
  const button = screen.getByRole('button', { name: 'Use pnpm' });
  expect(button.querySelector('[role="button"], [tabindex], [aria-label]')).toBeNull();
  fireEvent.click(screen.getByText('pnpm'));
  await flush();
  expect(pick).toHaveBeenCalledTimes(1);
  expect(writeText).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('npm'));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['npm']]));
});
