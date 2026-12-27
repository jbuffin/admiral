import { Fragment, type ComponentChildren } from 'preact';
import type { CrewAccess, CrewBoat } from './api';
import { chipState, killedWords } from './flotilla';
import { reasonWords } from './inboxRow';

const ACCESS: Record<CrewAccess, { word: string; how: string; line: string; readOnly: boolean }> = {
  'readonly-sandbox': { word: 'Read-only', how: 'OS sandbox', line: 'Read-only: the OS sandbox stops it writing files.', readOnly: true },
  'readonly-tools': { word: 'Read-only', how: 'tool list only', line: 'Read-only by its tool list. No OS sandbox.', readOnly: true },
  writer: { word: 'Writes', how: 'can edit files and run commands', line: 'Can edit files and run commands.', readOnly: false },
  unknown: { word: 'Unknown', how: 'Admiral can’t tell from its flags', line: 'Admiral can’t tell its access from its flags.', readOnly: false },
};

const READING_ROLES = new Set(['reviewer', 'security-reviewer', 'brief-checker', 'triager', 'fix-checker']);

// A peer station's value arrives unchecked, and an older one sends none.
const accessOf = (b: Pick<CrewBoat, 'access'>): CrewAccess => (b.access && Object.hasOwn(ACCESS, b.access) ? b.access : 'unknown');

/** How a boat's access reads. A flagged boat is a role that only reads, launched so that it can write. */
export function accessView(b: Pick<CrewBoat, 'role' | 'access'>) {
  const access = accessOf(b);
  const view = { ...ACCESS[access], flagged: access === 'writer' && READING_ROLES.has(b.role ?? '') };
  if (!view.flagged) return view;
  return { ...view, how: `a ${b.role} launched as a writer`, line: `Can write: launched without read-only flags, though its role is ${b.role}.` };
}

export function accessSummary(crew: CrewBoat[]): string {
  const readOnly = crew.filter((b) => accessView(b).readOnly).length;
  const unknown = crew.filter((b) => accessOf(b) === 'unknown').length;
  const parts = [`${crew.length} crew ${crew.length === 1 ? 'boat' : 'boats'}`, `${readOnly} read-only`, `${crew.length - readOnly - unknown} can write`];
  if (unknown) parts.push(`${unknown} unknown`);
  return parts.join(' · ');
}

type StateFields = Pick<CrewBoat, 'status' | 'reason' | 'exit_code' | 'exit_signal' | 'terminal'>;

export function boatState(b: StateFields): { words: string; tone: 'working' | 'idle' | 'needs' | 'finished' | 'error' } {
  const chip = chipState(b);
  if (chip === 'finished') return { words: 'finished', tone: 'finished' };
  if (chip === 'error') {
    if (b.exit_code !== null) return { words: `error · exit ${b.exit_code}`, tone: 'error' };
    return { words: b.exit_signal ? killedWords(b.exit_signal) : 'error', tone: 'error' };
  }
  if (b.terminal) return { words: b.terminal.uncertain ? 'may need you · in its terminal' : 'needs you · in its terminal', tone: 'needs' };
  if (b.status === 'needs_you') return { words: b.reason ? `needs you · ${reasonWords(b.reason)}` : 'needs you', tone: 'needs' };
  if (b.status === 'idle') return { words: 'idle', tone: 'idle' };
  return { words: 'working', tone: 'working' };
}

type LaunchFields = Pick<CrewBoat, 'harness' | 'access' | 'launch_args'>;

/** What the boat's launch leaves open: the accepted risks, and only those. */
export function gaps(b: LaunchFields): ComponentChildren[] {
  const access = accessOf(b);
  if (access === 'readonly-tools')
    return [
      'No OS sandbox: only the tool list keeps it read-only',
      <>
        <code>git log --output=&lt;file&gt;</code> can still write a file
      </>,
    ];
  if (access === 'readonly-sandbox') return ['Your ~/.codex/rules allow rules run outside the sandbox'];
  const settings = b.launch_args?.some((a) => a === '--settings' || a.startsWith('--settings='));
  if (b.harness === 'claude' && access === 'unknown' && settings) return ['Its settings file decides what it can edit, and Admiral does not read it'];
  return [];
}

export function LaunchDetail({ boat }: { boat: LaunchFields }) {
  const open = gaps(boat);
  return (
    <>
      {boat.launch_args?.length ? (
        // One element per argument, so a value holding a space still reads as one.
        <p class="roster-flags">
          {boat.launch_args.map((a, i) => (
            <Fragment key={i}>
              {i > 0 ? ' ' : null}
              <code>{a}</code>
            </Fragment>
          ))}
        </p>
      ) : null}
      {open.length ? (
        <ul class="roster-gaps">
          {open.map((g, i) => (
            <li key={i}>{g}</li>
          ))}
        </ul>
      ) : null}
    </>
  );
}
