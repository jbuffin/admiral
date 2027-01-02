import type { AllowRuleCard, Ship } from './api';
import { fleetRef, type FleetAddress } from './fleetAddress';
import type { InboxItem } from './inbox';
import type { ReviewerFields } from './reviewerNote';
import type { AnswerBody } from '../questions';
import { chatSettingsPath } from './router';
import { shipPath, isLocal, shipAt } from './shipAddress';

export interface ChatAnswer {
  answers?: AnswerBody['answers'];
  note?: string;
}

export type ChatQuestion = InboxItem & { answer: ChatAnswer | null };

/** The card Admiral posts when a commitment fires, as the chat log carries it. */
export interface CommitmentCard {
  commitment: string;
  outcome: 'launched' | 'reminded' | 'cant_run' | 'dropped' | 'aged' | 'ended' | 'too_large';
  ship?: string;
  reason?: string;
  child?: string;
}

/** The A0 card for an outside event: the Lookout's summary or the metadata line, never the event's own text. */
export interface EventCard extends ReviewerFields {
  routine: string;
  routine_name?: string;
  tier?: string;
  sender?: string;
  link?: string;
  dedupe_key?: string;
  metadata?: boolean;
  mute_by?: string[];
}

/** The card an event launch posts for its ship: the event card's fields without the reviewer's, the ship, its level and, at A3, its restricted profile. */
export interface LaunchCard extends Omit<EventCard, keyof ReviewerFields> {
  ship: string;
  level: 'A3' | 'A4' | 'A5';
  restricted?: 'investigate' | 'draft_fix';
}

/** The card Admiral posts in a ship's fleet's chat when its result comes in. */
export interface ShipCard {
  ship: string;
  name?: string;
  title?: string;
  first_launched?: string;
  fleet: string;
  skill: string;
  skill_kind: 'commodore' | 'skill' | 'none' | 'scout' | 'quick';
  result: 'sailed_off' | 'anchored' | 'moored' | 'ready_to_merge' | 'returned' | 'lost' | 'failed' | 'done';
  prs: { url: string; number: number }[];
  /** The branch a local-only ship committed its work on, on a done card. */
  branch?: string;
  findings?: boolean;
  /** The paired station a crossed ship runs on. */
  station?: string;
}

/** The line AdmiralBot's launch posts in the chat: what it sent and why, with its launch text as written. */
export interface LaunchLine {
  ship: string;
  name?: string;
  title?: string;
  first_launched?: string;
  fleet: string;
  kind: string;
  reason: string;
  text: string;
}

/** What a ship sent AdmiralBot names; the words are the entry's text. */
export interface ShipMessageCard {
  ship: string;
  name?: string;
  first_launched?: string;
}

/** What AdmiralBot sent a ship names; the words are the entry's text and `status` is merged in as the server serves it. */
export interface AdmiralBotMessageCard extends ShipMessageCard {
  status?: 'waiting' | 'delivered' | 'undelivered' | 'unconfirmed';
  /** The stall sign, on Admiral's own nudge only. */
  nudge?: string;
}

export interface ChatEntry {
  id: string;
  kind: 'message' | 'question' | 'reset' | 'interrupted' | 'commitment' | 'event_card' | 'answer' | 'launch_card' | 'ship_card' | 'launch_line' | 'campaign_draft_card' | 'following_card' | 'need_card' | 'ship_message' | 'admiralbot_message' | 'stall';
  role?: 'user' | 'assistant';
  text: string;
  at: string;
  card?: InboxItem | CommitmentCard | EventCard | LaunchCard | ShipCard | LaunchLine | CampaignDraftCard | FollowingCard | NeedCard | ShipMessageCard | AdmiralBotMessageCard;
  /** The id of the ship card this entry belongs to: a report turn and its reply. */
  thread?: string;
}

/** A fleet's chat as the server serves it: GET /api/chat/<fleet>/session and the `chat` socket message. */
export interface ChatSnapshot {
  fleet: string;
  running: boolean;
  state: 'idle' | 'working' | 'waiting' | '';
  messages: ChatEntry[];
  questions: ChatQuestion[];
  error?: string;
  needsTerminal?: boolean;
}

/** A message of the chat; `report` marks the user entry Admiral typed as a ship's report turn, which is not the engineer's. */
export type ThreadMessage = { kind: 'message'; id: string; role: 'user' | 'assistant'; text: string; at: string; report?: true };

