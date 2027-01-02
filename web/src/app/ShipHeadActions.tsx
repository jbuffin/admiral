import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { call, relayBudget, SLOW_TIMEOUT_MS, type Ship } from './api';
import { Actions, Button, ReasonContext } from './Button';
import { isPending, runPending } from './busy';
import { HAND_LABEL, HandToCommodore, useHandToCommodore } from './HandAction';
import { LostShipButtons, useLostActions } from './lostActions';
import { MenuItem, MoreMenu } from './MoreMenu';
import { OpenInVSCode, type Editors } from './OpenInVSCode';
import { OpenPRs } from './OpenPRs';
import { go, surfacePath } from './router';
import { fleetSearch } from './fleets';
import { Sheet, useCancelFocus } from './Sheet';
import { SURFACES } from './surfaces';
import { otherStation, shipApi, shipKey } from './shipAddress';
import { relayReason } from './stations';

const shipsSurface = SURFACES.find((s) => s.id === 'ships')!;
const back = () => go(surfacePath(shipsSurface), fleetSearch.value);

interface ShipActionProps {
  ship: Ship;
  label: string;
  variant: 'primary' | 'danger';
  cls: string;
  action: string;
  question: string;
  done: (moored: boolean) => void;
  // The ship's own state while the transition runs, past the request's answer.
  busy?: boolean;
  busyLabel: string;
  // The sheet offers Moor beside the ending when the ship has open PRs as it opens.
  moor: { end: string; endVariant?: 'danger'; explain: ComponentChildren };
}

/** The action's asking state and confirmation sheet, apart from the control that opens it, so a menu item can open it and close. */
function useShipAction({ ship, label, variant, action, question, done, moor }: ShipActionProps) {
  const [asking, setAsking] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  // Frozen when the sheet opens, so a tap aimed at one button never lands on another that appeared meanwhile.
  const [prs, setPrs] = useState<string[]>([]);
  const withMoor = prs.length > 0;
  const key = ['ship', shipKey(ship), action] as const;
  useCancelFocus(asking);
  const run = async (moored = false) => {
    setSending(true);
    setError('');
    const r = await call('POST', shipApi(ship, `/${action}`), moored ? { moor: true } : undefined, undefined, relayBudget(ship, moored ? { timeoutMs: SLOW_TIMEOUT_MS } : undefined));
    setSending(false);
    if (!r.ok) return setError(r.error);
    setAsking(false);
    done(moored);
  };
  const ask = () => {
    setError('');
    setPrs(ship.open_prs ?? []);
    setAsking(true);
  };
  const sheet = asking ? (
    <Sheet label={label} kind="launch-backdrop stop-backdrop" onClose={() => !sending && setAsking(false)}>
      {withMoor ? (
        <>
          <OpenPRs name={ship.name} urls={prs} />
          <p class="line">{moor.explain}</p>
        </>
      ) : (
        <p class="line">{question}</p>
      )}
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        <Button local label="Cancel" onClick={() => setAsking(false)} />
        <Button label={withMoor ? moor.end : label} variant={withMoor ? moor.endVariant : variant} pending={key} onClick={() => run()} />
        {withMoor ? <Button label="Moor" variant="primary" pending={['ship', shipKey(ship), 'moor']} onClick={() => run(true)} /> : null}
      </Actions>
    </Sheet>
  ) : null;
  return { ask, key, sheet };
}

function ShipAction(props: ShipActionProps) {
  const { ask, key, sheet } = useShipAction(props);
  return (
    <>
      <Button label={props.label} variant={props.variant} class={props.cls} busyLabel={props.busyLabel} busy={props.busy} pending={key} onClick={ask} />
      {sheet}
    </>
  );
}

const returnProps = (ship: Ship): ShipActionProps => ({
  ship,
  label: 'Return to port',
  variant: 'primary',
  cls: 'return-port',
  action: 'return',
  busy: ship.returning,
  busyLabel: 'Returning to port',
  question: `Return ${ship.name} to port? Once its turn ends it's told to clean up after itself, and then it's stopped with its crew.`,
  done: (moored) => moored && back(),
  moor: {
    end: 'Return to port',
    explain: (
      <>
        <strong>Moor</strong> ends the session now with no clean-up prompt and keeps the PRs. <strong>Return to port</strong> tells it to clean up, then stops it and forgets the PRs.
      </>
    ),
  },
});

const stopProps = (ship: Ship): ShipActionProps => ({
  ship,
  label: 'Stop ship',
  variant: 'danger',
  cls: 'stop-ship',
  action: 'stop',
  busyLabel: 'Stopping',
  question:
    ship.status === 'moored'
      ? `Stop ${ship.name} for good? Admiral forgets it; its PRs stay open on GitHub.`
      : `Stop ${ship.name}? Its harness and crew end now.`,
  done: back,
  moor: {
    end: 'Stop for good',
    endVariant: 'danger',
    explain: (
      <>
        <strong>Moor</strong> ends the session now and keeps the PRs; the ship wakes when reviews come in. <strong>Stop for good</strong> ends it and forgets them.
      </>
    ),
  },
});

