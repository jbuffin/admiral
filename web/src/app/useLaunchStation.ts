import { useEffect, useRef, useState } from 'preact/hooks';
import { fetchLaunchView, fetchStations, type Fleet, type LaunchView, type StationFleet, type StationsView } from './api';

const OTHER_LINKS = 'Every fleet there is in another link; edit the links in Settings';

/** The fleet on `station` that a link joins with this station's `fleet`: `null` with no link holding it, `''` when that link has no fleet there. */
export function linkedFleet(view: StationsView, fleet: string, station: string): string | null {
  const link = view.links.find((l) => l.fleets.some((f) => f.station === view.self.id && f.fleet === fleet));
  return link ? (link.fleets.find((f) => f.station === station)?.fleet ?? '') : null;
}

const inALink = (view: StationsView, station: string, fleet: string) => view.links.some((l) => l.fleets.some((f) => f.station === station && f.fleet === fleet));

/** Why a station can't be chosen, from the stations list alone; empty when it can. */
export function greyed(view: StationsView, fleet: string, station: string): string {
  const s = view.stations.find((x) => x.id === station)!;
  if (!s.online) return 'Offline';
  const linked = linkedFleet(view, fleet, station);
  if (linked === '') return 'This fleet is linked elsewhere; edit the links in Settings';
  return linked === null && s.fleets.length > 0 && s.fleets.every((f) => inALink(view, station, f.key)) ? OTHER_LINKS : '';
}

// With no link: a fleet sharing an owner with the launching one, else the only one that can launch.
function preselect(fleets: StationFleet[], owners: string[]): string {
  const mine = new Set(owners.map((o) => o.toLowerCase()));
  const shared = fleets.find((f) => f.owners.some((o) => mine.has(o.toLowerCase())));
  return shared?.key ?? (fleets.length === 1 ? fleets[0]!.key : '');
}

/** `message` after the station's name, unless the relay already opened with it. */
export const namedBy = (name: string, message: string) => (message.startsWith(`${name}:`) || message.startsWith(`${name} `) ? message : `${name}: ${message}`);

/** The station a hand launch goes to; `onSwitch` runs before the station or its fleet changes. */
export function useLaunchStation(fleet: Fleet, hand: boolean, onSwitch: () => void) {
  const [view, setView] = useState<StationsView | null>(null);
  const [chosen, setChosen] = useState('');
  const [far, setFar] = useState<{ id: string; view: LaunchView; fleet: string } | null>(null);
  // Stations whose launch view ruled them out, with why.
  const [failed, setFailed] = useState<Record<string, string>>({});
  const switched = useRef(onSwitch);
  switched.current = onSwitch;

  useEffect(() => {
    if (!hand) return;
    let live = true;
    void fetchStations().then((r) => {
      if (live && r.ok && r.data.stations.length > 0) setView(r.data);
    });
    return () => {
      live = false;
    };
  }, [hand]);

  const choose = (id: string) => {
    if (id === chosen) return;
    switched.current();
    setFar(null);
    setChosen(id);
  };

  // Read through a ref: a refreshed fleet must not read the station again over the engineer's pick.
  const now = useRef({ view, fleet });
  now.current = { view, fleet };
  useEffect(() => {
    const { view, fleet } = now.current;
    if (!chosen || !view) return;
    let live = true;
    const name = view.stations.find((s) => s.id === chosen)!.name;
    const refuse = (why: string) => {
      setFailed((cur) => ({ ...cur, [chosen]: why }));
      switched.current();
      setChosen('');
    };
    void fetchLaunchView(chosen).then((r) => {
      if (!live) return;
      // The card is already titled with the name, so offline reads as it does before the sheet's pick.
      if (!r.ok) return refuse(r.error === `${name} is offline` ? 'Offline' : namedBy(name, r.error));
      const linked = linkedFleet(view, fleet.key, chosen);
      if (linked !== null) return setFar({ id: chosen, view: r.data, fleet: r.data.fleets.some((f) => f.key === linked) ? linked : '' });
      const free = r.data.fleets.filter((f) => !inALink(view, chosen, f.key));
      const usable = free.filter((f) => f.can_launch);
      if (usable.length === 0) return refuse(free.find((f) => f.reason)?.reason ?? (!free.length && r.data.fleets.length ? OTHER_LINKS : 'No fleet there can launch'));
      setFar({ id: chosen, view: r.data, fleet: preselect(usable, fleet.owners ?? []) });
    });
    return () => {
      live = false;
    };
  }, [chosen]);

  const away = () => {
    if (!chosen || !view) return null;
    const read = far?.id === chosen ? far : null;
    const linked = linkedFleet(view, fleet.key, chosen);
    const there = read?.view.fleets.find((f) => f.key === read.fleet);
    return {
      cant: there && (!there.can_launch || !there.docks.length) ? there.reason || "That fleet can't launch" : '',
      id: chosen,
      name: view.stations.find((s) => s.id === chosen)!.name,
      view: read?.view,
      fleet: read?.fleet ?? '',
      docks: there?.docks ?? [],
      // A link's own fleet stays listed even when it can't launch, so the sheet says why.
      offered: (read?.view.fleets ?? []).filter((f) => f.key === linked || (f.can_launch && (linked !== null || !inALink(view, chosen, f.key)))),
      linked: linked !== null,
    };
  };

  const chooseFleet = (key: string) => {
    switched.current();
    setFar((cur) => cur && { ...cur, fleet: key });
  };

  return { view, away: away(), failed, choose, chooseFleet };
}