export type ThreadItem =
  | ThreadMessage
  | { kind: 'reset'; id: string; text: string; at: string }
  | { kind: 'interrupted'; id: string; text: string; at: string }
  | { kind: 'stall'; id: string; text: string; at: string }
  | { kind: 'commitment'; id: string; text: string; at: string; card: CommitmentCard }
  | { kind: 'event'; id: string; text: string; at: string; card: EventCard }
  | { kind: 'launch'; id: string; text: string; at: string; card: LaunchCard }
  | { kind: 'launch_line'; id: string; text: string; at: string; card: LaunchLine }
  | { kind: 'ship'; id: string; text: string; at: string; card: ShipCard; thread?: ThreadMessage[] }
  | { kind: 'ship_message'; id: string; text: string; at: string; card: ShipMessageCard }
  | { kind: 'admiralbot_message'; id: string; text: string; at: string; card: AdmiralBotMessageCard }
  | { kind: 'campaign_draft'; id: string; text: string; at: string; card: CampaignDraftCard }
  | { kind: 'following'; id: string; text: string; at: string; card: FollowingCard }
  | { kind: 'need'; id: string; text: string; at: string; card: Exclude<NeedCard, { item_kind: 'stop' }> }
  /** One ship's nudges and ended turns, oldest first; `id` is the first member's. */
  | { kind: 'ship_turns'; id: string; at: string; members: TurnMember[] }
  | { kind: 'question'; id: string; at: string; card: InboxItem; state: 'open' | 'answered' | 'withdrawn'; answer?: ChatAnswer; kept?: string };

type Nudge = { kind: 'admiralbot_message'; id: string; text: string; at: string; card: AdmiralBotMessageCard };
type EndedTurn = { kind: 'need'; id: string; text: string; at: string; card: ShipNeedBase & { item_kind: 'stop' } };
export type TurnMember = Nudge | EndedTurn;

interface NeedCardBase {
  item: string;
  state: 'open' | 'answered' | 'removed' | 'moved_on' | 'settled_terminal';
  answered_in?: 'chat' | 'inbox' | 'admiralbot';
}
interface ShipNeedBase extends NeedCardBase {
  ship: string;
  /** The paired station that runs the ship; unset for this station's. */
  station?: string;
}

/** The card Admiral posts in a fleet's chat for each thing in its Inbox, and each stop of a ship, that needs the engineer. */
export type NeedCard =
  | (ShipNeedBase & { item_kind: 'question'; questions: NonNullable<InboxItem['question']>['questions'] })
  | (ShipNeedBase & { item_kind: 'review'; events: string[]; discard: boolean; pr_url?: string })
  | (ShipNeedBase & { item_kind: 'findings'; cards: { id: string; proposal: { kind: string; content: string } | null }[] })
  | (NeedCardBase & { item_kind: 'routine_proposal'; action: string; reason: string; expires_at?: string; routine_name?: string })
  | (NeedCardBase & { item_kind: 'allow_rules'; cards: AllowRuleCard[] })
  | (NeedCardBase & { item_kind: 'campaign_draft'; repo: string; title: string; body: string })
  // A stop card's item is the id of the one stop it is bound to; answerable false says to answer in the terminal.
  | (ShipNeedBase & { item_kind: 'permission' | 'not_started'; tool?: string; answerable: boolean })
  | (ShipNeedBase & { item_kind: 'stop'; tool?: string; answerable: boolean });

export interface FollowingCard {
  ship: string;
  campaign_id: string;
  title: string;
}

export interface CampaignDraftCard {
  title: string;
  url?: string;
  created?: boolean;
  failed?: string;
}

/** The snapshot's entries oldest first; entries with one time, or none that parses, keep the served order. */
/** The server says the chat waits on a startup prompt only the terminal answers. */
export const needsTerminal = (s: ChatSnapshot) => s.needsTerminal === true;

