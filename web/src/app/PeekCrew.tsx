import { useRef } from 'preact/hooks';
import { call, SLOW_TIMEOUT_MS } from './api';
import type { Entry } from './inbox';
import { MissionEditor, type Draft } from './MissionEditor';
import { readFields } from './missions';
import { pinnedPeek, useReleasePin } from './riskPin';
import { Sheet } from './Sheet';
import { crewMemberFold, missionFold, type MissionItem, type CrewMemberItem, type CrewNote, type NoteScope, markHidden, readCrewMember, scopeKey } from './crewItems';
import { Actions, Button } from './Button';
import { MarkdownView } from './MarkdownView';
import { splitNote } from './crew';
import { type Acting, itemKey } from './PeekItem';
import { listedStationName, needsUpdate } from './stations';
import { itemApi, otherStation } from './shipAddress';
import { useFocusOnClose, useShowRefusal } from './hooks/focus';

// Every string below was written by a ship and never renders as HTML: markdown goes through MarkdownView, whose renderer parses no raw HTML.

export type MemberStep = 'idle' | 'keep' | 'drop';

export const isCrewKind = (kind: string | undefined) => kind === 'crew_notes' || kind === 'crew_member' || kind === 'mission';

/** The item's crew object, which both kinds share the head fields of. */
export const readCrew = (entry: Entry): CrewMemberItem => readCrewMember(entry.item?.kind === 'crew_member' ? entry.item.crew_member : entry.item?.kind === 'mission' ? entry.item.mission : entry.item?.crew_notes);

const scopeLine = (n: Pick<CrewNote, 'scope' | 'repo'>) => (n.scope === 'repo' ? `Repo ${n.repo ?? ''}` : 'Fleet');

export const shown = (text: string) => markHidden(text).text;

export const scopeName = (s: NoteScope) => shown(`${s.member} · ${scopeLine(s)}`);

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

function NoteText({ n }: { n: CrewNote }) {
  return (
    <>
      <span class="inbox-eyebrow">
        {n.member}
        {n.role ? ` · ${n.role}` : ''}
      </span>
      <span class="inbox-eyebrow">{scopeLine(n)}</span>
      <MarkdownView src={n.note} variant="approval" class="inbox-why" />
      {n.replaces !== null && <SavedFact label="Replaces:" line={n.replaces} />}
    </>
  );
}

/** An old item from another station can be answered only there; one of this machine's waits to be converted at start. */
export function UpdateToAccept({ station }: { station?: string }) {
  const other = otherStation({ station });
  if (!other) return <p class="line">Admiral couldn't convert these old notes. It tries again each time it starts.</p>;
  const name = listedStationName(other);
  return <p class="line">{`Update Admiral on ${name ? shown(name) : 'that machine'} to accept these notes.`}</p>;
}

export function OldCrewNotesBody({ entry, item }: { entry: Entry; item: CrewMemberItem }) {
  return (
    <>
      <UpdateToAccept station={entry.station} />
      {item.notes.map((n, idx) => (
        <section key={n.id} class="inbox-finding" aria-label={`Note card ${idx + 1}`}>
          <NoteText n={n} />
          {n.sources.length > 0 && (
            <div class="inbox-send-row">
              {n.sources.map((s, k) => (
                <span key={k} class="crew-source">
                  {shown([s.ship, s.run_date].filter(Boolean).join(' · '))}
                </span>
              ))}
            </div>
          )}
        </section>
      ))}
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
  drop: 'The mission is discarded. You can restore it from Dropped on Missions.',
};

/** The editor over a refused Keep; saving there keeps the mission as edited. */
function FixSheet({ entry, item, refusal, onKept, onClose }: { entry: Entry; item: MissionItem; refusal: NonNullable<Acting['refusal']>; onKept: (text: string) => void; onClose: () => void }) {
  const saving = useRef(false);
  const fields = readFields(refusal.fields);
  const problems = refusal.problems ?? (refusal.field ? [{ field: refusal.field, message: refusal.error }] : []);
  const kept = useRef<{ file_written?: boolean }>({});
  const save = async (d: Draft) => {
    saving.current = true;
    const r = await call<{ name: string; file_written?: boolean }>('POST', itemApi(entry, entry.id!, '/mission'), { decision: 'edit', ...('fields' in d ? d.fields : d) }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    saving.current = false;
    if (r.ok) kept.current = r.data;
    return r;
  };
  return (
    <Sheet label={`Fix ${shown(item.name)}`} kind="launch-backdrop stop-backdrop" wide onClose={() => !saving.current && onClose()}>
      <MissionEditor
        label={`Fix ${shown(item.name)}`}
        initial={fields ? { fields } : { text: item.text }}
        named
        proposed={item.text}
        refused={{ problems: problems.map((p) => ({ field: p.field, message: shown(p.message) })), error: problems.length ? '' : shown(refusal.error) }}
        save={save}
        onSaved={(name) => onKept(missionFold('keep', item.name, { ...kept.current, name }))}
        onCancel={onClose}
      />
    </Sheet>
  );
}

export function MissionBody({ entry, item, step, setStep, acting, decided, fix, removing }: { removing?: boolean; entry: Entry; item: MissionItem; step: MemberStep; setStep: (s: MemberStep) => void; acting: Acting; decided: () => void; fix?: { editing: boolean; setEditing: (open: boolean) => void; fold: (text: string) => void } }) {
  const editing = !!fix?.editing;
  const opener = useRef<HTMLDivElement>(null);
  useFocusOnClose(editing, () => opener.current?.querySelector('button'));
  useReleasePin(entry.key);
  // The reason sits beside what it is about, where the phone's nav bar can't cover it.
  const reason = useRef<HTMLParagraphElement>(null);
  useShowRefusal(acting.refusals ?? 0, reason);
  // A station too old to read missions has no route to save one through.
  const fixable = !!fix && acting.refusal?.code === 'editable' && !(entry.station && needsUpdate(entry.station, 'missions'));
  const edit = (open: boolean) => {
    pinnedPeek.value = open ? entry.key : '';
    fix?.setEditing(open);
  };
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
      {!editing && step === 'idle' && (
        <div class="inbox-send-row">
          <Button label="Keep" variant="primary" disabled={off} onClick={() => go('keep')} />
          <Button label="Drop" variant="danger" disabled={off} onClick={() => go('drop')} />
        </div>
      )}
      {!editing && step !== 'idle' && (
        <div class={`inbox-ask confirm${step === 'drop' ? ' discard' : ''}`}>
          <p>{MISSION_CONFIRM[step]}</p>
          <Actions class="inbox-send-row">
            <Button label={`${step === 'keep' ? 'Keep' : 'Drop'} ${item.name}`} variant={step === 'keep' ? 'primary' : 'danger'} pending={itemKey(entry, `mission:${step}`)} disabled={acting.locked} onClick={() => answer(step)} />
            <Button local label="Cancel" onClick={() => go('idle')} />
          </Actions>
        </div>
      )}
      {acting.error && !removing ? (
        <p ref={reason} class="inbox-error peek-refusal" role="alert" tabIndex={-1}>
          {acting.error}
        </p>
      ) : null}
      {fixable && (
        <div class="inbox-send-row" ref={opener}>
          <Button local label="Open in editor" onClick={() => edit(true)} />
        </div>
      )}
      {editing && acting.refusal ? (
        <FixSheet
          entry={entry}
          item={item}
          refusal={acting.refusal}
          onKept={(text) => {
            fix?.fold(text);
            edit(false);
          }}
          onClose={() => edit(false)}
        />
      ) : null}
    </>
  );
}
