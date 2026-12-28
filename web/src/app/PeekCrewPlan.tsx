import { useMemo, useState } from 'preact/hooks';
import type { Entry } from './inbox';
import { type CrewNote, noteFact, type PlanChange, type PlanScope, readCrewNotes } from './crewItems';
import { Button } from './Button';
import { MarkdownView } from './MarkdownView';
import { SavedFact, scopeName, shown } from './PeekCrew';
import { Failure } from './PeekItem';
import { call, SLOW_TIMEOUT_MS } from './api';
import { crewApi } from './crew';
import { itemApi } from './shipAddress';
import { pinnedPeek, useReleasePin } from './riskPin';

// A saved line comes as its file has it, list marker and all.
const bare = (line: string) => line.replace(/^- /, '');

// Every string below was written by a ship or a model and renders only as text or through the approval markdown.

/** A choice on one change, good only for the revision of the plan it was made on. */
interface Pick_ {
  scope: string;
  plan: string;
  leaveOut?: boolean;
  note?: string;
}

interface Kept {
  saved?: number;
  waiting?: number;
}

interface Refusal {
  change?: string;
  scope?: string;
  text: string;
}

interface Sent {
  done?: 'applied' | 'undone';
  said?: string;
  error?: string;
  refused?: Refusal;
  /** The revision of each scope an accept applied. */
  plans?: Record<string, string>;
  /** The scopes an accept was refused for, at the revision it named. */
  stale?: { id: string; plan: string }[];
}

const STALE = 'New notes arrived. The proposal is being updated.';

export function useCrewPlan(entry: Entry) {
  const raw = entry.item?.kind === 'crew_notes' ? entry.item.crew_notes : undefined;
  const item = useMemo(() => readCrewNotes(raw), [raw]);
  const [picks, setPicks] = useState<Record<string, Pick_>>({});
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [sent, setSent] = useState<Sent>({});
  // Busy follows the request, not the shared spinner minimum: a stale answer can be followed by another tap at once.
  const [sending, setSending] = useState('');
  useReleasePin(entry.key);
  const send = async (what: string, request: () => Promise<void>) => {
    setSending(what);
    await request();
    setSending('');
  };
  // A scope planned again after its accept is a new proposal.
  const replanned = sent.done === 'applied' && item.scopes?.some((s) => ready(s) && sent.plans?.[s.id] && sent.plans[s.id] !== s.plan);
  return { item, picks, setPicks, open, setOpen, sent, setSent, sending, send, done: replanned ? undefined : sent.done };
}
export type CrewPlanState = ReturnType<typeof useCrewPlan>;

const ready = (s: PlanScope) => s.state === 'ready';

/** The choice that still holds for the change. */
const pickOf = (picks: Record<string, Pick_>, s: PlanScope, c: PlanChange) => {
  const p = picks[c.id];
  return p && p.scope === s.id && p.plan === s.plan ? p : undefined;
};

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
    const without = s.changes.filter((c) => pickOf(rest, s, c)).map((c) => Object.fromEntries(Object.entries(rest).filter(([id]) => id !== c.id)));
    if (without.length === 0) return 0;
    rest = without.reduce((best, next) => (afterOf(next, s) < afterOf(best, s) ? next : best));
  }
}

const wouldHave = (s: PlanScope, after: number | string) => `${scopeName(s)} would have ${after} of ${s.limit} notes.`;

function overBy(picks: Record<string, Pick_>, s: PlanScope) {
  const n = toPutBack(picks, s);
  return `${wouldHave(s, afterOf(picks, s))} ${n > 0 ? `Put back ${n} more ${n === 1 ? 'change' : 'changes'}.` : 'Leave out new notes, or remove saved notes on the Crew page.'}`;
}

