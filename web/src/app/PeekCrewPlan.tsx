import { useMemo, useRef, useState } from 'preact/hooks';
import { useExpire } from './hooks/expire';
import { useFocusOnOpen } from './hooks/focus';
import { useAutoGrow } from './hooks/grow';
import { clockTime } from './chat';
import type { Entry } from './inbox';
import { type CrewNote, noteFact, type PlanChange, planEditProblem, type PlanScope, readCrewNotes, scopeKey } from './crewItems';
import { Button } from './Button';
import { MarkdownView } from './MarkdownView';
import { SavedFact, scopeName, shown } from './PeekCrew';
import { Failure } from './PeekItem';
import { call, SLOW_TIMEOUT_MS } from './api';
import { crewApi } from './crew';
import { itemApi, otherStation } from './shipAddress';
import { inboxItems } from './shipsLink';
import { pinnedPeek, useReleasePin } from './riskPin';
import { PeekLink } from './NavLink';

// A saved line comes as its file has it, list marker and all.
const bare = (line: string) => line.replace(/^- /, '');

// Every string below was written by a ship or a model and renders only as text or through the approval markdown.

/** A choice on one change. It holds for any plan's change made from the same notes. */
interface Pick_ {
  scope: string;
  /** The scope's name, for an edit whose scope has gone. */
  name: string;
  leaveOut?: boolean;
  note?: string;
  /** The plan's text the edit started from; a note that still says it was not typed. */
  from?: string;
}

interface Kept {
  saved?: number;
  waiting?: number;
}

/** Why an accept was refused: at one change, or for a scope that would pass its limit. */
interface Refusal {
  scope?: string;
  plan?: string;
  change?: string;
  reason?: string;
  over?: { after: number; limit: number; excess: number };
}

interface Sent {
  done?: 'applied' | 'undone';
  said?: string;
  error?: string;
  refused?: Refusal;
  /** The plans `said` or `error` was about; it goes when they change. */
  about?: string;
  /** A tidy is under way, so `said` also stays while a plan is being worked out. */
  tidying?: boolean;
  /** The revision of each scope an accept applied. */
  plans?: Record<string, string>;
  /** The accept took proposals, which Undo brings back. */
  proposed?: boolean;
  /** The scopes an accept was refused for, at the revision it named. */
  stale?: { id: string; plan: string; had: ReadonlySet<string> }[];
}

interface Carried {
  /** The item the accept answered. */
  from: string;
  notes: Set<string>;
  picks: Record<string, Pick_>;
  last: [string, PlanScope][];
}

// The choices on members an accept left waiting, by station and fleet, until the item those members move to is opened.
const carried = new Map<string, Carried>();
const carriedKey = (entry: Entry, fleet: string) => JSON.stringify([otherStation(entry) ?? '', fleet]);

function takeCarried(entry: Entry, item: ReturnType<typeof readCrewNotes>): Carried | undefined {
  const key = carriedKey(entry, item.fleet);
  const was = carried.get(key);
  // A tidy has no proposals to know its member by, so its scope does.
  const here = was && was.from !== entry.id && (item.notes.some((n) => was.notes.has(n.id)) || (was.notes.size === 0 && item.scopes?.some((s) => Object.values(was.picks).some((p) => p.scope === s.id))));
  if (!here) return undefined;
  carried.delete(key);
  return was;
}

const staleLine = (grown: boolean, seen: boolean) =>
  grown || seen ? `${grown ? 'New notes arrived' : 'The saved notes changed'}. The proposal is being updated.` : 'The plan changed, so nothing was accepted. Check it and accept again.';

export function useCrewPlan(entry: Entry) {
  const raw = entry.item?.kind === 'crew_notes' ? entry.item.crew_notes : undefined;
  const item = useMemo(() => readCrewNotes(raw), [raw]);
  const [start] = useState(() => (raw ? takeCarried(entry, item) : undefined));
  const [picks, setPicks] = useState<Record<string, Pick_>>(start?.picks ?? {});
  // Read after an accept answers, so a choice made while it was under way is carried too.
  const latestPicks = useRef(picks);
  latestPicks.current = picks;
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [sent, setSent] = useState<Sent>({});
  // Busy follows the request, not the shared spinner minimum: a stale answer can be followed by another tap at once.
  const [sending, setSending] = useState('');
  // A scope's last ready plan, so an open edit keeps its field while the next one is worked out.
  const last = useRef(new Map<string, PlanScope>(start?.last));
  useReleasePin(entry.key);
  const send = async (what: string, request: () => Promise<void>) => {
    setSending(what);
    await request();
    setSending('');
  };
  // A scope planned again after its accept is a new proposal.
  const replanned = sent.done === 'applied' && item.scopes?.some((s) => ready(s) && sent.plans?.[s.id] && sent.plans[s.id] !== s.plan);
  return { item, latestPicks, picks, setPicks, open, setOpen, sent, setSent, sending, send, last: last.current, done: replanned ? undefined : sent.done };
}
export type CrewPlanState = ReturnType<typeof useCrewPlan>;

