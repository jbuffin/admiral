import { useMemo, useRef, useState } from 'preact/hooks';
import type { Entry } from './inbox';
import { byScope, createNoteDecisions, crewMemberFold, missionFold, type MissionItem, type CrewMemberItem, type CrewNote, type NoteEdit, type NoteScope, type SavedChange, type Sent, markHidden, noteEditProblems, NOTE_MAX, overCapScopes, readCrewMember, readCrewNotes, SAVED_MAX, savedLines, scopeKey } from './crewItems';
import { Actions, Button } from './Button';
import { MarkdownView } from './MarkdownView';
import { crewApi, type CrewData, normalizeCrew, splitNote } from './crew';
import { call, SLOW_TIMEOUT_MS } from './api';
import { localFleet } from './fleetAddress';
import { usePollUntil } from './hooks/poll';
import { type Acting, Failure, itemKey } from './PeekItem';
import { itemApi } from './shipAddress';

// Every string below was written by a ship and never renders as HTML: markdown goes through MarkdownView, whose renderer parses no raw HTML.

export type MemberStep = 'idle' | 'keep' | 'drop';

export const isCrewKind = (kind: string | undefined) => kind === 'crew_notes' || kind === 'crew_member' || kind === 'mission';

/** The item's crew object, which both kinds share the head fields of. */
export const readCrew = (entry: Entry): CrewMemberItem => readCrewMember(entry.item?.kind === 'crew_member' ? entry.item.crew_member : entry.item?.kind === 'mission' ? entry.item.mission : entry.item?.crew_notes);

export function useCrewNotes(entry: Entry) {
  const raw = entry.item?.kind === 'crew_notes' ? entry.item.crew_notes : undefined;
  // A dismissed note leaves at once; the server's next item no longer holds it.
  const [gone, setGone] = useState<ReadonlySet<string>>(new Set());
  const item = useMemo(() => {
    const read = readCrewNotes(raw);
    return gone.size === 0 ? read : { ...read, notes: read.notes.filter((n) => !gone.has(n.id)) };
  }, [raw, gone]);
  const made = useRef(new Map<string, Sent>()).current;
  const d = createNoteDecisions(item.notes, made);
  const [, setRev] = useState(0);
  const [drafts, setDrafts] = useState<Record<string, NoteEdit>>({});
  const [marks, setMarks] = useState<Record<string, SavedChange>>({});
  const [replacing, setReplacing] = useState<Record<string, Replacing>>({});
  const sent = useRef<{ answer: string; saved: SavedChange[] }>({ answer: '', saved: [] });
  // The crew route is not relayed, so another station's saved lines can't be read.
  const fleet = item.fleet ? localFleet({ station: entry.station, key: item.fleet }) : null;
  const url = fleet ? crewApi(fleet, '') : '';
  const [read, setRead] = useState<CrewData | 'failed'>();
  // One read: the tick answers true, so nothing polls.
  usePollUntil(
    async (isLive) => {
      const r = await call<Record<string, unknown>>('GET', url);
      const data = r.ok ? normalizeCrew(r.data ?? {}) : null;
      if (isLive()) setRead(data && data.errors.length === 0 ? data : 'failed');
      return true;
    },
    [url],
    { everyMs: 1000, active: !!url },
  );
  const crew = raw !== undefined && !url ? ('failed' as const) : read;
  const loading = !!url && read === undefined;
  const dismissed = (id: string) => setGone((g) => new Set(g).add(id));
  return { item, d, drafts, setDrafts, marks, setMarks, replacing, setReplacing, sent, crew, loading, dismissed, changed: () => setRev((n) => n + 1) };
}
export type CrewNotesState = ReturnType<typeof useCrewNotes>;

const scopeLine = (n: Pick<CrewNote, 'scope' | 'repo'>) => (n.scope === 'repo' ? `Repo ${n.repo ?? ''}` : 'Fleet');

const shown = (text: string) => markHidden(text).text;

export const scopeName = (s: NoteScope) => shown(`${s.member} · ${scopeLine(s)}`);

type SavedLine = NoteScope & { line: string };
type Replacing = SavedLine & { text: string };

const lineKey = (l: SavedLine) => JSON.stringify([scopeKey(l), l.line]);

export function SavedFact({ line, label }: { line: string; label?: string }) {
  const { stamp, fact } = splitNote(shown(line));
  return (
    <div class="inbox-why">
      {label ? <b>{label} </b> : null}
      {stamp ? <span class="crew-note-stamp">{stamp}</span> : null}
      <MarkdownView src={fact} variant="approval" />
    </div>
  );
}

