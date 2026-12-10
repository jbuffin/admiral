import { clockTime } from './chat';
import { listedStationName } from './stations';

export interface OfflineFacts {
  station: string;
  since: string;
  drops: number;
  back?: string;
  /** The name the server saw on the last drop, for a station this one no longer lists. */
  name?: string;
}

/** The facts of a well-formed offline line, or undefined for anything else. */
export function offlineFactsOf(raw: unknown): OfflineFacts | undefined {
  if (typeof raw !== 'object' || raw === null) return undefined;
  const f = raw as Record<string, unknown>;
  const timeOk = (v: unknown) => typeof v === 'string';
  if (typeof f.station !== 'string' || !timeOk(f.since) || typeof f.drops !== 'number' || !Number.isFinite(f.drops)) return undefined;
  if (f.back !== undefined && !timeOk(f.back)) return undefined;
  if (f.name !== undefined && typeof f.name !== 'string') return undefined;
  return { station: f.station, since: f.since as string, drops: f.drops, ...(f.back === undefined ? {} : { back: f.back as string }), ...(f.name === undefined ? {} : { name: f.name }) };
}

const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

// An earlier day names its date so a clock alone never reads as today.
const stamp = (iso: string, than: Date) => {
  const day = sameDay(new Date(iso), than) ? '' : `${new Date(iso).toLocaleDateString([], { month: 'short', day: 'numeric' })} `;
  return day + clockTime(iso);
};

/** The one Inbox line a station's drops make, in plain text, read from its facts. */
export function offlineLine(f: OfflineFacts, now: Date): string {
  const name = listedStationName(f.station) ?? f.name ?? f.station.slice(0, 6);
  // A range across midnight names the day it came back too.
  if (f.back) return `${name} was offline ${stamp(f.since, now)}–${stamp(f.back, new Date(f.since))}`;
  if (f.drops > 1) return `${name} went offline · ${f.drops} times since ${stamp(f.since, now)}`;
  return `${name} went offline`;
}
