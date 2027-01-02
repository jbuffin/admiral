import { useCallback, useState } from 'preact/hooks';
import type { Fleet, StationStatus, StationsView } from './api';
import { fleetAddress, isLocalFleet } from './fleetAddress';
import { homeStation } from './fleets';
import { thisStation } from './shipAddress';
import { StationFigures, type Figures } from './StationFigures';
import { offlineStation } from './shipsLink';
import { orderStations } from './stationOrder';
import { LAUNCH_NEEDS_UPDATE, offlineDetail } from './stations';
import { greyed, NO_FLEET } from './useLaunchStation';
import { useReportedFigures } from './useStationFigures';
import { thisCap } from './platform';

interface Props {
  /** Null when the stations list couldn't be read: this Mac is then the only card. */
  view: StationsView | null;
  fleet: Fleet;
  /** The chosen station's ID, empty for this one, null for none. */
  chosen: string | null;
  /** The home station's ID when it is another station. */
  home: string | undefined;
  failed: Record<string, string>;
  onChoose: (id: string) => void;
}

interface CardProps {
  station: StationStatus;
  thisMac: boolean;
  name: string;
  why: string;
  on: boolean;
  isHome: boolean;
  onChoose: () => void;
  onFigures: (id: string, figures: Figures) => void;
}

function StationCard({ station, thisMac, name, why, on, isHome, onChoose, onFigures }: CardProps) {
  const figures = useReportedFigures(station, thisMac, onFigures);
  // The listing can say offline before the ships list does, so the time may come later.
  const gone = why === 'Offline' ? (offlineStation(station.id) ?? (station.reason ? { reason: station.reason } : undefined)) : undefined;
  const said = gone ? `${why} · ${offlineDetail(gone)}` : why;
  return (
    <label class={`dock station-card${on ? ' on' : ''}${why ? ' off' : ''}${gone?.reason || why === LAUNCH_NEEDS_UPDATE || why === NO_FLEET ? ' said' : ''}`}>
      <input type="radio" name="station" checked={on} disabled={!!why} onChange={onChoose} />
      <span class="station-card-name">{name}</span>
      {isHome ? <> <span class="station-card-home">home</span></> : null}
      {why ? <span class="meta" title={said}>{said}</span> : null}
      {station.online ? <StationFigures figures={figures} /> : null}
    </label>
  );
}

function LoadLine({ station, figures }: { station: StationStatus; figures: Figures | undefined }) {
  const { load, cores } = figures?.state === 'ok' ? figures.load : {};
  const count = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;
  const oneMinute = load?.[0];
  const tone = oneMinute === undefined || !cores ? undefined : oneMinute > 1.5 * cores ? 'err' : oneMinute > cores ? 'warn' : undefined;
  const parts = [station.name, load?.length ? `load ${load.map((n) => n.toFixed(2)).join(' ')}` : '', cores ? count(cores, 'core') : '', count(station.ships, 'ship')];
  return (
    <p class="note station-load" data-tone={tone}>
      {parts.filter(Boolean).join(' · ')}
    </p>
  );
}

const UNREAD: StationsView = { self: { id: '', name: '', online: false, version: '', ships: 0, fleets: [], missing: [] }, stations: [], links: [], recent: [] };

export function LaunchStationPicker({ view: read, fleet, chosen, home, failed, onChoose }: Props) {
  const view = read ?? UNREAD;
  const [figures, setFigures] = useState<Record<string, Figures>>({});
  const report = useCallback((id: string, next: Figures) => setFigures((cur) => ({ ...cur, [id]: next })), []);
  const address = fleetAddress(fleet);
  const there = isLocalFleet(address) ? undefined : address.station;
  // Another station's fleet launches only there: a pick would read its key as one of this station's fleets.
  const cards = there
    ? view.stations.filter((s) => s.id === there).map((s) => ({ id: s.id, name: s.name, why: '', station: s as StationStatus }))
    : orderStations(
        { id: view.self.id, name: thisCap(), why: '', station: view.self },
        view.stations.map((s) => ({ id: s.id, name: s.name, why: failed[s.id] ?? greyed(view, fleet.key, s.id), station: s as StationStatus })),
        view.recent,
        home,
      );
  const picked = read && chosen !== null ? cards.find((c) => c.id === (chosen || there || view.self.id)) : undefined;
  return (
    <fieldset>
      <legend>Station</legend>
      <div class="station-grid">
        {cards.map((c) => {
          const thisMac = c.id === view.self.id;
          // '' is no pick: the launch goes where the fleet is.
          const id = thisMac || c.id === there ? '' : c.id;
          return <StationCard key={c.id} station={c.station} thisMac={thisMac} name={c.name} why={c.why} on={chosen === id} isHome={!!homeStation.value && (c.id || thisStation.value) === homeStation.value} onChoose={() => onChoose(id)} onFigures={report} />;
        })}
      </div>
      {picked ? <LoadLine station={picked.station} figures={figures[picked.id]} /> : null}
    </fieldset>
  );
}
