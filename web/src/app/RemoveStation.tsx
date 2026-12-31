import { useState } from 'preact/hooks';
import { fetchStationRemoval, removeStation, type Result, type StationRemoval, type StationStatus } from './api';
import { Button } from './Button';
import { Sheet, useCancelFocus } from './Sheet';
import { loadStations } from './stations';

// The same words as the CLI's confirmation.
function stopsShowing({ ships, moored, keeps_running_on: on, known }: StationRemoval) {
  const where = on || 'their own stations';
  if (known === 'none') return `Its ships stop showing here; they keep running on ${where}.`;
  const count = moored ? `, ${moored} moored,` : '';
  if (ships === 1) return `1 ship${count} stops showing here; it keeps running on ${on || 'its own station'}.`;
  return `${ships} ships${count} stop showing here; they keep running on ${where}.`;
}

interface Props {
  station: StationStatus;
  /** This computer's own row, which leaves the group instead. */
  leave: boolean;
  onResult: (r: Result<unknown>) => void;
  reload: () => Promise<void>;
}

/** The Remove or Leave group button of a station's row, with its confirmation. */
export function RemoveStation({ station, leave, onResult, reload }: Props) {
  const [asking, setAsking] = useState<StationRemoval | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useCancelFocus(!!asking);
  const label = leave ? 'Leave group' : 'Remove';

  const ask = async () => {
    setError(null);
    setBusy(true);
    const r = await fetchStationRemoval(station.id);
    setBusy(false);
    onResult(r);
    if (!r.ok) return setError(r.error);
    setAsking(r.data);
  };

  const remove = async () => {
    setAsking(null);
    setBusy(true);
    const r = await removeStation(station.id);
    onResult(r);
    if (!r.ok) setError(r.error);
    // Read even after a failure, which may have removed it all the same.
    void loadStations();
    await reload();
    setBusy(false);
  };

  return (
    <>
      <Button label={label} busy={busy} onClick={ask} />
      {error ? (
        <p class="note error-text station-removal-error" role="alert">
          {error}
        </p>
      ) : null}
      {asking ? (
        <Sheet label={leave ? 'Leave the group?' : `Remove ${station.name} from the group?`} onClose={() => setAsking(null)} kind="launch-backdrop stop-backdrop">
          <p class="sheet-sub">{stopsShowing(asking)}</p>
          <div class="launch-foot">
            <Button label="Cancel" onClick={() => setAsking(null)} />
            <Button label={label} variant="danger" onClick={remove} />
          </div>
        </Sheet>
      ) : null}
    </>
  );
}
