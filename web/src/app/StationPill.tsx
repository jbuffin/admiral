import type { ComponentChildren } from 'preact';
import { activeFleet, fleetGone } from './fleets';
import { thisStation } from './shipAddress';
import { offlineStation } from './shipsLink';
import { hasPairedStation, offlineDetail, offlineReason, stationName } from './stations';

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
  const online = !offlineStation(station);
  return (
    <span class={online ? 'station-pill station-chip' : 'station-pill station-chip offline'} title={online ? `On ${name}` : `${name} is offline`}>
      <Mac />
      <span>{online ? name : `${name} · offline`}</span>
    </span>
  );
}

/** The line a fleet's surface shows in place of loading while its station is offline; nothing otherwise. */
export function OfflineLine() {
  const gone = fleetGone.value;
  return gone ? <p class="offline-banner" role="status">{`${offlineReason(gone.station)} · ${offlineDetail(gone.gone)}`}</p> : null;
}

/** A fleet surface that reads why its station is offline or needs an update, under its own heading, instead of loading its children. */
export function OfflineFleet({ name, title, children }: { name: string; title: boolean; children: ComponentChildren }) {
  const lost = activeFleet.value?.unavailable;
  if (!fleetGone.value && !lost) return <>{children}</>;
  return (
    <main class="panel">
      {title ? <h1>{name}</h1> : null}
      {lost ? <p class="line">{lost}</p> : <OfflineLine />}
    </main>
  );
}

/** The station a ship runs on; nothing until this station has a paired one. */
export function StationPill({ ship }: { ship: { station?: string } }) {
  const id = ship.station || thisStation.value;
  if (!hasPairedStation() || !id) return null;
  const name = stationName(id);
  const gone = offlineStation(id);
  return (
    <span class={`station-pill${gone ? ' offline' : ''}`} title={gone ? `${name} · offline, ${offlineDetail(gone)}` : `Runs on ${name}`}>
      <Mac />
      <span class="station-name">{name}</span>
      {gone ? <span class="station-off">offline</span> : null}
    </span>
  );
}
