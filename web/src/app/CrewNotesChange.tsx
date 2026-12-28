import { useState } from 'preact/hooks';
import { call, relayBudget, SLOW_TIMEOUT_MS } from './api';
import { Button } from './Button';
import { crewApi } from './crew';
import { fleetRef, type FleetAddress } from './fleetAddress';
import { usePollUntil } from './hooks/poll';
import { itemApi } from './shipAddress';
import { when } from './when';

interface Change {
  id: string;
  at: string;
  changes: number;
}

/** The fleet's latest accepted change to its crew notes, with the Undo that outlives the Inbox item. */
export function CrewNotesChange({ fleet, onUndone }: { fleet: FleetAddress; onUndone: () => unknown }) {
  // Tagged with its fleet, so it doesn't follow a switch to another.
  const [state, setState] = useState<{ fleet: string; change?: Change; error?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const ref = fleetRef(fleet);
  const url = crewApi(fleet, '', '/notes/change');
  const { station } = fleet;

  usePollUntil(
    async (isLive) => {
      const r = await call<{ change?: Change | null }>('GET', url, undefined, undefined, relayBudget({ station }));
      // A station too old to have the read just shows nothing.
      if (isLive() && r.ok) setState({ fleet: ref, change: r.data?.change ?? undefined });
      return true;
    },
    [url, station, ref],
    { everyMs: 1000 },
  );

  const latest = state?.fleet === ref ? state.change : undefined;
  if (!latest) return null;

  const undo = async () => {
    setBusy(true);
    const r = await call('POST', itemApi({ station, session: '_admiral' }, latest.id, '/crew-notes/undo'), {}, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    setBusy(false);
    if (!r.ok) return setState({ fleet: ref, change: latest, error: r.error });
    setState(null);
    await onUndone();
  };

  return (
    <div class="crew-changed">
      <span class="line">{`Crew notes changed ${when(latest.at)}: ${latest.changes} ${latest.changes === 1 ? 'change' : 'changes'}`}</span>
      <Button label="Undo" busy={busy} onClick={() => void undo()} />
      {state?.error ? (
        <p class="alert" role="alert">
          {state.error}
        </p>
      ) : null}
    </div>
  );
}
