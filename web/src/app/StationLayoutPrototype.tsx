// PROTOTYPE: throwaway layouts for ships from several stations. Lives only on a prototype/ branch; never merge.
// Four arrangements of the Ships list and the Inbox, switchable with ?variant=A|B|C|D on /app/ under npm run dev.
// The station label itself is fixed at variant B of the label prototype (the glyph pill).
import type { ComponentChildren } from 'preact';
import { useVariant } from './PrototypeSwitcher';
import { stationOf, type Station } from './StationLabelPrototype';
import './StationLabelPrototype.css';

export const LAYOUT_VARIANTS = [
  { key: 'A', name: 'One merged list, pill on every row' },
  { key: 'B', name: 'A section per station' },
  { key: 'C', name: 'Station sub-groups inside each status' },
  { key: 'D', name: 'Merged list with station filter chips' },
];

export const useLayout = () => useVariant(LAYOUT_VARIANTS.map((v) => v.key))[0];

/** Stations in the order every variant lists them: home, then by name, unreachable last. */
export function stationsOf<T>(items: T[], session: (t: T) => string): { station: Station; items: T[] }[] {
  const by = new Map<string, { station: Station; items: T[] }>();
  for (const it of items) {
    const s = stationOf(session(it));
    if (!by.has(s.name)) by.set(s.name, { station: s, items: [] });
    by.get(s.name)!.items.push(it);
  }
  const rank = (s: Station) => (s.home ? 0 : s.reachable ? 1 : 2);
  return [...by.values()].sort((a, b) => rank(a.station) - rank(b.station) || a.station.name.localeCompare(b.station.name));
}

export function Glyph() {
  return (
    <svg class="st-glyph" viewBox="0 0 16 16" aria-hidden="true">
      <rect x="2" y="3" width="12" height="8" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.4" />
      <path d="M5.5 13.5h5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
    </svg>
  );
}

/** Variant B's top-level section heading. */
export function StationSection({ station, count, children }: { station: Station; count: number; children: ComponentChildren }) {
  const off = !station.reachable;
  return (
    <section class={`sl-section${off ? ' st-row-off' : ''}`}>
      <h2 class={`sl-section-head${off ? ' sl-off' : ''}`}>
        <Glyph />
        <span>{station.name}</span>
        {station.home ? <span class="sl-home">home</span> : null}
        <span class="count">{count}</span>
        {off ? <span class="sl-offline">offline · seen {station.seen}</span> : null}
      </h2>
      {children}
    </section>
  );
}

/** Variant C's sub-heading inside a status group, styled like a repo group's head. */
export function StationSubhead({ station, count }: { station: Station; count: number }) {
  const off = !station.reachable;
  return (
    <div class={`sl-sub${off ? ' sl-off' : ''}`}>
      <Glyph />
      <span>{station.name}</span> <span class="count">{count}</span>
      {off ? <span class="sl-offline">offline</span> : null}
    </div>
  );
}

const pickedStation = () => new URLSearchParams(location.search).get('station') ?? '';

/** Variant D's filter: All, then one chip per station with its count. */
export function useStationFilter<T>(items: T[], session: (t: T) => string): { chips: ComponentChildren; keep: (t: T) => boolean; all: boolean } {
  const picked = pickedStation();
  const stations = stationsOf(items, session);
  const set = (name: string) => {
    const u = new URL(location.href);
    if (name) u.searchParams.set('station', name);
    else u.searchParams.delete('station');
    history.replaceState(history.state, '', u);
    window.dispatchEvent(new Event('prototype-variant'));
  };
  const chips = (
    <div class="sl-chips" role="group" aria-label="Station">
      <button type="button" class="sl-chip" aria-pressed={!picked} onClick={() => set('')}>
        All <span class="count">{items.length}</span>
      </button>
      {stations.map(({ station, items: its }) => (
        <button type="button" key={station.name} class={`sl-chip${station.reachable ? '' : ' sl-off'}`} aria-pressed={picked === station.name} onClick={() => set(station.name)}>
          <Glyph />
          {station.name} <span class="count">{its.length}</span>
          {station.reachable ? null : <span class="sl-offline">offline</span>}
        </button>
      ))}
    </div>
  );
  return { chips, keep: (t) => !picked || stationOf(session(t)).name === picked, all: !picked };
}
