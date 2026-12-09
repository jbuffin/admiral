import { Button } from './Button';
import { OnlyThere } from './OnlyThere';
import { unreadableSteps, type CommodoreOutcome } from './commodoreOutcome';
import { commodoreAction, commodoreNote, type SkillsAnswer } from './launchForm';

export interface CommodoreRun {
  action: 'install' | 'update';
  // `refreshing` is the skills read that follows a good run, so the stale offer stays busy until it lands.
  status: 'running' | 'refreshing' | 'failed';
  /** Set when failed: what happened and what to do. */
  outcome?: CommodoreOutcome;
}

interface Props {
  commodore: SkillsAnswer['commodore'];
  /** The run for the dock the dialog is on, if any. */
  run: CommodoreRun | null;
  /** What the last good run came to. */
  note: CommodoreOutcome | null;
  /** Set on another station's fleet, where only that station can install. */
  station?: string;
  onRun: (action: 'install' | 'update') => void;
}

export function LaunchCommodoreOffer({ commodore, run, note: done, station, onRun }: Props) {
  const busy = run?.status === 'running' || run?.status === 'refreshing';
  const note = commodoreNote(commodore);
  const action = commodoreAction(commodore.state);
  if (!action && !note && !run && !done) return null;
  const label = action === 'install' ? 'Install Commodore' : 'Update';
  return (
    <div class="commodore-offer">
      {note ? <p class="note">{note}</p> : null}
      {commodore.state === 'unknown-version' ? (
        <p class="note">{commodore.loose ? 'To fix a loose copy, press Switch to plugin in the Commodore sheet, which the badge beside the version opens.' : unreadableSteps(commodore.path)}</p>
      ) : null}
      {action ? (
        <div>
          {station ? <OnlyThere label={label} station={station} /> : <Button label={label} busyLabel={action === 'install' ? 'Installing Commodore…' : 'Updating…'} busy={busy} onClick={() => onRun(action)} />}
        </div>
      ) : null}
      <CommodoreRunNotes run={run} note={done} />
    </div>
  );
}

/** What the last run came to: a failed run's outcome, or a good run's note once its state is read again. */
export function CommodoreRunNotes({ run, note }: { run: CommodoreRun | null; note: CommodoreOutcome | null }) {
  const outcome = run?.status === 'failed' ? run.outcome : run ? null : note;
  return outcome ? <CommodoreOutcomeNote outcome={outcome} /> : null;
}

export function CommodoreOutcomeNote({ outcome: o }: { outcome: CommodoreOutcome }) {
  return (
    <div class="commodore-outcome" data-tone={o.tone} role="status">
      <p class={o.tone === 'problem' ? 'note warn' : 'note'}>
        <strong>{o.what}</strong>
      </p>
      <p class="note">{o.worry}</p>
      <p class="note">{o.next}</p>
      {o.detail ? (
        <p class="note">
          Admiral said: <code class="commodore-detail">{o.detail}</code>
        </p>
      ) : null}
      {o.output ? <pre class="commodore-output">{o.output}</pre> : null}
      {o.commands?.length ? <p class="note">{o.commandsLabel}</p> : null}
      {o.commands?.map((c) => (
        <code key={c} class="commodore-command">
          {c}
        </code>
      ))}
    </div>
  );
}
