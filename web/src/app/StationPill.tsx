import { thisStation } from './shipAddress';
import { offlineStation } from './shipsLink';
import { hasPairedStation, offlineDetail, stationName } from './stations';

/** The station a ship runs on; nothing until this station has a paired one. */
export function StationPill({ ship }: { ship: { station?: string } }) {
  const id = ship.station || thisStation.value;
  if (!hasPairedStation() || !id) return null;
  const name = stationName(id);
  const gone = offlineStation(id);
  return (
    <span class={`station-pill${gone ? ' offline' : ''}`} title={gone ? `${name} · offline, ${offlineDetail(gone)}` : `Runs on ${name}`}>
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="2" y="3" width="12" height="8" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.4" />
        <path d="M5.5 13.5h5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
      </svg>
      <span class="station-name">{name}</span>
      {gone ? <span class="station-off">offline</span> : null}
    </span>
  );
}
