// PROTOTYPE: throwaway. Lives only on prototype/crew-access; never merge.
// Question (Prototype: how does the crew view show a teammate's harness, read-only profile and state?):
// three variants of a ship's crew view, switchable with ?variant=A|B|C and ?pick=<boat>, over stub data.
// "Profile" is a word GLOSSARY.md keeps for fleets, so the prototype calls it a boat's access.
import { useEffect, useState } from 'preact/hooks';
import { Flag } from './Flag';
import './CrewAccessPrototype.css';

type Harness = 'claude' | 'codex' | 'copilot';
type Status = 'underway' | 'needs_you' | 'anchored';
// Access as the server would derive it from the boat's argv (dock args + --arg values), per harness.
type Access = 'readonly-sandbox' | 'readonly-tools' | 'writer' | 'unknown';

interface Boat {
  name: string;
  harness: Harness;
  role?: string;
  status: Status;
  reason?: string;
  exit?: number;
  access: Access;
  /** The flags access was read from, as the launcher passed them. */
  flags: string[];
  /** What the flags leave open, in the engineer's words. */
  gaps: string[];
  last: string;
}

const READ_ROLES = new Set(['reviewer', 'security-reviewer', 'brief-checker', 'triager', 'fix-checker']);

const CREW: Boat[] = [
  {
    name: 'implementer', harness: 'claude', role: 'implementer', status: 'underway', access: 'writer',
    flags: ['--permission-mode', 'acceptEdits', '--model', 'opus'],
    gaps: [], last: '2 min ago',
  },
  {
    name: 'reviewer', harness: 'copilot', role: 'reviewer', status: 'needs_you', reason: 'question', access: 'readonly-tools',
    flags: ['--available-tools', 'bash view glob grep', '--deny-tool=write', '--allow-tool', 'shell(git log)', '--allow-tool', 'shell(git diff)', '…'],
    gaps: ['No OS sandbox: only the tool list keeps it read-only', '`git log --output=<file>` can still write a file'], last: 'just now',
  },
  {
    name: 'security-reviewer', harness: 'codex', role: 'security-reviewer', status: 'underway', access: 'readonly-sandbox',
    flags: ['--sandbox', 'read-only', '-c', 'approval_policy=never'],
    gaps: ['Your ~/.codex/rules allow rules run outside the sandbox'], last: '40 s ago',
  },
  {
    name: 'brief-checker', harness: 'codex', role: 'brief-checker', status: 'anchored', exit: 0, access: 'writer',
    flags: ['--sandbox', 'workspace-write', '-c', 'approval_policy=never'],
    gaps: [], last: '12 min ago',
  },
  {
    name: 'scribe', harness: 'copilot', role: 'scribe', status: 'anchored', exit: 1, access: 'writer',
    flags: ['--allow-all-tools', '--available-tools', 'bash view edit create glob grep', '--deny-tool', 'shell(git push:*)', '…'],
    gaps: [], last: '25 min ago',
  },
  {
    name: 'probe', harness: 'claude', status: 'underway', access: 'unknown',
    flags: ['--settings', '/tmp/probe-settings.json'],
    gaps: ['Its settings file decides what it can edit, and Admiral does not read it'], last: '5 min ago',
  },
];

const HARNESS_NAME: Record<Harness, string> = { 'claude': 'Claude Code', codex: 'Codex', copilot: 'Copilot' };
const ACCESS_WORD: Record<Access, string> = { 'readonly-sandbox': 'Read-only', 'readonly-tools': 'Read-only', writer: 'Writes', unknown: 'Unknown' };
const ACCESS_HOW: Record<Access, string> = {
  'readonly-sandbox': 'OS sandbox',
  'readonly-tools': 'tool list only',
  writer: 'can edit files and run commands',
  unknown: 'Admiral can’t tell from its flags',
};
const isRead = (a: Access) => a === 'readonly-sandbox' || a === 'readonly-tools';
/** A role that reads but a launch that writes: the roster that passes for a crew review. */
const mismatch = (b: Boat) => !!b.role && READ_ROLES.has(b.role) && !isRead(b.access);
const stateWord = (b: Boat) =>
  b.status === 'underway' ? 'working' : b.status === 'needs_you' ? `needs you · ${b.reason}` : b.exit ? `error · exit ${b.exit}` : 'finished';