/** Counts of what accept does. With the server's answer, what it says stayed is taken from it. */
function tally(picks: Record<string, Pick_>, scopes: PlanScope[], kept?: Record<string, Kept>) {
  const n = { new: 0, combined: 0, replaced: 0, removed: 0, 'already covered': 0, 'left out': 0, 'to come up again': 0 };
  for (const s of scopes) {
    const lost = lostOf(picks, s);
    for (const c of s.changes) {
      const why = lost.get(c.id);
      if (pickOf(picks, s, c)?.leaveOut || (why === 'left out' && c.action === 'skip')) n['left out']++;
      else if (c.action === 'add') n.new += c.proposals.length || 1;
      else if (c.action === 'combine') n.combined += c.proposals.length || c.saved.length;
      else if (c.action === 'replace') n.replaced += c.proposals.length || 1;
      else if (c.action === 'drop') n.removed += why && !kept ? 0 : c.saved.length;
      else n[why && !kept ? 'to come up again' : 'already covered'] += c.proposals.length;
    }
    n.removed -= kept?.[s.id]?.saved ?? 0;
    n['already covered'] -= kept?.[s.id]?.waiting ?? 0;
  }
  return Object.entries(n)
    .flatMap(([what, k]) => (k > 0 ? [`${k} ${what}`] : []))
    .join(', ');
}

