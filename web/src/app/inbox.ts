import type { CrewBoat, Ship } from './api';
import { respondedPRs, reviews } from './moored';
import { otherStation, shipKey, type ShipAddress, thisStation } from './shipAddress';
import { isRunning } from './shipList';

// The Inbox queue of the new shell: items and needs-you stops across every fleet. It is pure: time comes in
// as `now` and nothing here sets a timer or reads a signal.

// The server's item file (internal/inbox). Item files are written by ships and are untrusted.
export interface InboxItem {
  version: number;
  id: string;
  session: string;
  station?: string;
  kind: 'question' | 'review' | 'findings' | 'notice' | 'wake_proposal' | 'routine_proposal' | 'event_proposal' | 'crew_notes' | 'crew_member' | 'mission' | 'campaign_draft' | 'drafting_ended' | 'allow_rules' | 'consolidation' | 'risk_unaccepted';
  created: string;
  title: string;
  body?: string;
  name?: string;
  ship_title?: string;
  harness?: string;
  fleet?: string;
  fleet_name?: string;
  fleet_color?: string;
  order_url?: string;
  context?: string;
  question?: { questions: InboxQuestion[] };
  review?: { pr_url?: string; review_id?: number | string; summary?: string };
  findings?: { pr_url?: string; cards?: unknown };
  notice?: { body?: string; offline?: { station: string; since: string; drops: number; back?: string; name?: string }; entries?: { key: string; name: string; panel: string; fleet?: string }[] };
  routine_proposal?: { fleet?: string; routine?: string; routine_name?: string; trigger?: string; action?: string; reason?: string; expires_at?: string };
  event_proposal?: { fleet?: string; routine?: string; routine_name?: string; trigger?: string; tier?: string; expires_at?: string };
  campaign_draft?: { fleet?: string; repo?: string; title?: string; body?: string; via?: string };
  drafting_ended?: { ship: string; name: string; fleet: string; harness: string };
  wake_proposal?: { ship?: string; ship_title?: string; session?: string; pr?: string; login?: string };
  allow_rules?: { fleet?: string; cards?: unknown };
  crew_notes?: unknown;
  crew_member?: unknown;
  consolidation?: unknown;
  risk_unaccepted?: { fleet: string; harness: string; platform: string; what?: string; at?: string; held?: string[]; held_more?: number; waiting?: string[]; not_retried?: string[] };
  mission?: unknown;
}

export interface InboxQuestion {
  id: string;
  text: string;
  options: { label: string; description?: string }[];
  recommended?: string;
  multi?: boolean;
}

export interface EntryFleet {
  key: string;
  name: string;
  color: string;
}

export interface Entry {
  key: string;
  type: 'item' | 'stop' | 'standing_by' | 'merge' | 'rereview' | 'lost';
  /** Empty on a lost entry, which is addressed by station alone. */
  session: string;
  station?: string;
  id?: string;
  item?: InboxItem;
  ship?: Ship;
  /** Set on a crew stop only: the crew boat that needs you. `ship` is its lead. */
  crew?: CrewBoat;
  /** Set on a lost entry only: the station's lost ships. */
  ships?: Ship[];
  /** The folded line's text while the entry is held after an action, else null. */
  folded: string | null;
  since: number;
  /** Absent on a notice, which belongs to no fleet. */
  fleet?: EntryFleet;
}

// How long a folded entry stays before it slides out (tokens.json inboxConfirmHold).
export const HOLD_MS = 5000;

export const itemKey = (a: ShipAddress, id: string) => `item:${shipKey(a)}/${id}`;
export const stopKey = (a: ShipAddress) => `stop:${shipKey(a)}`;
export const mergeKey = (a: ShipAddress) => `merge:${shipKey(a)}`;
export const rereviewKey = (a: ShipAddress) => `rereview:${shipKey(a)}`;
export const crewKey = (a: ShipAddress, crew: string) => `stop:${shipKey(a)}/${crew}`;
export const lostKey = (a: { station?: string }) => `lost:${otherStation(a) ?? ''}`;

