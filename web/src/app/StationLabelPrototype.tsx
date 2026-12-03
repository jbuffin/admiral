// PROTOTYPE: throwaway station label variants. Lives only on a prototype/ branch; never merge.
// Three variants of the label that says which station a ship runs on, switchable with ?variant=A|B|C on any /app/ page under npm run dev.
// Ships get a stub station from a hash of their session: Mac Studio (home, the one you opened), MacBook Pro, and Mac mini (unreachable).
import { useVariant } from './PrototypeSwitcher';
import './StationLabelPrototype.css';

export const LABEL_VARIANTS = [
  { key: 'A', name: 'Muted text where the meta already sits' },
  { key: 'B', name: 'Glyph pill after the name' },
  { key: 'C', name: 'Monogram beside the flag' },
];

export type Station = { name: string; mono: string; home: boolean; reachable: boolean; seen?: string };
const STATIONS: Station[] = [
  { name: 'Mac Studio', mono: 'MS', home: true, reachable: true },
  { name: 'MacBook Pro', mono: 'MB', home: false, reachable: true },
  { name: 'Mac Studio', mono: 'MS', home: true, reachable: true },
  { name: 'Mac mini', mono: 'MM', home: false, reachable: false, seen: '14 min ago' },
];

export function stationOf(session: string): Station {
  let h = 0;
  for (const c of session) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return STATIONS[h % STATIONS.length]!;
}

export type At = 'row-flag' | 'row-name' | 'row-side' | 'head' | 'head-sub' | 'inbox-flag' | 'inbox-name' | 'inbox-fleet' | 'camp' | 'chip';

const PLACES: Record<string, At[]> = {
  A: ['row-side', 'head-sub', 'inbox-fleet', 'camp'],
  B: ['row-name', 'head', 'inbox-name', 'camp'],
  C: ['row-flag', 'head', 'inbox-flag', 'camp'],
};

function Glyph() {
  return (
    <svg class="st-glyph" viewBox="0 0 16 16" aria-hidden="true">
      <rect x="2" y="3" width="12" height="8" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.4" />
      <path d="M5.5 13.5h5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
    </svg>
  );
}

export function StationTag({ session, at }: { session: string; at: At }) {
  // The label is decided (pill, variant B); the layout prototype decides only whether rows still need it.
  const [layout] = useVariant(['A', 'B', 'C', 'D']);
  const v: string = 'B';
  const q = new URLSearchParams(location.search);
  if (q.get('stations') === '1') return null;
  if ((layout === 'B' || layout === 'C') && (at === 'row-name' || at === 'inbox-name')) return null;
  if (layout === 'D' && q.get('station') && (at === 'row-name' || at === 'inbox-name')) return null;
  if (!PLACES[v]!.includes(at)) return null;
  const s = stationOf(session);
  const off = !s.reachable;
  const tip = off ? `${s.name} · unreachable, seen ${s.seen}` : `Runs on ${s.name}`;
  if (v === 'A') {
    const text = off ? `${s.name} · unreachable` : s.name;
    if (at === 'head-sub') return <span class={`st-a st-a-head${off ? ' st-off' : ''}`} title={tip}>on {text}</span>;
    if (at === 'camp' || at === 'inbox-fleet') return <span class={`st-a${off ? ' st-off' : ''}`} title={tip}> · {text}</span>;
    return <span class={`st-a${off ? ' st-off' : ''}`} title={tip}>{text}</span>;
  }
  if (v === 'B') {
    return (
      <span class={`st-b${off ? ' st-off' : ''}${at === 'head' ? ' st-b-head' : ''}`} title={tip}>
        <Glyph />
        {s.name}
        {off ? <span class="st-b-off">offline</span> : null}
      </span>
    );
  }
  return (
    <span class={`st-c-wrap${at === 'head' ? ' st-c-head' : ''}`} title={tip}>
      <span class={`st-c${off ? ' st-off' : ''}`} aria-label={tip}>{s.mono}</span>
      {at === 'head' ? <span class={`st-c-name${off ? ' st-off' : ''}`}>{off ? `${s.name} · unreachable` : s.name}</span> : null}
    </span>
  );
}

/** Dims a row whose ship sits on an unreachable station, in every variant. */
export const offClass = (session: string) => (stationOf(session).reachable ? '' : ' st-row-off');