function Check({ n }: { n: CrewNote }) {
  if (n.check !== 'covered' && n.check !== 'duplicate') return null; // the other states say nothing yet
  const covered = n.check === 'covered';
  const { stamp, fact } = covered ? splitNote(shown(n.check_ref ?? '')) : { stamp: '', fact: shown(n.check_ref ?? '') };
  return (
    <div class="inbox-why">
      <b>{covered ? 'Covered' : 'Duplicate'}:</b> {covered ? 'a saved note says this.' : 'another waiting item proposes this.'} {stamp ? <span class="crew-note-stamp">{stamp}</span> : null}
      <MarkdownView src={fact} variant="approval" />
    </div>
  );
}

function NoteText({ n, edited }: { n: CrewNote; edited?: NoteEdit }) {
  const cur = edited ?? n;
  return (
    <>
      <span class="inbox-eyebrow">
        {n.member}
        {n.role ? ` · ${n.role}` : ''}
        {edited ? ' · edited' : ''}
      </span>
      <span class="inbox-eyebrow">{scopeLine(cur)}</span>
      <MarkdownView src={cur.note} variant="approval" class="inbox-why" />
      {n.replaces !== null && <SavedFact label="Replaces:" line={n.replaces} />}
      <Check n={n} />
    </>
  );
}

function EditForm({ n, i, draft, setDraft, save, cancel, locked }: { n: CrewNote; i: number; draft: NoteEdit; setDraft: (e: NoteEdit) => void; save: () => void; cancel: () => void; locked: boolean }) {
  const problems = noteEditProblems(draft);
  return (
    <div class="inbox-proposal">
      <textarea class="inbox-note" aria-label={`Edit note ${i}`} rows={3} value={draft.note} readOnly={locked} onInput={(e) => setDraft({ ...draft, note: (e.target as HTMLTextAreaElement).value })} />
      {problems.note && <span class="inbox-hint">{problems.note}</span>}
      <div class="inbox-send-row" role="group" aria-label={`Scope for note ${i}`}>
        {(['fleet', 'repo'] as const).map((s) => (
          <Button local key={s} label={s === 'fleet' ? 'Fleet' : 'Repo'} pressed={draft.scope === s} disabled={locked} onClick={() => setDraft({ ...draft, scope: s })} />
        ))}
      </div>
      {draft.scope === 'repo' && (
        <>
          <input class="inbox-input" aria-label="Repo (owner/repo)" placeholder="owner/repo" value={draft.repo ?? ''} readOnly={locked} onInput={(e) => setDraft({ ...draft, repo: (e.target as HTMLInputElement).value })} />
          {problems.repo && <span class="inbox-hint">{problems.repo}</span>}
        </>
      )}
      <div class="inbox-send-row">
        <Button label="Save" variant="primary" disabled={locked || Object.keys(problems).length > 0} onClick={save} />
        <Button local label="Cancel" onClick={cancel} />
      </div>
      <span class="inbox-hint">At most {NOTE_MAX} characters, on one line. {n.replaces !== null ? 'The line it replaces stays as proposed.' : ''}</span>
    </div>
  );
}

