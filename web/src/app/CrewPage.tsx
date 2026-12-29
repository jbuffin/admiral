import type { ComponentChildren } from 'preact';
import { useEffect, useId, useReducer, useRef, useState, useMemo } from 'preact/hooks';
import { call, relayBudget, type Dock, type Fleet, type Result } from './api';
import { Actions, Button } from './Button';
import { CrewImport } from './CrewImport';
import { CrewNotesChange } from './CrewNotesChange';
import { ConnectGitHubLink, SharePanel, UnpublishConfirm, type SharingView } from './CrewShare';
import { CrewUpdate } from './CrewUpdate';
import { Flag } from './Flag';
import { fleetAddress, fleetRef, type FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { usePollUntil } from './hooks/poll';
import { ModelSelect } from './LaunchPickers';
import { MarkdownView } from './MarkdownView';
import { crewPath, go, loc } from './router';
import { Sheet } from './Sheet';
import { peekPath } from './shipAddress';
import { SkillPicker } from './SkillPicker';
import {
  ADD_CREW_START,
  BASED_ON_ROLES,
  CUSTOM_ROLE,
  HARNESSES,
  ROLES,
  addCrewStep,
  addShownFields,
  attached,
  canDraft,
  clearProblems,
  DESCRIPTION_MAX,
  createBody,
  createMember,
  crewApi,
  draftCrew,
  fieldError,
  formOf,
  groupMembers,
  memberBody,
  moveChoices,
  moveTarget,
  noteCount,
  normalizeCrew,
  scopesOf,
  shownFields,
  splitNote,
  updateWords,
  type CrewData,
  type CrewMember,
  type DraftProblem,
  type NewMemberForm,
  type Notes,
  type Scope,
  type UpdateStates,
} from './crew';

const CREW_COLORS = 5;

function Avatar({ name }: { name: string }) {
  let h = 0;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) % 9973;
  return (
    <svg class="crew-avatar" width="22" height="22" viewBox="0 0 8.5 8.5" aria-hidden="true" style={{ '--crew': `var(--crew-${h % CREW_COLORS}, #7FC8FF)` }}>
      <rect x="0.8" y="0.8" width="6.9" height="6.9" rx="1.3" style="fill:var(--crew,#7FC8FF)" />
      <rect x="2.4" y="3.1" width="1.2" height="1.2" fill="#14304A" />
      <rect x="4.9" y="3.1" width="1.2" height="1.2" fill="#14304A" />
    </svg>
  );
}

function roleLine(m: CrewMember) {
  return ROLES.includes(m.role) || !m['based-on'] ? m.role : `${m.role}, based on ${m['based-on']}`;
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

function MemberRow({ m, current, states }: { m: CrewMember; current: boolean; states: UpdateStates | null }) {
  const search = fleetSearch.value;
  const n = noteCount(m.notes);
  const words = updateWords(m, states);
  return (
    <li class="crew-item">
      <a
        class="crew-row"
        href={crewPath(m.name) + search}
        aria-current={current ? 'page' : undefined}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(crewPath(m.name), search);
        }}
      >
        <Avatar name={m.name} />
        <span class="crew-main">
          <span class="crew-title">
            <span class="crew-name">{m.name}</span>
            {m.customized ? <span class="pill">customized</span> : null}
            {words ? <span class="pill">{words}</span> : null}
          </span>
          <span class="crew-sub">{roleLine(m)}</span>
          {m['pick-me-when'] ? <span class="crew-pick">{m['pick-me-when']}</span> : null}
        </span>
        <span class="crew-side">
          {m.harness ? <Flag harness={m.harness} size="row" label={`runs on ${m.harness}`} /> : null}
          {n > 0 ? <span class="crew-count">{plural(n, 'note')}</span> : null}
        </span>
      </a>
    </li>
  );
}

function Group({ id, title, empty, members, selected, states }: { id: string; title: string; empty: string; members: CrewMember[]; selected: string | null; states: UpdateStates | null }) {
  return (
    <section class="crew-group" aria-labelledby={id}>
      <h2 id={id} class="group-head">
        {title} <span class="count">{members.length}</span>
      </h2>
      {members.length === 0 ? (
        empty ? <p class="muted">{empty}</p> : null
      ) : (
        <ul class="ship-list">
          {members.map((m) => (
            <MemberRow key={m.name} m={m} current={m.name === selected} states={states} />
          ))}
        </ul>
      )}
    </section>
  );
}

function Field({ label, error, children }: { label: string; error?: string; children: (a: { id: string; 'aria-describedby'?: string; 'aria-invalid'?: boolean }) => ComponentChildren }) {
  const id = useId();
  const errId = `${id}-err`;
  return (
    <div class="field crew-field">
      <label for={id}>{label}</label>
      {children({ id, 'aria-describedby': error ? errId : undefined, 'aria-invalid': error ? true : undefined })}
      {error ? (
        <p id={errId} class="note error">
          {error}
        </p>
      ) : null}
    </div>
  );
}

/** The form an edit and an Add crew draft share. A draft's problems sit beside their fields until the field changes. */
const COUNT_FROM = 3500;