const ready = (s: PlanScope) => s.state === 'ready';
const revisions = (scopes: PlanScope[]) => JSON.stringify(scopes.map((s) => [s.id, ready(s) ? s.plan : s.state]));

const madeFrom = (c: PlanChange) => JSON.stringify([[...c.proposals].sort(), [...c.saved].sort()]);
/** Names a change by what it is made from, and by its turn among the scope's changes made from the same. */
const keyOf = (s: PlanScope, c: PlanChange) => {
  const from = madeFrom(c);
  return JSON.stringify([s.id, from, s.changes.filter((o) => madeFrom(o) === from).indexOf(c)]);
};
const typed = (p: Pick_) => p.note !== undefined && p.note !== p.from;
const pickOf = (picks: Record<string, Pick_>, s: PlanScope, c: PlanChange): Pick_ | undefined => {
  const p = picks[keyOf(s, c)];
  return p && p.note !== undefined && !typed(p) ? { ...p, note: c.note, from: c.note } : p;
};
const edited = (picks: Record<string, Pick_>, s: PlanScope) => Object.values(picks).some((p) => p.scope === s.id && typed(p));

const writes = (c: PlanChange) => c.action !== 'drop' && c.action !== 'skip';

/** How many more saved notes the scope holds with the change left out. */
const delta = (c: PlanChange) => (c.action === 'skip' ? 0 : c.action === 'drop' ? c.saved.length : c.saved.length - 1);

const editedBy = (c: PlanChange, p: Pick_ | undefined) => writes(c) && !p?.leaveOut && p?.note !== undefined && p.note.trim() !== c.note;

/** The removals and skips whose covering note these choices no longer put in the scope, by the server's rule. */
function uncovered(picks: Record<string, Pick_>, s: PlanScope): Set<string> {
  const said = new Set<string>();
  const gone = new Map<string, number>();
  for (const c of s.changes) {
    const p = pickOf(picks, s, c);
    if (p?.leaveOut) continue;
    for (const line of c.saved) gone.set(line, (gone.get(line) ?? 0) + 1);
    if (writes(c) && !editedBy(c, p)) said.add(c.note);
  }
  for (const line of s.changes.flatMap((c) => c.saved)) {
    const left = gone.get(line) ?? 0;
    if (left > 0) gone.set(line, left - 1);
    else said.add(noteFact(line));
  }
  return new Set(s.changes.filter((c) => !writes(c) && c.covered_by && !said.has(c.covered_by) && !pickOf(picks, s, c)?.leaveOut).map((c) => c.id));
}

type Lost = 'left out' | 'edited';

/** What the choices cost each covered change, and why. */
function lostOf(picks: Record<string, Pick_>, s: PlanScope): Map<string, Lost> {
  // The page sees only the lines the changes name, so a cover missing even with no choices is one it cannot see.
  const unseen = uncovered({}, s);
  return new Map(
    [...uncovered(picks, s)]
      .filter((id) => !unseen.has(id))
      .map((id) => {
        const cover = s.changes.find((c) => c.id === id)!.covered_by;
        return [id, s.changes.some((c) => c.note === cover && editedBy(c, pickOf(picks, s, c))) ? 'edited' : 'left out'];
      }),
  );
}

function afterOf(picks: Record<string, Pick_>, s: PlanScope) {
  const lost = lostOf(picks, s);
  return s.changes.reduce((n, c) => (pickOf(picks, s, c)?.leaveOut || lost.has(c.id) ? n + delta(c) : n), s.after);
}

/** The fewest choices to take back for the scope to fit, or none when taking them all back would not. */
function toPutBack(picks: Record<string, Pick_>, s: PlanScope): number {
  let rest = picks;
  for (let n = 0; ; n++) {
    if (afterOf(rest, s) <= s.limit) return n;
    const without = s.changes.filter((c) => pickOf(rest, s, c)).map((c) => Object.fromEntries(Object.entries(rest).filter(([key]) => key !== keyOf(s, c))));
    if (without.length === 0) return 0;
    rest = without.reduce((best, next) => (afterOf(next, s) < afterOf(best, s) ? next : best));
  }
}

const wouldHave = (s: PlanScope, after: number | string) => `${scopeName(s)} would have ${after} of ${s.limit} notes.`;

function overBy(picks: Record<string, Pick_>, s: PlanScope) {
  const n = toPutBack(picks, s);
  return `${wouldHave(s, afterOf(picks, s))} ${n > 0 ? `Put back ${n} more ${n === 1 ? 'change' : 'changes'}.` : 'Leave out new notes, or remove saved notes on the Crew page.'}`;
}

