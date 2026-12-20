import { useEffect, useRef, useState } from 'preact/hooks';
import { call, LAUNCH_TIMEOUT_MS } from './api';
import { fleetApi, type FleetAddress } from './fleetAddress';
import { stationName } from './stations';
import type { CommodoreRun } from './LaunchCommodoreOffer';
import { commodoreFailed, commodoreSucceeded, type CommodoreDone, type CommodoreOutcome } from './commodoreOutcome';

// A map by dock that a late async result can read and write without a stale closure.
function useByDock<T>() {
  const [map, setMap] = useState<Record<string, T>>({});
  const now = useRef(map);
  const put = (dock: string, value: T | undefined) => {
    const { [dock]: had, ...rest } = now.current;
    if (value === undefined && had === undefined) return;
    now.current = value === undefined ? rest : { ...rest, [dock]: value };
    setMap(now.current);
  };
  return { map, now, put };
}

/** An install or update per dock (fleet and harness), so a result shows whenever the dialog is on the dock it was for and on no other. Never starts without a fleet; on another station's fleet it runs there. */
export function useCommodoreRun(address: FleetAddress | null, harness: string, button?: string) {
  const fleet = address?.key;
  const dock = `${address?.station ?? ''}\n${fleet}\n${harness}`;
  const dockNow = useRef(dock);
  dockNow.current = dock;
  const runs = useByDock<CommodoreRun>();
  const notes = useByDock<CommodoreOutcome>();
  // What a good run came to shows once the skills are read again, with the answer it belongs to.
  const noteNext = useRef<Record<string, CommodoreOutcome>>({});
  // Bumped after a good run, so the skills are read again for the same dock.
  const [refresh, setRefresh] = useState(0);

  const settle = (d: string) => {
    runs.put(d, undefined);
    const note = noteNext.current[d];
    delete noteNext.current[d];
    if (note) notes.put(d, note);
  };

  // A dock left while its re-read was pending never sees that read land.
  useEffect(() => {
    for (const [d, r] of Object.entries(runs.now.current)) if (d !== dock && r.status === 'refreshing') settle(d);
  }, [dock]);

  const start = async (action: CommodoreRun['action']) => {
    if (!address) return;
    const d = dock;
    const cur = runs.now.current[d];
    if (cur && cur.status !== 'failed') return;
    runs.put(d, { action, status: 'running' });
    notes.put(d, undefined);
    delete noteNext.current[d];
    const ask = { action, harness, fleet: fleet ?? '', button, station: address.station && stationName(address.station) };
    const r = await call<CommodoreDone>('POST', fleetApi(address, '/launch-orders/commodore'), { fleet, harness, action }, undefined, { timeoutMs: LAUNCH_TIMEOUT_MS });
    if (!r.ok) return runs.put(d, { action, status: 'failed', outcome: commodoreFailed(ask, r) });
    noteNext.current[d] = commodoreSucceeded(ask, r.data ?? { state: '' });
    if (dockNow.current !== d) return settle(d);
    runs.put(d, { action, status: 'refreshing' });
    setRefresh((n) => n + 1);
  };

  return {
    run: runs.map[dock] ?? null,
    /** What the last good run on this dock came to. */
    note: notes.map[dock] ?? null,
    refresh,
    start,
    /** The skills of this dock have been read again. */
    read: () => {
      if (runs.now.current[dockNow.current]?.status === 'refreshing') settle(dockNow.current);
    },
  };
}
