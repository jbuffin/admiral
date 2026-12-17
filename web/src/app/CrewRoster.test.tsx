// The Agents tab's crew roster: each boat's harness, access and state, the flagged ones, and its launch flags.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { describe, expect, test } from 'vitest';
import { logoUrl, type CrewBoat, type Ship } from './api';
import { AgentsTab } from './AgentsTab';

const AT = '2026-10-24T09:30:00Z';
const boat = (b: Partial<CrewBoat> & { name: string }): CrewBoat => ({ conversation: false, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, launched: '2026-10-24T09:00:00Z', last_activity: AT, ...b });
const shipOf = (crew: CrewBoat[], agents: unknown[] = []) => ({ session: 'calm-otter', name: 'Calm Otter', crew, agents }) as unknown as Ship;
const roster = (...crew: CrewBoat[]) => render(<AgentsTab ship={shipOf(crew)} />);

const rowOf = (name: string): HTMLElement => {
  const found = screen.getAllByRole('row').filter((r) => within(r).queryByText(name) !== null);
  expect(found, `rows naming ${name}`).toHaveLength(1);
  return found[0];
};
const text = (e: Element) => e.textContent ?? '';

describe('a boat’s row', () => {
  const crew = [
    boat({ name: 'claude-reads', role: 'reviewer', harness: 'claude', access: 'readonly-tools' }),
    boat({ name: 'claude-writes', role: 'implementer', harness: 'claude', access: 'writer' }),
    boat({ name: 'codex-reads', role: 'security-reviewer', harness: 'codex', access: 'readonly-sandbox' }),
    boat({ name: 'codex-writes', role: 'test-writer', harness: 'codex', access: 'writer' }),
    boat({ name: 'copilot-reads', role: 'triager', harness: 'copilot', access: 'readonly-tools' }),
    boat({ name: 'copilot-writes', role: 'scribe', harness: 'copilot', access: 'writer' }),
  ];

  test.each([
    ['claude-reads', 'claude', /Claude/, /Read-only/, /tool list only/],
    ['claude-writes', 'claude', /Claude/, /Writes/, /can edit files and run commands/],
    ['codex-reads', 'codex', /Codex/, /Read-only/, /OS sandbox/],
    ['codex-writes', 'codex', /Codex/, /Writes/, /can edit files and run commands/],
    ['copilot-reads', 'copilot', /Copilot/, /Read-only/, /tool list only/],
    ['copilot-writes', 'copilot', /Copilot/, /Writes/, /can edit files and run commands/],
  ])('%s shows its harness with the logo, its access and its state', (name, harness, harnessName, word, how) => {
    roster(...crew);
    const row = rowOf(name);
    expect(row.querySelector('img')?.getAttribute('src')).toBe(logoUrl(harness));
    expect(text(row)).toMatch(harnessName);
    expect(text(row)).toMatch(word);
    expect(text(row)).toMatch(how);
    expect(text(row)).toContain('working');
    expect(text(row)).not.toContain('launched as a writer');
  });

  test('shows the role with the name under it, once when they are the same, and Teammate for a boat with no role', () => {
    roster(boat({ name: 'rev-2', role: 'reviewer' }), boat({ name: 'scribe', role: 'scribe' }), boat({ name: 'probe' }));
    expect(within(rowOf('rev-2')).getByText('reviewer')).toBeTruthy();
    expect(within(rowOf('scribe')).getAllByText('scribe')).toHaveLength(1);
    expect(within(rowOf('probe')).getByText('Teammate')).toBeTruthy();
  });

  test.each<[string, Partial<CrewBoat>, RegExp]>([
    ['underway', { status: 'underway' }, /working/],
    ['idle', { status: 'idle' }, /idle/],
    ['asking for a permission', { status: 'needs_you', reason: 'permission:Bash' }, /needs you · Wants to run Bash/],
    ['asking a question', { status: 'needs_you', reason: 'question' }, /needs you · Asked a question/],
    ['exited 0', { status: 'anchored', exit_code: 0 }, /finished/],
    ['exited 3', { status: 'anchored', exit_code: 3 }, /error · exit 3/],
    ['killed by a signal', { status: 'anchored', exit_signal: 'KILL' }, /Killed \(KILL\)/],
  ])('a boat that is %s says so, with when it was last active', (_, b, want) => {
    roster(boat({ name: 'mate', access: 'writer', ...b }));
    const row = rowOf('mate');
    expect(text(row)).toMatch(want);
    expect([...row.querySelectorAll('time')].map((t) => t.getAttribute('datetime'))).toContain(AT);
    expect(text(row)).not.toContain('permission:');
    if (b.status !== 'underway') expect(text(row)).not.toContain('working');
    if (b.exit_signal) expect(text(row)).not.toContain('exit ');
  });

  test.each<[string, Partial<CrewBoat>]>([
    ['an unknown access', { access: 'unknown' }],
    ['no access, from an older station', {}],
  ])('a reading role with %s reads as unknown, not as read-only and not flagged', (_, b) => {
    roster(boat({ name: 'rev', role: 'reviewer', ...b }));
    const row = rowOf('rev');
    expect(text(row)).toContain('Unknown');
    expect(text(row)).toMatch(/Admiral can.t tell from its flags/);
    expect(text(row)).not.toMatch(/read-only|launched as a writer/i);
    expect(screen.queryByText(/flagged/)).toBeNull();
  });
});

