// The crew Inbox items are written by ships and are untrusted: every reader degrades a wrong-typed field to an
// empty value, and every string here is rendered as text or through renderMarkdown, never as HTML.

import { renderMarkdown, type RenderOptions } from './markdown';

export interface CrewNote {
  id: string;
  member: string;
  role: string;
  scope: 'fleet' | 'repo';
  repo?: string;
  note: string;
  replaces: string | null;
  sources: NoteSource[];
}

export interface NoteSource {
  run: string;
  ship: string;
  run_date: string;
}

export interface NoteScope {
  member: string;
  scope: 'fleet' | 'repo';
  repo?: string;
}

export interface CrewNotesItem {
  fleet: string;
  ship: string;
  run_date: string;
  notes: CrewNote[];
  /** The merge plan of each scope; absent from a station too old to make one. */
  scopes?: PlanScope[];
  more_waiting?: number;
}

export interface PlanChange {
  id: string;
  action: 'add' | 'combine' | 'replace' | 'drop' | 'skip';
  note: string;
  proposals: string[];
  saved: string[];
  ships: string[];
  reason: string;
  covered_by: string;
}

export interface PlanScope extends NoteScope {
  id: string;
  state: 'working' | 'ready' | 'failed';
  error: string;
  cause: string;
  /** Failed plans in a row from the same notes. */
  tries: number;
  retry_at: string;
  basis: string;
  plan: string;
  /** Fingerprint of the saved and waiting notes the plan was made from. */
  base: string;
  before: number;
  after: number;
  limit: number;
  tidy: boolean;
  /** The plan came from a tidy that has finished. */
  tidied: boolean;
  changes: PlanChange[];
}

export interface CrewMemberItem extends CrewNotesItem {
  member: string;
  role: string;
  ad_hoc_run: string;
  definition: string;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

const readSources = (raw: unknown): NoteSource[] =>
  (Array.isArray(raw) ? raw : []).map(obj).flatMap((o) => (str(o.ship) ? [{ run: str(o.run), ship: str(o.ship), run_date: str(o.run_date) }] : []));

function readNotes(raw: unknown): CrewNote[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: CrewNote[] = [];
  for (const r of raw) {
    const o = obj(r);
    const id = o.id;
    if (typeof id !== 'string' || id === '' || seen.has(id)) continue;
    seen.add(id);
    const scope = o.scope === 'repo' ? 'repo' : 'fleet';
    out.push({
      id,
      member: str(o.member),
      role: str(o.role),
      scope,
      ...(scope === 'repo' && { repo: str(o.repo) }),
      note: str(o.note),
      replaces: typeof o.replaces === 'string' ? o.replaces : null,
      sources: readSources(o.sources),
    });
  }
  return out;
}

const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const strings = (v: unknown): string[] => list(v).filter((x): x is string => typeof x === 'string');
const count = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);
const ACTIONS: readonly string[] = ['add', 'combine', 'replace', 'drop', 'skip'];

const readChanges = (raw: unknown): PlanChange[] =>
  list(raw)
    .map(obj)
    .flatMap((o) =>
      str(o.id) && ACTIONS.includes(str(o.action))
        ? [{ id: str(o.id), action: o.action as PlanChange['action'], note: str(o.note), proposals: strings(o.proposals), saved: strings(o.saved), ships: strings(o.ships), reason: str(o.reason), covered_by: str(o.covered_by) }]
        : [],
    );

const readPlans = (raw: unknown): PlanScope[] =>
  list(raw)
    .map(obj)
    .filter((o) => str(o.id))
    .map((o) => ({
      id: str(o.id),
      member: str(o.member),
      ...(o.scope === 'repo' ? { scope: 'repo' as const, repo: str(o.repo) } : { scope: 'fleet' as const }),
      state: o.state === 'ready' || o.state === 'failed' ? o.state : 'working',
      error: str(o.error),
      cause: str(o.cause),
      tries: count(o.tries),
      retry_at: Number.isNaN(Date.parse(str(o.retry_at))) ? '' : str(o.retry_at),
      basis: str(o.basis),
      plan: str(o.plan),
      base: str(o.base),
      before: count(o.before),
      after: count(o.after),
      limit: count(o.limit) || SAVED_MAX,
      tidy: o.tidy === true,
      tidied: o.tidied === true,
      changes: readChanges(o.changes),
    }));

export function readCrewNotes(raw: unknown): CrewNotesItem {
  const o = obj(raw);
  const scopes = readPlans(o.scopes);
  const more_waiting = count(o.more_waiting);
  return { fleet: str(o.fleet), ship: str(o.ship), run_date: str(o.run_date), notes: readNotes(o.notes), ...(scopes.length > 0 && { scopes }), ...(more_waiting > 0 && { more_waiting }) };
}

export function readCrewMember(raw: unknown): CrewMemberItem {
  const o = obj(raw);
  return { ...readCrewNotes(raw), member: str(o.member), role: str(o.role), ad_hoc_run: str(o.ad_hoc_run), definition: str(o.definition) };
}

export interface ConsolidationChange extends NoteScope {
  id: string;
  type: 'merge' | 'remove' | 'reword';
  lines: string[];
  note: string;
}

