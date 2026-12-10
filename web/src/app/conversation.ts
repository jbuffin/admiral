import { conversationUrl, type ConversationPage, type Item } from './api';
import { onShipsMessage, onShipsOpen, sendShips } from './shipsLink';
import { otherStation, type ShipAddress } from './shipAddress';

export interface Conversation {
  state: 'loading' | 'ok' | 'none' | 'unreadable' | 'gone';
  items: Item[];
  more: boolean;
}

// The server never answers an open for a ship with nothing recorded, so the page is read anyway after this wait.
const ACK_WAIT_MS = 1500;
// A ship whose transcript has not appeared is asked about again until it does; a harness with no adapter is not.
const RETRY_MS = 3000;

// With `keepRounds`, a divider already in `have` is kept: a held one can carry a state the page has since cleared.
function merge(have: Item[], incoming: Item[], keepRounds = false): Item[] {
  const at = new Map(have.map((it, i) => [it.id, i]));
  const next = [...have];
  for (const it of incoming) {
    const i = at.get(it.id);
    if (i === undefined) {
      at.set(it.id, next.length);
      next.push(it);
    } else if (!(keepRounds && it.kind === 'round')) next[i] = it;
  }
  return next;
}

/** Follows one ship's conversation, or its crew boat's when one is named, over the ships socket: subscribe, read the page, then take the pushes. */
export function followConversation(
  a: ShipAddress,
  onChange: (c: Conversation) => void,
  { retryNone = true, crew }: { retryNone?: boolean | (() => boolean); crew?: string } = {},
): { loadOlder(): Promise<void>; stop(): void } {
  const { session } = a;
  let c: Conversation = { state: 'loading', items: [], more: false };
  let stopped = false;
  // Once an older page is held, the page read no longer decides whether there is more.
  let olderLoaded = false;
  const wantsNone = () => (typeof retryNone === 'function' ? retryNone() : retryNone);
  let acked = false;
  let wait: ReturnType<typeof setTimeout> | undefined;
  // Whether `wait` holds the re-read of a page with nothing recorded, which a push of items makes stale.
  let waitingOnNone = false;
  // A reply to an older read must not overwrite a newer one.
  let reads = 0;
  const named = () => {
    const station = otherStation(a);
    return { ship: session, ...(station ? { station } : {}), ...(crew === undefined ? {} : { crew }) };
  };
  const set = (next: Conversation) => {
    c = next;
    onChange(c);
  };

  const read = async () => {
    const n = ++reads;
    let page: ConversationPage;
    try {
      const res = await fetch(conversationUrl(a, undefined, crew));
      if (res.status === 404) return stopped || n !== reads ? undefined : set({ state: 'gone', items: [], more: false });
      if (!res.ok) return;
      page = await res.json();
    } catch {
      return;
    }
    if (stopped || n !== reads) return;
    const items = page.items ?? [];
    if (page.state !== 'ok') set({ state: page.state, items: [], more: false });
    // The page is the base; what a push already delivered replaces it by id, and the rest follows in order.
    else set({ state: 'ok', items: olderLoaded ? merge(c.items, items) : merge(items, c.items, true), more: olderLoaded ? c.more : page.more });
    if (page.state === 'none' && wantsNone()) retry(true);
    else if (page.state === 'ok' && !acked) retry();
  };

  const retry = (onNone = false) => {
    clearTimeout(wait);
    wait = setTimeout(open, RETRY_MS);
    waitingOnNone = onNone;
  };

  const open = () => {
    if (stopped) return;
    acked = false;
    clearTimeout(wait);
    waitingOnNone = false;
    if (sendShips({ type: 'conversation_open', ...named() })) wait = setTimeout(() => void read(), ACK_WAIT_MS);
    else retry();
  };

  const offMessage = onShipsMessage((m) => {
    // Boats and other stations' ships can share the ship's id, so the station and the boat must match too.
    if (m.ship !== session || otherStation(m) !== otherStation(a) || (m.crew || undefined) !== crew) return;
    if (m.type === 'conversation_opened') {
      acked = true;
      clearTimeout(wait);
      void read();
    } else if (m.type === 'conversation' && c.state !== 'gone') {
      // Left armed, it would read a ship stopped in the meantime, and get a 404.
      if (waitingOnNone) clearTimeout(wait);
      if (m.reset) {
        // The ship's harness started a new transcript: what was held belongs to the old one.
        olderLoaded = false;
        set({ state: 'ok', items: (m.items ?? []) as Item[], more: false });
        void read();
        return;
      }
      set({ ...c, state: 'ok', items: merge(c.items, (m.items ?? []) as Item[]) });
    }
  });
  const offOpen = onShipsOpen(open);
  open();

  return {
    async loadOlder() {
      const first = c.items[0];
      if (!first || !c.more) return;
      let page: ConversationPage;
      try {
        const res = await fetch(conversationUrl(a, first.id, crew));
        if (!res.ok) return;
        page = (await res.json()) as ConversationPage;
      } catch {
        // The button stays, so another tap tries again.
        return;
      }
      if (stopped) return;
      const older = page.items ?? [];
      const have = new Set(c.items.map((i) => i.id));
      olderLoaded = true;
      set({ ...c, items: [...older.filter((i) => !have.has(i.id)), ...c.items], more: page.more });
    },
    stop() {
      if (stopped) return;
      stopped = true;
      clearTimeout(wait);
      offMessage();
      offOpen();
      sendShips({ type: 'conversation_close', ...named() });
    },
  };
}