describe('a reading role launched as a writer', () => {
  test.each(['brief-checker', 'reviewer', 'security-reviewer'])('flags the %s’s row and counts it above the roster', (role) => {
    roster(boat({ name: 'check', role, access: 'writer' }), boat({ name: 'impl', role: 'implementer', access: 'writer' }));
    expect(text(rowOf('check'))).toContain(`a ${role} launched as a writer`);
    expect(text(rowOf('impl'))).not.toContain('launched as a writer');
    expect(screen.getByText('1 flagged')).toBeTruthy();
  });

  test('is not flagged when the same roles read only, and neither is an implementer that writes', () => {
    roster(boat({ name: 'check', role: 'brief-checker', access: 'readonly-tools' }), boat({ name: 'rev', role: 'reviewer', access: 'readonly-tools' }), boat({ name: 'impl', role: 'implementer', access: 'writer' }));
    expect(text(rowOf('check'))).toContain('tool list only');
    expect(screen.queryByText(/launched as a writer/)).toBeNull();
    expect(screen.queryByText(/flagged/)).toBeNull();
  });
});

describe('the summary line', () => {
  test('counts read-only, writing and unknown boats apart, and the flagged ones', () => {
    const { container } = roster(
      boat({ name: 'a', role: 'reviewer', access: 'readonly-tools' }),
      boat({ name: 'b', role: 'security-reviewer', harness: 'codex', access: 'readonly-sandbox' }),
      boat({ name: 'c', role: 'brief-checker', harness: 'codex', access: 'writer' }),
      boat({ name: 'd', role: 'triager', access: 'writer', status: 'anchored', exit_code: 0 }),
      boat({ name: 'e', role: 'implementer', access: 'writer' }),
      boat({ name: 'f', access: 'unknown' }),
      boat({ name: 'g' }),
    );
    expect(text(container)).toContain('7 crew boats · 2 read-only · 3 can write · 2 unknown');
    expect(screen.getByText('2 flagged')).toBeTruthy();
  });

  test('leaves unknown out when every boat’s access is known', () => {
    const { container } = roster(boat({ name: 'a', access: 'readonly-tools' }), boat({ name: 'b', access: 'writer' }));
    expect(text(container)).toContain('2 crew boats · 1 read-only · 1 can write');
    expect(text(container)).not.toContain('unknown');
  });

  test('says one boat in the singular', () => {
    const { container } = roster(boat({ name: 'a', access: 'writer' }));
    expect(text(container)).toMatch(/1 crew boat · 0 read-only · 1 can write/);
  });
});

