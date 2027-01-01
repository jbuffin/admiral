import { useState } from 'preact/hooks';
import { call, type Ship } from './api';
import { Actions, Button } from './Button';
import { riskStation, useRiskGate } from './RiskSheet';
import { Sheet, useCancelFocus } from './Sheet';
import { handAction, handBody } from './hand';
import { shipApi, shipKey } from './shipAddress';

export const HAND_LABEL = 'Hand to Commodore';

/** The hand-over's asking state and sheet, apart from the control that opens it, so a menu item can open it and close. */
export function useHandToCommodore(ship: Ship) {
  const act = handAction(ship);
  const [asking, setAsking] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  const [kind, setKind] = useState<'issue' | 'other'>('issue');
  const [text, setText] = useState('');
  const gate = useRiskGate();
  const key = ['ship', shipKey(ship), 'commodore'] as const;
  useCancelFocus(asking);
  const submit = async () => {
    setSending(true);
    setError('');
    const r = await gate.guard(() => call('POST', shipApi(ship, '/commodore'), handBody(kind, text)), { station: riskStation(ship) });
    setSending(false);
    if (!r) return;
    if (!r.ok) return setError(r.error);
    setAsking(false);
  };
  const ask = () => {
    setError('');
    setKind('issue');
    setText('');
    setAsking(true);
  };
  const sheet = asking ? (
    <Sheet label={HAND_LABEL} kind="launch-backdrop stop-backdrop" onClose={() => !sending && setAsking(false)}>
      <p class="line">
        {kind === 'issue'
          ? `${ship.name} files its plan as an issue, then Admiral relaunches it as a Commodore ship with the same name, checkout and conversation.`
          : `${ship.name} follows your note, then Admiral relaunches it as a Commodore ship with the same name, checkout and conversation.`}
      </p>
      <fieldset class="seg" role="radiogroup" aria-label="What the ship hands over">
        {(
          [
            ['issue', 'GitHub issue (recommended)'],
            ['other', 'Other'],
          ] as const
        ).map(([k, label]) => (
          <label key={k} class={kind === k ? 'seg-opt on' : 'seg-opt'}>
            <input type="radio" name="hand-kind" checked={kind === k} disabled={sending} onChange={() => setKind(k)} />
            {label}
          </label>
        ))}
      </fieldset>
      {kind === 'other' ? (
        <label class="field">
          <span>Your note</span>
          <textarea rows={4} value={text} disabled={sending} onInput={(e) => setText(e.currentTarget.value)} />
        </label>
      ) : null}
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        <Button local label="Cancel" onClick={() => setAsking(false)} />
        <Button label={HAND_LABEL} variant="primary" pending={key} disabled={kind === 'other' && text.trim() === ''} onClick={submit} />
      </Actions>
    </Sheet>
  ) : null;
  return {
    act,
    ask,
    key,
    sheet: (
      <>
        {sheet}
        {gate.sheet}
      </>
    ),
  };
}

export function HandToCommodore({ ship }: { ship: Ship }) {
  const { act, ask, key, sheet } = useHandToCommodore(ship);
  if (!act.show) return null;
  return (
    <>
      <Button label={HAND_LABEL} variant="primary" class="hand-commodore" busyLabel="Handing to Commodore" busy={act.busy} pending={key} disabled={!!act.refusal} onClick={ask} />
      {sheet}
    </>
  );
}
