import { signal } from '@preact/signals';
import { useState } from 'preact/hooks';
import { call, relayBudget, SLOW_TIMEOUT_MS, type Ship } from './api';
import { Actions, Button } from './Button';
import { isPending, runPending } from './busy';
import { shipApi, shipKey } from './shipAddress';
import { Sheet, useCancelFocus } from './Sheet';

/** Why a ship didn't come back, by ship key. Outside any component, so it can still be read after the entry is reopened. */
const failures = signal<Record<string, string>>({});

function setFailure(who: string, error: string) {
  const { [who]: _old, ...rest } = failures.peek();
  failures.value = error ? { ...rest, [who]: error } : rest;
}

const actionKey = (who: string, action: string) => ['ship', who, action] as const;

/** Sends the lost ship's offered action; a refusal is kept for the ship in the server's own words. */
async function bringBack(ship: Ship) {
  const who = shipKey(ship);
  setFailure(who, '');
  const action = ship.recover === 'fresh' ? 'relaunch' : 'resume';
  const r = await call('POST', shipApi(ship, `/${action}`), undefined, undefined, relayBudget(ship, { timeoutMs: SLOW_TIMEOUT_MS }));
  if (!r.ok) setFailure(who, r.error);
}

const recoverKey = (ship: Ship) => actionKey(shipKey(ship), ship.recover === 'fresh' ? 'relaunch' : 'resume');

/** Brings back each ship that offers it, one after another, past any that don't come back. */
export async function bringBackEach(ships: Ship[]) {
  for (const s of ships) if (s.recover) await runPending(recoverKey(s), () => bringBack(s));
}

/** This station's Resume all, which the server does in one call; answers its refusal, or null. */
export async function resumeAll(): Promise<string | null> {
  const r = await call<{ ships?: { session: string; error?: string }[] }>('POST', '/lost/resume', undefined, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
  if (!r.ok) return r.error;
  for (const s of r.data.ships ?? []) setFailure(s.session, s.error ?? '');
  return null;
}

/** A lost ship's actions and their confirmations, apart from the controls that open them, so a menu item can open one and close. */
export function useLostActions(ship: Ship, dismissed?: () => void) {
  const who = shipKey(ship);
  const [asking, setAsking] = useState<'relaunch' | 'dismiss' | null>(null);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  useCancelFocus(asking !== null);
  const label = ship.recover === 'resume' ? 'Resume' : ship.recover === 'fresh' ? 'Relaunch fresh' : null;
  const key = recoverKey(ship);
  const dismissKey = actionKey(who, 'dismiss');
  const busy = isPending(key) || isPending(dismissKey);
  const ask = (what: 'relaunch' | 'dismiss') => {
    setError('');
    setAsking(what);
  };
  const relaunch = async () => {
    setSending(true);
    await bringBack(ship);
    setSending(false);
    setAsking(null);
  };
  const dismiss = async () => {
    setSending(true);
    setError('');
    const r = await call('POST', shipApi(ship, '/dismiss'), undefined, undefined, relayBudget(ship));
    setSending(false);
    if (!r.ok) return setError(r.error);
    setFailure(who, '');
    setAsking(null);
    dismissed?.();
  };
  const sheet = asking ? (
    <Sheet label={asking === 'dismiss' ? 'Dismiss' : 'Relaunch fresh'} kind="launch-backdrop stop-backdrop" onClose={() => !sending && setAsking(null)}>
      <p class="line">
        {asking === 'dismiss'
          ? `Dismiss ${ship.name}? Its name is freed for a new ship, and the lost session can't be brought back. If it was following its PRs, that ends too.`
          : `Relaunch ${ship.name} fresh? It starts again from what it was launched with. Its earlier conversation isn't coming back.`}
      </p>
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        <Button label="Cancel" onClick={() => setAsking(null)} />
        {asking === 'dismiss' ? <Button label="Dismiss" variant="danger" pending={dismissKey} onClick={dismiss} /> : <Button label="Relaunch fresh" variant="primary" pending={key} onClick={relaunch} />}
      </Actions>
    </Sheet>
  ) : null;
  return {
    label,
    busy,
    recoverKey: key,
    dismissKey,
    /** Resume goes at once; a fresh start asks first. */
    recover: () => (ship.recover === 'fresh' ? ask('relaunch') : bringBack(ship)),
    askDismiss: () => ask('dismiss'),
    sheet,
  };
}

export function LostShipButtons({ ship, dismissed }: { ship: Ship; dismissed?: () => void }) {
  const lost = useLostActions(ship, dismissed);
  return (
    <>
      {lost.label ? <Button label={lost.label} variant="primary" pending={lost.recoverKey} disabled={lost.busy} onClick={lost.recover} /> : null}
      <Button label="Dismiss" pending={lost.dismissKey} disabled={lost.busy} onClick={lost.askDismiss} />
      {lost.sheet}
    </>
  );
}

/** What a lost ship's actions can't say: why it has none, and why it didn't come back. */
export function LostNotes({ ship }: { ship: Ship }) {
  const error = failures.value[shipKey(ship)];
  return (
    <>
      {ship.recover ? null : <p class="lost-note">It ran with limits Admiral can't rebuild, so it can't be resumed or relaunched.</p>}
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
    </>
  );
}
