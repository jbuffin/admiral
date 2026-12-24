import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { setPlatform } from './platform';
import { OpenInVSCode, OpenInVSCodeNote, useEditors, vscodeUrl } from './OpenInVSCode';

afterEach(() => {
  vi.unstubAllGlobals();
  setPlatform('darwin');
});

const REMOTE = 'Not available for remote users yet.';
const MISSING = "VS Code isn't installed on this Mac.";

const ship = (over: Partial<Ship> = {}) => ({ session: 'vscode-ship', name: 'Zulu', dir: '/Users/me/my repo', ...over }) as Ship;

function stub(answer: () => Response | Promise<Response>) {
  const paths: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string) => {
    paths.push(path);
    return answer();
  }));
  return paths;
}
const editors = (local: boolean, installed: boolean) => () => new Response(JSON.stringify({ local, vscode: { installed } }), { status: 200 });

function Bar({ ship: s, note = true }: { ship: Ship; note?: boolean }) {
  const editors = useEditors();
  return (
    <>
      <OpenInVSCode ship={s} editors={editors} />
      {note ? <OpenInVSCodeNote ship={s} editors={editors} /> : null}
    </>
  );
}
const view = (s: Ship) => render(<Bar ship={s} />);
const control = () => screen.getByText('Open in VS Code').closest('a,button') as HTMLElement;

test('on this Mac with VS Code installed it is a link to the ship folder with a trailing slash and the spaces encoded', async () => {
  const paths = stub(editors(true, true));
  view(ship());
  await waitFor(() => expect(control().tagName).toBe('A'));
  expect(control().getAttribute('href')).toBe('vscode://file/Users/me/my%20repo/');
  expect(control().getAttribute('target')).toBeNull();
  expect(paths).toContain('/api/v1/editors');
  expect(screen.queryByText(REMOTE)).toBeNull();
  expect(screen.queryByText(MISSING)).toBeNull();
});

test('a ship with a worktree opens the worktree and not its checkout', async () => {
  stub(editors(true, true));
  view(ship({ worktree: '/Users/me/.admiral/worktrees/vscode-ship' }));
  await waitFor(() => expect(control().getAttribute('href')).toBe('vscode://file/Users/me/.admiral/worktrees/vscode-ship/'));
});

test('the folder the server says to open wins over the worktree and the checkout', async () => {
  stub(editors(true, true));
  view(ship({ open_dir: '/work/app/.claude/worktrees/u1', worktree: '/Users/me/.admiral/worktrees/vscode-ship' }));
  await waitFor(() => expect(control().getAttribute('href')).toBe('vscode://file/work/app/.claude/worktrees/u1/'));
});

test('a # in the path is encoded so it survives the link', async () => {
  stub(editors(true, true));
  view(ship({ dir: '/work/c#/app' }));
  await waitFor(() => expect(control().getAttribute('href')).toBe('vscode://file/work/c%23/app/'));
});

test('a remote request gets a disabled control and the remote note, with no link', async () => {
  stub(editors(false, true));
  view(ship());
  await screen.findByText(REMOTE);
  expect(control().tagName).toBe('BUTTON');
  expect((control() as HTMLButtonElement).disabled).toBe(true);
  expect(control().getAttribute('href')).toBeNull();
});

test('a remote request wins over a missing VS Code', async () => {
  stub(editors(false, false));
  view(ship());
  await screen.findByText(REMOTE);
  expect(screen.queryByText(MISSING)).toBeNull();
});

test('on this Mac without VS Code it is disabled with the install note and no link', async () => {
  stub(editors(true, false));
  view(ship());
  await screen.findByText(MISSING);
  expect((control() as HTMLButtonElement).disabled).toBe(true);
  expect(control().getAttribute('href')).toBeNull();
  expect(screen.queryByText(REMOTE)).toBeNull();
});

test('while the answer is loading it is disabled with no note', async () => {
  stub(() => new Promise<Response>(() => undefined));
  view(ship());
  await waitFor(() => expect(screen.getByText('Open in VS Code')).toBeTruthy());
  expect((control() as HTMLButtonElement).disabled).toBe(true);
  expect(control().getAttribute('href')).toBeNull();
  expect(screen.queryByText(REMOTE)).toBeNull();
  expect(screen.queryByText(MISSING)).toBeNull();
});

test('when the request fails it stays disabled with no note and no link', async () => {
  const paths = stub(() => new Response('{"error":"boom"}', { status: 500 }));
  view(ship());
  await waitFor(() => expect(paths).toContain('/api/v1/editors'));
  await waitFor(() => expect(screen.getByText('Open in VS Code')).toBeTruthy());
  expect((control() as HTMLButtonElement).disabled).toBe(true);
  expect(control().getAttribute('href')).toBeNull();
  expect(screen.queryByText(REMOTE)).toBeNull();
  expect(screen.queryByText(MISSING)).toBeNull();
});

