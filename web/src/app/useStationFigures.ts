import { useEffect, useRef, useState } from 'preact/hooks';
import { fetchOwnLoad, fetchStationLoad, type Result, type StationStatus } from './api';
import { usePollUntil } from './hooks/poll';
import type { Figures } from './StationFigures';

const LOAD_MS = 5_000;
// One object each, so a caller can tell the figures changed by identity.
const FAILED: Figures = { state: 'failed' };
const NO_LOAD: Figures = { state: 'no-load' };

/** A station's load figures, polled; `listed` counts the list's answers, and a station that refused is asked again only after a newer one. */
export function useStationFigures(station: StationStatus, thisMac: boolean, listed: number, onResult: (r: Result<unknown>) => void): Figures {
  const [figures, setFigures] = useState<Figures>({ state: 'ok', load: {} });
  const [refusedAt, setRefusedAt] = useState<number | null>(null);
  const lacks = station.missing.includes('station-load');
  // This Mac's own refusal lasts as long as the page.
  const refused = refusedAt !== null && (thisMac || refusedAt === listed);
  // A ref, so a new list or render does not restart the poll.
  const latest = useRef({ thisMac, listed, onResult });
  latest.current = { thisMac, listed, onResult };
  usePollUntil(
    async (isLive) => {
      const r = await (latest.current.thisMac ? fetchOwnLoad() : fetchStationLoad(station.id));
      if (!isLive()) return;
      latest.current.onResult(r);
      if (r.ok) setFigures({ state: 'ok', load: r.data });
      else if (r.status !== 501) setFigures(FAILED);
      else {
        setFigures(NO_LOAD);
        setRefusedAt(latest.current.listed);
        return true;
      }
    },
    [station.id],
    { everyMs: LOAD_MS, active: station.online && !lacks && !refused },
  );
  if (!station.online) return FAILED;
  return lacks ? NO_LOAD : figures;
}

// The picker reads the stations list once, so a poll's answer has no list to re-ask.
const ignore = () => {};

/** A card's figures, also handed up for the line under the cards; `report` must keep its identity between renders. */
export function useReportedFigures(station: StationStatus, thisMac: boolean, report: (id: string, figures: Figures) => void): Figures {
  const figures = useStationFigures(station, thisMac, 0, ignore);
  useEffect(() => report(station.id, figures), [report, station.id, figures]);
  return figures;
}