function MemberEditor({
  label,
  fleet,
  docks,
  pageHarness,
  members,
  self,
  initial,
  named,
  lockedTo,
  problems = [],
  saveLabel = 'Save',
  secondaryLabel,
  onSecondary,
  onSubmit,
  onSaved,
}: {
  label: string;
  fleet: FleetAddress;
  /** The fleet's docks, and the page's selected harness, which lists the models for a member with no Harness of its own. */
  docks: Dock[];
  pageHarness: string;
  members: CrewMember[];
  self?: string;
  initial: NewMemberForm;
  named: boolean;
  lockedTo?: string;
  problems?: DraftProblem[];
  saveLabel?: string;
  secondaryLabel: string;
  onSecondary: () => void;
  onSubmit: (f: NewMemberForm) => Promise<Result<unknown>>;
  onSaved: (f: NewMemberForm) => Promise<void> | void;
}) {
  const [f, setF] = useState<NewMemberForm>(initial);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<{ field: string | null; message: string } | null>(null);
  const [open, setOpen] = useState<DraftProblem[]>(problems);
  const modelErrId = useId();
  const shown = named ? addShownFields(f.role) : shownFields(f.role);
  const set = (k: keyof NewMemberForm) => (e: Event) => {
    setF({ ...f, [k]: (e.currentTarget as HTMLInputElement).value });
    setOpen(clearProblems(open, k));
  };
  const custom = f.role === CUSTOM_ROLE;
  const fixChecker = f.role === 'fix-checker';
  const at = (field: string) => (err?.field === field ? err.message : open.find((p) => p.field === field)?.message);
  const unplaced = open.filter((p) => !shown.includes(p.field));
  const save = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setErr(null);
    const r = await onSubmit(f);
    if (!r.ok) {
      setErr(fieldError(r, shown));
      setBusy(false);
      return;
    }
    await onSaved(f);
  };
  return (
    <form class="crew-form" aria-label={label} onSubmit={save}>
      {err && err.field === null ? (
        <p class="alert" role="alert">
          {err.message}
        </p>
      ) : null}
      {unplaced.map((p) => (
        <p key={p.field} class="note error">
          {p.message}
        </p>
      ))}
      {lockedTo ? (
        <p class="note">
          {custom ? 'Role and based on come' : 'Role comes'} from the built-in {lockedTo}, so they stay as they are.
        </p>
      ) : null}
      {named ? (
        <Field label="Name" error={at('name')}>
          {(a) => <input {...a} type="text" value={f.name} autocapitalize="off" autocomplete="off" spellcheck={false} onInput={set('name')} />}
        </Field>
      ) : null}
      <Field label="Role" error={at('role')}>
        {(a) => (
          <select {...a} value={f.role} disabled={!!lockedTo} onChange={set('role')}>
            {ROLES.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
            <option value={CUSTOM_ROLE}>Custom…</option>
          </select>
        )}
      </Field>
      {custom ? (
        <Field label="Custom role" error={at('role')}>
          {(a) => <input {...a} type="text" value={f.customRole} readOnly={!!lockedTo} onInput={set('customRole')} />}
        </Field>
      ) : null}
      {custom ? (
        <Field label="Based on" error={at('based-on')}>
          {(a) => (
            <select {...a} value={f.basedOn} disabled={!!lockedTo} onChange={set('basedOn')}>
              {f.basedOn === '' ? <option value="">Choose a built-in role</option> : null}
              {BASED_ON_ROLES.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          )}
        </Field>
      ) : null}
      <Field label="Pick me when" error={at('pick-me-when')}>
        {(a) => <input {...a} type="text" value={f.pickMeWhen} onInput={set('pickMeWhen')} />}
      </Field>
      {fixChecker ? null : (
        <SkillPicker
          fleet={fleet}
          harness={f.harness}
          skills={f.skills}
          onChange={(skills) => {
            setF({ ...f, skills });
            setOpen(clearProblems(open, 'skills'));
          }}
          role={custom ? f.customRole.trim() : f.role}
          pickMeWhen={f.pickMeWhen}
          members={members}
          self={self}
          error={at('skills')}
        />
      )}
      <div class="pair">
        <div class="crew-field">
          <ModelSelect
            key={f.harness || pageHarness}
            dock={docks.find((d) => d.harness === (f.harness || pageHarness))}
            model={f.model}
            onModel={(model) => {
              setF({ ...f, model });
              setOpen(clearProblems(open, 'model'));
            }}
            describedBy={at('model') ? `${modelErrId}` : undefined}
          />
          {at('model') ? (
            <p id={modelErrId} class="note error">
              {at('model')}
            </p>
          ) : null}
        </div>
        <Field label="Harness" error={at('harness')}>
          {(a) => (
            <select {...a} value={f.harness} onChange={set('harness')}>
              <option value="">none</option>
              {f.harness && !HARNESSES.includes(f.harness) ? <option value={f.harness}>{f.harness}</option> : null}
              {HARNESSES.map((h) => (
                <option key={h} value={h}>
                  {h}
                </option>
              ))}
            </select>
          )}
        </Field>
      </div>
      {fixChecker ? null : (
        <Field label="Instructions" error={at('instructions')}>
          {(a) => <textarea {...a} rows={8} value={f.instructions} onInput={set('instructions')} />}
        </Field>
      )}
      <Actions class="crew-actions">
        <Button type="submit" variant="primary" label={saveLabel} busy={busy} />
        <Button label={secondaryLabel} onClick={onSecondary} />
      </Actions>
    </form>
  );
}

function EditForm({ member, members, fleet, harness, docks, pageHarness, onDone, onSaved }: { member: CrewMember; members: CrewMember[]; fleet: FleetAddress; harness: string; docks: Dock[]; pageHarness: string; onDone: () => void; onSaved: () => Promise<void> }) {
  return (
    <MemberEditor
      label={`Edit ${member.name}`}
      fleet={fleet}
      docks={docks}
      pageHarness={pageHarness}
      members={members}
      self={member.name}
      initial={{ ...formOf(member), name: '' }}
      named={false}
      lockedTo={member.customized ? member.name : undefined}
      secondaryLabel="Cancel"
      onSecondary={onDone}
      onSubmit={(f) => call('PUT', crewApi(fleet, harness, `/members/${encodeURIComponent(member.name)}`), memberBody(f))}
      onSaved={async () => {
        await onSaved();
        onDone();
      }}
    />
  );
}

/** Describe, draft, review: nothing reaches disk until the editor's Save. */
function AddCrewPanel({ fleet, harness, docks, pageHarness, members, onClose, onCreated }: { fleet: FleetAddress; harness: string; docks: Dock[]; pageHarness: string; members: CrewMember[]; onClose: () => void; onCreated: (name: string) => Promise<void> }) {
  const [s, send] = useReducer(addCrewStep, ADD_CREW_START);
  const abort = useRef<AbortController | null>(null);
  const textId = useId();
  const countId = `${textId}-count`;
  const length = [...s.description].length;
  const drafting = s.phase === 'drafting';
  useEffect(() => {
    if (!drafting) return;
    const t = setInterval(() => send({ type: 'tick' }), 1000);
    return () => clearInterval(t);
  }, [drafting]);
  useEffect(() => () => abort.current?.abort(), []);
  const draft = async () => {
    if (!canDraft(s.description)) return;
    send({ type: 'draft' });
    abort.current?.abort();
    const ctl = new AbortController();
    abort.current = ctl;
    const result = await draftCrew(fleet, s.description, ctl.signal, harness);
    if (abort.current === ctl) send({ type: 'result', result });
  };
  const stop = () => {
    abort.current?.abort();
    abort.current = null;
    send({ type: 'stop' });
  };
  const describing = s.phase === 'describe' || s.phase === 'failed' || s.phase === 'nojudge';
  return (
    <section class="crew-add" aria-label="Add crew">
      <h2 class="crew-add-head">Add crew</h2>
      {s.phase === 'draft' && s.form ? (
        <>
          <p class="note">Drafted from your description. Check every field before you save; nothing is written until you do.</p>
          <MemberEditor
            label="New crew member"
            fleet={fleet}
            docks={docks}
            pageHarness={pageHarness}
            members={members}
            initial={s.form}
            named
            problems={s.problems}
            secondaryLabel="Discard"
            onSecondary={() => send({ type: 'discard' })}
            onSubmit={(f) => createMember(fleet, createBody(f))}
            onSaved={(f) => onCreated(f.name.trim())}
          />
        </>
      ) : (
        <>
          <div class="field crew-field">
            <label for={textId}>Describe the member</label>
            <textarea id={textId} rows={6} value={s.description} readOnly={drafting} aria-describedby={length > COUNT_FROM ? countId : undefined} onInput={(e) => send({ type: 'edit', description: (e.currentTarget as HTMLTextAreaElement).value })} />
            {length > COUNT_FROM ? (
              <p id={countId} class={`note${length > DESCRIPTION_MAX ? ' error' : ''}`}>
                {length} / {DESCRIPTION_MAX}
                {length > DESCRIPTION_MAX ? ' The description is too long; shorten it to draft.' : ''}
              </p>
            ) : null}
          </div>
          {s.phase === 'nojudge' ? (
            <p class="alert" role="alert">
              Drafting needs a harness proven to run with no tools and no network. Run the harness checks in Settings.{s.reason ? ` ${s.reason}` : ''}
            </p>
          ) : null}
          {s.phase === 'failed' ? (
            <p class="alert" role="alert">
              {s.error}
            </p>
          ) : null}
          {drafting ? (
            <p class="line" role="status">
              Drafting… {s.seconds}s
            </p>
          ) : null}
          <Actions class="crew-actions">
            {drafting ? <Button key="stop" label="Stop" onClick={stop} /> : <Button key="draft" variant="primary" label={s.phase === 'failed' ? 'Try again' : 'Draft'} disabled={!canDraft(s.description)} onClick={draft} />}
            {describing ? <Button label="Cancel" onClick={onClose} /> : null}
          </Actions>
        </>
      )}
    </section>
  );
}

function RenameSheet({ member, fleet, harness, onClose, onRenamed }: { member: CrewMember; fleet: FleetAddress; harness: string; onClose: () => void; onRenamed: (to: string) => Promise<void> }) {
  const [to, setTo] = useState(member.name);
  const [carry, setCarry] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    const name = to.trim();
    setBusy(true);
    setError('');
    const r = await call('POST', crewApi(fleet, harness, `/members/${encodeURIComponent(member.name)}/rename`), { to: name, carry_notes: carry });
    if (!r.ok) {
      setError(r.error);
      setBusy(false);
      return;
    }
    await onRenamed(name);
  };
  const left = member.customized ? `with the built-in ${member.name}` : 'under Unclaimed';
  return (
    <Sheet label={`Rename ${member.name}`} onClose={onClose}>
      <form class="crew-form" onSubmit={submit}>
        <Field label="New name">{(a) => <input {...a} type="text" value={to} autocapitalize="none" autocomplete="off" onInput={(e) => setTo((e.currentTarget as HTMLInputElement).value)} />}</Field>
        <label class="check">
          <input type="checkbox" checked={carry} onChange={(e) => setCarry((e.currentTarget as HTMLInputElement).checked)} />
          Carry notes
        </label>
        <p class="note">Checked moves its notes to the new name; unchecked leaves the notes {left}.</p>
        {error ? (
          <p class="alert" role="alert">
            {error}
          </p>
        ) : null}
        <Actions class="crew-actions">
          <Button type="submit" variant="primary" label="Rename" busy={busy} disabled={!to.trim() || to.trim() === member.name} />
          <Button label="Cancel" onClick={onClose} />
        </Actions>
      </form>
    </Sheet>
  );
}

