// The crew Inbox items are written by ships and are untrusted: every reader degrades a wrong-typed field to an
// empty value, and every string here is rendered as text or through renderMarkdown, never as HTML.

import { renderMarkdown, type RenderOptions } from './markdown';
import type { CrewData } from './crew';

export interface CrewNote {
  id: string;
  member: string;
  role: string;
  scope: 'fleet' | 'repo';
  repo?: string;
  note: string;
  replaces: string | null;
  check?: 'processing' | 'not_checked' | 'covered' | 'duplicate' | 'extends' | 'new';
  check_ref?: string;
  check_item?: string;
  status?: 'processing';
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
  opened?: string;
  notes: CrewNote[];
  over_cap?: NoteScope[];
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
  basis: string;
  plan: string;
  before: number;
  after: number;
  limit: number;
  tidy: boolean;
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
      ...((o.check === 'processing' || o.check === 'not_checked' || o.check === 'new') && { check: o.check }),
      ...((o.check === 'covered' || o.check === 'duplicate' || o.check === 'extends') && { check: o.check, check_ref: str(o.check_ref) }),
      ...(o.check === 'duplicate' && { check_item: str(o.check_item) }),
      ...(o.status === 'processing' && { status: 'processing' }),
      sources: readSources(o.sources),
    });
  }
  return out;
}

const readScopes = (raw: unknown): NoteScope[] =>
  (Array.isArray(raw) ? raw : []).map((r) => {
    const o = obj(r);
    const scope = o.scope === 'repo' ? 'repo' : 'fleet';
    return { member: str(o.member), scope, ...(scope === 'repo' && { repo: str(o.repo) }) };
  });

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
      basis: str(o.basis),
      plan: str(o.plan),
      before: count(o.before),
      after: count(o.after),
      limit: count(o.limit) || SAVED_MAX,
      tidy: o.tidy === true,
      changes: readChanges(o.changes),
    }));

export function readCrewNotes(raw: unknown): CrewNotesItem {
  const o = obj(raw);
  const over_cap = readScopes(o.over_cap);
  const opened = str(o.opened);
  const scopes = readPlans(o.scopes);
  const more_waiting = count(o.more_waiting);
  return { fleet: str(o.fleet), ship: str(o.ship), run_date: str(o.run_date), ...(opened && { opened }), notes: readNotes(o.notes), ...(over_cap.length > 0 && { over_cap }), ...(scopes.length > 0 && { scopes }), ...(more_waiting > 0 && { more_waiting }) };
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
  source: 'text' | 'judge';
}

export interface Consolidation {
  judged: boolean;
  /** The scopes the judge has yet to look at. */
  processing: NoteScope[];
  changes: ConsolidationChange[];
}

export function readConsolidation(raw: unknown): Consolidation {
  const o = obj(raw);
  const seen = new Set<string>();
  const changes = (Array.isArray(o.changes) ? o.changes : []).map(obj).flatMap((c): ConsolidationChange[] => {
    const id = str(c.id);
    const type = c.type;
    const lines = (Array.isArray(c.lines) ? c.lines : []).filter((l): l is string => typeof l === 'string');
    if (!id || seen.has(id) || (type !== 'merge' && type !== 'remove' && type !== 'reword') || lines.length === 0) return [];
    seen.add(id);
    return [{ id, type, ...readScopes([c])[0], lines, note: str(c.note), source: c.source === 'text' ? 'text' : 'judge' }];
  });
  return { judged: o.judged === true, processing: readScopes(o.processing), changes };
}

export type NoteDecision = 'keep' | 'drop' | 'edit';
export interface NoteEdit {
  note: string;
  scope: 'fleet' | 'repo';
  repo?: string;
}

export type Sent = { decision: 'keep' | 'drop' } | ({ decision: 'edit' } & NoteEdit);

/** A change to a saved line that makes room in its scope; `line` is as the crew lists it. */
export interface SavedChange extends NoteScope {
  line: string;
  decision: 'remove' | 'replace';
  note?: string;
}

export interface NoteAnswer {
  notes: Record<string, Sent>;
  saved?: SavedChange[];
}

/** The decisions on an item's proposals; `made` outlives a rewrite of the item. */
export function createNoteDecisions(notes: CrewNote[], made = new Map<string, Sent>()) {
  const checked = notes.filter((n) => n.status !== 'processing');
  const ids = new Set(checked.map((n) => n.id));
  for (const n of checked) if (!made.has(n.id)) made.set(n.id, { decision: n.check === 'covered' ? 'drop' : 'keep' });
  const put = (id: string, v: Sent) => void (ids.has(id) && made.set(id, v));
  const get = (id: string) => (ids.has(id) ? made.get(id) : undefined);
  return {
    keep: (id: string) => put(id, { decision: 'keep' }),
    drop: (id: string) => put(id, { decision: 'drop' }),
    save(id: string, e: NoteEdit): boolean {
      if (!ids.has(id)) return false;
      put(id, { decision: 'edit', note: e.note, scope: e.scope, ...(e.scope === 'repo' && { repo: e.repo ?? '' }) });
      return true;
    },
    decision: (id: string): NoteDecision | undefined => get(id)?.decision,
    edit: (id: string): NoteEdit | undefined => {
      const v = get(id);
      return v?.decision === 'edit' ? { note: v.note, scope: v.scope, repo: v.repo } : undefined;
    },
    canSend: () => checked.every((n) => made.has(n.id)),
    payload: (): NoteAnswer => ({ notes: Object.fromEntries(checked.map((n) => [n.id, made.get(n.id)!])) }),
  };
}
export type NoteDecisions = ReturnType<typeof createNoteDecisions>;

