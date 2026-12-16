import type { ComponentChildren } from 'preact';
import { useId, useRef, useState } from 'preact/hooks';
import { fetchChatSession, fetchFleetCommodore, sendChatMessage, startCommodoreFix, type CommodoreDock } from './api';
import { Button } from './Button';
import { commodoreFailed, commodoreSucceeded, harnessName, type CommodoreAsk, type CommodoreOutcome } from './commodoreOutcome';
import { Failure } from './PeekItem';
import { fleetRef } from './fleetAddress';
import { Flag } from './Flag';
import { MarkdownView } from './MarkdownView';
import { usePollUntil } from './hooks/poll';
import { commodoreAction } from './launchForm';
import { CommodoreOutcomeNote, CommodoreRunNotes } from './LaunchCommodoreOffer';
import { MessageSheet } from './ModuleActions';
import { go } from './router';
import { Sheet } from './Sheet';
import { useCommodoreRun } from './useCommodoreRun';

export const REFRESH_MS = 5 * 60_000;
// While something is being fixed, or AdmiralBot was just asked to.
const WATCH_MS = 5_000;
const SEND_AGAIN_MS = 60_000;

const ASK = 'Ask AdmiralBot to fix';

const dockKey = (d: CommodoreDock) => `${d.fleet}\n${d.harness}`;
const running = (d: CommodoreDock) => d.fix?.state === 'running';
// The fix route skips a version Admiral can't read, unless the copy is loose.
const fixable = (d: CommodoreDock) => d.state !== 'unknown-version' || !!d.loose;

function names(docks: CommodoreDock[]): string {
  const all = docks.map((d) => harnessName(d.harness));
  return all.length < 2 ? (all[0] ?? '') : `${all.slice(0, -1).join(', ')} and ${all.at(-1)}`;
}

type Issue = 'missing' | 'outdated' | 'behind' | 'loose' | 'unknown';

function issueOf(d: CommodoreDock): Issue | null {
  if (d.state === 'ok') return null;
  if (d.state === 'update-available') return 'behind';
  if (d.state === 'missing' || d.state === 'outdated') return d.state;
  return d.loose ? 'loose' : 'unknown';
}

const EXPLAIN: Record<Issue, (docks: CommodoreDock[]) => string> = {
  missing: (docks) => `${names(docks)} ${docks.length > 1 ? "don't" : "doesn't"} have Commodore. Install adds the harness plugin.`,
  outdated: (docks) => `${names(docks)} ${docks.length > 1 ? 'run' : 'runs'} a Commodore older than this Admiral needs, so launches still get the old one. Update brings in the new release.`,
  behind: (docks) => `A newer Commodore, ${docks[0]!.latest}, is available for ${names(docks)}. Update brings it in; nothing is broken.`,
  loose: (docks) =>
    `${names(docks)} ${docks.length > 1 ? 'load' : 'loads'} Commodore as loose skills, so Admiral can't tell which version runs. Switch to plugin installs the harness plugin and moves the loose skills into a backup.`,
  unknown: (docks) => `Admiral can't read which Commodore version ${names(docks)} ${docks.length > 1 ? 'use' : 'uses'}, so it can't tell what to fix.`,
};

function shortState(d: CommodoreDock): string {
  switch (issueOf(d)) {
    case 'missing':
      return 'Not installed';
    case 'outdated':
      return `Out of date: ${d.installed}, needs ${d.minimum}`;
    case 'behind':
      return `Update available: ${d.installed} → ${d.latest}`;
    case 'loose':
      return 'Loose skills';
    case 'unknown':
      return 'Version unknown';
    default:
      return 'Up to date';
  }
}

const IN_MESSAGE: Record<Issue, (d: CommodoreDock) => string> = {
  missing: () => 'is not installed',
  outdated: (d) => `is out of date (${d.installed}, needs ${d.minimum})`,
  behind: (d) => `is behind the latest version (${d.installed}, latest ${d.latest})`,
  loose: () => 'is loose skills',
  unknown: () => 'is a version Admiral cannot read',
};