/** The stamp as muted text, then only the fact through chat's renderer. */
function NoteText({ text }: { text: string }) {
  const { stamp, fact } = splitNote(text);
  return (
    <div class="crew-note-text">
      {stamp ? <span class="crew-note-stamp">{stamp}</span> : null}
      <MarkdownView src={fact} class="msg" />
    </div>
  );
}

type NoteMode = { kind: 'edit'; text: string } | { kind: 'move'; to: string; typed: string };

function NoteItem({ pendingBase, text, scope, notes, mode, setMode, busy, error, run }: { pendingBase: readonly string[]; text: string; scope: Scope; notes: Notes; mode: NoteMode | null; setMode: (m: NoteMode | null) => void; busy: boolean; error: string; run: (body: object) => Promise<void> }) {
  const base = { scope: scope.scope, repo: scope.repo, note: text };
  if (mode?.kind === 'edit') {
    return (
      <li class="crew-note editing">
        {splitNote(text).stamp ? <span class="crew-note-stamp">{splitNote(text).stamp}</span> : null}
        <textarea aria-label="Note text" rows={2} value={mode.text} onInput={(e) => setMode({ kind: 'edit', text: (e.currentTarget as HTMLTextAreaElement).value })} />
        {error ? <p class="note error">{error}</p> : null}
        <Actions class="crew-actions">
          <Button variant="primary" label="Save" disabled={busy || !mode.text.trim()} onClick={() => run({ op: 'edit', ...base, text: mode.text.trim() })} />
          <Button label="Cancel" onClick={() => setMode(null)} />
        </Actions>
      </li>
    );
  }
  if (mode?.kind === 'move') {
    const choices = moveChoices(notes, scope);
    const target = moveTarget(mode.to, mode.typed);
    return (
      <li class="crew-note editing">
        <NoteText text={text} />
        <select aria-label="Move to" value={mode.to} onChange={(e) => setMode({ ...mode, to: (e.currentTarget as HTMLSelectElement).value })}>
          {choices.map((c) => (
            <option key={c.value} value={c.value}>
              {c.label}
            </option>
          ))}
        </select>
        {mode.to === 'typed' ? <input type="text" aria-label="Repository, owner/repo" placeholder="owner/repo" value={mode.typed} autocapitalize="none" onInput={(e) => setMode({ ...mode, typed: (e.currentTarget as HTMLInputElement).value })} /> : null}
        {error ? <p class="note error">{error}</p> : null}
        <Actions class="crew-actions">
          <Button variant="primary" label="Move" disabled={busy || !target} onClick={() => target && run({ op: 'move', ...base, to: target })} />
          <Button label="Cancel" onClick={() => setMode(null)} />
        </Actions>
      </li>
    );
  }
  return (
    <li class="crew-note">
      <NoteText text={text} />
      <Actions class="crew-actions">
        <Button variant="quiet" label="Edit note" disabled={busy} onClick={() => setMode({ kind: 'edit', text: splitNote(text).fact })}>
          Edit
        </Button>
        <Button variant="quiet" label="Move note" disabled={busy} onClick={() => setMode({ kind: 'move', to: moveChoices(notes, scope)[0].value, typed: '' })}>
          Move
        </Button>
        <Button variant="quiet" label="Delete note" disabled={busy} pending={[...pendingBase, 'note', scope.key, text, 'delete']} onClick={() => run({ op: 'delete', ...base })}>
          Delete
        </Button>
      </Actions>
    </li>
  );
}

