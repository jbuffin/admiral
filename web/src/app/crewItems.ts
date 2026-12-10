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
  check?: 'processing' | 'not_checked' | 'covered' | 'duplicate' | 'extends' | 'new';
  check_ref?: string;
  check_item?: string;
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
  over_cap?: NoteScope[];
}

export interface CrewMemberItem extends CrewNotesItem {
  member: string;
  role: string;
  ad_hoc_run: string;
  definition: string;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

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

export function readCrewNotes(raw: unknown): CrewNotesItem {
  const o = obj(raw);
  const over_cap = readScopes(o.over_cap);
  return { fleet: str(o.fleet), ship: str(o.ship), run_date: str(o.run_date), notes: readNotes(o.notes), ...(over_cap.length > 0 && { over_cap }) };
}

export function readCrewMember(raw: unknown): CrewMemberItem {
  const o = obj(raw);
  return { ...readCrewNotes(raw), member: str(o.member), role: str(o.role), ad_hoc_run: str(o.ad_hoc_run), definition: str(o.definition) };
}

export type NoteDecision = 'keep' | 'drop' | 'edit';
export interface NoteEdit {
  note: string;
  scope: 'fleet' | 'repo';
  repo?: string;
}

type Sent = { decision: 'keep' | 'drop' } | ({ decision: 'edit' } & NoteEdit);

export function createNoteDecisions(notes: CrewNote[]) {
  const ids = new Set(notes.map((n) => n.id));
  const made = new Map<string, Sent>();
  const put = (id: string, v: Sent) => void (ids.has(id) && made.set(id, v));
  return {
    keep: (id: string) => put(id, { decision: 'keep' }),
    drop: (id: string) => put(id, { decision: 'drop' }),
    save(id: string, e: NoteEdit): boolean {
      if (!ids.has(id)) return false;
      put(id, { decision: 'edit', note: e.note, scope: e.scope, ...(e.scope === 'repo' && { repo: e.repo ?? '' }) });
      return true;
    },
    decision: (id: string): NoteDecision | undefined => made.get(id)?.decision,
    edit: (id: string): NoteEdit | undefined => {
      const v = made.get(id);
      return v?.decision === 'edit' ? { note: v.note, scope: v.scope, repo: v.repo } : undefined;
    },
    progress: () => ({ decided: made.size, total: notes.length }),
    canSend: () => notes.length > 0 && made.size === notes.length,
    payload: () => ({ notes: Object.fromEntries(notes.filter((n) => made.has(n.id)).map((n) => [n.id, made.get(n.id)!])) }),
  };
}
export type NoteDecisions = ReturnType<typeof createNoteDecisions>;

export const NOTE_MAX = 300;
// The server's ValidNote refuses these in a note.
const HIDDEN_NOTE = /[\p{Cc}\p{Cf}\p{Cs}\p{Co}\p{Cn}\p{Zl}\p{Zp}]/u;
const REPO = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/;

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
  return markHidden(plain(html).trim() === '' && src.trim() !== '' ? `<p>${escape(src)}</p>` : html).text;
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