const listed = (counts: Record<string, number>) =>
  Object.entries(counts)
    .flatMap(([what, k]) => (k > 0 ? [`${k} ${what}`] : []))
    .join(', ');

/**
 * Counts of what accept does: what becomes of each proposed note, and, apart from them, the saved notes it changes on their own.
 * With the server's answer, what it says stayed is taken from it.
 */
function tally(picks: Record<string, Pick_>, scopes: PlanScope[], kept?: Record<string, Kept>, waiting = { working: 0, unchecked: 0 }) {
  const n = { new: 0, combined: 0, replaced: 0, 'already covered': 0, 'left out': 0, 'to come up again': 0, 'being worked out': waiting.working, 'not checked': waiting.unchecked };
  const saved = { combined: 0, replaced: 0, removed: 0 };
  for (const s of scopes) {
    const lost = lostOf(picks, s);
    for (const c of s.changes) {
      const why = lost.get(c.id);
      const count = c.proposals.length;
      if (pickOf(picks, s, c)?.leaveOut || (why === 'left out' && c.action === 'skip')) n['left out'] += count;
      else if (c.action === 'add') n.new += count;
      else if (c.action === 'drop') saved.removed += why && !kept ? 0 : c.saved.length;
      else if (c.action === 'skip') n[why && !kept ? 'to come up again' : 'already covered'] += count;
      else {
        const what = c.action === 'combine' ? 'combined' : 'replaced';
        if (count) n[what] += count;
        else saved[what] += c.saved.length;
      }
    }
    saved.removed -= kept?.[s.id]?.saved ?? 0;
    n['already covered'] -= kept?.[s.id]?.waiting ?? 0;
  }
  const alone = Object.entries(saved).flatMap(([what, k]) => (k > 0 ? [`${plural(k, 'saved note', 'saved notes')} ${what}`] : []));
  return { total: Object.values(n).reduce((sum, k) => sum + Math.max(k, 0), 0), proposed: listed(n), saved: listed(saved), savedAlone: alone.join(', ') };
}