const botMessage = (docks: CommodoreDock[]) =>
  `Fix Commodore on this fleet: ${docks.map((d) => `${harnessName(d.harness)} ${IN_MESSAGE[issueOf(d)!](d)}`).join('; ')}.`;

interface Confirm {
  text: string;
  send: () => void;
}

export function CommodoreSheet({ docks, reload, onClose }: { docks: CommodoreDock[]; reload: () => Promise<void>; onClose: () => void }) {
  // A row that had an issue since the sheet opened stays, so what became of it can be read.
  const shown = useRef(new Set<string>());
  for (const d of docks) if (issueOf(d) || running(d)) shown.current.add(dockKey(d));
  const rows = docks.filter((d) => shown.current.has(dockKey(d)));
  const fleets = [...new Set(rows.map((d) => d.fleet))];
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  // Both sheets hear Escape, so this one stays while the message is up.
  const confirming = useRef(false);
  confirming.current = !!confirm;
  // What the badge showed may be minutes old: the engineer may have fixed a dock since.
  usePollUntil(
    async () => {
      await reload();
    },
    [reload],
    { everyMs: docks.some(running) ? WATCH_MS : REFRESH_MS },
  );
  return (
    <>
      <Sheet label="Set up Commodore" onClose={() => confirming.current || onClose()} wide kind="commodore-sheet">
        <p class="sheet-sub">
          Commodore is the skill that plans and runs a task force. It adds the default task-force launch, the built-in crew, the autopilot judge and Hand to Commodore. Admiral works without it.
        </p>
        {fleets.map((fleet) => (
          <FleetSection key={fleet} rows={rows.filter((d) => d.fleet === fleet)} all={docks.filter((d) => d.fleet === fleet)} reload={reload} confirm={setConfirm} />
        ))}
        {docks.every((d) => !issueOf(d)) ? <p class="sheet-sub">Commodore is ready. It is now the default skill in the launch dialog.</p> : null}
        <div class="launch-foot">
          <Button label="Close" variant="primary" onClick={onClose} />
        </div>
      </Sheet>
      {confirm ? (
        <MessageSheet
          label={ASK}
          text={confirm.text}
          busy={false}
          changed={false}
          onClose={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            confirm.send();
          }}
        />
      ) : null}
    </>
  );
}

function FleetSection({ rows, all, reload, confirm }: { rows: CommodoreDock[]; all: CommodoreDock[]; reload: () => Promise<void>; confirm: (c: Confirm) => void }) {
  const id = useId();
  const issues = rows.filter(issueOf);
  const kinds = [...new Set(issues.map((d) => issueOf(d)!))];
  return (
    <section class="commodore-fleet" aria-labelledby={id}>
      <h3 id={id}>{rows[0]!.fleet_name}</h3>
      {kinds.map((kind) => (
        <p key={kind} class="note">
          {EXPLAIN[kind](issues.filter((d) => issueOf(d) === kind))}
        </p>
      ))}
      {rows.map((d) => (
        <DockRow key={dockKey(d)} dock={d} reload={reload} />
      ))}
      <AskAdmiralBot fleet={rows[0]!.fleet} issues={issues.filter(fixable)} all={all} reload={reload} confirm={confirm} />
    </section>
  );
}

const fixIds = (docks: CommodoreDock[]) => docks.flatMap((d) => (d.fix ? [`${d.harness} ${d.fix.started}`] : []));

