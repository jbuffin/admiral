import type { ComponentChildren } from 'preact';
import type { CrewAccess, CrewBoat } from './api';
import { chipState, killedWords } from './flotilla';
import { reasonWords } from './inboxRow';

export const ACCESS: Record<CrewAccess, { word: string; how: string; line: string }> = {
  'readonly-sandbox': { word: 'Read-only', how: 'OS sandbox', line: 'Read-only: the OS sandbox stops it writing files.' },
  'readonly-tools': { word: 'Read-only', how: 'tool list only', line: 'Read-only by its tool list. No OS sandbox.' },
  writer: { word: 'Writes', how: 'can edit files and run commands', line: 'Can edit files and run commands.' },
  unknown: { word: 'Unknown', how: 'Admiral can’t tell from its flags', line: 'Admiral can’t tell its access from its flags.' },
};

// A peer station's value arrives unchecked, and an older one sends none.
export const accessOf = (b: Pick<CrewBoat, 'access'>): CrewAccess => (b.access && Object.hasOwn(ACCESS, b.access) ? b.access : 'unknown');

type StateFields = Pick<CrewBoat, 'status' | 'reason' | 'exit_code' | 'exit_signal'>;

export function boatState(b: StateFields): { words: string; tone: 'working' | 'idle' | 'needs' | 'finished' | 'error' } {
  const chip = chipState(b);
  if (chip === 'finished') return { words: 'finished', tone: 'finished' };
  if (chip === 'error') {
    if (b.exit_code !== null) return { words: `error · exit ${b.exit_code}`, tone: 'error' };
    return { words: b.exit_signal ? killedWords(b.exit_signal) : 'error', tone: 'error' };
  }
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
      {boat.launch_args?.length ? <code class="crew-flags">{boat.launch_args.join(' ')}</code> : null}
      {open.length ? (
        <ul class="crew-gaps">
          {open.map((g, i) => (
            <li key={i}>{g}</li>
          ))}
        </ul>
      ) : null}
    </>
  );
}
