import type { Ship } from './api';
import { shipKey, worksOrderOf } from './shipAddress';

export type ChildStatus = 'ready' | 'blocked' | 'underway' | 'claimed-no-ship' | 'done';
export type Mode = 'with-you' | 'without-you';

export interface Blocker {
  url: string;
  title?: string;
  capped?: boolean;
}

export interface SkillView {
  kind: 'commodore' | 'skill' | 'none' | '';
  name: string;
  args: string;
}

export interface CampaignNode {
  number: number;
  title: string;
  url: string;
  repo?: string;
  closed?: boolean;
  parent?: boolean;
  unreadable?: number;
  status?: ChildStatus;
  mode?: Mode;
  skill?: SkillView;
  labels?: string[];
  overridden?: boolean;
  default_mode?: Mode;
  default_skill?: SkillView;
  blockers?: Blocker[];
  ship?: string;
  ship_station?: string;
  ship_station_id?: string;
  ship_lost?: boolean;
  children?: CampaignNode[];
}

export interface Campaign {
  /** The other station it was read from; absent means this station. */
  station?: string;
  id: string;
  url: string;
  fleet: string;
  work_repo: string;
  ended: boolean;
  last_read: string;
  read_error: string;
  progress: { closed: number; total: number };
  counts: Record<string, number>;
  title: string;
  number: number;
  repo: string;
  followed_at: string;
  ended_at?: string;
  end_reason?: 'unfollowed' | 'ended';
  ready_with_you: number;
  ready_without_you: number;
  reading: boolean;
  last_tried?: string;
  max_ships?: number | null;
  max_ships_default?: number;
  commitment?: { id: string; ts: string; launched?: number; waiting_children?: number; held_reason?: string; children?: { url: string; state: string; reason?: string }[]; auto_merge?: boolean };
  root?: CampaignNode;
}

export type GroupKey = 'ready-with-you' | 'ready-without-you' | 'claimed' | 'blocked' | 'done';

export interface Row {
  node: CampaignNode;
  /** The title of the nested parent the child sits under; empty for a child of the root. */
  prefix: string;
}

export interface Group {
  key: GroupKey;
  title: string;
  note: string;
  rows: Row[];
}

const GROUPS: { key: GroupKey; title: string; note: string }[] = [
  { key: 'ready-with-you', title: 'Ready, with you', note: 'needs your answers' },
  { key: 'ready-without-you', title: 'Ready, without you', note: 'AdmiralBot can run these later' },
  { key: 'claimed', title: 'Claimed, no ship', note: 'assigned on GitHub, nothing running here' },
  { key: 'blocked', title: 'Blocked', note: 'waits on GitHub blocks' },
  { key: 'done', title: 'Done', note: '' },
];

function groupOf(n: CampaignNode): GroupKey | null {
  switch (n.status) {
    case 'ready':
    case 'underway':
      return n.mode === 'without-you' ? 'ready-without-you' : 'ready-with-you';
    case 'claimed-no-ship':
      return 'claimed';
    case 'blocked':
      return 'blocked';
    case 'done':
      return 'done';
    default:
      return null;
  }
}

/** The non-empty status groups of a campaign's tree, in the page's order, each in sub-issue order. */
export function groupChildren(root: CampaignNode): Group[] {
  const by = new Map<GroupKey, Row[]>();
  const walk = (n: CampaignNode, prefix: string) => {
    for (const c of n.children ?? []) {
      if (c.parent) {
        walk(c, c.title);
        continue;
      }
      const key = groupOf(c);
      if (key) by.set(key, [...(by.get(key) ?? []), { node: c, prefix }]);
    }
  };
  walk(root, '');
  return GROUPS.filter((g) => by.has(g.key)).map((g) => ({ ...g, rows: by.get(g.key)! }));
}

const STATUS_LABELS: Record<ChildStatus, string> = {
  ready: 'Ready',
  blocked: 'Blocked',
  underway: 'Underway',
  'claimed-no-ship': 'Claimed, no ship',
  done: 'Done',
};

export const statusLabel = (status: ChildStatus): string => STATUS_LABELS[status];

export const modeLabel = (mode: Mode): string => (mode === 'with-you' ? 'With you' : 'Without you');

/** The skill a child's ship starts on, as the page words it. */
export function skillLabel(s: SkillView | undefined): string {
  if (!s || s.kind === 'none' || s.kind === '') return 'Just launch';
  if (s.kind === 'commodore') return s.args ? `Commodore ${s.args}` : 'Commodore';
  return `/${s.name}${s.args ? ` ${s.args}` : ''}`;
}