// Sends the chat message an engineer would type; AdmiralBot then starts the fix with its own tool call.
function AskAdmiralBot({ fleet, issues, all, reload, confirm }: { fleet: string; issues: CommodoreDock[]; all: CommodoreDock[]; reload: () => Promise<void>; confirm: (c: Confirm) => void }) {
  const [sent, setSent] = useState<{ text: string; at: number; before: string[] } | null>(null);
  const [seen, setSeen] = useState(false);
  const [again, setAgain] = useState(false);
  const [busy, setBusy] = useState(false);
  const [notReady, setNotReady] = useState(false);
  const [error, setError] = useState('');
  const address = { key: fleet };
  const query = `?fleet=${encodeURIComponent(fleetRef(address))}`;

  usePollUntil(
    () => {
      if (!sent || Date.now() - sent.at < SEND_AGAIN_MS) return false;
      setAgain(true);
      return true;
    },
    [sent],
    { everyMs: 1000, active: !!sent && !again },
  );

  // The message's answer does not say when the fix starts, so look until a new one shows.
  usePollUntil(
    async (isLive) => {
      const r = await fetchFleetCommodore({ key: fleet });
      if (!isLive() || !r.ok || !sent || fixIds(r.data?.docks ?? []).every((f) => sent.before.includes(f))) return;
      await reload();
      setSeen(true);
    },
    [sent, reload, fleet],
    { everyMs: WATCH_MS, active: !!sent && !seen },
  );

  const send = async (text: string) => {
    setBusy(true);
    setError('');
    setNotReady(false);
    // A finished fix's record stays, so only one that was not there before counts.
    const before = fixIds(all);
    // Never starts the chat: a chat that is not up yet is set up on its own screen.
    const state = await fetchChatSession<{ running?: boolean; error?: string }>(address);
    if (!state.ok) setError(state.error);
    else if (!state.data.running || state.data.error) setNotReady(true);
    else {
      const r = await sendChatMessage(address, { text });
      if (r.ok) {
        setSeen(false);
        setAgain(false);
        setSent({ text, at: Date.now(), before });
      } else if (r.status === 409) setNotReady(true);
      else setError(r.error);
    }
    setBusy(false);
  };

  const chatLink = (
    <a
      href={`/app/chat${query}`}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go('/app/chat', query);
      }}
    >
      Open the chat
    </a>
  );

  if (!sent && !issues.some((d) => !running(d))) return null;
  return (
    <>
      {sent ? (
        <p class="note">
          Sent to AdmiralBot. {chatLink}
          {again ? <Button variant="quiet" label="Send again" busy={busy} onClick={() => send(sent.text)} /> : null}
        </p>
      ) : (
        <Button label={ASK} busy={busy} onClick={() => confirm({ text: botMessage(issues), send: () => void send(botMessage(issues)) })} />
      )}
      {notReady ? (
        <p class="alert" role="alert">
          AdmiralBot's chat isn't ready yet. {chatLink} to set it up.
        </p>
      ) : null}
      {error ? <Failure message={error} /> : null}
    </>
  );
}

function DockRow({ dock, reload }: { dock: CommodoreDock; reload: () => Promise<void> }) {
  // Only the sheet offers an update to a dock that is merely behind; the launch dialog does not.
  const action = dock.state === 'update-available' ? 'update' : commodoreAction(dock.state);
  const label = action === 'install' ? 'Install' : 'Update';
  const { run, note, start, read } = useCommodoreRun({ key: dock.fleet }, dock.harness, label);
  // A refusal holds only until the dock has a record it did not have at the press.
  const [refused, setRefused] = useState<{ outcome: CommodoreOutcome; before?: string } | null>(null);
  const readNow = useRef(read);
  readNow.current = read;
  // Docks can share one identity, so every row reads again after any run.
  usePollUntil(
    async () => {
      await reload();
      readNow.current();
      return true;
    },
    [reload],
    { everyMs: REFRESH_MS, active: run?.status === 'refreshing' },
  );
  const fix = dock.fix;
  const fixing = running(dock);
  const busy = run?.status === 'running' || run?.status === 'refreshing';

  const switchToPlugin = async () => {
    setRefused(null);
    const before = fix?.started;
    const r = await startCommodoreFix({ key: dock.fleet }, dock.harness);
    if (!r.ok) setRefused({ outcome: commodoreFailed({ action: 'install', harness: dock.harness, fleet: dock.fleet, button: 'Switch to plugin' }, r), before });
    await reload();
  };

  let button: ComponentChildren = null;
  if (action) {
    button = <Button label={label} busyLabel={action === 'install' ? 'Installing Commodore…' : 'Updating Commodore…'} busy={busy} disabled={fixing} onClick={() => void start(action)} />;
  } else if (issueOf(dock) === 'loose') {
    button = <Button label="Switch to plugin" disabled={fixing} onClick={switchToPlugin} />;
  }

  return (
    <div class="commodore-dock">
      <div class="commodore-dock-head">
        <Flag harness={dock.harness} size="row" />
        <strong>{harnessName(dock.harness)}</strong>
        <span class="note">{shortState(dock)}</span>
      </div>
      {fixing ? (
        <p class="commodore-running" role="status">
          <span class="spinner" aria-hidden="true" />
          <span>{fix!.by === 'AdmiralBot' ? 'Fixing… (started by AdmiralBot)' : 'Fixing…'}</span>
        </p>
      ) : null}
      {/* A record lasts until Admiral restarts, so a done Update can predate the release the dock is now behind. */}
      {fix?.state === 'done' && (dock.state === 'ok' || (dock.state === 'update-available' && (fix.action === 'install' || fix.action === 'switch'))) ? <FixDone dock={dock} /> : null}
      {fix?.state === 'failed' && issueOf(dock) && !run && !note ? <FixFailed dock={dock} /> : null}
      {button}
      {refused && !fixing && refused.before === fix?.started ? <CommodoreOutcomeNote outcome={refused.outcome} /> : null}
      <CommodoreRunNotes run={run} note={note} />
    </div>
  );
}