const stateClass = (b: Boat) => (b.status === 'anchored' ? (b.exit ? 'error' : 'finished') : b.status === 'needs_you' ? 'needs' : 'running');

// ---- switcher ----

const VARIANTS = ['A', 'B', 'C'] as const;
const VARIANT_NAMES: Record<string, string> = { A: 'Flotilla chips carry it', B: 'Agents tab becomes a crew roster', C: 'Picked boat gets an access strip' };
const param = (k: string, d: string) => new URLSearchParams(location.search).get(k) ?? d;

function useParams() {
  const [, tick] = useState(0);
  useEffect(() => {
    const on = () => tick((n) => n + 1);
    window.addEventListener('prototype-variant', on);
    return () => window.removeEventListener('prototype-variant', on);
  }, []);
  const set = (k: string, v: string | null) => {
    const u = new URL(location.href);
    if (v === null) u.searchParams.delete(k);
    else u.searchParams.set(k, v);
    history.replaceState(history.state, '', u);
    window.dispatchEvent(new Event('prototype-variant'));
  };
  const v = param('variant', 'A');
  return { variant: (VARIANTS as readonly string[]).includes(v) ? v : 'A', pick: param('pick', '') || null, tab: param('tab', 'Conversation'), set };
}

function Bar({ p }: { p: ReturnType<typeof useParams> }) {
  const at = VARIANTS.indexOf(p.variant as (typeof VARIANTS)[number]);
  const step = (d: number) => p.set('variant', VARIANTS[(at + d + VARIANTS.length) % VARIANTS.length]!);
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement).closest('input, textarea, select, [contenteditable]')) return;
      if (e.key === 'ArrowLeft') step(-1);
      if (e.key === 'ArrowRight') step(1);
    };
    window.addEventListener('keydown', on);
    return () => window.removeEventListener('keydown', on);
  });
  return (
    <div class="proto-switch ca-switch">
      <button type="button" class="arrow" aria-label="Previous variant" onClick={() => step(-1)}>‹</button>
      <span>{`${p.variant} · ${VARIANT_NAMES[p.variant]}`}</span>
      <button type="button" class="arrow" aria-label="Next variant" onClick={() => step(1)}>›</button>
    </div>
  );
}

// ---- shared ship frame (the real ShipView's classes, stub content) ----

function Frame({ p, flotilla, agents, strip }: { p: ReturnType<typeof useParams>; flotilla: preact.ComponentChildren; agents: preact.ComponentChildren; strip?: preact.ComponentChildren }) {
  const boat = CREW.find((b) => b.name === p.pick);
  const running = CREW.filter((b) => b.status !== 'anchored').length;
  return (
    <div class="ca-page">
      <section class={`ship-view on-${p.tab.toLowerCase()}`}>
        <div class="ship-view-head">
          <span class="ca-back">‹ Back</span>
          <h1>fix-login-redirect</h1>
          <span class="ship-repo">acme/web</span>
          <span class="ship-clock">1h 12m</span>
        </div>
        {flotilla}
        <div class="view-tabs-row">
          <div role="tablist" class="view-tabs">
            {['Conversation', 'Terminal', 'PR', 'Agents'].map((t) => (
              <button key={t} type="button" role="tab" aria-selected={p.tab === t} class="view-tab" onClick={() => p.set('tab', t)}>
                {t}
                {t === 'Agents' ? <span class="tab-count">{running}</span> : null}
              </button>
            ))}
          </div>
        </div>
        <div class="view-panel">
          {p.tab === 'Agents' ? (
            agents
          ) : (
            <div class="ca-convo">
              {strip}
              <div class="ca-bubble">{boat ? `(${boat.name}'s conversation)` : '(the ship’s conversation)'}</div>
              <div class="ca-bubble ca-me">Looks good, carry on.</div>
            </div>
          )}
        </div>
      </section>
    </div>
  );
}

