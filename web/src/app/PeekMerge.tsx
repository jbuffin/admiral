import { useEffect, useRef, useState } from 'preact/hooks';
import { relayReason } from './stations';
import { Button } from './Button';
import { call, fetchStackShape, mergeShip, updateBranch, type Ship, type StackShape } from './api';
import { fleetSearch } from './fleets';
import { MooredPRs } from './MooredPRs';
import { mergeHint } from './moored';
import { Failure } from './PeekItem';
import { go } from './router';
import { shipPath, shipKey } from './shipAddress';

const STALE_MERGE = 'Admiral restarted, reload to merge';
const STALE_UPDATE = 'Admiral restarted, reload to update the branch';

/** Merge for a ready ship with the method it will use: the ship's one PR, its whole stack (`stack`), or with `pr` that independent PR alone. The caller shows it only when the ship is ready, and shows the error it reports. */
export function MergeControl({ ship, pr, stack = false, onMerged, onError, stale: lifted, onStale, locked = false, onBusy }: { ship: Ship; pr?: string; stack?: boolean; onMerged: () => void; onError: (e: string) => void; stale?: boolean; onStale?: (stale: boolean) => void; locked?: boolean; onBusy?: (busy: boolean) => void }) {
  const [ownStale, setOwnStale] = useState(false);
  // A caller that keeps the stale state shows Reload with the error, which outlives this control.
  const setStale = onStale ?? setOwnStale;
  const stale = onStale ? !!lifted : ownStale;
  const busy = useRef(false);
  const hint = mergeHint(ship.merge_method, stack);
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
      void call('POST', '/moored/refresh');
      return onMerged();
    }
    const refused = r.status === 403;
    setStale(refused);
    onError(refused ? STALE_MERGE : r.error);
  };
  return (
    <div class="peek-merge">
      <Button label="Merge" variant="primary" pending={['ship', shipKey(ship), 'merge', pr ?? '']} disabled={locked} reason={relayReason(ship.station)} onClick={merge} />
      {hint ? <span class="merge-hint">{hint}</span> : null}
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
      void call('POST', '/moored/refresh');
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