/** A member's notes by scope. Regions in the detail; plain headings under Unclaimed, so a scope name is one region at most. */
function NoteScopes({ member, notes, regions, fleet, harness, reload }: { member: string; notes: Notes; regions: boolean; fleet: FleetAddress; harness: string; reload: () => Promise<void> }) {
  const [open, setOpen] = useState<{ key: string; text: string; mode: NoteMode } | null>(null);
  const [busy, setBusy] = useState(false);
  const [raised, setRaised] = useState<{ message: string; seen: string } | null>(null);
  const uid = useId();
  const seen = JSON.stringify(notes);
  // An error holds only while the notes are the ones it was raised on; a reload that changes them supersedes it.
  const error = raised && raised.seen === seen ? raised.message : '';
  const run = async (body: object) => {
    setBusy(true);
    setRaised(null);
    const r = await call('POST', crewApi(fleet, harness, '/notes'), { member, ...body });
    if (!r.ok) {
      setRaised({ message: r.status === 409 ? 'That note changed or there is no room for it, so the notes are reloaded. Try again.' : r.error, seen });
      if (r.status === 409) {
        setOpen(null);
        await reload();
      }
    } else {
      setOpen(null);
      await reload();
    }
    setBusy(false);
  };
  const scopes = scopesOf(notes);
  if (scopes.length === 0) return null;
  return (
    <>
      {error && !open ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {scopes.map((s) => {
        const headId = `${uid}-${s.key}`;
        const list = (
          <ul class="crew-notes">
            {s.notes.map((text, i) => {
              const mine = open?.key === s.key && open.text === text;
              return <NoteItem pendingBase={['member', fleetRef(fleet), harness, member]} key={`${i}:${text}`} text={text} scope={s} notes={notes} mode={mine ? open!.mode : null} setMode={(m) => setOpen(m ? { key: s.key, text, mode: m } : null)} busy={busy} error={mine ? error : ''} run={run} />;
            })}
          </ul>
        );
        return regions ? (
          <section key={s.key} class="crew-scope" aria-labelledby={headId}>
            <h3 id={headId}>{s.title}</h3>
            {list}
          </section>
        ) : (
          <div key={s.key} class="crew-scope">
            <h4>{s.title}</h4>
            {list}
          </div>
        );
      })}
    </>
  );
}

function Detail({ member, members, fleet, harness, docks, pageHarness, sharing, view, states, reload, afterUpdate, afterRename, afterDelete }: { member: CrewMember; members: CrewMember[]; fleet: FleetAddress; harness: string; docks: Dock[]; pageHarness: string; sharing?: Fleet['crew_sharing']; view?: SharingView; states: UpdateStates | null; reload: () => Promise<void>; afterUpdate: () => Promise<void>; afterRename: (to: string) => Promise<void>; afterDelete: () => Promise<void> }) {
  // The fleet prop is stale after a repo is created here, so the new repo is kept beside it.
  const [made, setMade] = useState('');
  const shareRepo = made || view?.crew_sharing.share_repo || sharing?.share_repo || '';
  const [sharingOpen, setSharingOpen] = useState(false);
  const [unpublishing, setUnpublishing] = useState(false);
  const [editing, setEditing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [makingMine, setMakingMine] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [detaching, setDetaching] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const act = async (fn: () => Promise<{ ok: boolean; error?: string }>, then: () => Promise<void>) => {
    setBusy(true);
    setError('');
    const r = await fn();
    if (!r.ok) setError(r.error ?? 'The request failed.');
    else await then();
    setBusy(false);
  };
  const path = `/members/${encodeURIComponent(member.name)}`;
  const builtIn = member.layer === 'built-in';
  const words = updateWords(member, states);
  const follows = attached(member);
  const canUpdate = follows && words === 'Update available';
  return (
    <article class="crew-detail">
      <header class="crew-head">
        <Avatar name={member.name} />
        <h2>{member.name}</h2>
        {member.customized ? <span class="pill">customized</span> : null}
        {member.published ? (
          shareRepo ? (
            <a class="pill" href={`https://github.com/${shareRepo}/blob/HEAD/crew/${encodeURIComponent(member.name)}.md`} target="_blank" rel="noopener noreferrer">
              Published
            </a>
          ) : (
            <span class="pill">Published</span>
          )
        ) : null}
        {member.shared ? (
          <>
            {member.shared_url ? (
              <a class="pill" href={member.shared_url} target="_blank" rel="noopener noreferrer">
                Shared by {member.shared.owner}
              </a>
            ) : (
              <span class="pill">Shared by {member.shared.owner}</span>
            )}
            <span class="muted">
              {member.shared.commit.slice(0, 7)}
              {member.shared.tag ? ` ${member.shared.tag}` : ''}
            </span>
          </>
        ) : null}
        {words ? <span class="pill">{words}</span> : null}
        {member.harness ? <Flag harness={member.harness} size="header" label={`runs on ${member.harness}`} /> : null}
      </header>
      <p class="crew-sub">{roleLine(member)}</p>
      {member.shared?.detached ? <p class="note">Edited here, so it no longer gets updates from {member.shared.owner}/{member.shared.repo}.</p> : null}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="crew-actions">
        {builtIn ? (
          <Button variant="primary" label="Customize for this fleet" pending={['member', fleetRef(fleet), harness, member.name, 'customize']} onClick={() => act(() => call('POST', crewApi(fleet, harness, `${path}/customize`)), reload)} />
        ) : (
          <>
            {canUpdate ? <Button label="Update" disabled={busy || updating} onClick={() => setUpdating(true)} /> : null}
            <Button label="Edit" disabled={busy || editing || detaching} onClick={() => (follows ? setDetaching(true) : setEditing(true))} />
            <Button label="Rename" disabled={busy} onClick={() => setRenaming(true)} />
            {sharing?.enabled && view?.connected && !member.shared && !member.sidecar_unreadable ? <Button label="Share" disabled={busy} onClick={() => setSharingOpen(true)} /> : null}
            {member.published ? <Button label="Unpublish" disabled={busy || unpublishing} onClick={() => setUnpublishing(true)} /> : null}
            {member.shared || member.sidecar_unreadable ? <Button label="Make mine" disabled={busy || makingMine} onClick={() => setMakingMine(true)} /> : null}
            <Button variant="danger" label="Delete" disabled={busy || confirming} onClick={() => setConfirming(true)} />
          </>
        )}
      </Actions>
      {sharing?.enabled && view && !view.connected && !builtIn ? (
        <p class="note">
          Sharing needs GitHub.{' '}
          <ConnectGitHubLink fleet={fleet} />
        </p>
      ) : null}
      {unpublishing ? (
        <UnpublishConfirm
          name={member.name}
          fleet={fleet}
          harness={harness}
          onCancel={() => setUnpublishing(false)}
          onDone={async () => {
            setUnpublishing(false);
            await reload();
          }}
          onGone={async () => {
            setUnpublishing(false);
            await reload();
          }}
        />
      ) : null}
      {detaching && member.shared ? (
        <div class="crew-confirm">
          <p>Editing detaches this member from {member.shared.owner}/{member.shared.repo}. It won't get updates.</p>
          <Actions class="crew-actions">
            <Button variant="primary" label="Continue" onClick={() => { setDetaching(false); setEditing(true); }} />
            <Button label="Cancel" onClick={() => setDetaching(false)} />
          </Actions>
        </div>
      ) : null}
      {updating && follows ? <CrewUpdate name={member.name} fleet={fleet} harness={harness} reload={reload} onApplied={afterUpdate} onClose={() => setUpdating(false)} /> : null}
      {makingMine ? (
        <div class="crew-confirm">
          <p>{member.shared ? `Stop tracking ${member.shared.owner}/${member.shared.repo}? This member will no longer get updates or show who shared it.` : 'Stop tracking where this member came from? This member will no longer get updates or show who shared it.'}</p>
          <Actions class="crew-actions">
            <Button variant="primary" label="Confirm" pending={['member', fleetRef(fleet), harness, member.name, 'make-mine']} onClick={() => act(() => call('POST', crewApi(fleet, harness, `${path}/make-mine`)), async () => { setMakingMine(false); await reload(); })} />
            <Button label="Cancel" onClick={() => setMakingMine(false)} />
          </Actions>
        </div>
      ) : null}
      {confirming ? (
        <div class="crew-confirm">
          <p>{member.customized ? `Delete this fleet's ${member.name}? The built-in one takes its place.` : `Delete ${member.name}? Its notes stay under Unclaimed.`}</p>
          <Actions class="crew-actions">
            <Button variant="danger" label="Confirm delete" pending={['member', fleetRef(fleet), harness, member.name, 'delete']} onClick={() => act(() => call('DELETE', crewApi(fleet, harness, path)), afterDelete)} />
            <Button label="Cancel" onClick={() => setConfirming(false)} />
          </Actions>
        </div>
      ) : null}
      {sharingOpen ? (
        <SharePanel member={member} fleet={fleet} harness={harness} repo={shareRepo} login={view?.login ?? ''} onRepo={setMade} onPublished={reload} onClose={() => setSharingOpen(false)} />
      ) : editing ? (
        <EditForm member={member} members={members} fleet={fleet} harness={harness} docks={docks} pageHarness={pageHarness} onDone={() => setEditing(false)} onSaved={reload} />
      ) : (
        <dl class="crew-facts">
          {member['pick-me-when'] ? (
            <>
              <dt>Pick me when</dt>
              <dd>{member['pick-me-when']}</dd>
            </>
          ) : null}
          {member['based-on'] && !ROLES.includes(member.role) ? (
            <>
              <dt>Based on</dt>
              <dd>{member['based-on']}</dd>
            </>
          ) : null}
          {member.model ? (
            <>
              <dt>Model</dt>
              <dd>{member.model}</dd>
            </>
          ) : null}
          {member.skills.length > 0 ? (
            <>
              <dt>Skills</dt>
              <dd>
                <ul class="crew-skills">
                  {member.skills.map((s) => (
                    <li key={s}>{s}</li>
                  ))}
                </ul>
              </dd>
            </>
          ) : null}
          {member.instructions ? (
            <>
              <dt>Instructions</dt>
              <dd>
                <MarkdownView src={member.instructions} class="crew-instructions" />
              </dd>
            </>
          ) : null}
        </dl>
      )}
      <NoteScopes member={member.name} notes={member.notes} regions fleet={fleet} harness={harness} reload={reload} />
      {renaming ? (
        <RenameSheet
          member={member}
          fleet={fleet}
          harness={harness}
          onClose={() => setRenaming(false)}
          onRenamed={async (to) => {
            setRenaming(false);
            await afterRename(to);
          }}
        />
      ) : null}
    </article>
  );
}

function Unclaimed({ data, fleet, harness, reload }: { data: CrewData; fleet: FleetAddress; harness: string; reload: () => Promise<void> }) {
  if (data.unclaimed.length === 0) return null;
  return (
    <section class="crew-group" aria-labelledby="crew-unclaimed">
      <h2 id="crew-unclaimed" class="group-head">
        Unclaimed notes
      </h2>
      <p class="muted">Notes no built-in or fleet member uses.</p>
      {data.unclaimed.map((u) => (
        <div key={u.member} class="crew-unclaimed">
          <h3>{u.member}</h3>
          <NoteScopes member={u.member} notes={u.notes} regions={false} fleet={fleet} harness={harness} reload={reload} />
        </div>
      ))}
    </section>
  );
}

interface CrewProps {
  fleet: Fleet;
  name: string | null;
  title: boolean;
  phone: boolean;
}

const tidyOutcome = (state?: string) =>
  state === 'ready'
    ? 'Checked the notes. A tidy proposal is in the Inbox.'
    : state === 'failed'
      ? "The tidy didn't finish."
      : state === 'waiting'
        ? 'The tidy is waiting for room among the open proposals.'
        : 'Checked the notes. Nothing from this tidy is waiting.';

export function CrewPage(props: CrewProps) {
  const { key, station } = fleetAddress(props.fleet);
  // One object per fleet, so effects that read it run on a switch and not on every render.
  const at = useMemo((): FleetAddress => (station ? { station, key } : { key }), [key, station]);
  return <OwnCrew {...props} at={at} />;
}

function OwnCrew({ fleet, at, name, title, phone }: CrewProps & { at: FleetAddress }) {
  const [data, setData] = useState<CrewData | null>(null);
  const [failed, setFailed] = useState('');
  const [harness, setHarness] = useState('');
  const seq = useRef(0);
  const search = fleetSearch.value;

  const [importing, setImporting] = useState(false);
  const [view, setView] = useState<SharingView | undefined>();
  const sharingOn = !!fleet.crew_sharing?.enabled;

  const load = async () => {
    const mine = ++seq.current;
    // Sharing asks the station's gh, which can take longer than the member list, so the list doesn't wait for it.
    if (sharingOn) {
      void call<SharingView>('GET', crewApi(at, harness, '/sharing'), undefined, undefined, relayBudget(at)).then((v) => {
        if (mine === seq.current) setView(v.ok ? v.data : undefined);
      });
    } else setView(undefined);
    const r = await call<Record<string, unknown>>('GET', crewApi(at, harness));
    if (mine !== seq.current) return;
    if (r.ok) {
      setData(normalizeCrew(r.data ?? {}));
      setFailed('');
    } else setFailed(r.error);
  };
  useEffect(() => {
    void load();
  }, [at, harness, sharingOn]);

  // The page-open check; until it answers the list shows what the last check stored.
  const [states, setStates] = useState<UpdateStates | null>(null);
  const [checking, setChecking] = useState(true);
  // Bumped to check again after an update was applied.
  const [checkRound, setCheckRound] = useState(0);
  const checked = useRef('');
  usePollUntil(
    async (isLive) => {
      const where = `${at.key}/${harness}`;
      // A new round of the same fleet keeps what is shown; another fleet or harness starts blank.
      if (!checked.current.startsWith(`${where}#`)) setStates(null);
      checked.current = `${where}#${checkRound}`;
      setChecking(true);
      const r = await call<{ updates: UpdateStates | null }>('GET', crewApi(at, harness, '/updates'), undefined, undefined, relayBudget(at));
      if (!isLive()) return true;
      setChecking(false);
      if (r.ok) setStates(r.data.updates ?? {});
      return true;
    },
    [at, harness, checkRound],
    { everyMs: 1000 },
  );

  // Tagged with its fleet, so it doesn't follow a switch to another.
  const [consolidated, setConsolidated] = useState<{ fleet: string; said?: string; error?: string; checking?: boolean; item?: string } | null>(null);
  const consolidate = async () => {
    setConsolidated(null);
    const r = await call<{ id: string }>('POST', crewApi(at, '', '/notes/consolidate'), {});
    if (!r.ok) return setConsolidated({ fleet: fleetRef(at), error: r.error });
    setConsolidated(
      r.data.id
        ? { fleet: fleetRef(at), checking: true, said: 'Checking the notes. A proposal shows in the Inbox if there is something to combine.' }
        : { fleet: fleetRef(at), said: 'There is nothing to tidy.' },
    );
  };
  usePollUntil(
    async (isLive) => {
      const r = await call<{ tidy?: { state: string; item: string } | null }>('GET', crewApi(at, '', '/notes/change'), undefined, undefined, relayBudget(at));
      if (!isLive()) return true;
      if (!r.ok) return r.status === 404;
      const { tidy } = r.data;
      if (tidy === undefined) return true; // an older station can't say
      if (tidy?.state === 'checking') return false;
      setConsolidated({ fleet: fleetRef(at), said: tidyOutcome(tidy?.state), item: tidy?.item });
      return true;
    },
    [at],
    { everyMs: 1000, active: !!consolidated?.checking && consolidated.fleet === fleetRef(at) },
  );

  const adding = name === null && !data?.commodore_reason && new URLSearchParams(loc.value.search).get('add') === '1';
  const toList = (replace = false) => go('/app/crew', search, replace);
  const openAdd = () => go('/app/crew', `${search}${search ? '&' : '?'}add=1`);
  const heading = title ? <h1>Crew</h1> : null;

  if (!data) {
    return (
      <main class="panel crew">
        {heading}
        {failed ? (
          <>
            <p class="alert" role="alert">
              {failed}
            </p>
            <Button label="Try again" onClick={load} />
          </>
        ) : (
          <p class="line">Loading…</p>
        )}
      </main>
    );
  }

  const groups = groupMembers(data.members);
  const selected = name === null ? null : (data.members.find((m) => m.name === name) ?? null);
  const showList = !phone || (name === null && !adding);
  const pageHarness = harness || data?.harness || fleet.docks[0]?.harness || '';
  const showDetail = name !== null || adding;
  const dock = fleet.docks.length > 1 ? (
    <label class="crew-dock">
      <span>Dock</span>
      <select value={harness || data.harness || fleet.docks[0].harness} onChange={(e) => setHarness((e.currentTarget as HTMLSelectElement).value)}>
        {fleet.docks.map((d) => (
          <option key={d.harness} value={d.harness}>
            {d.harness}
          </option>
        ))}
      </select>
    </label>
  ) : null;
  const back = (
    <a class="back-link" href={'/app/crew' + search} onClick={(e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      toList();
    }}>
      Back to crew
    </a>
  );

  return (
    <main class={`panel crew${showList && showDetail ? ' split' : ''}`}>
      {heading}
      {failed ? (
        <p class="alert" role="alert">
          {failed}
        </p>
      ) : null}
      {view?.published_error ? (
        <p class="alert" role="alert">
          Admiral could not read what is published, so Published marks are missing: {view.published_error}
        </p>
      ) : null}
      {data.errors.length > 0 ? (
        <div class="alert" role="alert">
          <p>Admiral can't read some crew files. Fix the file on disk, then reload.</p>
          <Button label="Reload" onClick={load} />
          <ul>
            {data.errors.map((d, i) => (
              <li key={i}>
                {d.file ? <code>{d.file}</code> : null} {d.message}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      {data.warnings.length > 0 ? (
        <ul class="crew-warnings muted">
          {data.warnings.map((d, i) => (
            <li key={i}>
              {d.file ? `${d.file}: ` : ''}
              {d.message}
            </li>
          ))}
        </ul>
      ) : null}
      <CrewNotesChange fleet={at} onUndone={load} />
      <div class={`crew-grid${showList && showDetail ? ' split' : ''}`}>
        {showList ? (
          <div class="crew-list">
            <div class="crew-toolbar">
              {dock}
              <div class="crew-toolbar-actions">
                <Button label="Add crew" reason={data.commodore_reason} onClick={openAdd} />
                <Button label="Import" onClick={() => setImporting((v) => !v)} />
                <Button label="Tidy up all notes" class="crew-consolidate" onClick={consolidate} />
              </div>
            </div>
            {consolidated?.fleet !== fleetRef(at) ? null : consolidated.error ? (
              <p class="alert" role="alert">
                {consolidated.error}
              </p>
            ) : (
              <p class="line crew-waiting" role="status">
                {consolidated.said}
                {consolidated.item ? (
                  <>
                    {' '}
                    <a class="btn link" href={peekPath({ station: at.station, session: '_admiral', item: consolidated.item }) + fleetSearch.value}>Open it</a>
                  </>
                ) : null}
              </p>
            )}
            {checking && data.members.some(attached) ? <p class="muted">Checking for updates</p> : null}
            {importing ? <CrewImport fleet={at} harness={harness} reload={load} onClose={() => setImporting(false)} /> : null}
            {data.members.length === 0 && data.errors.length === 0 ? <p class="line">No crew members yet.</p> : null}
            <Group id="crew-fleet" title={groups[0].title} empty={data.errors.length > 0 ? '' : 'No fleet members yet.'} members={groups[0].members} selected={name} states={states} />
            <Group id="crew-built-in" title={groups[1].title} empty={data.errors.length > 0 ? '' : 'No built-in members here.'} members={groups[1].members} selected={name} states={states} />
            <Unclaimed data={data} fleet={at} harness={harness} reload={load} />
          </div>
        ) : null}
        {showDetail ? (
          <div class="crew-pane">
            {adding ? (
              <AddCrewPanel
                key={fleet.key}
                fleet={at}
                harness={harness}
                docks={fleet.docks}
                pageHarness={pageHarness}
                members={data.members}
                onClose={() => toList()}
                onCreated={async (to) => {
                  await load();
                  go(crewPath(to), search);
                }}
              />
            ) : null}
            {!adding && (phone || !selected) ? back : null}
            {adding ? null : selected ? (
              <Detail
                key={`${harness}:${selected.name}`}
                member={selected}
                members={data.members}
                fleet={at}
                harness={harness}
                docks={fleet.docks}
                pageHarness={pageHarness}
                sharing={fleet.crew_sharing}
                view={view}
                states={states}
                reload={load}
                afterUpdate={async () => {
                  await load();
                  setCheckRound((n) => n + 1);
                }}
                afterRename={async (to) => {
                  await load();
                  go(crewPath(to), search, true);
                }}
                afterDelete={async () => {
                  await load();
                  toList();
                }}
              />
            ) : (
              <p class="line">Member not found.</p>
            )}
          </div>
        ) : null}
      </div>
    </main>
  );
}