export function threadOf(s: ChatSnapshot): ThreadItem[] {
  const answers = new Map(s.questions.map((q) => [q.id, q.answer]));
  // A question the server removed after its answer keeps that answer in the log.
  const kept = new Map(s.messages.filter((m) => m.kind === 'answer').map((m) => [m.id, m.text]));
  const rows = s.messages.flatMap((m, i): { t: number; i: number; item: Unfolded }[] => {
    const t = Date.parse(m.at);
    if (m.kind === 'stall') return [{ t, i, item: { kind: 'stall', id: m.id, text: m.text, at: m.at } }];
    if (m.kind === 'reset') return [{ t, i, item: { kind: 'reset', id: m.id, text: m.text, at: m.at } }];
    if (m.kind === 'interrupted') return [{ t, i, item: { kind: 'interrupted', id: m.id, text: m.text, at: m.at } }];
    if (m.kind === 'commitment' && m.card) return [{ t, i, item: { kind: 'commitment', id: m.id, text: m.text, at: m.at, card: m.card as CommitmentCard } }];
    if (m.kind === 'event_card' && m.card) return [{ t, i, item: { kind: 'event', id: m.id, text: m.text, at: m.at, card: m.card as EventCard } }];
    if (m.kind === 'launch_card' && m.card) return [{ t, i, item: { kind: 'launch', id: m.id, text: m.text, at: m.at, card: m.card as LaunchCard } }];
    if (m.kind === 'launch_line' && m.card) return [{ t, i, item: { kind: 'launch_line', id: m.id, text: m.text, at: m.at, card: m.card as LaunchLine } }];
    if (m.kind === 'ship_message' && m.card) return [{ t, i, item: { kind: 'ship_message', id: m.id, text: m.text, at: m.at, card: m.card as ShipMessageCard } }];
    if (m.kind === 'admiralbot_message' && m.card) return [{ t, i, item: { kind: 'admiralbot_message', id: m.id, text: m.text, at: m.at, card: m.card as AdmiralBotMessageCard } }];
    if (m.kind === 'ship_card' && m.card) return [{ t, i, item: { kind: 'ship', id: m.id, text: m.text, at: m.at, card: m.card as ShipCard } }];
    if (m.kind === 'campaign_draft_card' && m.card) return [{ t, i, item: { kind: 'campaign_draft', id: m.id, text: m.text, at: m.at, card: m.card as CampaignDraftCard } }];
    if (m.kind === 'following_card' && m.card) return [{ t, i, item: { kind: 'following', id: m.id, text: m.text, at: m.at, card: m.card as FollowingCard } }];
    if (m.kind === 'need_card' && m.card) return [{ t, i, item: { kind: 'need', id: m.id, text: m.text, at: m.at, card: m.card as NeedCard } as Unfolded }];
    if (m.kind === 'question' && m.card) {
      const card = m.card as InboxItem;
      const answer = answers.get(card.id);
      const keptText = answer === undefined ? kept.get('a-' + card.id) : undefined;
      const state = answer === undefined && keptText === undefined ? 'withdrawn' : answer === null ? 'open' : 'answered';
      return [{ t, i, item: { kind: 'question', id: m.id, at: m.at, card, state, ...(answer ? { answer } : {}), ...(keptText !== undefined ? { kept: keptText } : {}) } }];
    }
    if (m.kind === 'message' && m.role) return [{ t, i, item: { kind: 'message', id: m.id, role: m.role, text: m.text, at: m.at, ...(m.thread && m.role === 'user' ? { report: true as const } : {}), ...(m.thread ? { threadId: m.thread } : {}) } }];
    return [];
  });
  rows.sort((a, b) => (Number.isNaN(a.t) || Number.isNaN(b.t) ? 0 : a.t - b.t) || a.i - b.i);
  // A report turn and the replies marked with a ship card that is in the window go under that ship card; the rest stay where they fell.
  const out: Unfolded[] = [];
  const cards = new Map<string, Extract<ThreadItem, { kind: 'ship' }>>();
  for (const r of rows) if (r.item.kind === 'ship') cards.set(r.item.id, r.item);
  for (const r of rows) {
    const { threadId, ...rest } = r.item as Unfolded & { threadId?: string };
    const card = threadId ? cards.get(threadId) : undefined;
    if (card && rest.kind === 'message') (card.thread ??= []).push(rest);
    else out.push(r.item.kind === 'ship' ? r.item : (rest as Unfolded));
  }
  return foldTurns(out);
}

/** A thread entry before the fold, while a ship's ended turn still stands alone. */
type Unfolded = ThreadItem | EndedTurn;

