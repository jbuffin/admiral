import { useCallback, useRef, useState } from 'preact/hooks';
import { fetchCommodoreStatus, type CommodoreDock } from './api';
import { Button } from './Button';
import { usePollUntil } from './hooks/poll';
import { CommodoreRunNotes } from './LaunchCommodoreOffer';
import { Sheet } from './Sheet';
import { useCommodoreRun } from './useCommodoreRun';

const REFRESH_MS = 5 * 60_000;

const STATE_WORDS: Record<CommodoreDock['state'], string> = {
  ok: 'Commodore is installed and up to date',
  missing: 'Commodore is not installed',
  outdated: 'Commodore is out of date',
  'unknown-version': 'Commodore is installed as loose skills, so its version is unknown',
};

/** Beside the build version: shown while a dock of this station has no Commodore, or an old one. */
export function CommodoreBadge() {
  const [docks, setDocks] = useState<CommodoreDock[] | null>(null);
  const [open, setOpen] = useState(false);
  const reload = useCallback(
    () =>
      fetchCommodoreStatus().then((d) => {
        if (d) setDocks(d);
      }),
    [],
  );
  usePollUntil(
    async (isLive) => {
      const d = await fetchCommodoreStatus();
      if (d && isLive()) setDocks(d);
    },
    [],
    { everyMs: REFRESH_MS },
  );
  const label = docks?.some((d) => d.state === 'missing') ? 'Commodore not installed' : docks?.some((d) => d.state !== 'ok') ? 'Commodore update' : null;
  return (
    <>
      {label ? (
        <button type="button" class="commodore-badge" onClick={() => setOpen(true)}>
          {label}
        </button>
      ) : null}
      {open && docks ? <CommodoreSheet docks={docks} reload={reload} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

function CommodoreSheet({ docks, reload, onClose }: { docks: CommodoreDock[]; reload: () => Promise<void>; onClose: () => void }) {
  const ready = docks.every((d) => d.state === 'ok');
  return (
    <Sheet label="Set up Commodore" onClose={onClose} wide kind="commodore-sheet">
      <p class="sheet-sub">
        Commodore is the skill that plans and runs a task force. It adds the default task-force launch, the built-in crew, the autopilot judge and Hand to Commodore. Admiral works without it.
      </p>
      {docks.map((d) => (
        <CommodoreDockRow key={`${d.fleet}\n${d.harness}`} dock={d} reload={reload} />
      ))}
      {ready ? <p class="sheet-sub">Commodore is ready. It is now the default skill in the launch dialog.</p> : null}
      <div class="launch-foot">
        <Button label="Close" variant="primary" onClick={onClose} />
      </div>
    </Sheet>
  );
}

function CommodoreDockRow({ dock, reload }: { dock: CommodoreDock; reload: () => Promise<void> }) {
  const { run, warning, start, read } = useCommodoreRun({ key: dock.fleet }, dock.harness);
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
  const action = dock.state === 'missing' ? 'install' : dock.state === 'outdated' ? 'update' : null;
  const busy = run?.status === 'running' || run?.status === 'refreshing';
  return (
    <div class="commodore-dock">
      <div class="commodore-dock-head">
        <strong>{dock.fleet_name}</strong>
        <span class="note">{dock.harness}</span>
      </div>
      <p class="note">
        {STATE_WORDS[dock.state]}
        {dock.state === 'outdated' ? ` (${dock.installed} is older than ${dock.minimum})` : ''}
      </p>
      {dock.state === 'unknown-version' ? <p class="note">Remove the loose skill copy, then Install.</p> : null}
      {action ? (
        <Button
          label={action === 'install' ? 'Install Commodore' : 'Update Commodore'}
          busyLabel={action === 'install' ? 'Installing Commodore…' : 'Updating Commodore…'}
          busy={busy}
          onClick={() => void start(action)}
        />
      ) : null}
      <CommodoreRunNotes run={run} warning={warning} />
    </div>
  );
}
