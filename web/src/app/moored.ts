import type { MooredPR, Order, Ship } from './api';
import { feedbackBarText, prSummary } from './prTab';
import { GROUP_TITLES, shipAge } from './shipList';
import { worksOrderOf, worksUrl } from './shipAddress';

export type ChipTone = 'ok' | 'err' | 'muted';
export interface Chip {
  text: string;
  tone: ChipTone;
}

/** The chip for GitHub's review decision, undefined when it has none. */
export const reviewChip = (review: string): Chip | undefined => REVIEW[review];

const REVIEW: Record<string, Chip> = {
  APPROVED: { text: 'Approved', tone: 'ok' },
  CHANGES_REQUESTED: { text: 'Changes requested', tone: 'err' },
  REVIEW_REQUIRED: { text: 'Review required', tone: 'muted' },
};
const CHECKS: Record<string, Chip> = {
  SUCCESS: { text: 'Checks passing', tone: 'ok' },
  FAILURE: { text: 'Checks failing', tone: 'err' },
  ERROR: { text: 'Checks failing', tone: 'err' },
  PENDING: { text: 'Checks pending', tone: 'muted' },
  EXPECTED: { text: 'Checks pending', tone: 'muted' },
};
const MERGE: Record<string, Chip> = {
  MERGEABLE: { text: 'Mergeable', tone: 'ok' },
  CONFLICTING: { text: 'Conflicts', tone: 'err' },
};
const ENDED: Record<string, Chip> = {
  MERGED: { text: 'Merged', tone: 'muted' },
  CLOSED: { text: 'Closed', tone: 'muted' },
};

// A value the table doesn't know shows no chip rather than a guess.
export function prChips(pr: Pick<MooredPR, 'state' | 'review' | 'checks' | 'mergeable'>): Chip[] {
  const ended = ENDED[pr.state];
  if (ended) return [ended];
  return [REVIEW[pr.review], CHECKS[pr.checks], MERGE[pr.mergeable]].filter((c): c is Chip => c !== undefined);
}

/** `https://github.com/acme/api/pull/812` → `api#812`. */
export function prLabel(url: string): string {
  const m = /\/([^/]+)\/pull\/(\d+)/.exec(url);
  return m ? `${m[1]}#${m[2]}` : url;
}

/** Why a moored ship's wake starts fresh: its record has no valid resume text, so the typed message is the whole prompt. */
export const NO_RESUME_NOTE = 'No resume text: Wake starts it fresh, with your message as its prompt';

/** The moored row's buttons: all are off while a call is out. The note is why a due feedback round waits; Wake by hand stays on while one waits. A stale poll changes nothing, since waking needs no GitHub. */
export function rowButtons(ship: Pick<Ship, 'waiting'>, busy: boolean): { wake: boolean; others: boolean; note: string } {
  return { wake: busy, others: busy, note: ship.waiting ?? '' };
}

export function staleNote(ship: Ship, now: number): string {
  if (!ship.stale) return '';
  const age = shipAge(ship.polled_at ?? '', now);
  if (!age) return 'Poll failed';
  return `Poll failed · last checked ${age === 'now' ? 'under a minute' : age} ago`;
}

/** What Merge will do: the repository's method, and for a stack that the whole stack merges. */
export const mergeHint = (method?: string, stack = false): string => {
  const how = ({ squash: 'squash', rebase: 'rebase', merge: 'merge commit' })[method as 'merge'] ?? '';
  return stack ? [how, 'whole stack'].filter(Boolean).join(' · ') : how;
};

const prKey = (url: string) => url.replace(/\/+$/, '').toLowerCase();

/** What the first open PR that is not ready waits on: the first of conflicts, failing checks, requested changes, pending checks, a missing review. */
function prStep(prs: MooredPR[]): string {
  // A merged or closed layer waits on nothing, so it is skipped.
  const layer = prs.find((p) => p.state === 'OPEN' && !p.ready);
  if (!layer) return '';
  if (layer.conflicts || layer.mergeable === 'CONFLICTING') return 'Has conflicts';
  if (layer.checks === 'FAILURE' || layer.checks === 'ERROR') return 'Checks failing';
  if (layer.review === 'CHANGES_REQUESTED') return 'Changes requested';
  if (layer.checks === 'PENDING' || layer.checks === 'EXPECTED') return 'Checks pending';
  if (layer.review === 'REVIEW_REQUIRED' || !layer.review) return 'Waiting on review';
  return '';
}