test('a ship whose path is not absolute or is missing gets no enabled link, beside one that does', async () => {
  stub(editors(true, true));
  render(
    <>
      <div data-testid="good"><Bar ship={ship()} note={false} /></div>
      <div data-testid="relative"><Bar ship={ship({ dir: 'relative/repo' })} note={false} /></div>
      <div data-testid="none"><Bar ship={ship({ dir: '' })} note={false} /></div>
    </>,
  );
  await waitFor(() => expect(screen.getByTestId('good').querySelector('a')?.getAttribute('href')).toBe('vscode://file/Users/me/my%20repo/'));
  expect(screen.getByTestId('relative').querySelector('a[href]')).toBeNull();
  expect(screen.getByTestId('none').querySelector('a[href]')).toBeNull();
});

const phoneItem = (s: Ship, answer: ReturnType<typeof editors>) => {
  stub(answer);
  function PhoneBar() {
    const e = useEditors();
    return <OpenInVSCode ship={s} editors={e} phone />;
  }
  render(<PhoneBar />);
  return screen.findByRole('menuitem', { name: 'Open in VS Code' });
};

test('on the phone a remote request gets a disabled item, and tapping it shows the reason as a tooltip with no note line', async () => {
  const item = await phoneItem(ship(), editors(false, true));
  await waitFor(() => expect(item.getAttribute('aria-disabled')).toBe('true'));
  expect(item.getAttribute('href')).toBeNull();
  expect(screen.queryByRole('tooltip')).toBeNull();
  fireEvent.click(item);
  const tip = screen.getByRole('tooltip');
  expect(tip.textContent).toBe(REMOTE);
  expect(item.getAttribute('aria-describedby')).toBe(tip.id);
  expect(screen.getAllByText(REMOTE)).toHaveLength(1);
});

test('on the phone a Mac without VS Code gets the install reason as a tooltip', async () => {
  const item = await phoneItem(ship(), editors(true, false));
  await waitFor(() => expect(item.getAttribute('aria-disabled')).toBe('true'));
  fireEvent.click(item);
  expect(screen.getByRole('tooltip').textContent).toBe(MISSING);
});

test('on the phone, while the answer is loading, tapping the disabled item shows no reason', async () => {
  const item = await phoneItem(ship(), (() => new Promise<Response>(() => undefined)) as never);
  expect(item.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(item);
  expect(screen.queryByRole('tooltip')).toBeNull();
});

test('on the phone with VS Code installed here the item links to the ship folder and has no tooltip', async () => {
  const item = await phoneItem(ship(), editors(true, true));
  await waitFor(() => expect(item.getAttribute('href')).toBe('vscode://file/Users/me/my%20repo/'));
  expect(item.getAttribute('aria-disabled')).toBeNull();
  fireEvent.click(item);
  expect(screen.queryByRole('tooltip')).toBeNull();
});

test('on the phone Enter and Space on the disabled item show the reason', async () => {
  const item = await phoneItem(ship(), editors(false, true));
  await waitFor(() => expect(item.getAttribute('aria-disabled')).toBe('true'));
  fireEvent.keyDown(item, { key: 'Enter' });
  expect(screen.getByRole('tooltip').textContent).toBe(REMOTE);
});

test.each([
  ['windows', "VS Code isn't installed on this PC."],
  ['linux', "VS Code isn't installed on this computer."],
])('the missing note on a %s station names its own machine', async (goos, note) => {
  setPlatform(goos);
  stub(editors(true, false));
  view(ship());
  await screen.findByText(note);
});

test('a Windows ship opens its worktree, with forward slashes, the drive colon kept and each part encoded', async () => {
  setPlatform('windows');
  stub(editors(true, true));
  view(ship({ dir: 'C:\\Users\\me\\repo', worktree: 'C:\\Users\\me\\.admiral\\worktrees\\c# ship' }));
  await waitFor(() => expect(control().getAttribute('href')).toBe('vscode://file/C:/Users/me/.admiral/worktrees/c%23%20ship/'));
});

test('every form of a drive path makes a folder link, and a backslash in a Mac or Linux name stays in the name', () => {
  expect(vscodeUrl('d:/work/my app')).toBe('vscode://file/d:/work/my%20app/');
  expect(vscodeUrl('C:\\work\\')).toBe('vscode://file/C:/work/');
  expect(vscodeUrl('C:\\')).toBe('vscode://file/C:/');
  expect(vscodeUrl('/work/a\\b')).toBe('vscode://file/work/a%5Cb/');
  expect(vscodeUrl('C:repo')).toBeNull();
});