// The wire says needs_you/crew while only a crew boat waits, so the ship itself needs you on any other reason.
// A stop the engineer has looked at stays listed, muted, until it is answered or the ship stops again.
const needsYou = (s: Ship) => s.status === 'needs_you' && s.reason !== 'crew';
// A plain stop: the turn ended and nothing waits on you, so it is a review rather than an answer.
const standingBy = (s: Ship) => s.status === 'standing_by';
// A crew boat that no longer asks: an answered boat whose next turn ended between two pushes goes straight to idle.
const isBack = (c?: CrewBoat) => c?.status === 'underway' || c?.status === 'idle';
// A sailing-off ship's session is about to die with its crew, and a lost ship's is gone, so none of them waits on you.
const waiting = (s: Ship) => (s.status === 'sailing_off' || s.status === 'lost' ? [] : (s.crew ?? []).filter((c) => c.status === 'needs_you'));

// A moored ship whose whole stack can merge now. A reviewed PR never merges here, though the server serves stack_ready for it.
export const readyToMerge = (s: Ship) => s.status === 'moored' && s.stack_ready === true && !reviews(s);
// A moored ship reviewing a PR whose author has responded since the fleet's review.
const needsReReview = (s: Ship) => s.status === 'moored' && respondedPRs(s).length > 0;

const shipFleet = (s: Ship): EntryFleet => ({ key: s.fleet, name: s.fleet_name ?? '', color: s.fleet_color });
const itemFleet = (it: InboxItem): EntryFleet | undefined =>
  it.fleet === undefined ? undefined : { key: it.fleet, name: it.fleet_name ?? '', color: it.fleet_color ?? '' };

const RANK: Record<Entry['type'], number> = { item: 0, stop: 1, standing_by: 2, merge: 3, rereview: 4, lost: 5 };

const compare = (a: Entry, b: Entry) =>
  a.since - b.since ||
  RANK[a.type] - RANK[b.type] ||
  (a.session < b.session ? -1 : a.session > b.session ? 1 : 0) ||
  ((a.id ?? '') < (b.id ?? '') ? -1 : (a.id ?? '') > (b.id ?? '') ? 1 : 0);

interface Input {
  items: InboxItem[];
  ships: Ship[];
  /** The offline stations by ID: a lost ship there can't be acted on, so it raises no entry. */
  offline?: Record<string, unknown>;
}

