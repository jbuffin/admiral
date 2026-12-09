export type Level = 'A0' | 'A1' | 'A3' | 'A4' | 'A5';
export type Restricted = 'investigate' | 'draft_fix';

export interface Ceiling {
  level: Level;
  restricted?: Restricted;
  asks_first?: boolean;
}

export interface Scoped {
  value: string;
  routine?: string;
}

export interface Window {
  start: string;
  end: string;
  weekdays: string[];
}

export interface Limits {
  ceilings: { t1: Ceiling; t2: Ceiling; t3: Ceiling; fleet: Ceiling };
  sender_allowlist: string[];
  rates: { launches_per_hour: number; launches_per_sender_per_day: number; concurrent: number };
  quiet_hours: Window[];
  repo_allowlist: string[];
  wall_clock_minutes: number;
  quota_hold_percent: number;
  skip: { labels: Scoped[]; senders: Scoped[]; dedupe_keys: Scoped[] };
}

/** The `limits` object of a fleet save. */
export type LimitsPatch = Record<string, unknown>;

/** The sentence field each Limit's control carries as its id, in catalog order. */
export const LIMIT_FIELDS = [
  'ceilings.t1',
  'ceilings.t2',
  'ceilings.t3',
  'ceilings.fleet',
  'sender_allowlist',
  'rates.launches_per_hour',
  'rates.launches_per_sender_per_day',
  'rates.concurrent',
  'quiet_hours',
  'repo_allowlist',
  'wall_clock_minutes',
  'quota_hold_percent',
  'skip.labels',
  'skip.senders',
  'skip.dedupe_keys',
] as const;

export const LEVELS: Level[] = ['A0', 'A1', 'A3', 'A4', 'A5'];

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

function setPath(patch: LimitsPatch, path: string, value: unknown) {
  const keys = path.split('.');
  let at = patch;
  for (const k of keys.slice(0, -1)) {
    const next = at[k];
    at = at[k] = next && typeof next === 'object' ? (next as LimitsPatch) : {};
  }
  at[keys[keys.length - 1]] = value;
}

function ceilingPatch(path: string, shown: Ceiling, edited: Ceiling): Record<string, unknown> | null {
  const patch: Record<string, unknown> = {};
  if (shown.level !== edited.level) patch.level = edited.level;
  if (edited.restricted !== undefined && shown.restricted !== edited.restricted) patch.restricted = edited.restricted;
  if (edited.level === 'A3' && shown.level !== 'A3' && edited.restricted !== undefined) patch.restricted = edited.restricted;
  // The server leaves asks_first out when it is off.
  if (path === 'ceilings.t1' && !!shown.asks_first !== !!edited.asks_first) patch.asks_first = !!edited.asks_first;
  return Object.keys(patch).length ? patch : null;
}

/** What a Limits save sends: only the leaves that changed, `null` for each leaf in `resets`. */
export function limitsBody(shown: Limits, edited: Limits, resets: string[] = []): LimitsPatch {
  const patch: LimitsPatch = {};
  for (const field of LIMIT_FIELDS) {
    const get = (l: Limits) => field.split('.').reduce<unknown>((o, k) => (o as Record<string, unknown>)[k], l);
    const a = get(shown);
    const b = get(edited);
    if (field.startsWith('ceilings.')) {
      const c = ceilingPatch(field, a as Ceiling, b as Ceiling);
      if (c) setPath(patch, field, c);
    } else if (!same(a, b)) {
      setPath(patch, field, b);
    }
  }
  for (const r of resets) setPath(patch, r, null);
  return patch;
}

const list = <T,>(v: T[] | null | undefined): T[] => v ?? [];

/** The Limits a fleet carries with the lists the server leaves null made empty, so a form can map over them. */
export function normalizeLimits(l: Limits): Limits {
  return {
    ...l,
    sender_allowlist: list(l.sender_allowlist),
    quiet_hours: list(l.quiet_hours).map((w) => ({ ...w, weekdays: list(w.weekdays) })),
    repo_allowlist: list(l.repo_allowlist),
    skip: { labels: list(l.skip?.labels), senders: list(l.skip?.senders), dedupe_keys: list(l.skip?.dedupe_keys) },
  };
}

/** What to do when the fleet's Limits change under an open form. */
export function reconcileLimits(shown: Limits, edited: Limits, incoming: Limits): 'same' | 'adopt' | 'stale' {
  if (same(shown, incoming)) return 'same';
  return same(shown, edited) ? 'adopt' : 'stale';
}
