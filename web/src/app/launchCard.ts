import { call, type Ship, fetchRoutineRun, promoteRoutineRun, SLOW_TIMEOUT_MS, undoRoutineRun } from './api';
import type { LaunchCard } from './chat';
import { wallClockNote } from './messageBox';
import type { FleetAddress } from './fleetAddress';
import { otherStation, shipAt, shipPath, shipApi, type ShipAddress } from './shipAddress';

export interface LaunchCardView {
  eyebrow: string;
  text: string;
  ship: string;
  shipHref: string;
  /** The live ship's status, empty when the host no longer lists it. */
  status: string;
  actions: { stop: boolean; undo: boolean; mute: boolean; promote: boolean };
  undone: boolean;
  notice: string;
  undoConfirm: string;
  promoteConfirm: string;
  /** The normal ship Promote started, empty until then. */
  promotedShip: string;
  promotedHref: string;
}

export interface LaunchState { undone: boolean; promotedShip: string }

const PROFILE = { investigate: 'Investigate', draft_fix: 'Draft fix' } as const;

export function launchCardView(item: { text: string; card: LaunchCard }, o: { ships: Ship[]; undone: boolean; promotedShip?: string; station?: string }): LaunchCardView {
  const c = item.card;
  const live = shipAt(o.ships, { station: o.station, session: c.ship });
  const promoted = o.promotedShip ?? '';
  const profile = c.restricted ? ` · Restricted · ${PROFILE[c.restricted]}` : '';
  const stays = c.level === 'A3' ? '' : ' Anything the ship already pushed, and any PR it opened, stays.';
  return {
    eyebrow: `${c.routine_name ?? 'Routine'} · ${c.level}${profile} · Untrusted`,
    text: item.text,
    ship: c.ship,
    shipHref: shipPath({ session: c.ship }),
    status: live ? wallClockNote(live) || live.status : '',
    actions: { stop: !!live && !o.undone, undo: !o.undone && !promoted, mute: (c.mute_by?.length ?? 0) > 0, promote: c.restricted === 'draft_fix' && !o.undone && !promoted },
    undone: o.undone,
    notice: o.undone ? 'Launch undone: the ship was stopped and its local work deleted.' : promoted ? `Promoted to ${promoted}` : '',
    undoConfirm: `Stop ${c.ship} and delete its local clone and branch?${stays}`,
    promoteConfirm: 'Stops the restricted ship if it’s running and starts a normal ship from its work. That ship can push and open PRs.',
    promotedShip: promoted,
    promotedHref: promoted ? shipPath({ session: promoted }) : '',
  };
}

// The page waits as long as the relay does, so a station that hangs is named.
export const stopShip = (a: ShipAddress) => call<unknown>('POST', shipApi(a, '/stop'), undefined, undefined, otherStation(a) ? { timeoutMs: SLOW_TIMEOUT_MS } : undefined);

export const undoLaunch = (fleet: FleetAddress, routine: string, trigger: string) => undoRoutineRun(fleet, routine, trigger);

/** The launch record's undone and promoted state, or undefined when it can't be read. */
export async function fetchLaunchState(fleet: FleetAddress, routine: string, trigger: string): Promise<LaunchState | undefined> {
  const r = await fetchRoutineRun<{ undone?: boolean; promoted_ship?: string }>(fleet, routine, trigger);
  return r.ok ? { undone: !!r.data?.undone, promotedShip: r.data?.promoted_ship ?? '' } : undefined;
}

export const promoteLaunch = (fleet: FleetAddress, routine: string, trigger: string) => promoteRoutineRun(fleet, routine, trigger);