/** A GitHub stack URL, `https://<host>/<owner>/<repo>/stack/<N>`. */
export const isStackUrl = (url: string | undefined): boolean => /\/stack\/\d+\/?$/.test(url ?? '');

/** An order id as a ship's row shows it: a GitHub stack URL reads `stack #N`, anything else as it is. */
export const orderLabel = (id: string): string => {
  const n = isStackUrl(id) ? /\/stack\/(\d+)\/?$/.exec(id)?.[1] : undefined;
  return n ? `stack #${n}` : id;
};

/** Whether the ship carries a PR it reviews rather than one it opened. */
export const reviews = (ship: Pick<Ship, 'prs'>): boolean => (ship.prs ?? []).some((p) => p.reviewing);

/** Whether the ship carries a PR it opened itself, which auto-merge could land. */
export const hasOwnPR = (ship: Pick<Ship, 'prs'>): boolean => (ship.prs ?? []).some((p) => !p.reviewing);

/** Where the ship's Auto-merge switch shows, exactly once: the PR tab for a ship of this station with a PR of its own, else in the head, except for a ship that only reviews. */
export const autoMergeInTab = (ship: Pick<Ship, 'prs'> & { status?: Ship['status'] }, remote: boolean): boolean => ship.status !== 'lost' && !remote && hasOwnPR(ship);
export const autoMergeInHead = (ship: Pick<Ship, 'prs'> & { status?: Ship['status'] }, remote: boolean): boolean => ship.status !== 'lost' && !(reviews(ship) && !hasOwnPR(ship)) && (remote || !hasOwnPR(ship));

/** Why Merge isn't here yet, shown beside Moor on a live ship's PR tab. */
export const MOOR_LINE = 'Admiral merges only from a moored ship. Moor ends the session and keeps its PRs; a feedback round or your next message wakes it in a new session.';

/** The open PRs a live ship opened itself; reviewed ones never merge from Admiral. */
const ownOpenPRs = (ship: Pick<Ship, 'prs'>): MooredPR[] => (ship.prs ?? []).filter((p) => p.state === 'OPEN' && !p.reviewing);

/** Whether a live ship's PR tab offers Moor: it carries an open PR it opened, and isn't moored or returning. */
export function offersMoor(ship: Pick<Ship, 'status' | 'prs' | 'returning'>): boolean {
  return ship.status !== 'moored' && !ship.returning && ownOpenPRs(ship).length > 0;
}

/** What the Moor sheet says: the open PRs it keeps, why Moor is the way to merge, and for an underway ship that its turn is cut off. */
export function moorSheetParts(ship: Pick<Ship, 'name' | 'status' | 'prs'>): { urls: string[]; explain: string } {
  const urls = ownOpenPRs(ship).map((p) => p.url);
  const one = urls.length === 1;
  const cut = ship.status === 'underway' ? ` ${ship.name} is mid-turn: the turn is cut off.` : '';
  return {
    urls,
    explain: `Moor ends the session and keeps ${one ? 'the PR' : 'the PRs'}, so you can merge ${one ? 'it' : 'them'} here. A feedback round or a typed message wakes the ship in a new session.${cut}`,
  };
}

/** The reviewed PRs whose author has responded since the fleet's review, bottom layer first. */
export const respondedPRs = (ship: Pick<Ship, 'prs'>): MooredPR[] => (ship.prs ?? []).filter((p) => p.reviewing && p.responded && p.state === 'OPEN');

