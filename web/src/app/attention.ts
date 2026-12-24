import { computed, effect, signal } from '@preact/signals';
import type { Ship } from './api';
import { sharedInboxQueue, type InboxItem } from './inbox';
import { inboxItems, servedAttention, servedBadge, ships, offline } from './shipsLink';
import { thisStation } from './shipAddress';

export interface AttentionTarget {
  document: { title: string; querySelector(sel: string): { href: string } | null };
  navigator: { setAppBadge?(n?: number): Promise<void>; clearAppBadge?(): Promise<void> };
}

/** What the tab's dot, title and app badge show: the server's badge count, or its count when it serves no badge; null until one is served. */
export const attentionCount = computed(() => servedBadge.value ?? servedAttention.value);

const PLAIN_ICON = '/favicon.svg';
// The favicon's own markup with a dot in the corner (the redesign's needs-you red), so the logo itself stays as drawn.
export const DOT_ICON = `data:image/svg+xml,${encodeURIComponent(
  '<svg xmlns="http://www.w3.org/2000/svg" width="46" height="46" viewBox="0 0 46 46" fill="none"><path d="M5 20Q23 0 41 20Z" fill="#0B1F33" stroke="#FFC23D" stroke-width="2.5" stroke-linejoin="round"/><circle cx="23" cy="12" r="3" fill="#FFC23D"/><rect x="9" y="20" width="28" height="22" rx="4" fill="#FFC23D" stroke="#0B1F33" stroke-width="2.5"/><path fill="#14304A" d="M15 27h5v5h-5zM26 27h5v5h-5zM18 36h10v3H18z"/><circle cx="37" cy="9" r="8" fill="#E5532F" stroke="#0B1F33" stroke-width="2"/></svg>',
)}`;

export function applyAttention(count: number, target: AttentionTarget): void {
  target.document.title = count > 0 ? `(${count}) Admiral` : 'Admiral';
  const icon = target.document.querySelector('link[rel="icon"]');
  if (icon) icon.href = count > 0 ? DOT_ICON : PLAIN_ICON;
  const nav = target.navigator;
  // The badge is best effort: a browser may refuse it outside an installed app.
  if (count > 0) nav.setAppBadge?.(count)?.catch(() => {});
  else nav.clearAppBadge?.()?.catch(() => {});
}

/** An applier that skips the write when the count is the one it last applied. */
export function attentionApplier(target: AttentionTarget): (count: number) => void {
  let last: number | null = null;
  return (count) => {
    if (count === last) return;
    last = count;
    applyAttention(count, target);
  };
}

// Bumped when the shared queue changes without a new push (a fold, a hold running out), so readers render again.
export const queueRev = signal(0);

let synced: [InboxItem[], Ship[], string, typeof offline.value] | null = null;
/** Feeds the shared queue the shell's latest items and ships, once per push. */
export function syncSharedQueue(items: InboxItem[], fleetShips: Ship[]): void {
  // Which ships are local changes when this station's ID arrives, after the ships may have.
  const self = thisStation.value;
  const away = offline.value;
  if (synced && synced[0] === items && synced[1] === fleetShips && synced[2] === self && synced[3] === away) return;
  synced = [items, fleetShips, self, away];
  sharedInboxQueue().sync({ items, ships: fleetShips, offline: away }, Date.now());
}

/** Keeps the shared queue synced and ticking, and shows the server's badge count (its count, if it serves no badge) in the title, favicon and badge; returns a stop. */
export function watchAttention(target: AttentionTarget = { document, navigator }): () => void {
  const queue = sharedInboxQueue();
  const apply = attentionApplier(target);
  const stop = effect(() => {
    syncSharedQueue(inboxItems.value, ships.value);
    // Nothing is written until the server has served a count, so a page that knows nothing yet never shows 0.
    const served = attentionCount.value;
    if (served !== null) apply(served);
  });
  const timer = setInterval(() => {
    if (queue.tick(Date.now())) queueRev.value++;
  }, 1000);
  return () => {
    stop();
    clearInterval(timer);
  };
}