function ShipChip({ p }: { p: ReturnType<typeof useParams> }) {
  return (
    <button type="button" role="radio" aria-checked={p.pick === null} class="chip" onClick={() => p.set('pick', null)}>
      <Flag harness="claude" size="row" />
      <span class="chip-label">Ship</span>
    </button>
  );
}

function Lock({ a }: { a: Access }) {
  if (a === 'readonly-sandbox') return <span class="ca-lock sandbox" title="Read-only, OS sandbox">🔒</span>;
  if (a === 'readonly-tools') return <span class="ca-lock tools" title="Read-only by tool list">🔓</span>;
  return null;
}

// ---- A: the Flotilla chips carry harness, access and state; the Agents tab is unchanged ----

function VariantA({ p }: { p: ReturnType<typeof useParams> }) {
  const flotilla = (
    <div role="radiogroup" class="flotilla ca-a">
      <ShipChip p={p} />
      {CREW.map((b) => (
        <button key={b.name} type="button" role="radio" aria-checked={p.pick === b.name} class={`chip ca-a-chip ${stateClass(b)}${mismatch(b) ? ' warn' : ''}`} onClick={() => p.set('pick', b.name)}>
          <Flag harness={b.harness} size="row" label={HARNESS_NAME[b.harness]} />
          <span class={`ca-dot ${stateClass(b)}`} />
          <span class="chip-label">{b.role ?? 'Teammate'}</span>
          <span class={`ca-a-access ${b.access}`}>{isRead(b.access) ? <Lock a={b.access} /> : null}{mismatch(b) ? 'writes!' : b.access === 'writer' ? 'writes' : b.access === 'unknown' ? '?' : 'read-only'}</span>
        </button>
      ))}
    </div>
  );
  return (
    <Frame
      p={p}
      flotilla={
        <>
          {flotilla}
          <p class="ca-legend">🔒 read-only, OS sandbox · 🔓 read-only by tool list · <b>writes!</b> a reading role launched as a writer</p>
        </>
      }
      agents={<p class="agents-empty">(Agents tab as today)</p>}
    />
  );
}

// ---- B: the Agents tab becomes the crew roster; chips only gain the harness flag ----

function VariantB({ p }: { p: ReturnType<typeof useParams> }) {
  const [open, setOpen] = useState<string | null>(null);
  const flotilla = (
    <div role="radiogroup" class="flotilla">
      <ShipChip p={p} />
      {CREW.map((b) => (
        <button key={b.name} type="button" role="radio" aria-checked={p.pick === b.name} class={`chip ${stateClass(b)}`} onClick={() => p.set('pick', b.name)}>
          <Flag harness={b.harness} size="row" label={HARNESS_NAME[b.harness]} />
          <span class="chip-label">{b.role ?? 'Teammate'}</span>
        </button>
      ))}
    </div>
  );
  const reads = CREW.filter((b) => isRead(b.access)).length;
  const roster = (
    <div class="ca-b">
      <p class="ca-b-sum">
        {`${CREW.length} crew boats · ${reads} read-only · ${CREW.length - reads} can write`}
        {CREW.some(mismatch) ? <span class="ca-warn-pill">{`${CREW.filter(mismatch).length} reviewing role launched as a writer`}</span> : null}
      </p>
      <table class="ca-b-table">
        <thead>
          <tr><th>Boat</th><th>Harness</th><th>Access</th><th>State</th></tr>
        </thead>
        <tbody>
          {CREW.map((b) => (
            <>
              <tr key={b.name} class={mismatch(b) ? 'warn' : ''} onClick={() => setOpen(open === b.name ? null : b.name)}>
                <td><strong>{b.role ?? 'Teammate'}</strong>{b.role !== b.name ? <span class="ca-sub">{b.name}</span> : null}</td>
                <td><span class="ca-h"><Flag harness={b.harness} size="row" />{HARNESS_NAME[b.harness]}</span></td>
                <td>
                  <span class={`ca-acc ${b.access}`}>{ACCESS_WORD[b.access]}</span>
                  <span class="ca-sub">{mismatch(b) ? `a ${b.role} launched as a writer` : ACCESS_HOW[b.access]}</span>
                </td>
                <td><span class={`ca-dot ${stateClass(b)}`} />{stateWord(b)}<span class="ca-sub">{b.last}</span></td>
              </tr>
              {open === b.name ? (
                <tr class="ca-b-detail"><td colSpan={4}>
                  <code>{b.flags.join(' ')}</code>
                  {b.gaps.length ? <ul>{b.gaps.map((g) => <li>{g}</li>)}</ul> : null}
                </td></tr>
              ) : null}
            </>
          ))}
        </tbody>
      </table>
    </div>
  );
  return <Frame p={p} flotilla={flotilla} agents={roster} />;
}