/** Where Re-review is offered and with which URL, exactly as served: on the stack bar for a stack-URL ship with two or more PRs, else on the responded PR (with the stack's URL for a stack-URL ship); null unless the ship is moored with a responded reviewed PR. */
export function reReviewPlace(ship: Pick<Ship, 'status' | 'prs' | 'url'>): { place: 'stack' | 'pr'; url: string } | null {
  const responded = respondedPRs(ship);
  if (ship.status !== 'moored' || responded.length === 0) return null;
  if (!isStackUrl(ship.url)) return { place: 'pr', url: responded[0].url };
  return { place: (ship.prs ?? []).length >= 2 ? 'stack' : 'pr', url: ship.url! };
}

/** What a carrying ship does next: `ready` when its whole stack can merge (rendered by ReadyToMerge), else the ship's own note, else what its PR waits on. */
export function nextStep(ship: Ship): { ready: boolean; text: string } {
  // Admiral doesn't merge a reviewed PR, though the server still serves stack_ready for it.
  if (reviews(ship)) return { ready: false, text: prSummary(ship.prs) };
  if (ship.stack_ready) return { ready: true, text: '' };
  return { ready: false, text: rowButtons(ship, false).note || prStep(ship.prs ?? []) };
}

const requestedAgain = (o: Order): boolean => !!o.review_requested_at && o.reviewed_since_push !== true;

/** The own open PR a moored ship wakes on: the order's own when it has feedback, else the first with feedback. */
function wakePR(ship: Ship, order: Order): MooredPR | undefined {
  const key = prKey(order.url ?? '');
  const open = ownOpenPRs(ship).filter((p) => feedbackBarText(p) !== '');
  return open.find((p) => prKey(p.url) === key) ?? open[0];
}

/** The URL Re-review sends, exactly as the server serves it; null when nothing asks for a re-review. */
function reReviewUrl(ship: Ship, order: Order): string | null {
  const place = reReviewPlace(ship);
  if (place) return place.url;
  if (ship.status !== 'moored' || !reviews(ship) || !requestedAgain(order)) return null;
  const key = prKey(order.url ?? '');
  const matched = (ship.prs ?? []).find((p) => p.reviewing && prKey(p.url) === key);
  if (matched) return matched.url;
  return isStackUrl(ship.url) ? ship.url! : null;
}

export type RowAgain = { kind: 'rereview'; url: string } | { kind: 'fix'; pr: string } | { kind: 'wake'; pr: string } | { kind: 'wake'; stack: string } | null;

function againOf(ship: Ship, order: Order): RowAgain {
  if (ship.status !== 'moored') return null;
  const url = reReviewUrl(ship, order);
  if (url) return { kind: 'rereview', url };
  if (ship.fix) return { kind: 'fix', pr: ship.fix.pr };
  const pr = wakePR(ship, order);
  return pr ? { kind: 'wake', pr: pr.url } : null;
}

const openLayer = (o: Order): boolean => !!o.pr && (o.pr.state ?? 'OPEN') === 'OPEN';

/** What a moored ship on a whole GitHub stack asks of its row: Re-review stack when a reviewed layer needs you again, Wake when every open layer is yours and one has feedback. */
function stackAgainOf(ship: Ship, layers: Order[], viewer: string | undefined): RowAgain {
  if (ship.status !== 'moored') return null;
  if (reviews(ship)) {
    const asked = reReviewPlace(ship) !== null || layers.some(requestedAgain);
    return asked && isStackUrl(ship.url) ? { kind: 'rereview', url: ship.url! } : null;
  }
  const mine = !!viewer && layers.every((l) => l.author === viewer);
  const stack = layers.find((l) => l.stack)?.stack?.url;
  return mine && stack && ownOpenPRs(ship).some((p) => feedbackBarText(p) !== '') ? { kind: 'wake', stack } : null;
}

/** What a ship's row asks of it; only a ship that works the shown station's order is asked anything. */
const actionOf = (ship: Ship, order: Order, station?: string): RowAgain => (worksOrderOf(ship, station) ? againOf(ship, order) : null);

/** Row order: ships that work the station's order before those only shown on it; in each, a moored ship whose PR needs you again, then needs_you, standing_by, underway, moored. */
const STATUS_RANK = { needs_you: 1, standing_by: 2, underway: 3, moored: 4, lost: 5 };
// Wider than every status rank, so a ship that works the order always sorts before one only shown on it.
const OFF_ORDER_STEP = Object.keys(STATUS_RANK).length;
const rankOf = (s: Ship, again: RowAgain | undefined, station?: string): number => (again ? 0 : STATUS_RANK[s.status as 'moored'] + (worksOrderOf(s, station) ? 0 : OFF_ORDER_STEP));

