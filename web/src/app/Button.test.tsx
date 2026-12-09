import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { expect, test, vi } from 'vitest';
import { Button, ReasonContext } from './Button';

// A new render root numbers its ids from the start, so its first button gets the id the old root's first button had.
test('a button mounted where a busy one just unmounted is not busy and takes a tap', () => {
  render(<Button label="Go" onClick={() => new Promise<void>(() => {})} />);
  fireEvent.click(screen.getByRole('button', { name: 'Go' }));
  expect(screen.getByRole('button').getAttribute('aria-busy')).toBe('true');
  cleanup();

  const next = vi.fn();
  render(<Button label="Go" onClick={next} />);
  const fresh = screen.getByRole('button', { name: 'Go' });
  expect(fresh.getAttribute('aria-busy')).toBeNull();
  fireEvent.click(fresh);
  expect(next).toHaveBeenCalledTimes(1);
});

test('a button with a reason stays in place, is aria-disabled, ignores the tap and shows the reason after it', () => {
  const onClick = vi.fn();
  render(<Button label="Wake" reason="Studio needs an update for this" onClick={onClick} />);
  const wake = screen.getByRole('button', { name: 'Wake' });
  expect(wake.getAttribute('aria-disabled')).toBe('true');
  expect(screen.queryByRole('tooltip')).toBeNull();
  fireEvent.click(wake);
  expect(onClick).not.toHaveBeenCalled();
  expect(screen.getByRole('tooltip').textContent).toBe('Studio needs an update for this');
});

test('a button without a reason is not aria-disabled and takes the tap', () => {
  const onClick = vi.fn();
  render(<Button label="Wake" onClick={onClick} />);
  const wake = screen.getByRole('button', { name: 'Wake' });
  expect(wake.getAttribute('aria-disabled')).toBeNull();
  fireEvent.click(wake);
  expect(onClick).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole('tooltip')).toBeNull();
});

test('a shared reason disables a button that relays, and leaves a local one on', () => {
  const onLocal = vi.fn();
  const onRelay = vi.fn();
  render(
    <ReasonContext.Provider value="Studio needs an update for this">
      <Button label="Send" onClick={onRelay} />
      <Button local label="Cancel" onClick={onLocal} />
    </ReasonContext.Provider>,
  );
  expect(screen.getByRole('button', { name: 'Send' }).getAttribute('aria-disabled')).toBe('true');
  expect(screen.getByRole('button', { name: 'Cancel' }).getAttribute('aria-disabled')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Send' }));
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(onRelay).not.toHaveBeenCalled();
  expect(onLocal).toHaveBeenCalledTimes(1);
});