/** The changes of a consolidation item, which only a station running an older Admiral still serves. */
export function readConsolidation(raw: unknown): ConsolidationChange[] {
  const seen = new Set<string>();
  return list(obj(raw).changes)
    .map(obj)
    .flatMap((c): ConsolidationChange[] => {
      const id = str(c.id);
      const type = c.type;
      const lines = strings(c.lines);
      if (!id || seen.has(id) || (type !== 'merge' && type !== 'remove' && type !== 'reword') || lines.length === 0) return [];
      seen.add(id);
      return [{ id, type, member: str(c.member), ...(c.scope === 'repo' ? { scope: 'repo' as const, repo: str(c.repo) } : { scope: 'fleet' as const }), lines, note: str(c.note) }];
    });
}

const SAVED_MAX = 30;

/** A saved line's note without its date and ship, as the server compares it. */
export function noteFact(line: string): string {
  const at = line.indexOf('): ');
  return at < 0 ? '' : line.slice(at + 3);
}

export const scopeKey = (s: { member: string; scope: 'fleet' | 'repo'; repo?: string }): string => JSON.stringify([s.member, s.scope === 'repo' ? (s.repo ?? '') : '']);

// The server's ValidNote refuses these in a note.
const HIDDEN_NOTE = /[\p{Cc}\p{Cf}\p{Cs}\p{Co}\p{Cn}\p{Zl}\p{Zp}]/u;

// The server holds an edited merge plan note to this many bytes.
const EDIT_BYTES = 500;

/** What accept would refuse in the text of an edited plan note; an unchanged one is not an edit. */
export function planEditProblem(text: string, was: string): string {
  const note = text.trim();
  if (note === was) return '';
  if (note === '') return 'Write the note, or leave it out.';
  if (HIDDEN_NOTE.test(note)) return 'This note has characters that can\u2019t be saved, such as tabs or zero-width spaces.';
  const bytes = new TextEncoder().encode(note).length;
  return bytes > EDIT_BYTES ? `This note is too long (${bytes} bytes; the limit is ${EDIT_BYTES}).` : '';
}

export const crewMemberFold = (decision: 'keep' | 'drop', member: string, data: { file_removed?: boolean }): string =>
  decision === 'keep' ? `Kept ${member} in the fleet's crew` : droppedFold(member, data);

export const crewRemoveFold = (data: { file_removed?: boolean }, member: string): string => droppedFold(member, data);

const droppedFold = (member: string, data: { file_removed?: boolean }) =>
  data.file_removed === true ? `Dropped ${member}; the ad hoc file was deleted` : `Dropped ${member}; the ad hoc file was left in place`;

// Characters a reader can't see, so approving text that holds them would approve something else.
const HIDDEN = /[\p{Cc}\p{Cf}\p{Co}\p{Cn}\p{Zl}\p{Zp}\u{E0000}-\u{E007F}]/u;

/** The text with each hidden code point shown as ⟨U+XXXX⟩; a newline and a tab stay as they are. */
export function markHidden(text: string): { text: string; count: number } {
  let count = 0;
  let out = '';
  for (const ch of text) {
    if (ch !== '\n' && ch !== '\t' && HIDDEN.test(ch)) {
      count++;
      out += `⟨U+${ch.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟩`;
    } else out += ch;
  }
  return { text: out, count };
}

const plain = (html: string) => html.replace(/<[^>]*>/g, '');
const unescape = (t: string) => t.replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
const escape = (t: string) => t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

// The card is where a person approves exactly what a ship wrote, so the rendering may not hide any of it: entities decode
// to hidden characters after the source was checked, a link's target hides behind its text, and a lone reference
// definition renders to nothing.
export function approvalMarkdown(src: string, opts?: RenderOptions): string {
  const html = renderMarkdown(src, undefined, opts)
    .replace(/<a href="([^"]*)"([^>]*)>(.*?)<\/a>/g, (m, href: string, rest: string, inner: string) => (unescape(plain(inner)) === unescape(href) ? m : `${m} <span class="crew-note-stamp">(${href})</span>`));
  // No trailing newline, which would show as a space before whatever follows an inline tail.
  return markHidden(plain(html).trim() === '' && src.trim() !== '' ? `<p>${escape(src)}</p>` : html.replace(/\n+$/, '')).text;
}

export interface MissionItem {
  fleet: string;
  ship: string;
  run_date: string;
  name: string;
  scope: 'fleet' | 'repo';
  repo: string;
  text: string;
}

export function readMission(raw: unknown): MissionItem {
  const o = obj(raw);
  return { fleet: str(o.fleet), ship: str(o.ship), run_date: str(o.run_date), name: str(o.name), scope: o.scope === 'repo' ? 'repo' : 'fleet', repo: str(o.repo), text: str(o.text) };
}

export function missionFold(decision: 'keep' | 'drop', name: string, data: { name?: unknown; file_written?: boolean }): string {
  if (decision === 'drop') return `Dropped mission ${name}`;
  const saved = typeof data.name === 'string' && data.name ? markHidden(data.name).text : name;
  return data.file_written === false ? `Kept mission ${saved}; it was already saved` : `Kept mission ${saved}`;
}

/** A tidy with nothing proposed: when it finds nothing to change, the server drops it and its item goes. A ready one planned again says `tidied`. */
export function tidyOnly(raw: unknown): boolean {
  const { notes, scopes } = readCrewNotes(raw);
  return notes.length === 0 && !!scopes?.length && scopes.every((s) => (s.tidy || s.tidied) && s.state === 'working');
}
