import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { fetchLaunchView, fetchStations, type Fleet, type LaunchView, type StationFleet, type StationsView } from './api';
import { fleetAddress, isLocalFleet } from './fleetAddress';
import { homeStation } from './fleets';
import { thisStation } from './shipAddress';
import { lacks, LAUNCH_NEEDS_UPDATE } from './stations';
import { thisCap, thisOne } from './platform';

const OTHER_LINKS = 'All fleets linked';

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
  if (lacks(s.missing, 'launchHere')) return LAUNCH_NEEDS_UPDATE;
  const linked = linkedFleet(view, fleet, station);
  if (linked === '') return 'Not linked there';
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

// Why the home station can't be used, as the line under the picker says it.
function homeLine(name: string, why: string) {
  const said = why === 'offline' ? 'is offline' : `can't launch: ${why}`;
  return `${name}, the home station, ${said}. Pick a station to launch.`;
}

export function useStationResources(station: string | undefined) {
  const [resources, setResources] = useState<LaunchView['resources']>([]);
  useEffect(() => {
    if (!station) return;
    let live = true;
    void fetchLaunchView(station).then((r) => live && r.ok && setResources(r.data.resources ?? []));
    return () => {
      live = false;
    };
  }, [station]);
  return resources;
}

/** The station a hand or order launch goes to, the home station until a tap; `onSwitch` runs before the station or its fleet changes. */
export function useLaunchStation(fleet: Fleet, offered: boolean, onSwitch: () => void) {
  // Undefined until the stations list answers, null when it fails.
  const [list, setList] = useState<StationsView | null | undefined>(undefined);
  const view = list?.stations.length ? list : null;
  // Null when the home station can't be used: nothing is picked, and nothing falls back.
  const [chosen, setChosen] = useState<string | null>('');
  const tapped = useRef(false);
  const [far, setFar] = useState<{ id: string; view: LaunchView; fleet: string } | null>(null);
  // Stations whose launch view ruled them out, with why.
  const [failed, setFailed] = useState<Record<string, string>>({});
  const [refused, setRefused] = useState<Record<string, string>>({});
  const switched = useRef(onSwitch);
  switched.current = onSwitch;

  useEffect(() => {
    if (!offered) return;
    let live = true;
    void fetchStations().then((r) => {
      if (live) setList(r.ok ? r.data : null);
    });
    return () => {
      live = false;
    };
  }, [offered]);

  const home = homeStation.value;
  const elsewhere = offered && isLocalFleet(fleetAddress(fleet)) && !!home && home !== (list?.self.id ?? thisStation.value);
  // Where the home value puts the pick, undefined while the stations list is still unread.
  let target: string | null | undefined = '';
  let line = '';
  if (elsewhere) {
    const s = view?.stations.find((x) => x.id === home);
    const why = s ? greyed(view!, fleet.key, home).toLowerCase() || refused[home] : undefined;
    if (list === undefined) target = undefined;
    else if (!view) {
      target = null;
      line = `The stations couldn't be read, so the home station can't be checked. Pick ${thisCap()} to launch here.`;
    } else if (!s) {
      target = null;
      line = `The home station isn't one ${thisOne()} knows. Pick a station to launch.`;
    } else if (why) {
      target = null;
      line = homeLine(s.name, why);
    } else target = home;
  }

  const switchTo = useCallback((id: string | null) => {
    switched.current();
    setFar(null);
    setChosen(id);
  }, []);
  // A layout effect, so Launch is never drawn enabled for a station the home value has moved off.
  useLayoutEffect(() => {
    if (!tapped.current && target !== undefined && target !== chosen) switchTo(target);
  }, [target, chosen, switchTo]);
  const choose = (id: string) => {
    tapped.current = true;
    if (id !== chosen) switchTo(id);
  };

  // Read through a ref: a refreshed fleet must not read the station again over the engineer's pick.
  const now = useRef({ view, fleet });
  now.current = { view, fleet };
  useEffect(() => {
    const { view, fleet } = now.current;
    if (!chosen || !view) return;
    let live = true;
    const name = view.stations.find((s) => s.id === chosen)!.name;
    const refuse = (card: string, why = card) => {
      setFailed((cur) => ({ ...cur, [chosen]: card }));
      if (!tapped.current) return setRefused((cur) => ({ ...cur, [chosen]: why }));
      switched.current();
      setChosen('');
    };
    void fetchLaunchView(chosen).then((r) => {
      if (!live) return;
      // The card is already titled with the name, so offline reads as it does before the sheet's pick.
      if (!r.ok) return r.error === `${name} is offline` ? refuse('Offline', 'offline') : refuse(namedBy(name, r.error), r.error);
      const linked = linkedFleet(view, fleet.key, chosen);
      if (linked !== null) return setFar({ id: chosen, view: r.data, fleet: r.data.fleets.some((f) => f.key === linked) ? linked : '' });
      const free = r.data.fleets.filter((f) => !inALink(view, chosen, f.key));
      const usable = free.filter((f) => f.can_launch);
      if (usable.length === 0) {
        const reason = free.find((f) => f.reason)?.reason;
        if (reason) return refuse(reason, reason.charAt(0).toLowerCase() + reason.slice(1));
        return !free.length && r.data.fleets.length ? refuse(OTHER_LINKS, OTHER_LINKS.toLowerCase()) : refuse("Can't launch", 'no fleet there can launch');
      }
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

  return {
    view,
    away: away(),
    failed,
    choose,
    chooseFleet,
    chosen,
    home: elsewhere ? home : undefined,
    // The picker also shows with no list read when that leaves the home station unchecked.
    picker: !!view || (list !== undefined && (elsewhere || tapped.current)),
    line: chosen === null ? line : '',
    // Nothing is read or launched here while the list is unread or the pick has yet to move to the home station.
    blocked: chosen === null || (!tapped.current && target !== chosen),
  };
}