// A switch installs the harness plugin, so its words are an install's.
const askOf = (d: CommodoreDock): CommodoreAsk => ({
  action: d.fix!.action === 'update' ? 'update' : 'install',
  harness: d.harness,
  fleet: d.fleet,
  button: d.fix!.action === 'switch' ? 'Switch to plugin' : d.fix!.action === 'update' ? 'Update' : 'Install',
});

function FixDone({ dock }: { dock: CommodoreDock }) {
  const { backup, steps, message } = dock.fix!;
  return (
    <>
      <p class="note">
        <strong>Fixed</strong>
      </p>
      <CommodoreOutcomeNote outcome={commodoreSucceeded(askOf(dock), { state: 'ok', warning: message })} />
      <Backup path={backup} />
      {steps?.length ? <p class="note">To undo it, run these in a terminal:</p> : null}
      {steps?.map((s) => (
        <code key={s} class="commodore-command">
          {s}
        </code>
      ))}
    </>
  );
}

// The codes the launch dialog already has words for; for the others the server's message says what happened.
const WORDED = new Set(['command-failed', 'timed-out', 'no-executable', 'unsupported-harness']);

function Backup({ path }: { path?: string }) {
  return path ? (
    <p class="note">
      The loose copies are in <code>{path}</code>.
    </p>
  ) : null;
}

function FixFailed({ dock }: { dock: CommodoreDock }) {
  const { by, code = '', message = '', steps, backup } = dock.fix!;
  let words: ComponentChildren = <MarkdownView variant="restricted" class="note commodore-message" src={message} />;
  if (WORDED.has(code)) {
    // The message is the failed command and its error, then the end of what it printed.
    const [first = '', ...output] = message.split('\n');
    const colon = first.indexOf(': ');
    const outcome = commodoreFailed(askOf(dock), {
      ok: false,
      status: 502,
      code,
      command: colon < 0 ? undefined : first.slice(0, colon),
      error: colon < 0 ? first : first.slice(colon + 2),
      output: output.join('\n') || undefined,
    });
    words = <CommodoreOutcomeNote outcome={outcome} />;
  }
  return (
    <>
      <p class="note warn">
        <strong>{by === 'AdmiralBot' ? "AdmiralBot couldn't fix this" : "This didn't work"}</strong>
      </p>
      {words}
      <Backup path={backup} />
      {steps?.length ? (
        <ol class="commodore-steps">
          {steps.map((s) => (
            <li key={s}>
              <MarkdownView variant="inline" src={s} />
            </li>
          ))}
        </ol>
      ) : null}
    </>
  );
}