/** The kind label the design shows over the title: a wayfinder label makes it a Wayfinder map. */
export const kindLabel = (labels: string[] | undefined): string => ((labels ?? []).some((l) => l.startsWith('wayfinder')) ? 'Wayfinder map' : 'Campaign');

/** The type pill of a child, from its `wayfinder:<type>` label. */
export function typeLabel(labels: string[] | undefined): string {
  const t = (labels ?? []).map((l) => /^wayfinder:(.+)$/.exec(l)?.[1]).find((x) => x && x !== 'map');
  return t ? t.charAt(0).toUpperCase() + t.slice(1) : 'Task';
}

/** The override to save: a mode that differs from the label default; the default itself, or null, follows the labels again. */
export function overrideBody(node: CampaignNode, mode: Mode | null): { child_url: string; mode: Mode | '' } {
  return { child_url: node.url, mode: mode && mode !== node.default_mode ? mode : '' };
}

/** The label default's mode when the child runs on another, which is when the sheet says what the labels say. */
export const labelsDisagree = (node: CampaignNode): Mode | null => (node.default_mode && (node.mode ?? 'with-you') !== node.default_mode ? node.default_mode : null);

/** A link target safe to put in an href: only http and https pass. */
export function safeHref(url: string): string | null {
  try {
    const u = new URL(url);
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.href : null;
  } catch {
    return null;
  }
}

export type BlockerLine = { kind: 'link'; text: string; url: string } | { kind: 'note'; text: string };

export function blockerLine(b: Blocker): BlockerLine {
  if (b.capped) return { kind: 'note', text: b.title ?? '' };
  return { kind: 'link', text: b.title || b.url, url: b.url };
}

/** The second line of a sidebar row or list card: owner/repo#number and progress. */
export function campaignMeta(c: { repo: string; number: number; progress: { closed: number; total: number } }): string {
  const repo = c.repo.replace(/^[a-z]+:\/\/[^/]+\//i, '');
  return `${repo}#${c.number} · ${c.progress.closed} of ${c.progress.total}`;
}

/** The ship a child's campaign launch started, if one is afloat. */
export function shipOfChild(child: { url: string }, ships: Ship[], station?: string): Ship | undefined {
  return ships.find((s) => worksOrderOf(s, station) && s.source === 'campaign' && (s.url === child.url || !!s.issues?.includes(child.url)));
}

/** Changes whenever a ship of one of these children appears, goes or changes status. */
export function childShipsKey(children: { url: string }[], ships: Ship[], station?: string): string {
  const urls = new Set(children.map((c) => c.url));
  return ships
    .filter((s) => worksOrderOf(s, station) && s.source === 'campaign' && ((!!s.url && urls.has(s.url)) || !!s.issues?.some((u) => urls.has(u))))
    .map((s) => `${shipKey(s)}:${s.status}`)
    .sort()
    .join(',');
}

export const FAST_POLL_MS = 3000;
export const SLOW_POLL_MS = 60_000;

/** Milliseconds until the next get of the open page; `fastForMs` is how long the page has polled fast. */
export function nextPoll(s: { reading: boolean; fastForMs: number }): number {
  return s.reading && s.fastForMs < SLOW_POLL_MS ? FAST_POLL_MS : SLOW_POLL_MS;
}

/** Every child below the root, nested parents' children included. */
export function leaves(root: CampaignNode | undefined): CampaignNode[] {
  return (root?.children ?? []).flatMap((c) => (c.parent ? leaves(c) : [c]));
}

/** Whether any node in the tree has sub-issues Admiral couldn't read. */
export const hasUnreadable = (n: CampaignNode | undefined): boolean => !!n && ((n.unreadable ?? 0) > 0 || (n.children ?? []).some(hasUnreadable));

export interface SliceContext {
  ended: boolean;
  canStart: boolean;
  station?: string;
}

/** Whether a child can join a slice: ready, Without you, Commodore, no ship, on a live campaign the page can start. */
export function canJoinSlice(child: CampaignNode, ctx: SliceContext, ships: Ship[]): boolean {
  return child.status === 'ready' && child.mode === 'without-you' && child.skill?.kind === 'commodore' && !ctx.ended && ctx.canStart && !shipOfChild(child, ships, ctx.station);
}

/** The selected URLs that still qualify, in the order the rows show. */
export function keepSelectable(selected: string[], rows: CampaignNode[], ctx: SliceContext, ships: Ship[]): string[] {
  return rows.filter((r) => selected.includes(r.url) && canJoinSlice(r, ctx, ships)).map((r) => r.url);
}
