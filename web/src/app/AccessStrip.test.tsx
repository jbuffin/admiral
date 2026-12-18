// The access strip above a picked boat's conversation.
import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { expect, test } from 'vitest';
import { AccessStrip } from './AccessStrip';
import { logoUrl, type CrewBoat } from './api';

const boat = (b: Partial<CrewBoat> = {}): CrewBoat => ({ name: 'mate', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, ...b });
const strip = (b: Partial<CrewBoat> = {}) => render(<AccessStrip boat={boat(b)} />).container;
const text = (e: Element) => e.textContent ?? '';

test.each<[string, Partial<CrewBoat>, RegExp]>([
  ['read-only by its tool list', { role: 'reviewer', access: 'readonly-tools' }, /Read-only by its tool list\. No OS sandbox\./],
  ['in the OS sandbox', { role: 'reviewer', harness: 'codex', access: 'readonly-sandbox' }, /Read-only: the OS sandbox stops it writing files\./],
  ['a writer', { role: 'implementer', access: 'writer' }, /Can edit files and run commands\./],
  ['a reading role launched as a writer', { role: 'brief-checker', harness: 'codex', access: 'writer' }, /Can write: launched without read-only flags, though its role is brief-checker\./],
  ['unknown', { role: 'reviewer', access: 'unknown' }, /Admiral can.t tell its access from its flags\./],
  ['from an older station', { role: 'reviewer' }, /Admiral can.t tell its access from its flags\./],
])('says what a boat %s may do', (_, b, line) => {
  expect(text(strip(b))).toMatch(line);
});

test.each<[Partial<CrewBoat>, RegExp]>([
  [{ harness: 'claude', role: 'implementer' }, /implementer on Claude( Code)? · working/],
  [{ harness: 'codex', role: 'reviewer', status: 'idle' }, /reviewer on Codex · idle/],
  [{ harness: 'copilot', status: 'needs_you', reason: 'question' }, /Teammate on Copilot( CLI)? · needs you · Asked a question/],
])('names the boat’s role, harness and state beside the harness logo', (b, want) => {
  const at = strip({ access: 'writer', ...b });
  expect(text(at)).toMatch(want);
  expect(at.querySelector('img')?.getAttribute('src')).toBe(logoUrl(b.harness!));
});

test('the flags it was launched with are folded under Launched with', async () => {
  const at = strip({ harness: 'codex', access: 'readonly-sandbox', launch_args: ['--sandbox', 'read-only'] });
  const fold = at.querySelector('details') as HTMLDetailsElement;
  expect(fold.open).toBe(false);
  fireEvent.click(screen.getByText('Launched with'));
  await waitFor(() => expect(fold.open).toBe(true));
  expect(text(fold)).toContain('--sandbox read-only');
});

test.each<[string, string[] | undefined]>([
  ['none', []],
  ['no field for them', undefined],
])('a boat with %s as launch flags has no fold-out', (_, launch_args) => {
  const at = strip({ access: 'writer', launch_args });
  expect(text(at)).toContain('Can edit files and run commands.');
  expect(screen.queryByText('Launched with')).toBeNull();
});
