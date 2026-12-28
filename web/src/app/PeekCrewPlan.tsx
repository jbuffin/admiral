import { useMemo, useState } from 'preact/hooks';
import type { Entry } from './inbox';
import { type CrewNote, type PlanChange, type PlanScope, readCrewNotes } from './crewItems';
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
  return { item, picks, setPicks, open, setOpen, sent, setSent, sending, send, done: sent.done };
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

const afterOf = (picks: Record<string, Pick_>, s: PlanScope) => s.changes.reduce((n, c) => (pickOf(picks, s, c)?.leaveOut ? n + delta(c) : n), s.after);

// The server refuses a scope only when it ends over the limit and longer than it started.
const tooMany = (s: PlanScope, after: number) => after > s.limit && after > s.before;

function tally(picks: Record<string, Pick_>, scopes: PlanScope[]) {
  const n = { new: 0, combined: 0, replaced: 0, removed: 0, 'already covered': 0, 'left out': 0 };
  for (const s of scopes) {
    for (const c of s.changes) {
      if (pickOf(picks, s, c)?.leaveOut) n['left out']++;
      else if (c.action === 'add') n.new += c.proposals.length || 1;
      else if (c.action === 'combine') n.combined += c.proposals.length || c.saved.length;
      else if (c.action === 'replace') n.replaced += c.proposals.length || 1;
      else if (c.action === 'drop') n.removed += c.saved.length;
      else n['already covered'] += c.proposals.length;
    }
  }
  return Object.entries(n)
    .flatMap(([what, k]) => (k > 0 ? [`${k} ${what}`] : []))
    .join(', ');
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function summaryOf(picks: Record<string, Pick_>, scopes: PlanScope[], notes: number) {
  if (scopes.length === 0) return `${plural(notes, 'note', 'notes')} proposed.`;
  const proposed = scopes.reduce((n, s) => n + s.changes.reduce((m, c) => m + c.proposals.length, 0), 0);
  const parts = tally(picks, scopes);
  const head = proposed > 0 ? `${plural(proposed, 'note', 'notes')} proposed${parts && `: ${parts}`}.` : parts ? `Tidy up: ${parts}.` : 'Nothing to change.';
  const over = scopes.filter((s) => afterOf(picks, s) > s.limit);
  const room = over.length === 0 ? `All scopes stay within ${scopes[0].limit}.` : `${over.map(scopeName).join(', ')} would be over ${over[0].limit}.`;
  return `${head} ${room}`;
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
  set: (next: { leaveOut?: boolean; note?: string }) => void;
}

function Change({ change: c, at, scope, after, pick, proposals, ship, refusal, set }: ChangeProps) {
  const left = !!pick?.leaveOut;
  const note = pick?.note;
  const off = !ready(scope);
  // A new note that reads as proposed is shown once.
  const same = c.action === 'add' && proposals.length === 1 && proposals[0].note === c.note;
  const from = (n: CrewNote) => shown(n.sources.map((s) => s.ship).join(', ') || ship);
  return (
    <div class={`inbox-finding${left ? ' crew-left-out' : ''}`} role="group" aria-label={`Change ${at}`}>
      <span class="inbox-eyebrow">{left ? `${ACTION[c.action]} · left out` : ACTION[c.action]}</span>
      {c.saved.map((line, i) => (
        <SavedFact key={i} label="Saved:" line={bare(line)} />
      ))}
      {!same && proposals.map((n) => <Text key={n.id} label={`Proposed by ${from(n)}:`} src={n.note} />)}
      {writes(c) && note === undefined && <Text label={c.action === 'add' ? 'Note:' : 'Becomes:'} src={c.note} />}
      {writes(c) && note !== undefined && !left && <input class="inbox-input" type="text" aria-label="Note" value={note} disabled={off} onInput={(e) => set({ note: (e.target as HTMLInputElement).value })} />}
      {c.covered_by && <SavedFact label="Covered by:" line={bare(c.covered_by)} />}
      {c.reason && <Text label="Why:" src={c.reason} />}
      {c.ships.length > 0 && <span class="inbox-hint">From {shown(c.ships.join(', '))}</span>}
      {left && delta(c) > 0 && tooMany(scope, after) && <span class="inbox-error">{`Leaving this out would leave ${after} notes, over ${scope.limit}.`}</span>}
      <Failure message={refusal} />
      {c.action !== 'skip' && (
        <div class="inbox-send-row">
          <Button local label={left ? 'Put back' : 'Leave out'} disabled={off} onClick={() => set({ leaveOut: !left, note })} />
          {writes(c) && !left && <Button local label={note === undefined ? 'Edit' : 'Undo edit'} disabled={off} onClick={() => set({ note: note === undefined ? c.note : undefined })} />}
        </div>
      )}
    </div>
  );
}

export function CrewPlanBody({ entry, state }: { entry: Entry; state: CrewPlanState }) {
  const { item, picks, setPicks, open, setOpen, sent, setSent, sending, send } = state;
  const scopes = item.scopes ?? [];
  const accepted = scopes.filter(ready);
  const working = scopes.filter((s) => s.state === 'working');
  const failed = scopes.filter((s) => s.state === 'failed');
  const byText = accepted.filter((s) => s.error);
  const notes = new Map(item.notes.map((n) => [n.id, n]));
  const stale = sent.stale?.some((was) => scopes.some((s) => s.id === was.id && (s.state === 'working' || s.plan === was.plan)));
  const said = stale ? STALE : (sent.said ?? '');
  const waiting = [
    working.length > 0 && `${working.length} more ${working.length === 1 ? 'is' : 'are'} being worked out.`,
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
    const applied = tally(picks, accepted);
    const rest = scopes.length - accepted.length;
    setSent({});
    // Pinned before the request: the push that closes the item can arrive ahead of the answer.
    pinnedPeek.value = entry.key;
    const r = await call('POST', itemApi(entry, entry.id!, '/crew-notes/accept'), { plans, changes }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (r.ok) {
      const later = rest > 0 ? ` ${plural(rest, 'scope comes', 'scopes come')} back as a new item.` : '';
      return setSent({ done: 'applied', said: `Applied${applied && `: ${applied}`}.${later}` });
    }
    pinnedPeek.value = '';
    if (r.stale?.length) return setSent({ stale: r.stale.map((id) => ({ id, plan: plans[id] })) });
    const refused = refusalOf(r.error);
    if (!refused?.scope) return setSent({ error: r.error });
    setOpen((was) => new Set(was).add(refused.scope!));
    setSent({ refused });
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
      {sent.done ? (
        <>
          {sent.done === 'applied' && (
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
            const dropped = ready(s) && Object.values(picks).some((p) => p.scope === s.id && p.plan !== s.plan) && <p class="line">This scope changed, so your choices on it were dropped.</p>;
            const refusal = sent.refused && sent.refused.scope === s.id ? sent.refused : undefined;
            // A refusal of the whole scope shows at the changes left out, which are what made it too long.
            const refusedAt = (c: PlanChange) => (refusal && (refusal.change === c.id || (!refusal.change && pickOf(picks, s, c)?.leaveOut)) ? refusal.text : '');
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
                        refusal={refusedAt(c)}
                        set={(next) => set(s, c, next)}
                      />
                    ))}
                    {s.changes.length === 0 && <p class="line">{s.state === 'working' ? 'Being worked out.' : s.tidy && ready(s) ? 'There is nothing to tidy.' : 'No changes.'}</p>}
                    {refusal && !refusal.change && !s.changes.some((c) => pickOf(picks, s, c)?.leaveOut) && <Failure message={refusal.text} />}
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
