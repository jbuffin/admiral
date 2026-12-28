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

  usePollUntil(
    async (isLive) => {
      const r = await call<{ change?: Change | null }>('GET', crewApi(fleet, '', '/notes/change'), undefined, undefined, relayBudget(fleet));
      // A station too old to have the read just shows nothing.
      if (isLive() && r.ok) setState({ fleet: ref, change: r.data?.change ?? undefined });
      return true;
    },
    [ref],
    { everyMs: 1000 },
  );

  const change = state?.fleet === ref ? state.change : undefined;
  if (!change) return null;

  const undo = async () => {
    setBusy(true);
    const r = await call('POST', itemApi({ station: fleet.station, session: '_admiral' }, change.id, '/crew-notes/undo'), {}, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    setBusy(false);
    if (!r.ok) return setState({ fleet: ref, change, error: r.error });
    setState(null);
    await onUndone();
  };

  return (
    <div class="crew-changed">
      <span class="line">{`Crew notes changed ${when(change.at)}: ${change.changes} ${change.changes === 1 ? 'change' : 'changes'}`}</span>
      <Button label="Undo" busy={busy} onClick={() => void undo()} />
      {state?.error ? (
        <p class="alert" role="alert">
          {state.error}
        </p>
      ) : null}
    </div>
  );
}