/** The live or moored ships of any station on an order, the one its row shows first; newest launch first within a rank. `station` is the one the order's source is on. */
export function shipsOnOrder(ships: Ship[], order: Order, station?: string): Ship[] {
  if (!order.url) return [];
  const hits = ships.filter((s) => worksUrl(s, [order.url, order.stack?.url]));
  const rank = (s: Ship) => rankOf(s, actionOf(s, order, station), station);
  const at = (s: Ship) => Date.parse(s.launched) || 0;
  return hits.sort((a, b) => rank(a) - rank(b) || at(b) - at(a));
}

/** The ships on an order that can be acted on from it. */
export const actionableShipsOn = (ships: Ship[], order: Order, station?: string): Ship[] => shipsOnOrder(ships, order, station).filter((s) => worksOrderOf(s, station));

/** The moored ship on the order, wherever it ranks, so Merge doesn't hide behind a live ship. */
export const mooredShipOn = (ships: Ship[], order: Order, station?: string): Ship | undefined => actionableShipsOn(ships, order, station).find((s) => s.status === 'moored');

/** The Re-review sheet's line when the order asks for the review and no PR of the ship is responded; `url` is what Re-review sends. */
export function askedAgainLine(url: string): string {
  const n = /\/pull\/(\d+)\/?$/.exec(url)?.[1];
  return `You were asked to review ${isStackUrl(url) || !n ? 'the whole stack' : `#${n}`} again.`;
}

export type RowAction = { kind: 'launch' } | { kind: 'ship'; ship: Ship; word: string; needsYou: boolean; again: RowAgain };

/** What an order's row offers: the launch arrow, or its ship's pill with Re-review or Wake when a moored ship's PR needs you again. */
export function orderRowAction(ships: Ship[], order: Order, station?: string): RowAction {
  const ship = shipsOnOrder(ships, order, station)[0];
  if (!ship) return { kind: 'launch' };
  return { kind: 'ship', ship, word: GROUP_TITLES[ship.status as keyof typeof GROUP_TITLES], needsYou: ship.status === 'needs_you', again: actionOf(ship, order, station) };
}

/** Whether a moored ship on the order has its PR needing you again, which puts the order in Needs you. */
export const needsYouAgain = (ships: Ship[], order: Order, station?: string): boolean => {
  const a = orderRowAction(ships, order, station);
  return a.kind === 'ship' && a.again !== null;
};

/** A GitHub stack row's action: the pill of the one ship that holds every open layer, else the launch arrow. A layer's own action goes null where the ship's again moved to the stack row. */
export function stackRowActions(ships: Ship[], layers: Order[], viewer: string | undefined, station?: string): { row: RowAction; children: RowAction[] } {
  const open = layers.filter(openLayer);
  const holders = open.length === 0 ? [] : ships.filter((s) => open.every((l) => shipsOnOrder([s], l, station).length > 0));
  const again = new Map(holders.map((s) => [s, worksOrderOf(s, station) ? stackAgainOf(s, open, viewer) : null]));
  const rank = (s: Ship) => rankOf(s, again.get(s), station);
  const at = (s: Ship) => Date.parse(s.launched) || 0;
  const ship = holders.sort((a, b) => rank(a) - rank(b) || at(b) - at(a))[0];
  const children = layers.map((l) => orderRowAction(ships, l, station));
  if (!ship) return { row: { kind: 'launch' }, children };
  const stackAgain = again.get(ship) ?? null;
  return {
    row: { kind: 'ship', ship, word: GROUP_TITLES[ship.status as keyof typeof GROUP_TITLES], needsYou: ship.status === 'needs_you', again: stackAgain },
    children: children.map((c) => (stackAgain && c.kind === 'ship' && c.ship === ship ? { ...c, again: null } : c)),
  };
}
