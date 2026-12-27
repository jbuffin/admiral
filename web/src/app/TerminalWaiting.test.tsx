import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Item } from './api';
import { ConversationView } from './ConversationView';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { loc } from './router';
import { thisStation } from './shipAddress';
import { Shell } from './Shell';
import { ships, shipsLoaded } from './shipsLink';
import { TerminalWaiting } from './TerminalWaiting';
import { FakeSocket, SELF, ship } from './testStations';

afterEach(() => {
  cleanup();
  ships.value = [];
  shipsLoaded.value = false;
  thisStation.value = '';
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const both = { permission: true, asks: ['rm -rf build', 'https://example.com/a'], question: 'Which port?', choices: ['8080', '9090'] };

test('names the permission before the question, warns before Enter, and offers only the terminal', () => {
  const open = vi.fn();
  render(<TerminalWaiting wait={both} openTerminal={open} />);
  const text = document.body.textContent!;

  expect(text).toContain('Copilot is waiting for you in the terminal');
  for (const part of [...both.asks, 'Which port?', '8080', '9090', 'Read the prompt before pressing Enter']) expect(text).toContain(part);
  expect(text.indexOf('rm -rf build')).toBeLessThan(text.indexOf('Which port?'));
  expect(text.indexOf('needs your approval')).toBeLessThan(text.indexOf('Which port?'));
  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Open terminal']);
  fireEvent.click(screen.getByRole('button'));
  expect(open).toHaveBeenCalledTimes(1);
});

test('claims neither a permission nor a question it cannot tell', () => {
  render(<TerminalWaiting wait={{ permission: false }} openTerminal={() => undefined} />);
  expect(document.body.textContent).not.toMatch(/approval|question/i);
  expect(document.body.textContent).toContain('Read the prompt before pressing Enter');
});

const question: Item = { id: 'q', kind: 'question', question: { text: 'Which port?', pending: true, options: [{ label: '8080' }] } };

for (const state of ['ok', 'unreadable', 'none'] as const) {
  test(`a ${state} conversation of a waiting ship has one Open terminal button and no answer button`, () => {
    render(<ConversationView conv={{ state, items: state === 'ok' ? [question] : [], more: false }} harness="copilot" anchored noneTitle="No conversation for this boat" working={false} card={{ kind: 'waiting', wait: { permission: false } }} ship={{ session: 'w' }} openTerminal={() => undefined} loadOlder={() => undefined} />);
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Open terminal']);
    expect(screen.getByText('Copilot is waiting for you in the terminal')).toBeTruthy();
  });
}

test('says only that Copilot may be waiting when Admiral cannot read what it asks', () => {
  for (const permission of [false, true]) {
    render(<TerminalWaiting wait={{ permission, uncertain: true }} openTerminal={() => undefined} />);
    expect(document.body.textContent).toContain('Copilot may be waiting in its terminal');
    expect(document.body.textContent).not.toContain('is waiting');
    expect(document.body.textContent!.includes('It may need your approval.')).toBe(permission);
    expect(screen.getByRole('button', { name: 'Open terminal' })).toBeTruthy();
    cleanup();
  }
});

test('a lead ship’s conversation names its boat waiting in a terminal and opens that boat’s terminal', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  vi.stubGlobal('WebSocket', FakeSocket);
  const boat = { name: 'rev', harness: 'copilot', role: 'reviewer', access: 'writer' as const, conversation: false, status: 'needs_you', exit_code: null, exit_signal: null };
  thisStation.value = SELF;
  ships.value = [ship(SELF, 's1', 'Dory', { harness: 'copilot', crew: [{ ...boat, terminal: { permission: true, asks: ['rm -rf build'] } }] })];
  shipsLoaded.value = true;
  loc.value = { path: '/app/ships/s1', search: '' };
  render(<Shell />);
  const panel = () => screen.getByRole('tabpanel');

  expect(panel().textContent).toContain('rev: Copilot is waiting for you in the terminal');
  expect(panel().textContent).toContain('rm -rf build');
  fireEvent.click(within(panel()).getByRole('button', { name: 'Open terminal' }));
  expect(screen.getByRole('tab', { name: 'Terminal' }).getAttribute('aria-selected')).toBe('true');
  expect(screen.getByRole('radio', { name: /reviewer/ }).getAttribute('aria-checked')).toBe('true');
});

test('a lead ship’s Peek names its waiting boat and opens that boat’s terminal', () => {
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  vi.stubGlobal('WebSocket', FakeSocket);
  const boat = { name: 'rev', harness: 'copilot', role: 'reviewer', access: 'writer' as const, conversation: false, status: 'needs_you', exit_code: null, exit_signal: null };
  thisStation.value = SELF;
  ships.value = [ship(SELF, 's1', 'Dory', { harness: 'copilot', crew: [{ ...boat, terminal: { permission: true, asks: ['rm -rf build'] } }] })];
  shipsLoaded.value = true;
  render(<Peek entry={{ key: 'k', type: 'stop', session: 's1', station: SELF } as Entry} fold={() => undefined} />);

  expect(document.body.textContent).toContain('rev: Copilot is waiting for you in the terminal');
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(loc.value.path).toBe('/app/ships/s1');
  expect(new URLSearchParams(loc.value.search).get('crew')).toBe('rev');
});