const isTurnMember = (i: Unfolded): i is TurnMember => (i.kind === 'admiralbot_message' && !!i.card.nudge) || (i.kind === 'need' && i.card.item_kind === 'stop');

/** The same session on two stations is two ships. */
const shipKey = (c: { ship: string; station?: string }) => `${c.station ?? ''}/${c.ship}`;

/** Folds each ship's nudges and ended turns into one entry, placed where the newest falls, until something else is said. */
function foldTurns(items: Unfolded[]): ThreadItem[] {
  const out: (ThreadItem | null)[] = [];
  const open = new Map<string, { index: number; voyage: string; members: TurnMember[] }>();
  for (const item of items) {
    if (!isTurnMember(item)) {
      if (item.kind === 'message' || item.kind === 'reset' || item.kind === 'interrupted' || item.kind === 'stall') open.clear();
      else if ('card' in item && 'ship' in item.card && item.card.ship) open.delete(shipKey({ ship: item.card.ship, station: 'station' in item.card ? item.card.station : undefined }));
      // Every ended turn is a member, so what is left is a thread entry.
      out.push(item as ThreadItem);
      continue;
    }
    const member = item;
    const voyage = member.kind === 'admiralbot_message' ? (member.card.first_launched ?? '') : '';
    const key = shipKey(member.card);
    let fold = open.get(key);
    if (fold && voyage && fold.voyage && voyage !== fold.voyage) fold = undefined;
    if (fold) out[fold.index] = null;
    const members = [...(fold?.members ?? []), member];
    open.set(key, { index: out.length, voyage: voyage || fold?.voyage || '', members });
    out.push({ kind: 'ship_turns', id: members[0].id, at: member.at, members });
  }
  return out.filter((i) => i !== null);
}

/** What the engineer chose, as a line: every choice and typed answer, in question order. */
export function youAnswered(answer: ChatAnswer): string {
  const labels = Object.values(answer.answers ?? {}).flatMap((a) => [...(Array.isArray(a.choice) ? a.choice : a.choice ? [a.choice] : []), ...(a.other ? [a.other] : [])]);
  return `You answered: ${labels.join(', ')}`;
}

