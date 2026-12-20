import { computed, effect, signal, untracked } from '@preact/signals';
import { call, fetchCampaigns, followCampaign } from './api';
import type { Campaign } from './campaign';
import { activeFleetAddress, rememberFleet } from './fleets';
import { onStation, refIn, type FleetAddress } from './fleetAddress';
import { campaignPath, go } from './router';
import { otherStation } from './shipAddress';
import { offlineStation, ships } from './shipsLink';
import { needsUpdateReason, stationName } from './stations';

export const campaignList = signal<Campaign[]>([]);
// Other stations whose campaigns have been read, so an unread list isn't called empty.
export const campaignsReadFrom = signal<string[]>([]);
// The Campaigns list shows the ended campaigns instead of the followed ones.
export const endedOpen = signal(false);

// A read that overlapped a reorder is dropped, so it can't put the old list order back.
let writes = 0;
let unanswered = 0;
let sending: Promise<unknown> = Promise.resolve();

type Listed = { campaigns: Campaign[] | null };

/** A campaign as read from `station`: only that says whose it is, never the body. */
export function campaignFrom(c: Campaign, station?: string): Campaign {
  const { station: _body, ...rest } = c;
  const other = otherStation({ station });
  return other ? { ...rest, station: other } : rest;
}

// Each other station's list as last read, for its nav once it is offline and can't be read again.
const lastRead = new Map<string, Campaign[]>();

/** Replaces one station's campaigns and leaves the others'. */
function keep(station: string | undefined, list: Campaign[]) {
  const others = campaignList.value.filter((c) => c.station !== station);
  const mine = list.map((c) => campaignFrom(c, station));
  campaignList.value = station ? [...others, ...mine] : [...mine, ...others];
  if (station) lastRead.set(station, mine);
}

const shownStation = () => otherStation({ station: activeFleetAddress.peek()?.station });

async function readHere() {
  const before = writes;
  const r = await fetchCampaigns<Listed>();
  if (r.ok && before === writes && !unanswered) keep(undefined, r.data.campaigns ?? []);
}

// Reads are numbered so an older answer that arrives late can't replace a newer one.
let reads = 0;
const applied = new Map<string, number>();

async function readThere(station: string) {
  const mine = ++reads;
  const r = await fetchCampaigns<Listed>(station);
  if (!r.ok || shownStation() !== station || mine < (applied.get(station) ?? 0)) return;
  applied.set(station, mine);
  keep(station, r.data.campaigns ?? []);
  if (!campaignsReadFrom.peek().includes(station)) campaignsReadFrom.value = [...campaignsReadFrom.peek(), station];
}

export async function refreshCampaigns() {
  const station = shownStation();
  await Promise.all([readHere(), station && !offlineStation(station) ? readThere(station) : undefined]);
}

/** Shows the campaigns with these ids in this order at once and saves it on their station, as the server does: in the slots they already hold. Answers the refusal, or null. */
export async function reorderCampaigns(wanted: string[], station?: string): Promise<string | null> {
  const here = campaignList.value.filter((c) => c.station === station);
  const byId = new Map(here.map((c) => [c.id, c]));
  // A campaign that ended or left during a drag is not sent.
  const ids = wanted.filter((id) => byId.has(id) && !byId.get(id)!.ended);
  let next = 0;
  keep(station, here.map((c) => (ids.includes(c.id) ? byId.get(ids[next++]!)! : c)));
  writes++;
  unanswered++;
  // A read that began before this order can't put the old one back.
  if (station) applied.set(station, ++reads);
  // One at a time, so the server ends on the last order sent.
  const sent = sending.then(() => call<{ campaigns: Campaign[] }>('PUT', onStation(station, '/campaigns/order'), { ids }));
  sending = sent;
  const r = await sent;
  unanswered--;
  if (!r.ok) {
    await refreshCampaigns();
    return station && r.status === 404 ? needsUpdateReason(stationName(station)) : r.error;
  }
  if (sending === sent) keep(station, r.data.campaigns);
  return null;
}

/** Puts a campaign the page just read or changed into the list, so the sidebar doesn't wait for the next refresh. */
export function noteCampaign(c: Campaign, station?: string) {
  const { root: _tree, ...summary } = campaignFrom(c, station);
  const at = campaignList.value.findIndex((x) => x.id === summary.id && x.station === summary.station);
  campaignList.value = at < 0 ? [...campaignList.value, summary] : campaignList.value.map((x, i) => (i === at ? summary : x));
}

/** Puts a campaign into the list and opens its page, in the campaign's own fleet. */
export function openCampaign(c: Campaign, station?: string) {
  noteCampaign(c, station);
  const ref = refIn({ station, fleet: c.fleet });
  rememberFleet(ref);
  go(campaignPath(c.id), `?fleet=${encodeURIComponent(ref)}`);
}

/** Follows an issue and opens its page, in the campaign's own fleet; answers the refusal, or null. */
export async function followReference(reference: string, fleet?: FleetAddress): Promise<string | null> {
  const r = await followCampaign<Campaign>(fleet ? { reference, fleet: fleet.key } : { reference }, fleet?.station);
  if (!r.ok) return r.error;
  openCampaign(r.data, fleet?.station);
  return null;
}

/** Keeps the list fresh until the returned function is called: now, every minute, and shortly after the ships change. */
export function watchCampaigns() {
  // Only the shown station's campaigns are kept, so changing it drops the last one's and reads afresh.
  const station = computed(() => otherStation({ station: activeFleetAddress.value?.station }));
  // A flag, not the map: the relay sends a new map with every ships message.
  const away = computed(() => !!offlineStation(station.value ?? undefined));
  const stopShown = effect(() => {
    const shown = station.value;
    const gone = away.value;
    untracked(() => {
      campaignList.value = campaignList.value.filter((c) => !c.station || c.station === shown);
      const kept = gone && shown ? lastRead.get(shown) : undefined;
      if (kept && !campaignList.value.some((c) => c.station === shown)) campaignList.value = [...campaignList.value, ...kept];
      campaignsReadFrom.value = campaignsReadFrom.value.filter((s) => s === shown);
      void refreshCampaigns();
    });
  });
  const timer = setInterval(() => void refreshCampaigns(), 60_000);
  let later: ReturnType<typeof setTimeout> | undefined;
  const stopShips = effect(() => {
    void ships.value;
    clearTimeout(later);
    later = setTimeout(() => void refreshCampaigns(), 800);
  });
  return () => {
    stopShown();
    stopShips();
    clearInterval(timer);
    clearTimeout(later);
  };
}
