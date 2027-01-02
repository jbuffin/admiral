import { useEffect, useId, useRef, useState } from 'preact/hooks';
import { needsUpdate, needsUpdateReason, relayReason, stationName } from './stations';
import { Button } from './Button';
import { call, fetchStackShape, mergeShip, setMergeMethod, updateBranch, type MergeMethod, type Ship, type StackShape } from './api';
import { fleetSearch } from './fleets';
import { MooredPRs } from './MooredPRs';
import { mergeHint } from './moored';
import { Failure } from './PeekItem';
import { onStation } from './fleetAddress';
import { go } from './router';
import { shipPath, shipKey } from './shipAddress';

const STALE_MERGE = 'Admiral restarted, reload to merge';
const STALE_UPDATE = 'Admiral restarted, reload to update the branch';

const METHOD_LABELS: Record<MergeMethod, string> = { merge: 'Create a merge commit', squash: 'Squash and merge', rebase: 'Rebase and merge' };

type MergeFields = Pick<Ship, 'merge_method' | 'merge_methods' | 'merge_method_default'>;

/** The repository's merge method as the ship shows it: a push that changes the ship's fields drops the answer of the last choice at once. */
function useMergeFields(ship: Ship) {
  const pushed = `${ship.merge_method ?? ''}|${(ship.merge_methods ?? []).join()}|${ship.merge_method_default ?? ''}`;
  const [saved, setSaved] = useState<{ pushed: string; fields: MergeFields } | null>(null);
  // Dropped during render, so a push back to an earlier value can't bring the old answer back.
  if (saved && saved.pushed !== pushed) setSaved(null);
  return { fields: saved ? saved.fields : ship, save: (fields: MergeFields) => setSaved({ pushed, fields }) };
}

/** Merge for a ready ship with the method it will use: the ship's one PR, its whole stack (`stack`), or with `pr` that independent PR alone. The caller shows it only when the ship is ready, and shows the error it reports. */
export function MergeControl({ ship, pr, stack = false, onMerged, onError, stale: lifted, onStale, locked = false, onBusy }: { ship: Ship; pr?: string; stack?: boolean; onMerged: () => void; onError: (e: string) => void; stale?: boolean; onStale?: (stale: boolean) => void; locked?: boolean; onBusy?: (busy: boolean) => void }) {
  const [ownStale, setOwnStale] = useState(false);
  // A caller that keeps the stale state shows Reload with the error, which outlives this control.
  const setStale = onStale ?? setOwnStale;
  const stale = onStale ? !!lifted : ownStale;
  const busy = useRef(false);
  const { fields, save } = useMergeFields(ship);
  const [methodError, setMethodError] = useState('');
  const pickId = useId();
  const methods = (fields.merge_methods ?? []).filter((m): m is MergeMethod => Object.hasOwn(METHOD_LABELS, m));
  const hint = mergeHint(fields.merge_method, stack);
  const behind = ship.station && needsUpdate(ship.station, 'mergeMethod') ? needsUpdateReason(stationName(ship.station)) : undefined;
  const choose = async (method: MergeMethod) => {
    setMethodError('');
    // Choosing GitHub's own default goes back to following it.
    const r = await setMergeMethod(ship, method === fields.merge_method_default ? '' : method);
    if (r.ok) return save(r.data);
    setMethodError(r.status === 403 ? 'Admiral restarted, reload to change the merge method' : r.error);
  };
  const only = methods.length === 1 && fields.merge_method === methods[0];
  const merge = async () => {
    if (busy.current) return;
    busy.current = true;
    setStale(false);
    onBusy?.(true);
    onError('');
    const r = await mergeShip(ship, pr);
    busy.current = false;
    onBusy?.(false);
    if (r.ok) {
      void call('POST', onStation(ship.station, '/moored/refresh'));
      return onMerged();
    }
    const refused = r.status === 403;
    setStale(refused);
    onError(refused ? STALE_MERGE : r.error);
  };
  return (
    <div class="peek-merge">
      <Button label="Merge" variant="primary" pending={['ship', shipKey(ship), 'merge', pr ?? '']} disabled={locked} reason={relayReason(ship.station)} onClick={merge} />
      {behind && fields.merge_method ? (
        <>
          <select class="merge-method" aria-label="Merge method" id={pickId} value={fields.merge_method} disabled>
            <option value={fields.merge_method}>{METHOD_LABELS[fields.merge_method]}</option>
          </select>
          <span class="merge-hint">{behind}</span>
          {hint ? <span class="merge-hint">{hint}</span> : null}
        </>
      ) : behind ? (
        <>
          {hint ? <span class="merge-hint">{hint}</span> : null}
          <span class="merge-hint">{behind}</span>
        </>
      ) : methods.length > 1 ? (
        <>
          <select class="merge-method" aria-label="Merge method" id={pickId} value={fields.merge_method} disabled={locked || !!relayReason(ship.station)} onChange={(e) => void choose((e.target as HTMLSelectElement).value as MergeMethod)}>
            {methods.map((m) => (
              <option key={m} value={m}>
                {METHOD_LABELS[m]}
                {m === fields.merge_method_default ? ' (default)' : ''}
              </option>
            ))}
          </select>
          {hint ? <span class="merge-hint">{hint}</span> : null}
        </>
      ) : only ? (
        <span class="merge-hint">{[METHOD_LABELS[methods[0]!], stack ? 'whole stack' : ''].filter(Boolean).join(' · ')}</span>
      ) : hint ? (
        <span class="merge-hint">{hint}</span>
      ) : null}
      {methodError ? <span class="alert" role="alert">{methodError}</span> : null}
      {stale ? <Button local label="Reload" onClick={() => location.reload()} /> : null}
    </div>
  );
}

