import { computed, effect, signal } from '@preact/signals';
import { call, type StationStatus } from './api';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, offlineStation, onShipsMessage, onShipsOpen, paired, ships } from './shipsLink';

interface Station {
  id: string;
  name: string;
}

/** A paired station as the list last told it. */
export type ListedStation = Pick<StationStatus, 'id' | 'name' | 'online' | 'missing' | 'fleets'>;

const known = signal<{ names: Map<string, string>; others: ListedStation[] }>({ names: new Map(), others: [] });
/** Whether the list has been read or has failed to be; until then a station's fleet may still turn up. */
export const stationsSettled = signal(false);
let loadSeq = 0;
// A station dropped from the list keeps its name for what is still open from it.
const lastNames = new Map<string, string>();

export const pairedStations = computed(() => known.value.others);

/** Loads the paired stations with their fleets, and the names the station pill shows. */
export async function loadStations(): Promise<void> {
  const mine = ++loadSeq;
  const r = await call<{ self?: Station; stations?: Partial<ListedStation>[] }>('GET', '/stations');
  if (mine !== loadSeq) return;
  if (r.ok) {
    const others = (r.data.stations ?? []).map((s) => ({ id: s.id ?? '', name: s.name ?? '', online: s.online ?? true, missing: s.missing ?? [], fleets: s.fleets ?? [] }));
    const all = r.data.self ? [r.data.self, ...others] : others;
    for (const s of all) lastNames.set(s.id, s.name);
    known.value = { names: new Map(all.map((s) => [s.id, s.name])), others };
  }
  stationsSettled.value = true;
}

export const hasPairedStation = (): boolean => known.value.others.length > 0;

/** The name this station has listed for a station, or undefined for one it has never listed. */
export const listedStationName = (id: string): string | undefined => known.value.names.get(id) ?? lastNames.get(id);

export const stationName = (id: string): string => listedStationName(id) ?? id.slice(0, 6);

/** Why a control that only a station itself can use is off elsewhere. */
export const onlyOn = (station: string): string => `Only on ${stationName(station)} itself`;

export const needsUpdateReason = (name: string): string => `${name} needs an update for this`;

/** The station capability each gated feature needs; launching here and relayed actions are keyed to a chosen marker, not a dependency the relay code checks. */
export const stationCapabilityFor = {
  openFleet: 'fleet-relay',
  launchHere: 'fleet-relay',
  relayedAction: 'fleet-relay',
  mergeMethod: 'merge-method',
  chatTerminal: 'fleet-chat-bridge',
  stationUpdate: 'station-update',
  missions: 'missions',
} as const;

export type StationFeature = keyof typeof stationCapabilityFor;

/** The readable name of each station capability a person is told about; a capability not listed is left out of what is shown. */
const capabilityLabels: Record<string, string> = {
  'fleet-relay': 'Fleet relay',
  'station-status': 'Station status',
  'station-groups': 'Station groups',
  'fleet-links': 'Fleet links',
  'merge-method': 'Merge method',
  'station-remove': 'Station removal',
  'fleet-chat-bridge': 'AdmiralBot terminal',
  missions: 'Missions',
  'station-update': 'Station update',
};

/** What a station lacks, as readable labels: names without a label, and station-load (a build that reads no load lacks it for good), are left out. */
export const missingLabels = (missing: string[]): string[] => missing.flatMap((c) => (capabilityLabels[c] ? [capabilityLabels[c]!] : []));

/** An online station whose build lacks what `feature` needs. */
export const needsUpdate = (id: string, feature: StationFeature = 'relayedAction'): boolean =>
  known.value.others.some((s) => s.id === id && s.online && lacks(s.missing, feature));

/** Whether a missing list holds what `feature` needs. */
export const lacks = (missing: string[], feature: StationFeature): boolean => missing.includes(stationCapabilityFor[feature]);

/** The line that says a station is offline, wherever its ships or items are shown. */
export const offlineReason = (station: string): string => `${stationName(station)} is offline`;

/** Why a relayed action on this station's ship or Inbox item is off: the station is offline, or online and lacks what relaying needs. */
export const relayReason = (station: string | undefined): string | undefined =>
  station && offlineStation(station) ? offlineReason(station) : station && needsUpdate(station, 'relayedAction') ? needsUpdateReason(stationName(station)) : undefined;

/** Why AdmiralBot's terminal on this station's fleet is off: the station is offline, or lacks the chat bridge. */
export const chatTerminalReason = (station: string | undefined): string | undefined =>
  station && offlineStation(station) ? offlineReason(station) : station && needsUpdate(station, 'chatTerminal') ? needsUpdateReason(stationName(station)) : undefined;

export const LAUNCH_NEEDS_UPDATE = 'Update Admiral to launch here';

/** What follows "offline": why, else when the station was last seen. */
export function offlineDetail({ seen, reason }: { seen?: string; reason?: string }): string {
  if (reason) return reason;
  // Go's zero time parses to before 1970.
  const at = seen ? Date.parse(seen) : 0;
  return at > 0 ? `seen ${ago(Date.now() - at)}` : 'never seen';
}

/** How long ago, in the words offline copy uses; the app's other times stay compact. */
function ago(ms: number): string {
  const min = Math.floor(ms / 60_000);
  if (min < 1) return 'just now';
  if (min < 60) return `${min} min ago`;
  const hours = Math.floor(min / 60);
  return hours < 24 ? `${hours} h ago` : `${Math.floor(hours / 24)} d ago`;
}

/** The other stations of these ships or items that the loaded list does not name, as one comparable string. */
const unlistedStations = (list: { station?: string }[]): string =>
  [...new Set(list.flatMap((s) => (s.station && s.station !== thisStation.value && !known.value.names.has(s.station) ? [s.station] : [])))].sort().join(',');

/** Reads this station's ID now, and on each socket open while it is still unknown. */
export function watchStation(onOpen: (fn: () => void) => () => void = onShipsOpen): () => void {
  void loadStation();
  return onOpen(() => {
    if (!thisStation.peek()) void loadStation();
  });
}

/** The listed stations that are no longer paired, as one comparable string. */
const leftStations = (ids: string[] | null): string => (ids ? known.value.others.flatMap((s) => (ids.includes(s.id) ? [] : [s.id])).sort().join(',') : '');

/** Loads the list now, on each socket open, when the server says it changed, when a listed station stops being paired, and when the ships or the Inbox items show a station it doesn't name. */
export function watchStations(): () => void {
  void loadStations();
  // A restarted server counts from the start again, so the revision is forgotten with the socket.
  let rev: number | undefined;
  const offOpen = onShipsOpen(() => {
    rev = undefined;
    void loadStations();
  });
  const offMessage = onShipsMessage((msg) => {
    if (msg.type !== 'ships' || msg.stations_rev === undefined || msg.stations_rev === rev) return;
    rev = msg.stations_rev;
    void loadStations();
  });
  const unlisted = computed(() => unlistedStations([...ships.value, ...inboxItems.value]));
  // A computed notifies only on a new value, so a station that stays unlisted is asked for once.
  let seen = unlisted.peek();
  const dispose = effect(() => {
    const next = unlisted.value;
    if (next && next !== seen) void loadStations();
    seen = next;
  });
  const left = computed(() => leftStations(paired.value));
  const disposeLeft = effect(() => {
    if (left.value) void loadStations();
  });
  return () => {
    offOpen();
    offMessage();
    dispose();
    disposeLeft();
  };
}