/** What the server says stayed because of the choices. */
function keptLine(kept: Record<string, Kept>) {
  const sum = (of: keyof Kept) => Object.values(kept).reduce((n, k) => n + (k[of] ?? 0), 0);
  const parts = [sum('saved') > 0 && `${plural(sum('saved'), 'saved note', 'saved notes')} stayed`, sum('waiting') > 0 && `${plural(sum('waiting'), 'proposed note', 'proposed notes')} will come up again`];
  const said = parts.filter(Boolean).join(' and ');
  return said && ` ${said}.`;
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function summaryOf(picks: Record<string, Pick_>, scopes: PlanScope[], notes: number) {
  if (scopes.length === 0) return `${plural(notes, 'note', 'notes')} proposed.`;
  const proposed = scopes.reduce((n, s) => n + s.changes.reduce((m, c) => m + c.proposals.length, 0), 0);
  const parts = tally(picks, scopes);
  const head = proposed > 0 ? `${plural(proposed, 'note', 'notes')} proposed${parts && `: ${parts}`}.` : parts ? `Tidy up: ${parts}.` : 'Nothing to change.';
  const over = scopes.filter((s) => afterOf(picks, s) > s.limit);
  return over.length === 0 ? `${head} Everyone stays within ${scopes[0].limit} notes.` : head;
}

const sentence = (text: string) => shown(text).replace(/[.\s]+$/, '');

const ACTION: Record<PlanChange['action'], string> = { add: 'New', combine: 'Combined', replace: 'Replaced', drop: 'Removed', skip: 'Already covered' };

function Text({ label, src }: { label: string; src: string }) {
  return (
    <div class="inbox-why">
      <b>{label} </b>
      <MarkdownView src={src} variant="approval" />
    </div>
  );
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
  const from = (n: CrewNote) => shown(n.sources.map((s) => s.ship).join(', ') || ship);
  const label = c.action === 'add' ? 'Note:' : 'Becomes:';
  return (
    <div class={`inbox-finding${left ? ' crew-left-out' : ''}`} role="group" aria-label={`Change ${at}`}>
      <span class="inbox-eyebrow">{left ? `${ACTION[c.action]} · left out` : lost ? `${ACTION[c.action]} · ${c.action === 'drop' ? 'stays' : lost === 'edited' ? 'comes up again' : 'left out'}` : ACTION[c.action]}</span>
      {lost && <p class="line crew-lost">{c.action === 'drop' ? `Stays, because the note that would replace it was ${lost}.` : lost === 'edited' ? 'Comes up again after you accept.' : 'Left out too.'}</p>}
      {c.saved.map((line, i) => (
        <SavedFact key={i} label="Saved:" line={bare(line)} />
      ))}
      {!same && proposals.map((n) => <Text key={n.id} label={`Proposed by ${from(n)}:`} src={n.note} />)}
      {writes(c) && note === undefined && <Text label={label} src={c.note} />}
      {writes(c) && note !== undefined && !left && (
        <div class="inbox-why">
          <b>{label} </b>
          <input class="inbox-input" type="text" aria-label="Note" value={note} disabled={off} onInput={(e) => set({ note: (e.target as HTMLInputElement).value })} />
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
          {writes(c) && !left && <Button local label={note === undefined ? 'Edit' : 'Undo edit'} disabled={off} onClick={() => set({ note: note === undefined ? c.note : undefined })} />}
        </div>
      )}
    </div>
  );
}

export function CrewPlanBody({ entry, state }: { entry: Entry; state: CrewPlanState }) {
  const { item, picks, setPicks, open, setOpen, sent, setSent, sending, send, done } = state;
  const scopes = item.scopes ?? [];
  const accepted = scopes.filter(ready);
  const working = scopes.filter((s) => s.state === 'working');
  const failed = scopes.filter((s) => s.state === 'failed');
  const byText = accepted.filter((s) => s.error);
  const notes = new Map(item.notes.map((n) => [n.id, n]));
  const stale = sent.stale?.some((was) => scopes.some((s) => s.id === was.id && (s.state === 'working' || s.plan === was.plan)));
  const said = stale ? STALE : sent.done && !done ? '' : (sent.said ?? '');
  const waiting = [
    working.length > 0 && `${working.length}${accepted.length ? ' more' : ''} ${working.length === 1 ? 'is' : 'are'} being worked out.`,
    failed.length > 0 && `${plural(failed.length, 'check', 'checks')} didn't run.`,
  ]
    .filter(Boolean)
    .join(' ');

  const set = (s: PlanScope, c: PlanChange, next: { leaveOut?: boolean; note?: string }) => {
    setSent((was) => ({ ...was, refused: undefined, error: undefined }));
    setPicks((was) => {
      // A new choice clears the ones an earlier plan of the scope dropped.
      const kept = Object.fromEntries(Object.entries(was).filter(([id, p]) => id !== c.id && (p.scope !== s.id || p.plan === s.plan)));
      return next.leaveOut || next.note !== undefined ? { ...kept, [c.id]: { scope: s.id, plan: s.plan, ...next } } : kept;
    });
  };
  const toggle = (id: string) =>
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const refusalOf = (error: string): Refusal | undefined => {
    const [, kind, id, text] = /^(change|scope) ([^\s:]+): (.*)$/s.exec(error) ?? [];
    if (!id) return undefined;
    return kind === 'change' ? { change: id, scope: accepted.find((s) => s.changes.some((c) => c.id === id))?.id, text } : { scope: id, text };
  };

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
    const rest = scopes.length - accepted.length;
    setSent({});
    // Pinned before the request: the push that closes the item can arrive ahead of the answer.
    pinnedPeek.value = entry.key;
    const r = await call<{ kept?: Record<string, Kept> }>('POST', itemApi(entry, entry.id!, '/crew-notes/accept'), { plans, changes }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (r.ok) {
      const kept = r.data?.kept ?? {};
      const applied = tally(picks, accepted, kept);
      const later = rest > 0 ? ' The rest come back as a new item.' : '';
      return setSent({ done: 'applied', plans, said: `Applied${applied && `: ${applied}`}.${keptLine(kept)}${later}` });
    }
    pinnedPeek.value = '';
    if (r.stale?.length) return setSent({ stale: r.stale.map((id) => ({ id, plan: plans[id] })) });
    const refused = refusalOf(r.error);
    if (!refused?.scope) return setSent({ error: r.error });
    setOpen((was) => new Set(was).add(refused.scope!));
    if (refused.change) return setSent({ refused });
    setSent({ error: scopeRefusal(accepted.find((s) => s.id === refused.scope), refused.text) });
  };

  const scopeRefusal = (s: PlanScope | undefined, text: string) => {
    if (!s) return text;
    const [, after, , more] = /would leave (\d+) notes and (\d+) is the most: .*?(\d+) more/.exec(text) ?? [];
    if (!after) return `${scopeName(s)}: ${text}`;
    return toPutBack(picks, s) > 0 ? overBy(picks, s) : `${wouldHave(s, after)} Keep enough of the changes that ${more} more ${more === '1' ? 'note comes' : 'notes come'} out.`;
  };

  const undo = async () => {
    setSent((was) => ({ ...was, error: undefined }));
    const r = await call('POST', itemApi(entry, entry.id!, '/crew-notes/undo'), {}, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (!r.ok) return setSent((was) => ({ ...was, error: r.error }));
    setSent({ done: 'undone', said: 'Undone. The notes are as they were, and the proposals are back in the Inbox.' });
  };

  const retry = async () => {
    setSent({});
    const r = await call('POST', itemApi(entry, entry.id!, '/crew-notes/retry'), {});
    if (!r.ok) setSent({ error: r.error });
  };

  const tidy = async () => {
    setSent({});
    const r = await call<{ id?: string }>('POST', crewApi({ station: entry.station, key: item.fleet }, '', '/notes/consolidate'), {});
    if (!r.ok) return setSent({ error: r.error });
    setSent({ said: r.data?.id ? 'Tidying up. The plan updates here.' : 'There is nothing to tidy.' });
  };

  const names = (of: PlanScope[]) => of.map(scopeName).join(', ');
  const failures = [...new Set(failed.map((s) => s.error))];
  const fallbacks = [...new Set(byText.map((s) => s.error))];

  return (
    <>
      <p class="line crew-plan-status" role="status">
        {said}
      </p>
      {done ? (
        <>
          {done === 'applied' && (
            <div class="inbox-send-row">
              <Button label="Undo" class="crew-accept" busy={sending === 'undo'} onClick={() => void send('undo', undo)} />
            </div>
          )}
          <Failure message={sent.error ?? ''} />
        </>
      ) : (
        <>
          <p class="inbox-summary-text">{summaryOf(picks, accepted, item.notes.length)}</p>
          <div class="inbox-send-row">
            <Button label={accepted.length === scopes.length ? 'Accept all changes' : "Accept what's ready"} variant="primary" class="crew-accept" busy={sending === 'accept'} disabled={accepted.length === 0} onClick={() => void send('accept', accept)} />
            {waiting && <span class="inbox-hint">{waiting}</span>}
          </div>
          {!sent.error && accepted.filter((s) => afterOf(picks, s) > s.limit).map((s) => <p key={s.id} class="inbox-error">{overBy(picks, s)}</p>)}
          <Failure message={sent.error ?? ''} />
          {failures.map((why) => (
            <p key={why} class="line">{`${names(failed.filter((s) => s.error === why))}: The check didn't run${why && `: ${sentence(why)}`}. Your notes are safe.`}</p>
          ))}
          {fallbacks.map((why) => (
            <p key={why} class="line">{`${names(byText.filter((s) => s.error === why))}: ${sentence(why)}. Notes were matched by their text instead: exact repeats are joined and the rest are added as written.`}</p>
          ))}
          {failed.length + byText.length > 0 && (
            <div class="inbox-send-row">
              <Button label="Retry" busy={sending === 'retry'} onClick={() => void send('retry', retry)} />
            </div>
          )}
          {!!item.more_waiting && <p class="line">{`${plural(item.more_waiting, 'more note', 'more notes')} will come up after you accept these.`}</p>}
          {scopes.map((s) => {
            const name = scopeName(s);
            const after = afterOf(picks, s);
            const isOpen = open.has(s.id);
            const dropped = ready(s) && Object.values(picks).some((p) => p.scope === s.id && p.plan !== s.plan) && <p class="line">These notes changed, so your choices on them were dropped.</p>;
            const refusal = sent.refused && sent.refused.scope === s.id ? sent.refused : undefined;
            const lost = lostOf(picks, s);
            return (
              <div key={s.id} class="crew-group-body">
                <Button local variant="quiet" class="crew-group crew-scope" label={name} expanded={isOpen} onClick={() => toggle(s.id)}>
                  <span class="crew-scope-name">{name}</span>{' '}
                  {s.state === 'ready' ? (
                    <>
                      <span class="crew-scope-count">{`${s.before} → ${after} of ${s.limit}`}</span> <span class="inbox-hint">{tally(picks, [s])}</span>
                    </>
                  ) : (
                    <span class="inbox-hint">{s.state === 'working' ? 'being worked out' : "the check didn't run"}</span>
                  )}
                </Button>
                {!isOpen && dropped}
                {isOpen && (
                  <div class="crew-nest" role="region" aria-label={name}>
                    {dropped}
                    {s.changes.map((c, i) => (
                      <Change
                        key={c.id}
                        change={c}
                        at={i + 1}
                        scope={s}
                        after={after}
                        pick={pickOf(picks, s, c)}
                        proposals={c.proposals.flatMap((id) => notes.get(id) ?? [])}
                        ship={item.ship}
                        refusal={refusal?.change === c.id ? refusal.text : ''}
                        lost={lost.get(c.id)}
                        set={(next) => set(s, c, next)}
                      />
                    ))}
                    {s.changes.length === 0 && <p class="line">{s.state === 'working' ? 'Being worked out.' : s.tidy && ready(s) ? 'There is nothing to tidy.' : 'No changes.'}</p>}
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
