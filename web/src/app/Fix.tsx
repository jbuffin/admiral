import { useState } from 'preact/hooks';
import { call, type Ship } from './api';
import { Actions, Button } from './Button';
import { Sheet, useCancelFocus } from './Sheet';
import { fixItems, fixLabel } from './prTab';
import { shipApi, shipKey } from './shipAddress';
import { relayReason } from './stations';
import { riskStation, useRiskGate } from './RiskSheet';

/** The confirm behind Fix PR and Fix stack, from the PR tab and the order row: it lists each PR's problems, shows the server's command word for word and starts the round on confirm. `onBusy` follows the call; after a success it stays true until the ships push removes the action. */
export function FixSheet({ ship, onClose, onBusy }: { ship: Ship; onClose: () => void; onBusy: (busy: boolean) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useCancelFocus(true);
  const gate = useRiskGate();
  const label = fixLabel(ship);
  const run = async () => {
    setBusy(true);
    onBusy(true);
    setError('');
    const r = await gate.guard(() => call('POST', shipApi(ship, '/fix')), { station: riskStation(ship) });
    if (!r?.ok) {
      setBusy(false);
      onBusy(false);
      return r ? setError(r.error) : undefined;
    }
    onClose();
  };
  return (
    <>
    <Sheet label={label} kind="launch-backdrop stop-backdrop" onClose={() => !busy && onClose()}>
      <p class="line">Wakes {ship.name} under its name to clear what keeps {ship.fix?.stack ? 'the PRs' : 'the PR'} from merging. It answers any feedback waiting on its PRs in the same round.</p>
      <ul class="line">
        {fixItems(ship.fix).map((t) => (
          <li key={t}>{t}</li>
        ))}
      </ul>
      <p class="cmd-block mono">{ship.fix?.command}</p>
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        <Button local label="Cancel" disabled={busy} onClick={onClose} />
        <Button label={label} variant="primary" pending={['ship', shipKey(ship), 'fix']} disabled={busy} reason={relayReason(ship.station) ?? ship.commodore_reason} onClick={run} />
      </Actions>
    </Sheet>
    {gate.sheet}
    </>
  );
}

/** The Fix PR / Fix stack button of a ship with a fix on offer; its sheet lives in the PR tab, so the button can move between bars without closing it. */
export function FixButton({ ship, locked, onAsk }: { ship: Ship; locked: boolean; onAsk: () => void }) {
  return <Button label={fixLabel(ship)} variant="primary" pending={['ship', shipKey(ship), 'fix']} disabled={locked} reason={ship.commodore_reason} onClick={onAsk} />;
}
