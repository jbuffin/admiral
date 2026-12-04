import type { Fleet, StationsView } from './api';
import { greyed } from './useLaunchStation';

interface Props {
  view: StationsView;
  fleet: Fleet;
  /** The chosen station's ID, empty for this one. */
  chosen: string;
  failed: Record<string, string>;
  onChoose: (id: string) => void;
}

export function LaunchStationPicker({ view, fleet, chosen, failed, onChoose }: Props) {
  const others = view.stations
    .map((s) => ({ id: s.id, name: s.name, why: failed[s.id] ?? greyed(view, fleet.key, s.id) }))
    .sort((a, b) => Number(!!a.why) - Number(!!b.why) || a.name.localeCompare(b.name));
  return (
    <fieldset>
      <legend>Station</legend>
      <div class="station-grid">
        {[{ id: '', name: 'This Mac', why: '' }, ...others].map((s) => (
          <label key={s.id} class={`dock station-card${chosen === s.id ? ' on' : ''}${s.why ? ' off' : ''}`}>
            <input type="radio" name="station" checked={chosen === s.id} disabled={!!s.why} onChange={() => onChoose(s.id)} />
            <span class="station-card-name">{s.name}</span>
            {s.why ? <span class="meta">{s.why}</span> : null}
          </label>
        ))}
      </div>
    </fieldset>
  );
}