export function clockTime(at: string | undefined): string {
  const t = at ? Date.parse(at) : NaN;
  return Number.isNaN(t) ? '' : new Date(t).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

const dayIndex = (d: Date) => Math.round(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86400000);

/** A message's time by age in local calendar days: the clock today, Yesterday, the weekday within a week, else the date and clock. */
export function messageTime(at: string | undefined, now: Date = new Date()): string {
  const t = at ? Date.parse(at) : NaN;
  if (Number.isNaN(t)) return '';
  const d = new Date(t);
  const back = dayIndex(now) - dayIndex(d);
  if (back <= 0) return clockTime(at);
  if (back === 1) return 'Yesterday';
  if (back < 7) return d.toLocaleDateString([], { weekday: 'long' });
  return d.toLocaleString([], { month: 'short', day: 'numeric', ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' as const } : {}), hour: 'numeric', minute: '2-digit' });
}

const GROUP_GAP_MS = 5 * 60 * 1000;

/** Which items show their time: the last bubble of each run from one sender, each within five minutes of the one before and on the same local day. Non-bubbles (`bubble` returns null) sit inside a run; a bubble with no usable time shows none and ends the run. */
export function timedBubbles<T>(items: readonly T[], bubble: (item: T) => { sender: string; at: string | undefined } | null): boolean[] {
  const rows = items.map((item) => {
    const b = bubble(item);
    if (!b) return null;
    const t = b.at ? Date.parse(b.at) : NaN;
    return { sender: b.sender, t };
  });
  const shown = new Array<boolean>(rows.length).fill(false);
  let next: (typeof rows)[number] = null;
  for (let i = rows.length - 1; i >= 0; i--) {
    const row = rows[i];
    if (!row) continue;
    if (!Number.isNaN(row.t)) {
      const joined = next && next.sender === row.sender && !Number.isNaN(next.t) && Math.abs(next.t - row.t) <= GROUP_GAP_MS && dayIndex(new Date(next.t)) === dayIndex(new Date(row.t));
      shown[i] = !joined;
    }
    next = row;
  }
  return shown;
}

/** A reset marker's line: its text, then the time. */
export function resetLabel(text: string, at: string | undefined): string {
  const time = clockTime(at);
  return time ? `${text} · ${time}` : text;
}

/** owner/repo#n for a GitHub issue URL, else the URL as given. */
const childRef = (url: string): string => {
  const m = /^https?:\/\/[^/]+\/([^/]+\/[^/]+)\/(?:pull|issues)\/(\d+)/.exec(url);
  return m ? `${m[1]}#${m[2]}` : url;
};

/** What a commitment card shows: a one-line outcome, the commitment's text, and the ship page it links to. */
export function commitmentCardView(item: Extract<ThreadItem, { kind: 'commitment' }>, fleet?: FleetAddress): { eyebrow: string; text: string; reason: string; shipHref: string; settingsHref: string; childLabel: string } {
  const { outcome, ship, reason, child } = item.card;
  const eyebrow = { launched: 'AdmiralBot launched a ship', reminded: 'AdmiralBot reminds you', cant_run: "AdmiralBot can't run this", dropped: 'AdmiralBot dropped this', aged: 'Still want this?', ended: 'Campaign ended', too_large: 'Campaign too large to work on' }[outcome];
  const settingsHref = outcome === 'aged' && fleet ? chatSettingsPath(fleetRef(fleet)) : '';
  return { eyebrow, text: item.text, reason: reason ?? '', shipHref: outcome === 'launched' && ship ? shipPath({ session: ship, station: fleet?.station }) : '', settingsHref, childLabel: child ? childRef(child) : '' };
}

/** The eyebrow of an open question card: Admiral's own proposals read differently from AdmiralBot's questions. */
export const questionEyebrow = (id: string): string => (id.startsWith('campaign-') ? 'Admiral asks' : 'AdmiralBot asks');

const SHIP_RESULT: Record<ShipCard['result'], string> = { moored: 'Moored', anchored: 'Anchored', ready_to_merge: 'Ready to merge', sailed_off: 'Sailed off', returned: 'Returned to port', lost: 'Lost', failed: 'Failed', done: 'Done' };

const httpsHref = (url: string): string => {
  try {
    return new URL(url).protocol === 'https:' ? url : '';
  } catch {
    return '';
  }
};

const LAUNCH_KIND: Record<string, string> = { quick_ship: 'a quick ship', scout: 'a scout', commodore: 'a Commodore ship' };

/** The chat's own station's voyage of a card's ship, never a same-named one elsewhere. */
const isAfloat = (ships: Ship[], c: { ship: string; first_launched?: string }, station?: string) =>
  ships.some((s) => (station ? s.station === station : isLocal(s)) && s.session === c.ship && s.first_launched === c.first_launched);

/** What a launch line shows: its sentence, the ship and, while the ship is afloat, its page. */
export function launchLineView(item: Extract<ThreadItem, { kind: 'launch_line' }>, ships: Ship[], station?: string): { sentence: string; name: string; title: string; shipHref: string; text: string } {
  const c = item.card;
  const kind = Object.hasOwn(LAUNCH_KIND, c.kind) ? LAUNCH_KIND[c.kind] : `${/^[aeiou]/i.test(c.kind) ? 'an' : 'a'} ${c.kind} ship`;
  return { sentence: c.reason ? `Sent ${kind} ${c.reason}` : `Sent ${kind}`, name: c.name || c.ship, title: c.title ?? '', shipHref: isAfloat(ships, c, station) ? shipPath({ session: c.ship, station }) : '', text: c.text };
}

/** What a message between a ship and AdmiralBot shows beside its text: the ship and, while its voyage is afloat, its page. */
export function shipMessageView(item: Extract<ThreadItem, { kind: 'ship_message' | 'admiralbot_message' }>, ships: Ship[], station?: string): { name: string; shipHref: string } {
  const c = item.card;
  return { name: c.name || c.ship, shipHref: isAfloat(ships, c, station) ? shipPath({ session: c.ship, station }) : '' };
}

const MESSAGE_STATUS = { waiting: "Waiting for the ship's turn to end", delivered: 'Delivered', undelivered: 'Undelivered: the ship stopped running', unconfirmed: 'Delivery unconfirmed. Check the Terminal tab before sending again.' };

/** Where AdmiralBot's message to a ship stands, in words; empty for a status this version does not know. */
export const messageStatus = (card: AdmiralBotMessageCard): string => (card.status && Object.hasOwn(MESSAGE_STATUS, card.status) ? MESSAGE_STATUS[card.status] : '');

export const SETTLED_WORDS = { removed: 'Removed', moved_on: 'Moved on', settled_terminal: 'Settled in the terminal' } as const;
export const ANSWERED_WORDS = { inbox: 'Answered in the Inbox', admiralbot: 'Answered via AdmiralBot', chat: 'Answered in the chat' } as const;

/** What a folded entry says: the ship, its page while there is one, and the parts of its one line. */
export function shipTurnsView(item: Extract<ThreadItem, { kind: 'ship_turns' }>, ships: Ship[], station?: string): { name: string; shipHref: string; needsYou: boolean; words: string; tail: string; quiet: boolean } {
  const { members } = item;
  const session = members[0].card.ship;
  const nudges = members.filter((m): m is Nudge => m.kind === 'admiralbot_message');
  const stop = members.filter((m): m is EndedTurn => m.kind === 'need').at(-1)?.card;
  const at = stop?.station ?? station;
  const found = shipAt(ships, { station: at, session });
  const needsYou = stop?.state === 'open' && found?.status === 'needs_you' && found.reason === 'stop';
  // A nudge of another voyage means the listed ship isn't the one this entry is about, unless that ship needs the engineer.
  const listed = !needsYou && nudges.some((n) => n.card.first_launched && n.card.first_launched !== found?.first_launched) ? undefined : found;
  const newest = members.filter((m) => m.kind === 'need' || m.card.status !== 'undelivered').at(-1);
  const count = nudges.filter((n) => n.card.status === 'delivered' || n.card.status === 'unconfirmed').length;
  const nudged = count === 0 ? '' : count === 1 ? 'nudged once' : `nudged ${count} times`;
  const view = {
    name: listed?.name || nudges.find((n) => n.card.name)?.card.name || session,
    shipHref: listed ? shipPath({ session, station: at }) : '',
    needsYou: false,
    words: '',
    tail: '',
    quiet: false,
  };
  const line = (...parts: string[]) => parts.filter(Boolean).join(' · ');
  const tail = listed?.tail?.trim() ?? '';
  if (needsYou) return { ...view, needsYou, words: nudged, tail };
  if (newest?.kind === 'admiralbot_message') {
    // The status's first sentence, ahead of ours, so truncation never cuts it.
    const status = newest.card.status === 'waiting' || newest.card.status === 'unconfirmed' ? messageStatus(newest.card).split('. ')[0] : '';
    return { ...view, words: line(status, 'looked stalled, so Admiral nudged it') };
  }
  if (!newest || !stop) return { ...view, words: "looked stalled; the nudge wasn't delivered", quiet: true };
  if (stop.state === 'open') return { ...view, words: line('finished its turn', nudged), tail };
  const settled = stop.state === 'answered' ? ANSWERED_WORDS[stop.answered_in ?? 'chat'] : SETTLED_WORDS[stop.state];
  return { ...view, words: line('finished its turn', nudged, settled), quiet: true };
}

/** What a ship card shows: the ship and its kind, the result in words, each PR and, while its voyage is still in the ships list, the ship's page. */
export function shipCardView(item: Extract<ThreadItem, { kind: 'ship' }>, ships: Ship[], station?: string): { eyebrow: string; name: string; title: string; kind: string; result: string; prs: { label: string; url: string; href: string }[]; shipHref: string; findings: boolean; branch: string } {
  const c = item.card;
  const name = c.name || c.ship;
  const at = c.station ?? station;
  const kind = c.skill_kind === 'commodore' ? 'Commodore' : c.skill_kind === 'scout' ? 'Scout' : c.skill_kind === 'quick' ? 'Quick ship' : c.skill_kind === 'none' ? 'No skill' : c.skill || 'No skill';
  return {
    eyebrow: `${name} · ${kind}`,
    name,
    title: c.title ?? '',
    kind,
    result: Object.hasOwn(SHIP_RESULT, c.result) ? SHIP_RESULT[c.result] : 'Result unknown',
    prs: c.prs.map((p) => ({ label: `PR #${p.number}`, url: p.url, href: httpsHref(p.url) })),
    shipHref: isAfloat(ships, c, at) ? shipPath({ session: c.ship, station: at }) : '',
    findings: c.findings === true,
    branch: c.branch ?? '',
  };
}