export function createInboxQueue() {
  let input: Input = { items: [], ships: [] };
  let served: Entry[] = [];
  const held = new Map<string, { entry: Entry; text: string; until: number }>();
  // Answered items a stale push may still serve: they stay out until the server stops serving them.
  const answered = new Set<string>();
  // Merged ships a stale push may still serve ready: they stay out until the server stops serving them.
  const merged = new Set<string>();
  const stopFirstSeen = new Map<string, number>();
  const mergeFirstSeen = new Map<string, number>();
  // The mooring and poll each ship's ready entry was seen at, so a stale push without ready_seen can't bring it back.
  // A later poll without it means the server dropped the mark, however many pushes were missed.
  const seenMerge = new Map<string, { mooredAt: string; polledAt: string }>();
  const stillSeen = (s: Ship, mk: string) => {
    const seen = seenMerge.get(mk);
    return seen !== undefined && seen.mooredAt === (s.moored_at ?? '') && (s.polled_at ?? '') <= seen.polledAt;
  };
  // Re-reviewed ships a stale push may still serve moored and responded: they stay out until that stops.
  // Keyed to the mooring the entry was folded under: a later mooring is a new round, however many pushes were missed.
  const reReviewed = new Map<string, string>();
  const reviewFirstSeen = new Map<string, number>();
  // A crew stop's start, kept from first sight: the server keeps none for a crew boat.
  const crewSince = new Map<string, number>();

  const merge = (): Entry[] => {
    const out: Entry[] = [];
    for (const it of input.items) {
      const key = itemKey(it, it.id);
      if (answered.has(key) || held.has(key)) continue;
      out.push({ key, type: 'item', session: it.session, station: it.station, id: it.id, item: it, folded: null, since: Date.parse(it.created) || 0, fleet: itemFleet(it) });
    }
    for (const s of input.ships) {
      const key = stopKey(s);
      if (needsYou(s) && !held.has(key)) {
        out.push({ key, type: 'stop', session: s.session, station: s.station, ship: s, folded: null, since: Date.parse(s.stop_since ?? '') || (stopFirstSeen.get(key) ?? 0), fleet: shipFleet(s) });
      }
      // Keyed like a stop: a ship is never both, and Peek finds its entry by the stop key.
      if (standingBy(s) && !held.has(key)) {
        out.push({ key, type: 'standing_by', session: s.session, station: s.station, ship: s, folded: null, since: Date.parse(s.stop_since ?? '') || (stopFirstSeen.get(key) ?? 0), fleet: shipFleet(s) });
      }
      const mk = mergeKey(s);
      if (readyToMerge(s) && !stillSeen(s, mk) && !merged.has(mk) && !held.has(mk)) {
        out.push({ key: mk, type: 'merge', session: s.session, station: s.station, ship: s, folded: null, since: mergeFirstSeen.get(mk) ?? 0, fleet: shipFleet(s) });
      }
      const rk = rereviewKey(s);
      if (needsReReview(s) && !reReviewed.has(rk) && !held.has(rk)) {
        out.push({ key: rk, type: 'rereview', session: s.session, station: s.station, ship: s, folded: null, since: reviewFirstSeen.get(rk) ?? 0, fleet: shipFleet(s) });
      }
      for (const c of waiting(s)) {
        const ck = crewKey(s, c.name);
        if (held.has(ck)) continue;
        out.push({ key: ck, type: 'stop', session: s.session, station: s.station, id: c.name, ship: s, crew: c, folded: null, since: crewSince.get(ck) ?? 0, fleet: shipFleet(s) });
      }
    }
    return [...out, ...lostEntries()];
  };

  const lostEntries = (): Entry[] => {
    const byStation = new Map<string, Ship[]>();
    for (const s of input.ships) {
      if (s.status !== 'lost' || (s.station !== undefined && Object.hasOwn(input.offline ?? {}, s.station))) continue;
      byStation.set(lostKey(s), [...(byStation.get(lostKey(s)) ?? []), s]);
    }
    return [...byStation].map(([key, ships]) => {
      const lostAt = ships.map((s) => Date.parse(s.lost_at ?? '') || 0);
      return { key, type: 'lost', session: '', station: ships[0].station, ships, folded: null, since: Math.min(...lostAt) };
    });
  };

  const entries = (): Entry[] =>
    [...served, ...[...held.values()].map((h) => ({ ...h.entry, folded: h.text }))].sort(compare);

  return {
    sync(all: Input, now: number) {
      // An entry's key and routes depend on this station's ID, so what names a station waits for it.
      const placed = (x: { station?: string }) => thisStation.value !== '' || !x.station;
      const next = { items: all.items.filter(placed), ships: all.ships.filter(placed), offline: all.offline };
      const open = new Set(next.items.map((it) => itemKey(it, it.id)));
      for (const key of answered) if (!open.has(key)) answered.delete(key);
      const ships = new Map(next.ships.map((s) => [shipKey(s), s]));
      // A needs-you stop whose ship, or crew boat, went back to underway (or for a boat, idle) folds; any other way out is silent.
      // A ship that needed you itself folds when the wire turns to underway or to needs_you/crew.
      for (const e of served) {
        if ((e.type !== 'stop' && e.type !== 'standing_by') || held.has(e.key)) continue;
        const ship = ships.get(shipKey(e));
        const sailing = ship !== undefined && isRunning(ship);
        // A boat is answered whatever its ship's status, bar a ship that is sailing off or gone.
        const back = e.crew
          ? ship !== undefined && ship.status !== 'sailing_off' && isBack(ship.crew?.find((c) => c.name === e.crew!.name))
          : sailing && (e.type === 'standing_by' ? ship!.status === 'underway' : !needsYou(ship!) && !standingBy(ship!));
        if (back) held.set(e.key, { entry: e, text: 'Back underway', until: now + HOLD_MS });
      }
      const stillLost = new Set(next.ships.filter((s) => s.status === 'lost').map(lostKey));
      // A new loss takes the folded line's place.
      for (const key of stillLost) held.delete(key);
      for (const e of served) {
        // An offline station's entry goes without a word: nothing was done about its ships.
        if (e.type !== 'lost' || held.has(e.key) || stillLost.has(e.key) || Object.hasOwn(next.offline ?? {}, e.station ?? '')) continue;
        held.set(e.key, { entry: e, text: 'None left', until: now + HOLD_MS });
      }
      const live = new Set<string>();
      for (const s of next.ships) {
        const mk = mergeKey(s);
        if (readyToMerge(s)) {
          if (s.ready_seen) seenMerge.set(mk, { mooredAt: s.moored_at ?? '', polledAt: s.polled_at ?? '' });
          if (!mergeFirstSeen.has(mk)) mergeFirstSeen.set(mk, now);
        } else {
          mergeFirstSeen.delete(mk);
          merged.delete(mk);
        }
        const rk = rereviewKey(s);
        if (needsReReview(s)) {
          if (reReviewed.has(rk) && reReviewed.get(rk) !== (s.moored_at ?? '')) reReviewed.delete(rk);
          if (!reviewFirstSeen.has(rk)) reviewFirstSeen.set(rk, now);
        } else {
          reviewFirstSeen.delete(rk);
          reReviewed.delete(rk);
        }
        const key = stopKey(s);
        if ((needsYou(s) || standingBy(s)) && !stopFirstSeen.has(key)) stopFirstSeen.set(key, now);
        if (!needsYou(s) && !standingBy(s)) stopFirstSeen.delete(key);
        for (const c of waiting(s)) {
          const ck = crewKey(s, c.name);
          live.add(ck);
          if (!crewSince.has(ck)) crewSince.set(ck, Date.parse(c.last_activity ?? '') || Date.parse(c.launched ?? '') || now);
        }
      }
      for (const mk of [...mergeFirstSeen.keys()]) if (!ships.has(mk.slice('merge:'.length))) mergeFirstSeen.delete(mk);
      for (const mk of merged) if (!ships.has(mk.slice('merge:'.length))) merged.delete(mk);
      for (const mk of [...seenMerge.keys()]) if (!ships.has(mk.slice('merge:'.length))) seenMerge.delete(mk);
      for (const rk of [...reviewFirstSeen.keys()]) if (!ships.has(rk.slice('rereview:'.length))) reviewFirstSeen.delete(rk);
      for (const rk of reReviewed.keys()) if (!ships.has(rk.slice('rereview:'.length))) reReviewed.delete(rk);
      for (const ck of crewSince.keys()) if (!live.has(ck)) crewSince.delete(ck);
      input = next;
      served = merge();
    },

    // `known` covers an answer whose push left the queue before its response came back.
    fold(key: string, text: string, now: number, known?: Entry) {
      const entry = entries().find((e) => e.key === key) ?? known;
      if (!entry || held.has(key)) return;
      if (entry.type === 'item') answered.add(key);
      if (entry.type === 'merge') merged.add(key);
      if (entry.type === 'rereview') reReviewed.set(key, entry.ship?.moored_at ?? '');
      held.set(key, { entry: { ...entry, folded: null }, text, until: now + HOLD_MS });
      served = merge();
    },

    tick(now: number): boolean {
      const due = [...held].filter(([, h]) => h.until <= now);
      if (due.length === 0) return false;
      for (const [key] of due) held.delete(key);
      served = merge(); // a ship that asked again during its hold is back
      return true;
    },

    entries,
  };
}

export type InboxQueue = ReturnType<typeof createInboxQueue>;

// One queue for the whole shell, so a fold from any surface shows on every other.
const shared = createInboxQueue();
export const sharedInboxQueue = (): InboxQueue => shared;
