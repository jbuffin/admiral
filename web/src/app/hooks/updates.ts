import { useRef, useState } from 'preact/hooks';
import { call, relayBudget } from '../api';
import type { UpdateStates } from '../crew';
import type { ShareKind } from '../CrewShare';
import { fleetRef, type FleetAddress } from '../fleetAddress';
import { usePollUntil } from './poll';

/** The page-open update check of one kind of shared file; until it answers the page shows what the last check stored. */
export function useUpdateCheck(kind: ShareKind, fleet: FleetAddress, harness: string) {
  const [states, setStates] = useState<UpdateStates | null>(null);
  const [checking, setChecking] = useState(true);
  // Bumped to check again after an update was applied.
  const [round, setRound] = useState(0);
  const checked = useRef('');
  const shown = useRef('');
  shown.current = fleetRef(fleet);
  usePollUntil(
    async (isLive) => {
      const where = `${fleet.key}/${harness}`;
      // A new round of the same fleet keeps what is shown; another fleet or harness starts blank.
      if (!checked.current.startsWith(`${where}#`)) setStates(null);
      checked.current = `${where}#${round}`;
      setChecking(true);
      const r = await call<{ updates: UpdateStates | null }>('GET', kind.api(fleet, harness, '/updates'), undefined, undefined, relayBudget(fleet));
      if (!isLive()) return true;
      setChecking(false);
      if (r.ok) setStates(r.data.updates ?? {});
      return true;
    },
    [kind, fleet, harness, round],
    { everyMs: 1000 },
  );
  return {
    states,
    checking,
    recheck: () => setRound((n) => n + 1),
    // Another file may now stand at this name. A late call for a fleet no longer shown leaves the shown one's states.
    forget: (name: string) => {
      if (shown.current === fleetRef(fleet)) setStates((s) => (s ? Object.fromEntries(Object.entries(s).filter(([n]) => n !== name)) : s));
    },
  };
}
