import { clockTime } from './chat';
import { stationName } from './stations';

export interface OfflineFacts {
  station: string;
  since: string;
  drops: number;
  back?: string;
}

const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

// An earlier day names its date so a clock alone never reads as today.
const stamp = (iso: string, now: Date) => {
  const day = sameDay(new Date(iso), now) ? '' : `${new Date(iso).toLocaleDateString([], { month: 'short', day: 'numeric' })} `;
  return day + clockTime(iso);
};

/** The one Inbox line a station's drops make, in plain text, read from its facts. */
export function offlineLine(f: OfflineFacts, now: Date): string {
  const name = stationName(f.station);
  if (f.back) return `${name} was offline ${stamp(f.since, now)}–${clockTime(f.back)}`;
  if (f.drops > 1) return `${name} went offline · ${f.drops} times since ${stamp(f.since, now)}`;
  return `${name} went offline`;
}