export const SAVED_MAX = 30;

/** A saved line's note without its date and ship, as the server compares it. */
export function noteFact(line: string): string {
  const at = line.indexOf('): ');
  return at < 0 ? '' : line.slice(at + 3);
}

export const scopeKey = (s: { member: string; scope: 'fleet' | 'repo'; repo?: string }): string => JSON.stringify([s.member, s.scope === 'repo' ? (s.repo ?? '') : '']);

/** Fleet before repos, members and repos by name. */
export const byScope = (a: NoteScope, b: NoteScope): number => a.member.localeCompare(b.member) || (a.scope === 'repo' ? (a.repo ?? '') : '').localeCompare(b.scope === 'repo' ? (b.repo ?? '') : '');

export function savedLines(crew: Pick<CrewData, 'members' | 'unclaimed'>, s: NoteScope): string[] {
  const own = crew.members.find((m) => m.name === s.member)?.notes ?? crew.unclaimed.find((u) => u.member === s.member)?.notes;
  return (s.scope === 'repo' ? own?.repos[s.repo ?? ''] : own?.fleet) ?? [];
}

/** The proposal a kept or edited decision writes, in the scope it writes to. */
const written = (n: CrewNote, d: Sent) => (d.decision === 'edit' ? { ...d, member: n.member, note: d.note.trim() } : n);

/**
 * The scopes an answer would take past 30 saved lines, counted in the server's order: saved changes, then proposals
 * that replace a line, then the rest.
 */
export function overCapScopes(crew: Pick<CrewData, 'members' | 'unclaimed'>, notes: CrewNote[], answer: NoteAnswer): (NoteScope & { over: number })[] {
  const scopes = new Map<string, { at: NoteScope; lines: { line?: string; fact: string }[] }>();
  const open = ({ member, scope, repo }: NoteScope) => {
    const at: NoteScope = { member, scope, ...(scope === 'repo' && { repo: repo ?? '' }) };
    const key = scopeKey(at);
    let s = scopes.get(key);
    if (!s) scopes.set(key, (s = { at, lines: savedLines(crew, at).map((line) => ({ line, fact: noteFact(line) })) }));
    return s.lines;
  };
  const swap = (lines: ReturnType<typeof open>, old: string, fact?: string) => {
    const j = lines.findIndex((l) => l.line === old);
    if (j < 0) return;
    if (fact === undefined || lines.some((l, i) => i !== j && l.fact === fact)) lines.splice(j, 1);
    else lines[j] = { fact };
  };
  const kept = notes.flatMap((n) => {
    const d = answer.notes[n.id];
    return n.status !== 'processing' && d && d.decision !== 'drop' ? [{ ...written(n, d), replaces: n.replaces }] : [];
  });
  for (const c of answer.saved ?? []) swap(open(c), c.line, c.decision === 'replace' ? (c.note ?? '').trim() : undefined);
  for (const n of kept) if (n.replaces !== null) swap(open(n), n.replaces, n.note);
  for (const n of kept) {
    if (n.replaces !== null) continue;
    const lines = open(n);
    if (!lines.some((l) => l.fact === n.note)) lines.push({ fact: n.note });
  }
  return [...scopes.values()].flatMap((s) => (s.lines.length > SAVED_MAX ? [{ ...s.at, over: s.lines.length - SAVED_MAX }] : [])).sort(byScope);
}

export const NOTE_MAX = 300;
// The server's ValidNote refuses these in a note.
const HIDDEN_NOTE = /[\p{Cc}\p{Cf}\p{Cs}\p{Co}\p{Cn}\p{Zl}\p{Zp}]/u;
const REPO = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/;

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

/** What the server's note and repo checks would refuse, so Save is off until none is left. */
export function noteEditProblems(e: NoteEdit): { note?: string; repo?: string } {
  const out: { note?: string; repo?: string } = {};
  if (e.note.trim() === '') out.note = 'Write the note.';
  else if (/[\r\n]/.test(e.note)) out.note = 'A note is one line.';
  else if (HIDDEN_NOTE.test(e.note)) out.note = 'A note can\u2019t hold hidden characters such as tabs or zero-width spaces.';
  else if ([...e.note.trim()].length > NOTE_MAX) out.note = `A note is at most ${NOTE_MAX} characters.`;
  if (e.scope === 'repo' && (!REPO.test(e.repo ?? '') || (e.repo ?? '').split('/').some((p) => p === '.' || p === '..'))) out.repo = 'Write the repo as owner/repo.';
  return out;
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

export const missionFold = (decision: 'keep' | 'drop', name: string, data: { file_written?: boolean }): string =>
  decision === 'drop' ? `Dropped mission ${name}` : data.file_written === false ? `Kept mission ${name}; it was already saved` : `Kept mission ${name}`;

/** A tidy with nothing proposed: when it finds nothing to change, the server drops it and its item goes. */
export function tidyOnly(raw: unknown): boolean {
  const { notes, scopes } = readCrewNotes(raw);
  return notes.length === 0 && !!scopes?.length && scopes.every((s) => s.tidy && s.state === 'working');
}
