import { useEffect, useState } from 'preact/hooks';
import type { Fleet, StationStatus, StationsView } from './api';
import { StationFigures, type Figures } from './StationFigures';
import { orderStations } from './stationOrder';
import { greyed } from './useLaunchStation';
import { useStationFigures } from './useStationFigures';

interface Props {
  view: StationsView;
  fleet: Fleet;
  /** The chosen station's ID, empty for this one. */
  chosen: string;
  failed: Record<string, string>;
  onChoose: (id: string) => void;
}

interface CardProps {
  station: StationStatus;
  thisMac: boolean;
  name: string;
  why: string;
  on: boolean;
  onChoose: () => void;
  onFigures: (id: string, figures: Figures) => void;
}

// The picker reads the stations list once, so a poll's answer has no list to re-ask.
const ignore = () => {};

function StationCard({ station, thisMac, name, why, on, onChoose, onFigures }: CardProps) {
  const figures = useStationFigures(station, thisMac, 0, ignore);
  useEffect(() => onFigures(station.id, figures), [figures]);
  return (
    <label class={`dock station-card${on ? ' on' : ''}${why ? ' off' : ''}`}>
      <input type="radio" name="station" checked={on} disabled={!!why} onChange={onChoose} />
      <span class="station-card-name">{name}</span>
      {why ? <span class="meta">{why}</span> : null}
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

export function LaunchStationPicker({ view, fleet, chosen, failed, onChoose }: Props) {
  const [figures, setFigures] = useState<Record<string, Figures>>({});
  const report = (id: string, next: Figures) => setFigures((cur) => ({ ...cur, [id]: next }));
  const cards = orderStations(
    { id: view.self.id, name: 'This Mac', why: '', station: view.self },
    view.stations.map((s) => ({ id: s.id, name: s.name, why: failed[s.id] ?? greyed(view, fleet.key, s.id), station: s as StationStatus })),
    view.recent,
  );
  const picked = cards.find((c) => c.id === (chosen || view.self.id))!;
  return (
    <fieldset>
      <legend>Station</legend>
      <div class="station-grid">
        {cards.map((c) => {
          const thisMac = c.id === view.self.id;
          const id = thisMac ? '' : c.id;
          return <StationCard key={c.id} station={c.station} thisMac={thisMac} name={c.name} why={c.why} on={chosen === id} onChoose={() => onChoose(id)} onFigures={report} />;
        })}
      </div>
      <LoadLine station={picked.station} figures={figures[picked.id]} />
    </fieldset>
  );
}