/** What the server says stayed because of the choices. */
function keptLine(kept: Record<string, Kept>) {
  const sum = (of: keyof Kept) => Object.values(kept).reduce((n, k) => n + (k[of] ?? 0), 0);
  const parts = [sum('saved') > 0 && `${plural(sum('saved'), 'saved note', 'saved notes')} stayed`, sum('waiting') > 0 && `${plural(sum('waiting'), 'proposed note', 'proposed notes')} will come up again`];
  const said = parts.filter(Boolean).join(' and ');
  return said && ` ${said}.`;
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function summaryOf(picks: Record<string, Pick_>, scopes: PlanScope[], notes: CrewNote[], all: boolean) {
  if (scopes.length === 0) return `${plural(notes.length, 'note', 'notes')} proposed.`;
  const checked = new Set(scopes.filter(ready).map(scopeKey));
  const working = new Set(scopes.filter((s) => s.state === 'working').map(scopeKey));
  const waiting = notes.filter((n) => !checked.has(scopeKey(n)));
  const underWay = waiting.filter((n) => working.has(scopeKey(n))).length;
  const { proposed, saved } = tally(picks, scopes.filter(ready), undefined, { working: underWay, unchecked: waiting.length - underWay });
  const head =
    notes.length > 0
      ? `${plural(notes.length, 'note', 'notes')} proposed${proposed && `: ${proposed}`}.${saved && ` Saved notes: ${saved}.`}`
      : saved
        ? `Tidy up: ${saved}.`
        : scopes.every(ready)
          ? 'Nothing to change.'
          : '';
  const over = scopes.filter((s) => ready(s) && afterOf(picks, s) > s.limit);
  return all && over.length === 0 ? `${head} Everyone stays within ${scopes[0].limit} notes.` : head;
}

const sentence = (text: string) => shown(text).replace(/[.\s]+$/, '');

const CAUSES: Record<string, { why: string; hint: string }> = {
  timeout: { why: 'The model took too long to answer.', hint: 'Retry may help: how long the model takes varies.' },
  budget: { why: 'The model used up its budget before it answered.', hint: 'Retry may help: how much the model uses varies.' },
  unusable: { why: "The model answered, but its plan broke Admiral's rules, so Admiral didn't use it.", hint: 'Retry often helps: the model answers differently each time.' },
  not_run: { why: "The fleet's model couldn't run.", hint: 'Retry helps only once its harness is installed, signed in and within its usage limit.' },
};

/** Why a check didn't run and whether Retry helps; a cause the page doesn't know shows the sentence it was sent. */
function explain({ cause, error }: PlanScope) {
  const known = Object.hasOwn(CAUSES, cause) ? CAUSES[cause] : undefined;
  const why = known?.why ?? (error && `${sentence(error)}.`);
  // A single note too large to plan says to remove the item, so Retry is not the way out.
  const hint = known?.hint ?? (cause === 'too_big' && !error.includes('Remove this item') ? 'Retry helps only after that.' : '');
  return { why, hint };
}

function nextTry({ tries, retry_at }: PlanScope) {
  if (!retry_at) return tries > 1 ? `Admiral tried ${tries} times and has stopped trying by itself.` : '';
  return Date.parse(retry_at) > Date.now() ? `Admiral tries again by itself at ${clockTime(retry_at)}.` : 'Admiral is trying again by itself soon.';
}

const NO_ROOM = "There isn't room to add the new notes without combining some, so Admiral changed nothing. Your saved notes and the new ones are all kept.";
const UNCHANGED = 'Admiral changed nothing, and every note is kept.';
const BY_TEXT = 'Admiral matched the notes by their text instead: exact repeats are joined and the rest are added as written. You can accept that plan now.';

/** The scopes whose plan took the place of a text plan made from the same notes. */
function useSwapped(entry: string, scopes: PlanScope[], notes: CrewNote[]) {
  const seen = useRef(new Map<string, { plan: string; byText: boolean; from: string; swapped: boolean }>());
  const out = new Set<string>();
  for (const s of scopes) {
    const key = `${entry}/${s.id}`;
    let was = seen.current.get(key);
    if (ready(s) && was?.plan !== s.plan) {
      const from = JSON.stringify([s.base, notes.filter((n) => scopeKey(n) === scopeKey(s)).map((n) => n.id)]);
      was = { plan: s.plan, byText: s.basis === 'text' && !!s.error, from, swapped: !!was?.byText && was.from === from };
      seen.current.set(key, was);
    }
    if (was?.swapped) out.add(s.id);
  }
  return out;
}

const ACTION: Record<PlanChange['action'], string> = { add: 'New', combine: 'Combined', replace: 'Replaced', drop: 'Removed', skip: 'Already covered' };

function Text({ label, src }: { label: string; src: string }) {
  return (
    <div class="inbox-why">
      <b>{label} </b>
      <MarkdownView src={src} variant="approval" />
    </div>
  );
}

function Proposed({ note, ship }: { note: CrewNote; ship: string }) {
  return <Text label={`Proposed by ${shown(note.sources.map((s) => s.ship).join(', ') || ship)}:`} src={note.note} />;
}

interface ChangeProps {
  change: PlanChange;
  at: number;
  scope: PlanScope;
  after: number;
  pick: Pick_ | undefined;
  proposals: CrewNote[];
  ship: string;
  refusal: string;
  lost: Lost | undefined;
  set: (next: { leaveOut?: boolean; note?: string }) => void;
}

function Change({ change: c, at, scope, after, pick, proposals, ship, refusal, lost, set }: ChangeProps) {
  const left = !!pick?.leaveOut;
  const note = pick?.note;
  const off = !ready(scope);
  // A new note that reads as proposed is shown once.
  const same = c.action === 'add' && proposals.length === 1 && proposals[0].note === c.note;
  const label = c.action === 'add' ? 'Note:' : 'Becomes:';
  const box = useRef<HTMLTextAreaElement>(null);
  // Set by a tap on Edit, so an edit that was already open when the row mounted doesn't take the focus.
  const [editing, setEditing] = useState(false);
  useFocusOnOpen(editing && note !== undefined, box, { layout: true });
  useAutoGrow(box, left ? undefined : note);
  const problem = note === undefined || left ? '' : planEditProblem(note, c.note);
  return (
    <div class={`inbox-finding${left ? ' crew-left-out' : ''}`} role="group" aria-label={`Change ${at}`}>
      <span class="inbox-eyebrow">{`${at} · ${ACTION[c.action]}${left ? ' · left out' : lost ? ` · ${c.action === 'drop' ? 'stays' : lost === 'edited' ? 'comes up again' : 'left out'}` : ''}`}</span>
      {lost && <p class="line crew-lost">{c.action === 'drop' ? `Stays, because the note that would replace it was ${lost}.` : lost === 'edited' ? 'Comes up again after you accept.' : 'Left out too.'}</p>}
      {c.saved.map((line, i) => (
        <SavedFact key={i} label="Saved:" line={bare(line)} />
      ))}
      {!same && proposals.map((n) => <Proposed key={n.id} note={n} ship={ship} />)}
      {writes(c) && (left || note === undefined) && <Text label={label} src={(left && note?.trim()) || c.note} />}
      {/* Never disabled: that would drop the focus while the scope is worked out. */}
      {writes(c) && note !== undefined && !left && (
        <div class="inbox-why">
          <b>{label} </b>
          {problem && <span class="inbox-error">{problem}</span>}
          <textarea
            ref={box}
            class="inbox-input crew-edit"
            rows={1}
            aria-label="Note"
            value={note}
            onKeyDown={(e) => e.key === 'Enter' && !e.isComposing && e.preventDefault()}
            onInput={(e) => {
              const field = e.target as HTMLTextAreaElement;
              // A note is one line, so a pasted break becomes a space. Writing it back always would move the caret.
              if (/[\r\n]/.test(field.value)) field.value = field.value.replace(/[\r\n]+/g, ' ');
              set({ note: field.value });
            }}
          />

        </div>
      )}
      {c.covered_by && <SavedFact label="Covered by:" line={bare(c.covered_by)} />}
      {c.reason && <Text label="Why:" src={c.reason} />}
      {c.ships.length > 0 && <span class="inbox-hint">From {shown(c.ships.join(', '))}</span>}
      {left && delta(c) > 0 && after > scope.limit && <span class="inbox-error">{`Leaving this out would leave ${after} notes, over ${scope.limit}.`}</span>}
      <Failure message={refusal} />
      {c.action !== 'skip' && !lost && (
        <div class="inbox-send-row">
          <Button local label={left ? 'Put back' : 'Leave out'} disabled={off} onClick={() => set({ leaveOut: !left, note })} />
          {writes(c) && !left && <Button local label={note === undefined ? 'Edit' : 'Undo edit'} disabled={off} onClick={() => { setEditing(note === undefined); set({ note: note === undefined ? c.note : undefined }); }} />}
        </div>
      )}
    </div>
  );
}

const brief = ({ proposed, saved }: { proposed: string; saved: string }) => [proposed, saved && (proposed ? `saved notes: ${saved}` : saved)].filter(Boolean).join('; ');

/** What to announce: the scopes whose plan has just become ready, and those whose check has just failed. */
function useNews(key: string, scopes: PlanScope[]) {
  const seen = useRef<{ key: string; now: string; states: Map<string, string>; news: string } | null>(null);
  const now = revisions(scopes);
  if (seen.current?.key !== key || seen.current.now !== now) {
    const was = seen.current?.key === key ? seen.current.states : undefined;
    const turned = (state: PlanScope['state']) => (was ? scopes.filter((s) => s.state === state && was.get(s.id) !== (ready(s) ? s.plan : s.state)).map(scopeName).join(', ') : '');
    const done = turned('ready');
    const failed = turned('failed');
    const news = [done && `The plan for ${done} is ready.`, failed && `The check didn't run for ${failed}.`].filter(Boolean).join(' ');
    seen.current = { key, now, states: new Map(scopes.map((s) => [s.id, ready(s) ? s.plan : s.state])), news };
  }
  return seen.current.news;
}

/** What an answered item's page still leads to: the fleet's open crew notes item. */
function StillWaiting({ entry, fleet, undone }: { entry: Entry; fleet: string; undone: boolean }) {
  const next = inboxItems.value.find((i) => i.kind === 'crew_notes' && i.id !== entry.id && otherStation(i) === otherStation(entry) && readCrewNotes(i.crew_notes).fleet === fleet);
  if (!next) return null;
  const rest = readCrewNotes(next.crew_notes);
  const waiting = rest.notes.length + (rest.more_waiting ?? 0);
  return (
    <p class="line crew-waiting">
      {waiting === 0 ? "The tidy isn't finished." : undone ? '' : `${plural(waiting, 'note is', 'notes are')} still waiting.`}{' '}
      <PeekLink target={{ station: entry.station, session: '_admiral', item: next.id }}>{waiting > 1 ? 'Open them' : 'Open it'}</PeekLink>
    </p>
  );
}

export function CrewPlanBody({ entry, state }: { entry: Entry; state: CrewPlanState }) {
  const { item, latestPicks, picks, setPicks, open, setOpen, sent, setSent, sending, send, last, done } = state;
  const scopes = (item.scopes ?? []).map((s) => {
    if (ready(s)) last.set(s.id, s);
    const was = last.get(s.id);
    return s.state === 'working' && was && edited(picks, s) ? { ...s, plan: was.plan, changes: was.changes, before: was.before, after: was.after } : s;
  });
  // Only text that would be written holds Accept: one with no field on screen could never be finished.
  const held = scopes.filter((s) => s.state === 'working' && s.changes.some((c) => {
    const p = pickOf(picks, s, c);
    return writes(c) && !!p && typed(p) && !p.leaveOut;
  }));
  const accepted = scopes.filter(ready);
  const working = scopes.filter((s) => s.state === 'working');
  const failed = scopes.filter((s) => s.state === 'failed');
  const byText = accepted.filter((s) => s.error);
  // A left out change the plan no longer has, which the page says it dropped.
  const dropped = (s: PlanScope) => s.state !== 'working' && Object.entries(picks).some(([key, p]) => p.scope === s.id && p.leaveOut && !typed(p) && !s.changes.some((c) => keyOf(s, c) === key));
  const unchanged = (s: PlanScope) => ready(s) && !s.error && s.changes.length === 0 && !dropped(s);
  const listed = scopes.every(unchanged) ? scopes : scopes.filter((s) => !unchanged(s));
  const notes = new Map(item.notes.map((n) => [n.id, n]));
  const stale = sent.stale?.filter((was) => scopes.some((s) => s.id === was.id && (s.state === 'working' || s.plan === was.plan))) ?? [];
  const grown = stale.some((was) => item.notes.some((n) => !was.had.has(n.id) && scopes.some((s) => s.id === was.id && scopeKey(s) === scopeKey(n))));
  const now = revisions(scopes);
  const current = sent.about === undefined || sent.about === now;
  const tidying = working.some((s) => s.tidy);
  const said = stale.length > 0 ? staleLine(grown, stale.some((was) => scopes.some((s) => s.id === was.id && s.state === 'working'))) : sent.done && !done ? '' : current || (sent.tidying && tidying) ? (sent.said ?? '') : '';
  const error = current ? (sent.error ?? '') : '';
  const refused = sent.refused && accepted.some((s) => s.id === sent.refused!.scope && s.plan === sent.refused!.plan) ? sent.refused : undefined;
  const news = useNews(entry.key, scopes);
  const swapped = useSwapped(entry.key, scopes, item.notes);
  const summary = summaryOf(picks, scopes, item.notes, accepted.length === scopes.length);
  // Once its plans change, a message is gone for good, though they may come to look as before.
  useExpire(!current && (sent.about !== '' || (!!sent.tidying && !tidying)), () => setSent((was) => ({ ...was, about: '', tidying: was.tidying && tidying })));
  // A failure is about the plans on screen when it lands, which may have changed during the request.
  const latest = useRef(now);
  latest.current = now;
  const problems = accepted.flatMap((s) =>
    s.changes.flatMap((c, i) => {
      const p = pickOf(picks, s, c);
      const why = !p?.leaveOut && p?.note !== undefined && writes(c) ? planEditProblem(p.note, c.note) : '';
      return why ? [{ key: keyOf(s, c), line: `${scopeName(s)}, change ${i + 1}: ${why}` }] : [];
    }),
  );
  const at = refused && accepted.find((s) => s.id === refused.scope)?.changes.findIndex((c) => c.id === refused.change);
  const refusedLine = refused?.reason && at !== undefined && at >= 0 ? `${scopeName(accepted.find((s) => s.id === refused.scope)!)}, change ${at + 1}: ${refused.reason}` : '';
  const placed = (key: string) => scopes.some((s) => s.changes.some((c) => keyOf(s, c) === key && writes(c)));
  const adrift = Object.entries(picks).filter(([key, p]) => typed(p) && !placed(key));
  const beingMade = new Set(working.map((s) => s.member)).size;
  // A member with one part ready and another working is not one "more" member.
  const more = accepted.length > 0 && !working.some((w) => accepted.some((s) => s.member === w.member));
  const waiting = [
    held.length > 0 && `Accept waits for your edit in ${held.map(scopeName).join(', ')}.`,
    beingMade > 0 && `${beingMade}${more ? ' more' : ''} ${beingMade === 1 ? 'member is' : 'members are'} being worked out.`,
    failed.length > 0 && `${plural(failed.length, 'check', 'checks')} didn't run.`,
  ]
    .filter(Boolean)
    .join(' ');

  const set = (s: PlanScope, c: PlanChange, next: { leaveOut?: boolean; note?: string }) => {
    setSent((was) => ({ ...was, refused: undefined, error: undefined }));
    setPicks((was) => {
      const at = keyOf(s, c);
      // A new choice clears the ones a later plan of the scope dropped, but never typed text.
      const kept = Object.fromEntries(Object.entries(was).filter(([key, p]) => key !== at && (p.scope !== s.id || typed(p) || s.changes.some((o) => keyOf(s, o) === key))));
      return next.leaveOut || next.note !== undefined ? { ...kept, [at]: { scope: s.id, name: scopeName(s), ...next, from: next.note === undefined ? undefined : (pickOf(was, s, c)?.from ?? c.note) } } : kept;
    });
  };
  const toggle = (id: string) =>
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const accept = async () => {
    const plans = Object.fromEntries(accepted.map((s) => [s.id, s.plan]));
    const changes: Record<string, { leave_out: true } | { note: string }> = {};
    for (const s of accepted) {
      for (const c of s.changes) {
        const p = pickOf(picks, s, c);
        if (p?.leaveOut) changes[c.id] = { leave_out: true };
        else if (p?.note !== undefined && p.note !== c.note) changes[c.id] = { note: p.note };
      }
    }
    setSent({});
    // Pinned before the request: the push that closes the item can arrive ahead of the answer.
    pinnedPeek.value = entry.key;
    const r = await call<{ kept?: Record<string, Kept> }>('POST', itemApi(entry, entry.id!, '/crew-notes/accept'), { plans, changes }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (r.ok) {
      const waits = item.scopes?.filter((s) => !plans[s.id]) ?? [];
      const theirs = Object.entries(latestPicks.current).filter(([, p]) => waits.some((s) => s.id === p.scope));
      if (theirs.length > 0) {
        const notes = item.notes.filter((n) => waits.some((s) => scopeKey(s) === scopeKey(n))).map((n) => n.id);
        carried.set(carriedKey(entry, item.fleet), { from: entry.id!, notes: new Set(notes), picks: Object.fromEntries(theirs), last: [...last].filter(([id]) => !plans[id]) });
      }
      const kept = r.data?.kept ?? {};
      const counts = tally(picks, accepted, kept);
      const applied = [counts.proposed && `${plural(counts.total, 'proposal', 'proposals')}: ${counts.proposed}`, counts.savedAlone].filter(Boolean).join('; ');
      const proposed = accepted.some((s) => s.changes.some((c) => c.proposals.length > 0));
      return setSent({ done: 'applied', plans, proposed, said: `Applied${applied && `${counts.proposed ? '.' : ':'} ${applied}`}.${keptLine(kept)}` });
    }
    pinnedPeek.value = '';
    if (r.stale?.length) return setSent({ stale: r.stale.map((id) => ({ id, plan: plans[id], had: new Set(accepted.find((s) => s.id === id)?.changes.flatMap((c) => c.proposals)) })) });
    const scope = r.over_limit?.scope ?? accepted.find((s) => s.changes.some((c) => c.id === r.change))?.id;
    if (!scope || !plans[scope]) return setSent({ error: r.error, about: latest.current });
    setOpen((was) => new Set(was).add(scope));
    setSent({ refused: { scope, plan: plans[scope], change: r.change, reason: r.reason, over: r.over_limit } });
  };

  const overLine = (s: PlanScope) => {
    const over = refused?.scope === s.id ? refused.over : undefined;
    // The server's numbers are only for when the page's own count says the scope fits.
    if (afterOf(picks, s) > s.limit) return overBy(picks, s);
    if (!over) return '';
    const { after, excess } = over;
    return toPutBack(picks, s) > 0 ? overBy(picks, s) : `${wouldHave(s, after)} Keep enough of the changes that ${excess} more ${excess === 1 ? 'note comes' : 'notes come'} out.`;
  };

  const undo = async () => {
    setSent((was) => ({ ...was, error: undefined }));
    const r = await call('POST', itemApi(entry, entry.id!, '/crew-notes/undo'), {}, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (!r.ok) return setSent((was) => ({ ...was, error: r.error }));
    setSent((was) => ({ done: 'undone', proposed: was.proposed, said: `Undone. The notes are as they were${was.proposed ? ', and the proposals are back' : ''}.` }));
  };

  const retry = async () => {
    setSent({});
    const r = await call('POST', itemApi(entry, entry.id!, '/crew-notes/retry'), {});
    if (!r.ok) setSent({ error: r.error, about: latest.current });
  };

  const tidy = async () => {
    const about = now;
    setSent({});
    const r = await call<{ id?: string }>('POST', crewApi({ station: entry.station, key: item.fleet }, '', '/notes/consolidate'), {});
    if (!r.ok) return setSent({ error: r.error, about: latest.current });
    setSent(r.data?.id ? { said: 'Tidying up. The plan updates here.', tidying: true, about } : { said: 'There is nothing to tidy.', about });
  };

  const names = (of: PlanScope[]) => of.map(scopeName).join(', ');
  // Scopes that failed the same way and are tried again together are explained once.
  const troubles = new Map<string, { why: string; hint: string; next: string; scopes: PlanScope[] }>();
  for (const s of [...failed, ...byText]) {
    const told = { ...explain(s), next: nextTry(s) };
    const key = JSON.stringify(told);
    troubles.set(key, { ...told, scopes: [...(troubles.get(key)?.scopes ?? []), s] });
  }
  const instead = (s: PlanScope) => (s.state !== 'failed' ? BY_TEXT : s.cause !== 'too_big' && item.notes.some((n) => scopeKey(n) === scopeKey(s)) ? NO_ROOM : UNCHANGED);

  return (
    <>
      {/* Both always rendered, so a screen reader hears what appears in them, and apart, so neither hides the other. */}
      <p class={said ? 'line crew-plan-status' : 'visually-hidden'} role="status">
        {said}
      </p>
      <p class="visually-hidden" role="status">
        {done ? '' : news}
      </p>
      {done ? (
        <>
          {done === 'applied' && (
            <div class="inbox-send-row">
              <Button label="Undo" class="crew-accept" busy={sending === 'undo'} onClick={() => void send('undo', undo)} />
            </div>
          )}
          <Failure message={sent.error ?? ''} />
          <StillWaiting entry={entry} fleet={item.fleet} undone={done === 'undone'} />
        </>
      ) : (
        <>
          {summary && <p class="inbox-summary-text">{summary}</p>}
          <div class="inbox-send-row">
            <Button label={accepted.length === scopes.length ? 'Accept all changes' : "Accept what's ready"} variant="primary" class="crew-accept" busy={sending === 'accept'} disabled={accepted.length === 0 || held.length > 0 || problems.length > 0} onClick={() => void send('accept', accept)} />
            {waiting && <span class="inbox-hint">{waiting}</span>}
          </div>
          {accepted.map((s) => {
            const line = overLine(s);
            return line && <p key={s.id} class="inbox-error">{line}</p>;
          })}
          {problems.map((p) => (
            <p key={p.key} class="inbox-error">{p.line}</p>
          ))}
          <Failure message={refusedLine || error} />
          {[...troubles].map(([key, t]) => {
            const did = [...new Set(t.scopes.map(instead))];
            return (
              <div key={key}>
                <p class="line">{`${names(t.scopes)}: ${t.why}`}</p>
                {did.map((what) => (
                  <p key={what} class="line">{did.length > 1 ? `${names(t.scopes.filter((s) => instead(s) === what))}: ${what}` : what}</p>
                ))}
                {(t.hint || t.next) && <p class="line">{[t.hint, t.next].filter(Boolean).join(' ')}</p>}
              </div>
            );
          })}
          {failed.length + byText.length > 0 && (
            <div class="inbox-send-row">
              <Button label="Retry" busy={sending === 'retry'} onClick={() => void send('retry', retry)} />
            </div>
          )}
          {!!item.more_waiting && <p class="line">{`${plural(item.more_waiting, 'more note', 'more notes')} will come up after you accept these.`}</p>}
          {adrift.map(([key, p]) => (
            <div key={key} class="inbox-why">
              <b>{swapped.has(p.scope) ? `The plan in ${p.name} changed under your edit. Your text:` : `The notes under your edit in ${p.name} changed. Your text:`} </b>
              <textarea class="inbox-input" aria-label="Your edit" readOnly rows={3} value={p.note} />
            </div>
          ))}
          {listed.map((s) => {
            const name = scopeName(s);
            const after = afterOf(picks, s);
            const isOpen = open.has(s.id);
            const notice = dropped(s) && <p class="line">{swapped.has(s.id) ? 'The plan changed, so your choices on it were dropped.' : 'These notes changed, so your choices on them were dropped.'}</p>;
            const lost = lostOf(picks, s);
            return (
              <div key={s.id} class="crew-group-body">
                <Button local variant="quiet" class="crew-group crew-scope" label={name} expanded={isOpen} onClick={() => toggle(s.id)}>
                  <span class="crew-scope-name">{name}</span>{' '}
                  {s.state === 'ready' ? (
                    <>
                      <span class="crew-scope-count">{`${s.before} → ${after} of ${s.limit}`}</span> <span class="inbox-hint">{brief(tally(picks, [s]))}</span>
                    </>
                  ) : (
                    <span class="inbox-hint">{s.state === 'working' ? 'being worked out' : "the check didn't run"}</span>
                  )}
                </Button>
                {!isOpen && notice}
                {isOpen && (
                  <div class="crew-nest" role="region" aria-label={name}>
                    {notice}
                    {s.changes.map((c, i) => (
                      <Change
                        key={keyOf(s, c)}
                        change={c}
                        at={i + 1}
                        scope={s}
                        after={after}
                        pick={pickOf(picks, s, c)}
                        proposals={c.proposals.flatMap((id) => notes.get(id) ?? [])}
                        ship={item.ship}
                        refusal={refused?.change === c.id ? (refused.reason ?? '') : ''}
                        lost={lost.get(c.id)}
                        set={(next) => set(s, c, next)}
                      />
                    ))}
                    {s.state === 'failed' && item.notes.filter((n) => scopeKey(n) === scopeKey(s)).map((n) => <Proposed key={n.id} note={n} ship={item.ship} />)}
                    {s.state === 'failed' && !item.notes.some((n) => scopeKey(n) === scopeKey(s)) && <p class="line">No new notes are waiting here. The saved notes are as they were.</p>}
                    {s.changes.length === 0 && s.state !== 'failed' && <p class="line">{s.state === 'working' ? 'Being worked out.' : s.tidy || s.tidied ? 'There is nothing to tidy.' : 'No changes.'}</p>}
                  </div>
                )}
              </div>
            );
          })}
          <div class="inbox-send-row">
            <Button label="Tidy up all notes" busy={sending === 'tidy'} disabled={!item.fleet} onClick={() => void send('tidy', tidy)} />
          </div>
        </>
      )}
    </>
  );
}