/** One saved line of a full scope, with what the answer does to it. */
function SavedRow({ at, state, taken, off, error, touched }: { at: SavedLine; state: CrewNotesState; taken: boolean; off: boolean; error: string; touched: (undone?: boolean) => void }) {
  const { marks, setMarks, replacing, setReplacing } = state;
  const key = lineKey(at);
  const mark = marks[key];
  const field = replacing[key];
  const { stamp, fact } = splitNote(shown(at.line));
  // A kept proposal takes the line, so the mark is left out of the answer.
  const outcome = taken ? undefined : mark;
  const without = <T,>(m: Record<string, T>) => {
    const next = { ...m };
    delete next[key];
    return next;
  };
  const put = (c: Pick<SavedChange, 'decision' | 'note'>) => {
    touched();
    setMarks((m) => ({ ...m, [key]: { ...at, ...c } }));
    setReplacing(without);
  };
  const problem = field && noteEditProblems({ note: field.text, scope: 'fleet' }).note;
  return (
    <li class={`crew-note${field ? ' editing' : ''}`} role="group" aria-label={shown(at.line)}>
      <div class="crew-note-text">
        <div class={outcome ? 'crew-marked' : undefined}>
          {stamp ? <span class="crew-note-stamp">{stamp}</span> : null}
          <MarkdownView src={fact} variant="approval" />
        </div>
        {outcome?.decision === 'remove' && <span class="inbox-hint">Will be removed.</span>}
        {outcome?.decision === 'replace' && (
          <div class="inbox-hint">
            Will be replaced with: <MarkdownView src={shown(outcome.note ?? '')} variant="approval" />
          </div>
        )}
        {taken && <span class="inbox-hint">{mark ? 'Set aside: a kept proposal replaces this line.' : 'A kept proposal replaces this line.'}</span>}
        {error && (
          <p class="inbox-error" role="alert">
            {error}
          </p>
        )}
      </div>
      {field ? (
        <>
          <input class="inbox-input" type="text" aria-label="Replacement fact" value={field.text} readOnly={off} onInput={(e) => setReplacing((m) => ({ ...m, [key]: { ...field, text: (e.target as HTMLInputElement).value } }))} />
          {field.text !== '' && problem && <span class="inbox-hint">{problem}</span>}
          <div class="inbox-send-row">
            <Button local label="Save" variant="primary" disabled={off || !!problem} onClick={() => put({ decision: 'replace', note: field.text.trim() })} />
            <Button local label="Cancel" onClick={() => setReplacing(without)} />
          </div>
        </>
      ) : (
        <div class="inbox-send-row">
          {mark ? (
            <Button
              local
              label="Undo"
              disabled={off}
              onClick={() => {
                touched(true);
                setMarks(without);
              }}
            />
          ) : (
            <>
              <Button local label="Remove" disabled={off || taken} onClick={() => put({ decision: 'remove' })} />
              <Button local label="Replace" disabled={off || taken} onClick={() => setReplacing((m) => ({ ...m, [key]: { ...at, text: '' } }))} />
            </>
          )}
        </div>
      )}
    </li>
  );
}

function Header({ label, open, toggle }: { label: string; open: boolean; toggle: () => void }) {
  return <Button local variant="quiet" class="crew-group" label={label} expanded={open} onClick={toggle} />;
}

const DISMISS_ICON = (
  <svg viewBox="0 0 16 16" aria-hidden="true">
    <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" fill="none" />
  </svg>
);

