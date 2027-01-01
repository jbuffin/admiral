import type { Ship, ShipStatus } from './api';

export type VisibleStatus = Exclude<ShipStatus, 'sailing_off'>;

export interface ShipGroup {
  status: VisibleStatus;
  ships: Ship[];
}

export const GROUP_TITLES: Record<VisibleStatus, string> = {
  needs_you: 'Needs you',
  standing_by: 'Standing by',
  underway: 'Underway',
  moored: 'Moored',
  anchored: 'Anchored',
  lost: 'Lost',
};

const ORDER: VisibleStatus[] = ['needs_you', 'lost', 'standing_by', 'underway', 'moored', 'anchored'];

/** A fleet is on one station, and fleet keys of two stations are unrelated, so a ship belongs to a fleet by station and key together: the fleet it runs in, or the fleet that launched it across a link. */
export const inFleet = (s: Ship, fleetKey: string, station: string): boolean =>
  (s.fleet === fleetKey && (s.station ?? station) === station) || (s.launching_station === station && s.launching_fleet === fleetKey);

export function groupShips(ships: Ship[], fleetKey: string, station = ''): ShipGroup[] {
  const mine = ships.filter((s) => inFleet(s, fleetKey, station));
  return ORDER.map((status) => ({ status, ships: mine.filter((s) => s.status === status) })).filter((g) => g.ships.length > 0);
}

/** "now", then 12m, 3h, 2d; blank when the launch time is missing or unreadable. */
export function shipAge(launched: string, now: number): string {
  const at = Date.parse(launched);
  if (Number.isNaN(at)) return '';
  const min = Math.max(0, Math.floor((now - at) / 60000));
  if (min < 1) return 'now';
  if (min < 60) return `${min}m`;
  if (min < 24 * 60) return `${Math.floor(min / 60)}h`;
  return `${Math.floor(min / 1440)}d`;
}

/** <1m, then 12m, then 1h 12m (and 26h 5m past a day); blank when the launch time is missing or unreadable. */
export function runningFor(launched: string, now: number): string {
  const at = Date.parse(launched);
  if (Number.isNaN(at)) return '';
  const min = Math.max(0, Math.floor((now - at) / 60000));
  if (min < 1) return '<1m';
  if (min < 60) return `${min}m`;
  return `${Math.floor(min / 60)}h ${min % 60}m`;
}

/** A ship whose harness is still going: its clock runs from launch. */
export const isRunning = (ship: { status: string }): boolean => ship.status === 'underway' || ship.status === 'needs_you' || ship.status === 'standing_by';

/** A moored ship has no launch time on the wire; it has waited since it moored. */
export function shipRowAge(ship: Ship, now: number): string {
  if (isRunning(ship)) return runningFor(ship.launched, now);
  return shipAge(ship.status === 'moored' ? (ship.moored_at ?? '') : ship.launched, now);
}

export interface RepoGroup {
  repo: string;
  ships: Ship[];
}

const GITHUB_REPO_URL = /^https:\/\/github\.com\/([^/\s]+\/[^/\s#?]+)\/(?:pull|issues)\/\d+/;

const repoOfUrl = (url: string | undefined): string => GITHUB_REPO_URL.exec(url ?? '')?.[1] ?? '';

/** The repo a ship was launched in: its checkout's origin; with no origin, its PRs', else its order URL's, else the folder name. Re-homed when it came from the PRs or the order URL. */
export function workRepo(ship: Ship): { repo: string; rehomed: boolean } {
  if (ship.origin_repo) return { repo: ship.origin_repo, rehomed: false };
  const counts = new Map<string, { repo: string; n: number }>();
  for (const p of ship.prs ?? []) {
    const repo = repoOfUrl(p.url);
    if (!repo) continue;
    const key = repo.toLowerCase();
    const entry = counts.get(key) ?? { repo, n: 0 };
    entry.n++;
    counts.set(key, entry);
  }
  let best: { repo: string; n: number } | undefined;
  for (const entry of counts.values()) if (!best || entry.n > best.n) best = entry;
  if (best) return { repo: best.repo, rehomed: true };
  const fromOrder = repoOfUrl(ship.url);
  if (fromOrder) return { repo: fromOrder, rehomed: true };
  return { repo: ship.repo, rehomed: false };
}

/** One status group's ships under the repo each works in: most ships first, then by name; ships keep their order. */
export function byWorkRepo(ships: Ship[]): RepoGroup[] {
  const groups = new Map<string, RepoGroup>();
  for (const ship of ships) {
    const { repo } = workRepo(ship);
    const key = repo.toLowerCase();
    const group = groups.get(key) ?? { repo, ships: [] };
    group.ships.push(ship);
    groups.set(key, group);
  }
  return [...groups.values()].sort((a, b) => b.ships.length - a.ships.length || a.repo.toLowerCase().localeCompare(b.repo.toLowerCase()));
}

/** True when every ship works in the same repo, or there are none. */
export function oneWorkRepo(ships: Ship[]): boolean {
  return new Set(ships.map((s) => workRepo(s).repo.toLowerCase())).size <= 1;
}
