import { thisStation } from './shipAddress';
import { hasPairedStation, stationName, stationOnline } from './stations';

function Mac() {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true">
      <rect x="2" y="3" width="12" height="8" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.4" />
      <path d="M5.5 13.5h5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
    </svg>
  );
}

/** Marks another station's fleet with that station, dashed while it is offline. */
export function StationChip({ station }: { station: string }) {
  const name = stationName(station);
  const online = stationOnline(station);
  return (
    <span class={online ? 'station-pill station-chip' : 'station-pill station-chip offline'} title={online ? `On ${name}` : `${name} is offline`}>
      <Mac />
      <span>{online ? name : `${name} · offline`}</span>
    </span>
  );
}

/** The station a ship runs on; nothing until this station has a paired one. */
export function StationPill({ ship }: { ship: { station?: string } }) {
  const id = ship.station || thisStation.value;
  if (!hasPairedStation() || !id) return null;
  const name = stationName(id);
  return (
    <span class="station-pill" title={`Runs on ${name}`}>
      <Mac />
      <span>{name}</span>
    </span>
  );
}
