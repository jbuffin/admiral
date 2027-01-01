import { cleanup, fireEvent, render, screen } from '@testing-library/preact';
import { expect, test, vi } from 'vitest';
import { Button, ReasonContext } from './Button';
import { MenuItem } from './MoreMenu';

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

const SHARED = 'Studio is offline';
const OWN = "This Commodore doesn't run on Windows yet";

test.each([
  ['a button with its own reason', <Button label="Wake" reason={OWN} />, 'button', SHARED],
  ['a local button with its own reason', <Button local label="Wake" reason={OWN} />, 'button', OWN],
  ['a menu item with no reason of its own', <MenuItem label="Wake" />, 'menuitem', SHARED],
  ['a menu item with its own reason', <MenuItem label="Wake" disabled reason={OWN} />, 'menuitem', SHARED],
])('under a shared reason, %s is off and says why', (_, control, role, said) => {
  render(<ReasonContext.Provider value={SHARED}>{control}</ReasonContext.Provider>);
  const wake = screen.getByRole(role, { name: 'Wake' });
  expect(wake.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(wake);
  expect(screen.getByRole('tooltip').textContent).toBe(said);
});

test('a menu item under a shared reason does not act', () => {
  const onSelect = vi.fn();
  render(
    <ReasonContext.Provider value={SHARED}>
      <MenuItem label="Wake" onSelect={onSelect} />
    </ReasonContext.Provider>,
  );
  fireEvent.click(screen.getByRole('menuitem', { name: 'Wake' }));
  expect(onSelect).not.toHaveBeenCalled();
});

test('a link menu item goes where it leads under a shared reason', () => {
  render(
    <ReasonContext.Provider value={SHARED}>
      <MenuItem label="Open" href="/app/ships" />
    </ReasonContext.Provider>,
  );
  const open = screen.getByRole('menuitem', { name: 'Open' });
  expect(open.getAttribute('aria-disabled')).toBeNull();
  expect(open.getAttribute('href')).toBe('/app/ships');
});
