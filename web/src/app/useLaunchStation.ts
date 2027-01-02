import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { fetchLaunchView, fetchStations, type Fleet, type LaunchView, type StationFleet, type StationsView } from './api';
import { fleetAddress, isLocalFleet } from './fleetAddress';
import { homeStation } from './fleets';
import { thisStation } from './shipAddress';
import { lacks, LAUNCH_NEEDS_UPDATE, loadStations } from './stations';
import { thisCap, thisOne } from './platform';

const OTHER_LINKS = 'All fleets linked';
export const NO_FLEET = 'No fleet there can launch';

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
  const open = s.fleets.filter((f) => linked !== null || !inALink(view, station, f.key));
  if (s.fleets.length && !open.length) return OTHER_LINKS;
  // A fleet that doesn't say may be able to.
  return open.length && open.every((f) => f.can_launch === false) ? NO_FLEET : '';
}

// With no link: a fleet sharing an owner with the launching one, else the only one that can launch.
function preselect(fleets: StationFleet[], owners: string[]): string {
  const mine = new Set(owners.map((o) => o.toLowerCase()));
  const shared = fleets.find((f) => f.owners.some((o) => mine.has(o.toLowerCase())));
  return shared?.key ?? (fleets.length === 1 ? fleets[0]!.key : '');
}

/** `message` after the station's name, unless the relay already opened with it. */
export const namedBy = (name: string, message: string) => (message.startsWith(`${name}:`) || message.startsWith(`${name} `) ? message : `${name}: ${message}`);

const lowerFirst = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

// Why a station can't be used, as the line under the picker says it.
function cantUse(who: string, why: string) {
  const said = why === 'offline' ? 'is offline' : `can't launch: ${why}`;
  return `${who} ${said}. Pick a station to launch.`;
}

// A sheet can name another computer before anything else has read the stations.
export function useStationNames(elsewhere: string | undefined) {
  useEffect(() => {
    if (elsewhere) void loadStations();
  }, [elsewhere]);
}

/** The launch view of `station`, empty for this one; nothing is read while it is undefined. */
export function useStationView(station: string | undefined) {
  const [read, setRead] = useState<{ station: string; view: LaunchView } | null>(null);
  useEffect(() => {
    if (station === undefined) return;
    let live = true;
    void fetchLaunchView(station).then((r) => live && r.ok && setRead({ station, view: r.data }));
    return () => {
      live = false;
    };
  }, [station]);
  return read && read.station === station ? read.view : undefined;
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
  // The line for a tapped station that turned out unusable.
  const [turnedBack, setTurnedBack] = useState('');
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
      line = cantUse(`${s.name}, the home station,`, why);
    } else target = home;
  }

  const switchTo = useCallback((id: string | null) => {
    switched.current();
    setFar(null);
    setTurnedBack('');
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
      // Nothing is reset here, so what was typed stays until the next pick.
      setTurnedBack(cantUse(name, why));
      setChosen(null);
    };
    const noFleet = (fleets: StationFleet[]) => {
      const reason = fleets.find((f) => f.reason)?.reason;
      refuse(reason ?? NO_FLEET, lowerFirst(reason ?? NO_FLEET));
    };
    void fetchLaunchView(chosen).then((r) => {
      if (!live) return;
      // The card is already titled with the name, so offline reads as it does before the sheet's pick.
      if (!r.ok) return r.error === `${name} is offline` ? refuse('Offline', 'offline') : refuse(namedBy(name, r.error), r.error);
      const linked = linkedFleet(view, fleet.key, chosen);
      if (linked !== null) {
        if (r.data.fleets.every((f) => f.can_launch === false)) return noFleet(r.data.fleets);
        return setFar({ id: chosen, view: r.data, fleet: r.data.fleets.some((f) => f.key === linked) ? linked : '' });
      }
      const free = r.data.fleets.filter((f) => !inALink(view, chosen, f.key));
      const usable = free.filter((f) => f.can_launch !== false);
      if (usable.length === 0) {
        return !free.length && r.data.fleets.length ? refuse(OTHER_LINKS, OTHER_LINKS.toLowerCase()) : noFleet(free);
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
      cant: there && (there.can_launch === false || !there.docks.length) ? there.reason || "That fleet can't launch" : '',
      id: chosen,
      name: view.stations.find((s) => s.id === chosen)!.name,
      view: read?.view,
      fleet: read?.fleet ?? '',
      docks: there?.docks ?? [],
      // A link's own fleet stays listed even when it can't launch, so the sheet says why.
      offered: (read?.view.fleets ?? []).filter((f) => f.key === linked || (f.can_launch !== false && (linked !== null || !inALink(view, chosen, f.key)))),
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
    line: chosen === null ? turnedBack || line : '',
    // Nothing is read or launched here while the list is unread or the pick has yet to move to the home station.
    blocked: chosen === null || (!tapped.current && target !== chosen),
  };
}