describe('tapping a row', () => {
  const NO_SANDBOX = 'No OS sandbox: only the tool list keeps it read-only';
  const GIT_LOG = 'git log --output=<file> can still write a file';
  const CODEX_RULES = 'Your ~/.codex/rules allow rules run outside the sandbox';
  const SETTINGS = 'Its settings file decides what it can edit, and Admiral does not read it';
  const GAPS = [NO_SANDBOX, GIT_LOG, CODEX_RULES, SETTINGS];
  const toggle = (name: string) => within(rowOf(name)).getByRole('button');

  test('opens its launch flags and tapping again hides them', () => {
    const { container } = roster(boat({ name: 'rev', role: 'reviewer', harness: 'copilot', access: 'readonly-tools', launch_args: ['--deny-tool=write', '--available-tools', 'view grep'] }));
    expect(toggle('rev').getAttribute('aria-expanded')).toBe('false');
    expect(text(container)).not.toContain('--deny-tool=write');
    fireEvent.click(within(rowOf('rev')).getByText('reviewer'));
    expect(toggle('rev').getAttribute('aria-expanded')).toBe('true');
    for (const arg of ['--deny-tool=write', '--available-tools', 'view grep']) expect(text(container)).toContain(arg);
    fireEvent.click(within(rowOf('rev')).getByText('reviewer'));
    expect(toggle('rev').getAttribute('aria-expanded')).toBe('false');
    expect(text(container)).not.toContain('--deny-tool=write');
  });

  test('the row’s button, which a keyboard reaches, opens and closes it too', () => {
    const { container } = roster(boat({ name: 'rev', access: 'writer', launch_args: ['--model', 'opus'] }));
    fireEvent.click(toggle('rev'));
    expect(text(container)).toContain('--model opus');
    fireEvent.click(toggle('rev'));
    expect(text(container)).not.toContain('--model opus');
  });

  test.each<[string, Partial<CrewBoat>, string[]]>([
    ['a Claude boat read-only by its tool list', { harness: 'claude', access: 'readonly-tools', launch_args: ['--disallowedTools', 'Edit'] }, [NO_SANDBOX, GIT_LOG]],
    ['a Copilot boat read-only by its tool list', { harness: 'copilot', access: 'readonly-tools', launch_args: ['--deny-tool=write'] }, [NO_SANDBOX, GIT_LOG]],
    ['a Codex boat in the read-only sandbox', { harness: 'codex', access: 'readonly-sandbox', launch_args: ['--sandbox', 'read-only'] }, [CODEX_RULES]],
    ['a Claude boat given a settings file', { harness: 'claude', access: 'unknown', launch_args: ['--settings', '/tmp/s.json'] }, [SETTINGS]],
    ['a Claude boat given a settings file in one word', { harness: 'claude', access: 'unknown', launch_args: ['--settings=/tmp/s.json'] }, [SETTINGS]],
    ['a writer', { harness: 'codex', access: 'writer', launch_args: ['--sandbox', 'workspace-write'] }, []],
    ['a Codex boat with a profile', { harness: 'codex', access: 'unknown', launch_args: ['--profile', 'mine'] }, []],
    ['a Codex boat sandboxed by its config.toml, with no flags', { harness: 'codex', access: 'readonly-sandbox', launch_args: [] }, [CODEX_RULES]],
  ])('shows what the flags leave open for %s', (_, b, want) => {
    const { container } = roster(boat({ name: 'mate', ...b }));
    fireEvent.click(toggle('mate'));
    expect(toggle('mate').getAttribute('aria-expanded')).toBe('true');
    expect(GAPS.filter((g) => text(container).includes(g))).toEqual(want);
  });

  test.each<[string, Partial<CrewBoat>]>([
    ['no flags', { access: 'writer', launch_args: [] }],
    ['neither flags nor access, from an older station', {}],
  ])('a boat with %s has nothing to open', (_, b) => {
    roster(boat({ name: 'mate', ...b }));
    expect(within(rowOf('mate')).queryByRole('button')).toBeNull();
  });
});

describe('the rest of the tab', () => {
  test('keeps subagents and background work as a list after the roster, and boats out of that list', () => {
    render(<AgentsTab ship={shipOf([boat({ name: 'mate' })], [{ id: 'a1', type: 'Explore', start: AT, kind: 'subagent' }])} />);
    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(1);
    expect(text(items[0])).toContain('Explore');
    expect(rowOf('mate').compareDocumentPosition(items[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