// ---- C: the picked boat says who it is above its conversation; chips stay as today ----

function VariantC({ p }: { p: ReturnType<typeof useParams> }) {
  const boat = CREW.find((b) => b.name === p.pick);
  const flotilla = (
    <div role="radiogroup" class="flotilla">
      <ShipChip p={p} />
      {CREW.map((b) => (
        <button key={b.name} type="button" role="radio" aria-checked={p.pick === b.name} class={`chip ${stateClass(b)}`} onClick={() => p.set('pick', b.name)}>
          <span class="chip-label">{b.role ?? 'Teammate'}</span>
          {mismatch(b) ? <span class="ca-c-bang" title="Reading role launched as a writer">!</span> : null}
          {b.status === 'anchored' ? <span class="chip-state">{b.exit ? 'error' : 'finished'}</span> : null}
        </button>
      ))}
    </div>
  );
  const strip = boat ? (
    <div class={`ca-c-strip ${mismatch(boat) ? 'warn' : isRead(boat.access) ? 'read' : ''}`}>
      <Flag harness={boat.harness} size="header" />
      <div class="ca-c-text">
        <p class="ca-c-title">
          <strong>{boat.role ?? 'Teammate'}</strong>
          {` on ${HARNESS_NAME[boat.harness]} · `}
          <span class={`ca-dot ${stateClass(boat)}`} />
          {stateWord(boat)}
        </p>
        <p class="ca-c-access">
          {mismatch(boat)
            ? `Can write: launched without read-only flags, though its role is ${boat.role}.`
            : boat.access === 'readonly-sandbox'
              ? 'Read-only: the OS sandbox stops it writing files.'
              : boat.access === 'readonly-tools'
                ? 'Read-only by its tool list. No OS sandbox.'
                : boat.access === 'writer'
                  ? 'Can edit files and run commands.'
                  : 'Admiral can’t tell its access from its flags.'}
        </p>
        <details class="ca-c-flags">
          <summary>Launched with</summary>
          <code>{boat.flags.join(' ')}</code>
          {boat.gaps.length ? <ul>{boat.gaps.map((g) => <li>{g}</li>)}</ul> : null}
        </details>
      </div>
    </div>
  ) : null;
  return <Frame p={p} flotilla={flotilla} agents={<p class="agents-empty">(Agents tab as today)</p>} strip={strip} />;
}

export function CrewAccessPrototype() {
  const p = useParams();
  if (!import.meta.env.DEV) return null;
  const V = p.variant === 'A' ? VariantA : p.variant === 'B' ? VariantB : VariantC;
  return (
    <>
      <V p={p} />
      <Bar p={p} />
    </>
  );
}