/** Update branch for a PR that is behind its base: GitHub merges the base into the PR's head. The caller shows it only for a behind PR outside a stack, and shows the error it reports. */
export function UpdateBranchControl({ ship, pr, onError, locked = false, onBusy }: { ship: Ship; pr: string; onError: (e: string) => void; locked?: boolean; onBusy?: (busy: boolean) => void }) {
  const [stale, setStale] = useState(false);
  const busy = useRef(false);
  const update = async () => {
    if (busy.current) return;
    busy.current = true;
    setStale(false);
    onBusy?.(true);
    onError('');
    const r = await updateBranch(ship, pr);
    busy.current = false;
    onBusy?.(false);
    if (r.ok) {
      void call('POST', onStation(ship.station, '/moored/refresh'));
      return;
    }
    const refused = r.status === 403;
    setStale(refused);
    onError(refused ? STALE_UPDATE : r.error);
  };
  return (
    <div class="peek-merge">
      <Button label="Update branch" pending={['ship', shipKey(ship), 'update-branch', pr]} disabled={locked} reason={relayReason(ship.station)} onClick={update} />
      {stale ? <Button local label="Reload" onClick={() => location.reload()} /> : null}
    </div>
  );
}

/** The ship's shape, read once when a ship of two or more PRs shows ready; null until read, or when the read fails. */
function useStackShape(ship: Ship): StackShape | null {
  const [shape, setShape] = useState<StackShape | null>(null);
  const many = (ship.prs ?? []).length > 1 && !!ship.stack_ready;
  const who = shipKey(ship);
  const held = useRef(ship);
  held.current = ship;
  useEffect(() => {
    if (!many) return;
    let live = true;
    void fetchStackShape(held.current).then((r) => live && r.ok && setShape(r.data));
    return () => {
      live = false;
    };
  }, [who, many]);
  return shape;
}

const PR_TAB_LINK: Record<string, string> = {
  independent: "Merge each PR from the ship's PR tab",
  chained: "Stack these PRs from the ship's PR tab",
};

/** Merge for a ready ship outside its PR tab: a lone PR or a GitHub stack merges here, any other ship of several PRs is merged from the PR tab, which this points to. */
export function ShipMerge({ ship, onMerged, onError }: { ship: Ship; onMerged: () => void; onError: (e: string) => void }) {
  const shape = useStackShape(ship);
  if ((ship.prs ?? []).length < 2) return <MergeControl ship={ship} onMerged={onMerged} onError={onError} />;
  if (!shape) return null;
  if (shape.shape === 'stacked') return <MergeControl ship={ship} stack onMerged={onMerged} onError={onError} />;
  const search = `${fleetSearch.value}${fleetSearch.value ? '&' : '?'}tab=pr`;
  return (
    <Button
      label={PR_TAB_LINK[shape.shape] ?? "Open the ship's PR tab"}
      href={shipPath(ship) + search}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(shipPath(ship), search);
      }}
    />
  );
}

/** The PRs of a ready ship and its Merge button. */
export function MergeBody({ ship, fold }: { ship: Ship; fold: (text: string) => void }) {
  const [error, setError] = useState('');
  return (
    <div class="peek-form">
      <div class="moored-info">
        <MooredPRs ship={ship} now={Date.now()} />
      </div>
      <ShipMerge ship={ship} onMerged={() => fold('Merged')} onError={setError} />
      <Failure message={error} />
    </div>
  );
}
