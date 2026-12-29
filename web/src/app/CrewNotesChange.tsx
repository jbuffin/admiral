import { useRef, useState } from 'preact/hooks';
import { call, relayBudget, SLOW_TIMEOUT_MS } from './api';
import { Button } from './Button';
import { crewApi } from './crew';
import { readCrewNotes } from './crewItems';
import { fleetRef, type FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { useFocusWhenLost } from './hooks/focus';
import { usePollUntil } from './hooks/poll';
import { itemApi, otherStation, peekPath } from './shipAddress';
import { inboxItems } from './shipsLink';
import { when } from './when';

interface Change {
  id: string;
  at: string;
  changes: number;
  /** The proposed notes it dropped, sent when it changed no saved note. */
  left_out?: number;
  /** The proposals Undo puts back. */
  proposals?: number;
}

/** The fleet's latest accepted change to its crew notes, with the Undo that outlives the Inbox item. */
export function CrewNotesChange({ fleet, onUndone }: { fleet: FleetAddress; onUndone: () => unknown }) {
  // Tagged with its fleet, so it doesn't follow a switch to another.
  const [state, setState] = useState<{ fleet: string; change?: Change; error?: string; unread?: boolean; undone?: { proposals: number } } | null>(null);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const undone = useRef<HTMLSpanElement>(null);
  // The Undo button goes away with the change, so the focus moves to what replaces it.
  useFocusWhenLost(!!state?.undone, undone);
  // A Retry is a new ask, so what the last one said goes.
  const ref = `${fleetRef(fleet)}#${attempt}`;
  const url = crewApi(fleet, '', '/notes/change');
  const { station } = fleet;

  usePollUntil(
    async (isLive) => {
      const r = await call<{ change?: Change | null }>('GET', url, undefined, undefined, relayBudget({ station }));
      // A station too old to have the read just shows nothing.
      if (isLive() && (r.ok || r.status !== 404)) setState(r.ok ? { fleet: ref, change: r.data?.change ?? undefined } : { fleet: ref, unread: true });
      return true;
    },
    [url, station, ref],
    { everyMs: 1000 },
  );

  const mine = state?.fleet === ref ? state : undefined;
  if (mine?.unread) {
    return (
      <div class="crew-changed">
        <span class="line">Couldn't read the latest crew note change.</span>
        <Button label="Retry" onClick={() => setAttempt((n) => n + 1)} />
      </div>
    );
  }
  if (mine?.undone) {
    const back = mine.undone.proposals > 0;
    const item = back ? inboxItems.value.find((i) => i.kind === 'crew_notes' && otherStation(i) === otherStation({ station }) && readCrewNotes(i.crew_notes).fleet === fleet.key) : undefined;
    return (
      <div class="crew-changed">
        <span ref={undone} class="line" tabIndex={-1}>Undone. The notes are as they were{back ? ', and the proposals are back' : ''}.</span>
        {item ? (
          <a class="btn link" href={peekPath({ station, session: '_admiral', item: item.id }) + fleetSearch.value}>{mine.undone.proposals > 1 ? 'Open them' : 'Open it'}</a>
        ) : null}
      </div>
    );
  }
  const latest = mine?.change;
  if (!latest) return null;

  const undo = async () => {
    setBusy(true);
    const r = await call('POST', itemApi({ station, session: '_admiral' }, latest.id, '/crew-notes/undo'), {}, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    setBusy(false);
    if (!r.ok) return setState({ fleet: ref, change: latest, error: r.error });
    setState({ fleet: ref, undone: { proposals: latest.proposals ?? 0 } });
    await onUndone();
  };

  return (
    <div class="crew-changed">
      <span class="line">
        {latest.changes === 0 && latest.left_out
          ? `Crew notes left out ${when(latest.at)}: ${latest.left_out} ${latest.left_out === 1 ? 'note' : 'notes'}`
          : `Crew notes changed ${when(latest.at)}: ${latest.changes} ${latest.changes === 1 ? 'change' : 'changes'}`}
      </span>
      <Button label="Undo" busy={busy} onClick={() => void undo()} />
      {state?.error ? (
        <p class="alert" role="alert">
          {state.error}
        </p>
      ) : null}
    </div>
  );
}