export function CrewNotesBody({ entry, acting, state, decided: closeRemove, fold }: { entry: Entry; acting: Acting; state: CrewNotesState; decided: () => void; fold: (text: string) => void }) {
  const { item, d, drafts, setDrafts, marks, replacing, sent, crew, loading, changed, dismissed } = state;
  const [dismissError, setDismissError] = useState<{ id: string; error: string }>();
  const [closed, setClosed] = useState<Record<string, boolean>>({});
  const [savedOpen, setSavedOpen] = useState(false);
  const off = acting.busy || acting.locked;
  const checked = item.notes.filter((n) => n.status !== 'processing');
  const processing = item.notes.length - checked.length;
  const covered = checked.filter((n) => n.check === 'covered');
  const grouped = checked.filter((n) => n.check !== 'covered');

  const base = d.payload();
  // The server refuses an answer naming one line twice, so a line a kept proposal replaces takes no change of its own.
  const taken = new Set(
    checked.flatMap((n) => {
      const v = base.notes[n.id];
      if (n.replaces === null || v.decision === 'drop') return [];
      return [lineKey({ ...(v.decision === 'edit' ? { member: n.member, scope: v.scope, repo: v.repo } : n), line: n.replaces })];
    }),
  );
  const saved = Object.entries(marks).flatMap(([key, change]) => (taken.has(key) ? [] : [change]));
  const answer = saved.length > 0 ? { ...base, saved } : base;

  const over = crew && crew !== 'failed' ? overCapScopes(crew, item.notes, answer) : [];
  // The server's count stands until the answer it refused changes.
  const refusedOver = sent.current.answer === JSON.stringify(answer) ? (acting.over_cap ?? []) : [];
  const rooms = new Map<string, NoteScope>();
  if (crew) for (const s of [...over, ...(item.over_cap ?? []), ...(acting.over_cap ?? []), ...Object.values(marks), ...Object.values(replacing)]) rooms.set(scopeKey(s), { member: s.member, scope: s.scope, repo: s.repo });
  const overBy = (key: string) => (refusedOver.find((s) => scopeKey(s) === key) ?? over.find((s) => scopeKey(s) === key))?.over;

  const scopes = new Map<string, NoteScope>(rooms);
  for (const n of grouped) scopes.set(scopeKey(n), { member: n.member, scope: n.scope, repo: n.repo });
  const sorted = [...scopes.values()].sort(byScope);
  const members = [...new Set(sorted.map((s) => s.member))];

  const refusedLine = acting.saved === undefined ? undefined : sent.current.saved[acting.saved];

  // A refusal opens the groups that hold what it names, once, so they can be closed again.
  const [opened, setOpened] = useState('');
  if (opened !== acting.error) {
    setOpened(acting.error);
    const note = checked.find((n) => n.id === acting.note);
    if (note?.check === 'covered') setSavedOpen(true);
    const named: NoteScope[] = [...(acting.over_cap ?? []), ...(refusedLine ? [refusedLine] : []), ...(note ? [note] : [])];
    setClosed((c) => {
      const next = { ...c };
      for (const s of named) {
        delete next[s.member];
        delete next[scopeKey(s)];
      }
      return next;
    });
  }

  // Peek leaves a saved-change refusal to this body, which shows it here when its line isn't on screen.
  const offLine = acting.saved !== undefined && (!refusedLine || closed[refusedLine.member] || closed[scopeKey(refusedLine)]);

  const editing = checked.some((n) => drafts[n.id] !== undefined);
  const why = editing
    ? 'Save or Cancel the open edit first.'
    : Object.keys(replacing).length > 0
      ? 'Save or Cancel the open replacement first.'
      : loading
        ? 'Loading saved lines…'
        : over.length > 0
          ? `${scopeName(over[0])} is ${over[0].over} over ${SAVED_MAX}: drop a proposal or remove a saved line.${over.length > 1 ? ` ${over.length - 1} more ${over.length > 2 ? 'scopes are' : 'scope is'} over too.` : ''}`
        : '';

  const setDraft = (id: string, e: NoteEdit | undefined) =>
    setDrafts((m) => {
      const next = { ...m };
      if (e === undefined) delete next[id];
      else next[id] = e;
      return next;
    });
  const send = () => {
    if (!d.canSend() || why) return;
    sent.current = { answer: JSON.stringify(answer), saved };
    const counts = { keep: 0, edit: 0, drop: 0 };
    for (const n of checked) counts[d.decision(n.id)!]++;
    const text = `Crew notes sent: ${counts.keep} kept, ${counts.edit} edited, ${counts.drop} dropped`;
    return acting.run('crew-notes', answer, () => text);
  };

  const dismiss = async (n: CrewNote) => {
    if (acting.note === n.id) acting.clear();
    setDismissError(undefined);
    closeRemove();
    const r = await call<{ answered?: string }>('POST', itemApi(entry, entry.id!, `/crew-notes/${encodeURIComponent(n.id)}/dismiss`), undefined, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (!r.ok) return setDismissError({ id: n.id, error: r.error });
    if (r.data?.answered) return fold('Crew notes dismissed');
    setDraft(n.id, undefined);
    dismissed(n.id);
  };

  const row = (n: CrewNote) => {
    const i = item.notes.indexOf(n) + 1;
    const dec = d.decision(n.id);
    const draft = drafts[n.id];
    const refused = acting.note === n.id;
    const pick = (v: 'keep' | 'drop') => {
      if (refused) acting.clear();
      closeRemove();
      setDraft(n.id, undefined);
      if (v === 'keep') d.keep(n.id);
      else d.drop(n.id);
      changed();
    };
    return (
      <section key={n.id} class="inbox-finding crew-note-card" aria-label={`Note card ${i}`}>
        <Button icon variant="quiet" class="crew-note-dismiss" label={`Dismiss note ${i}`} title="Dismiss this note" pending={itemKey(entry, `dismiss-note:${n.id}`)} disabled={off} onClick={() => dismiss(n)}>
          {DISMISS_ICON}
        </Button>
        <NoteText n={n} edited={dec === 'edit' && draft === undefined ? d.edit(n.id) : undefined} />
        {n.sources.length > 0 && (
          <div class="inbox-send-row">
            {n.sources.map((s, k) => (
              <span key={k} class="crew-source">
                {shown([s.ship, s.run_date].filter(Boolean).join(' · '))}
              </span>
            ))}
          </div>
        )}
        {draft !== undefined && (
          <EditForm
            n={n}
            i={i}
            draft={draft}
            setDraft={(e) => setDraft(n.id, e)}
            locked={off}
            cancel={() => setDraft(n.id, undefined)}
            save={() => {
              if (d.save(n.id, draft)) setDraft(n.id, undefined);
              changed();
            }}
          />
        )}
        {refused && acting.error && (
          <p class="inbox-error" role="alert">
            {acting.error}
          </p>
        )}
        {dismissError?.id === n.id && (
          <p class="inbox-error" role="alert">
            {dismissError.error}
          </p>
        )}
        <div class="inbox-send-row" role="group" aria-label={`Decision for note ${i}`}>
          <Button local label="Keep" pressed={dec === 'keep'} disabled={off} onClick={() => pick('keep')} />
          <Button
            label="Edit"
            pressed={dec === 'edit'}
            disabled={off}
            onClick={() => {
              if (refused) acting.clear();
              closeRemove();
              setDraft(n.id, d.edit(n.id) ?? { note: n.note, scope: n.scope, repo: n.repo });
            }}
          />
          <Button local label="Drop" pressed={dec === 'drop'} disabled={off} onClick={() => pick('drop')} />
        </div>
      </section>
    );
  };

  const room = (key: string, at: NoteScope) => {
    const k = overBy(key);
    const lines = crew && crew !== 'failed' ? savedLines(crew, at) : [];
    return (
      <section class="inbox-finding" aria-label={`Make room for ${scopeName(at)}`}>
        {k ? <b>{`${scopeName(at)}: ${k} over ${SAVED_MAX}`}</b> : <span class="inbox-eyebrow">Saved lines</span>}
        {crew === 'failed' ? (
          <span class="inbox-hint">Saved lines couldn't be loaded.</span>
        ) : (
          <ul class="crew-notes">
            {lines.map((line, i) => {
              const l: SavedLine = { member: at.member, scope: at.scope, ...(at.scope === 'repo' && { repo: at.repo }), line };
              const named = refusedLine && lineKey(refusedLine) === lineKey(l);
              return (
                <SavedRow
                  key={`${i} ${line}`}
                  at={l}
                  state={state}
                  taken={taken.has(lineKey(l))}
                  off={off}
                  error={named ? acting.error : ''}
                  touched={(undone) => {
                    if (undone && named) acting.clear();
                    closeRemove();
                  }}
                />
              );
            })}
          </ul>
        )}
      </section>
    );
  };

  const toggle = (key: string) => () => setClosed((c) => ({ ...c, [key]: !c[key] }));
  return (
    <>
      {members.map((member) => (
        <div key={member} class="crew-group-body">
          <Header label={shown(member)} open={!closed[member]} toggle={toggle(member)} />
          {!closed[member] && (
            <div class="crew-nest">
              {sorted
                .filter((s) => s.member === member)
                .map((s) => {
                  const key = scopeKey(s);
                  return (
                    <div key={key} class="crew-group-body">
                      <Header label={scopeName(s)} open={!closed[key]} toggle={toggle(key)} />
                      {!closed[key] && (
                        <div class="crew-nest">
                          {rooms.has(key) && room(key, rooms.get(key)!)}
                          {grouped.filter((n) => scopeKey(n) === key).map(row)}
                        </div>
                      )}
                    </div>
                  );
                })}
            </div>
          )}
        </div>
      ))}
      {covered.length > 0 && (
        <div class="crew-group-body">
          <Header label={`Already saved (${covered.length})`} open={savedOpen} toggle={() => setSavedOpen((o) => !o)} />
          {savedOpen && <div class="crew-nest">{covered.map(row)}</div>}
        </div>
      )}
      {processing > 0 && <span class="inbox-hint">{`${processing} still processing; ${processing === 1 ? 'it moves' : 'they move'} to the next item when you send.`}</span>}
      {offLine && <Failure message={acting.error} />}
      <div class="inbox-send-row">
        <Button label="Send" variant="primary" pending={itemKey(entry, 'crew-notes')} disabled={!d.canSend() || why !== '' || off} onClick={send} />
        {why && <span class="inbox-hint">{why}</span>}
      </div>
    </>
  );
}

const CONFIRM: Record<'keep' | 'drop', string> = {
  keep: "This adds the member to the fleet's crew for every later run and keeps its notes.",
  drop: 'The ad hoc file is deleted and its notes are discarded.',
};

export function CrewMemberBody({ entry, item, step, setStep, acting, decided }: { entry: Entry; item: CrewMemberItem; step: MemberStep; setStep: (s: MemberStep) => void; acting: Acting; decided: () => void }) {
  const off = acting.busy || acting.locked;
  const go = (s: MemberStep) => {
    acting.clear();
    if (s !== 'idle') decided();
    setStep(s);
  };
  const hidden = markHidden(item.definition);
  const answer = (decision: 'keep' | 'drop') => acting.run('crew-member', { decision }, (data) => crewMemberFold(decision, item.member, data));
  return (
    <>
      <div class="inbox-summary">
        <span class="inbox-eyebrow">Ad hoc member</span>
        <p class="inbox-summary-text">
          <b>{item.member}</b>
          {item.role ? ` · ${item.role}` : ''}
        </p>
        {item.ad_hoc_run && <span class="inbox-hint">Ad hoc run {item.ad_hoc_run}</span>}
      </div>
      <div class="inbox-proposal">
        <span class="inbox-eyebrow">Definition</span>
        {hidden.count > 0 && <span class="inbox-hint">This definition has {hidden.count} hidden characters, shown as ⟨U+…⟩.</span>}
        <pre class="inbox-pre inbox-definition">{hidden.text}</pre>
      </div>
      {item.notes.map((n, idx) => (
        <section key={n.id} class="inbox-finding" aria-label={`Note card ${idx + 1}`}>
          <NoteText n={n} />
          {acting.note === n.id && acting.error && (
            <p class="inbox-error" role="alert">
              {`${acting.error} These notes can't be edited here: Drop or Remove the item.`}
            </p>
          )}
        </section>
      ))}
      {step === 'idle' && (
        <div class="inbox-send-row">
          <Button label="Keep" variant="primary" disabled={off} onClick={() => go('keep')} />
          <Button label="Drop" variant="danger" disabled={off} onClick={() => go('drop')} />
        </div>
      )}
      {step !== 'idle' && (
        <div class={`inbox-ask confirm${step === 'drop' ? ' discard' : ''}`}>
          <p>{CONFIRM[step]}</p>
          <Actions class="inbox-send-row">
            <Button label={`${step === 'keep' ? 'Keep' : 'Drop'} ${item.member}`} variant={step === 'keep' ? 'primary' : 'danger'} pending={itemKey(entry, `crew-member:${step}`)} disabled={acting.locked} onClick={() => answer(step)} />
            <Button local label="Cancel" onClick={() => go('idle')} />
          </Actions>
        </div>
      )}
    </>
  );
}

const MISSION_CONFIRM: Record<'keep' | 'drop', string> = {
  keep: 'The mission is saved for every later ship in the fleet.',
  drop: 'The mission is discarded and nothing is saved.',
};

export function MissionBody({ entry, item, step, setStep, acting, decided }: { entry: Entry; item: MissionItem; step: MemberStep; setStep: (s: MemberStep) => void; acting: Acting; decided: () => void }) {
  const off = acting.busy || acting.locked;
  const go = (s: MemberStep) => {
    acting.clear();
    if (s !== 'idle') decided();
    setStep(s);
  };
  const hidden = markHidden(item.text);
  const answer = (decision: 'keep' | 'drop') => acting.run('mission', { decision }, (data) => missionFold(decision, item.name, data));
  return (
    <>
      <div class="inbox-summary">
        <span class="inbox-eyebrow">Mission</span>
        <p class="inbox-summary-text">
          <b>{item.name}</b>
        </p>
        <span class="inbox-hint">{scopeLine(item)}</span>
      </div>
      <div class="inbox-proposal">
        <span class="inbox-eyebrow">Mission text</span>
        {hidden.count > 0 && <span class="inbox-hint">This mission has {hidden.count} hidden characters, shown as ⟨U+…⟩.</span>}
        <pre class="inbox-pre inbox-definition">{hidden.text}</pre>
      </div>
      {step === 'idle' && (
        <div class="inbox-send-row">
          <Button label="Keep" variant="primary" disabled={off} onClick={() => go('keep')} />
          <Button label="Drop" variant="danger" disabled={off} onClick={() => go('drop')} />
        </div>
      )}
      {step !== 'idle' && (
        <div class={`inbox-ask confirm${step === 'drop' ? ' discard' : ''}`}>
          <p>{MISSION_CONFIRM[step]}</p>
          <Actions class="inbox-send-row">
            <Button label={`${step === 'keep' ? 'Keep' : 'Drop'} ${item.name}`} variant={step === 'keep' ? 'primary' : 'danger'} pending={itemKey(entry, `mission:${step}`)} disabled={acting.locked} onClick={() => answer(step)} />
            <Button local label="Cancel" onClick={() => go('idle')} />
          </Actions>
        </div>
      )}
    </>
  );
}
