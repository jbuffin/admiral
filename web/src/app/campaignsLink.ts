import { effect, signal } from '@preact/signals';
import { call, fetchCampaigns, followCampaign } from './api';
import type { Campaign } from './campaign';
import { rememberFleet } from './fleets';
import { refIn, type FleetAddress } from './fleetAddress';
import { campaignPath, go } from './router';
import { ships } from './shipsLink';

export const campaignList = signal<Campaign[]>([]);
export const campaignsLoaded = signal(false);
// The Campaigns list shows the ended campaigns instead of the followed ones.
export const endedOpen = signal(false);

// A read that overlapped a reorder is dropped, so it can't put the old list order back.
let writes = 0;
let unanswered = 0;
let sending: Promise<unknown> = Promise.resolve();

export async function refreshCampaigns() {
  const before = writes;
  const r = await fetchCampaigns<{ campaigns: Campaign[] | null }>();
  if (r.ok && before === writes && !unanswered) campaignList.value = r.data.campaigns ?? [];
  campaignsLoaded.value = true;
}

/** Shows the campaigns with these ids in this order at once and saves it, as the server does: in the slots they already hold. Answers the refusal, or null. */
export async function reorderCampaigns(wanted: string[]): Promise<string | null> {
  const byId = new Map(campaignList.value.map((c) => [c.id, c]));
  // A campaign that ended or left during a drag is not sent.
  const ids = wanted.filter((id) => byId.has(id) && !byId.get(id)!.ended);
  let next = 0;
  campaignList.value = campaignList.value.map((c) => (ids.includes(c.id) ? byId.get(ids[next++]!)! : c));
  writes++;
  unanswered++;
  // One at a time, so the server ends on the last order sent.
  const sent = sending.then(() => call<{ campaigns: Campaign[] }>('PUT', '/campaigns/order', { ids }));
  sending = sent;
  const r = await sent;
  unanswered--;
  if (!r.ok) {
    await refreshCampaigns();
    return r.error;
  }
  if (sending === sent) campaignList.value = r.data.campaigns;
  return null;
}

/** Puts a campaign the page just read or changed into the list, so the sidebar doesn't wait for the next refresh. */
export function noteCampaign(c: Campaign, _station?: string) {
  const { root: _tree, ...summary } = c;
  const at = campaignList.value.findIndex((x) => x.id === c.id);
  campaignList.value = at < 0 ? [...campaignList.value, summary] : campaignList.value.map((x, i) => (i === at ? summary : x));
}

/** Puts a campaign into the list and opens its page, in the campaign's own fleet. */
export function openCampaign(c: Campaign, station?: string) {
  noteCampaign(c);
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

/** Keeps the list fresh: now, every minute, and shortly after the ships change. */
export function watchCampaigns() {
  void refreshCampaigns();
  setInterval(() => void refreshCampaigns(), 60_000);
  let later: ReturnType<typeof setTimeout> | undefined;
  effect(() => {
    void ships.value;
    clearTimeout(later);
    later = setTimeout(() => void refreshCampaigns(), 800);
  });
}