const ReturnToPort = ({ ship }: { ship: Ship }) => <ShipAction {...returnProps(ship)} />;
const StopShip = ({ ship }: { ship: Ship }) => <ShipAction {...stopProps(ship)} />;

const noReturn = (ship: Ship) => ship.status === 'anchored' || ship.status === 'sailing_off' || !!ship.carries_prs;

type HeadProps = { ship: Ship; editors: Editors | null; phone: boolean; wake: () => unknown; waking: boolean };

/** The ship head's actions: buttons, or on the phone one More actions menu whose items open the same confirmations. */
export function ShipHeadActions(props: HeadProps) {
  return (
    <ReasonContext.Provider value={relayReason(props.ship.station)}>
      <HeadActions {...props} />
    </ReasonContext.Provider>
  );
}

function HeadActions({ ship, editors, phone, wake, waking }: HeadProps) {
  const moored = ship.status === 'moored';
  if (phone) return ship.status === 'lost' ? <LostHeadMenu ship={ship} editors={editors} /> : <ShipHeadMenu ship={ship} editors={editors} wake={wake} waking={waking} />;
  // VS Code would open on this Mac, where another station's folder isn't.
  const vscode = otherStation(ship) ? null : <OpenInVSCode ship={ship} editors={editors} />;
  // A lost ship has no session, so none of the session actions apply.
  if (ship.status === 'lost')
    return (
      <div class="ship-actions">
        <LostShipButtons ship={ship} dismissed={back} />
        {vscode}
      </div>
    );
  return moored ? (
    <div class="ship-actions">
      <Button label="Wake" variant="primary" class="stop-ship" busyLabel="Waking" busy={waking} pending={['ship', shipKey(ship), 'wake']} reason={ship.commodore_reason} onClick={() => wake()} />
      {vscode}
      <StopShip ship={ship} />
    </div>
  ) : (
    <div class="ship-actions">
      {noReturn(ship) ? null : <ReturnToPort ship={ship} />}
      <HandToCommodore ship={ship} />
      {vscode}
      <StopShip ship={ship} />
    </div>
  );
}

function ShipHeadMenu({ ship, editors, wake, waking }: { ship: Ship; editors: Editors | null; wake: () => unknown; waking: boolean }) {
  const moored = ship.status === 'moored';
  const ret = useShipAction(returnProps(ship));
  const stop = useShipAction(stopProps(ship));
  const hand = useHandToCommodore(ship);
  const wakeKey = ['ship', shipKey(ship), 'wake'] as const;
  const showReturn = !moored && !noReturn(ship);
  const busy = waking || isPending(wakeKey) || (showReturn && (!!ship.returning || isPending(ret.key))) || isPending(stop.key) || (hand.act.show && (!!hand.act.busy || isPending(hand.key)));
  return (
    <div class="ship-actions">
      <MoreMenu busy={busy}>
        {() => (
          <>
            {moored ? <MenuItem label="Wake" onSelect={() => void runPending(wakeKey, () => wake())} disabled={!!ship.commodore_reason || waking || isPending(wakeKey)} reason={ship.commodore_reason} /> : null}
            {showReturn ? <MenuItem label="Return to port" onSelect={ret.ask} disabled={!!ship.returning || isPending(ret.key)} /> : null}
            {hand.act.show ? <MenuItem label={HAND_LABEL} onSelect={hand.ask} disabled={!!hand.act.refusal || !!hand.act.busy || isPending(hand.key)} reason={hand.act.refusal} /> : null}
            {otherStation(ship) ? null : <OpenInVSCode ship={ship} editors={editors} phone />}
            <MenuItem label="Stop ship" onSelect={stop.ask} />
          </>
        )}
      </MoreMenu>
      {ret.sheet}
      {stop.sheet}
      {hand.sheet}
    </div>
  );
}

function LostHeadMenu({ ship, editors }: { ship: Ship; editors: Editors | null }) {
  const lost = useLostActions(ship, back);
  return (
    <div class="ship-actions">
      <MoreMenu busy={lost.busy}>
        {() => (
          <>
            {lost.label ? <MenuItem label={lost.label} onSelect={() => void runPending(lost.recoverKey, lost.recover)} disabled={lost.busy} /> : null}
            <MenuItem label="Dismiss" onSelect={lost.askDismiss} disabled={lost.busy} />
            {otherStation(ship) ? null : <OpenInVSCode ship={ship} editors={editors} phone />}
          </>
        )}
      </MoreMenu>
      {lost.sheet}
    </div>
  );
}
