// The form a new mission, an edit and a broken file share; a file with no readable fields is edited as text.
import { useRef, useState } from 'preact/hooks';
import type { Result } from './api';
import { Actions, Button } from './Button';
import { ROLES } from './crew';
import { markHidden } from './crewItems';
import { useShowRefusal } from './hooks/focus';
import { Field } from './ListPage';
import { ENGINEER, editable, FIELD_KEYS, withForce, type FieldKey, type MissionFields } from './missions';

export const DROPS_UNKNOWN = "Saving drops the fields in this file that Commodore doesn't know.";
// An attached import saved with no change is left as its author wrote it.
export const DROPS_ON_CHANGE = "Saving a change drops the fields in this file that Commodore doesn't know.";

export type Draft = { fields: MissionFields } | { text: string };

export interface Problem {
  field: string;
  message: string;
}

export type Loaded = Draft & { revision: string | null; problems?: Problem[] };

export function MissionEditor({
  label,
  initial,
  revision,
  named,
  drops,
  file,
  found,
  save,
  current,
  onSaved,
  onCancel,
  cancelLabel = 'Cancel',
  refused,
  proposed,
}: {
  label: string;
  initial: Draft;
  /** The revision the editor opened with; a new mission has none. */
  revision?: string | null;
  named: boolean;
  drops?: string;
  /** The broken file being fixed. */
  file?: string;
  /** What was wrong with it when the editor opened. */
  found?: Problem[];
  save: (d: Draft, revision: string | null | undefined) => Promise<Result<{ name: string }>>;
  /** The file as it is now, why there is none to load, or undefined when it couldn't be asked. */
  current?: () => Promise<Loaded | string | undefined>;
  onSaved: (name: string) => Promise<void> | void;
  onCancel: () => void;
  cancelLabel?: string;
  /** Why a save was already refused, shown from the start. */
  refused?: { problems: Problem[]; error: string };
  /** The text of the proposal the editor was filled from. */
  proposed?: string;
}) {
  const [draft, setDraft] = useState<Draft>(() => ('fields' in initial ? { fields: editable(initial.fields) } : initial));
  const [opened, setOpened] = useState(revision);
  const [problems, setProblems] = useState<Problem[]>(refused?.problems ?? found ?? []);
  // A refusal the editor opens with is shown like a refused save.
  const [refusals, setRefusals] = useState(refused ? 1 : 0);
  const form = useRef<HTMLFormElement>(null);
  useShowRefusal(refusals, () => form.current?.querySelector<HTMLElement>('[aria-invalid="true"], fieldset[aria-describedby] input') ?? form.current?.querySelector<HTMLElement>('[role="alert"]'));
  const [error, setError] = useState(refused?.error ?? '');
  const [stale, setStale] = useState(false);
  const [busy, setBusy] = useState(false);

  const hidden = proposed ? markHidden(proposed).count : 0;
  const shown: string[] = 'fields' in draft ? FIELD_KEYS.filter((k) => k !== 'name' || named) : [];
  const at = (field: FieldKey) => problems.find((p) => p.field === field)?.message;
  const unplaced = problems.filter((p) => !shown.includes(p.field));

  const change = (fields: MissionFields, ...keys: FieldKey[]) => {
    setDraft({ fields });
    setProblems(problems.filter((p) => !keys.includes(p.field as FieldKey)));
  };

  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    setStale(false);
    setProblems([]);
    const r = await save(draft, opened);
    if (r.ok) return onSaved(r.data.name);
    setBusy(false);
    setRefusals((n) => n + 1);
    if (r.code === 'stale') setStale(true);
    else if (r.problems) setProblems(r.problems);
    else if (r.field) setProblems([{ field: r.field, message: r.error }]);
    else setError(r.error);
  };

  const load = async () => {
    setError('');
    const now = await current!();
    if (now === undefined || typeof now === 'string') {
      setRefusals((n) => n + 1);
      if (now !== undefined) setStale(false);
      return setError(now ?? "Couldn't load the current file.");
    }
    setStale(false);
    setDraft('fields' in now ? { fields: editable(now.fields) } : { text: now.text });
    setOpened(now.revision);
    setProblems(now.problems ?? []);
  };

  return (
    <form ref={form} class="crew-form mission-form" aria-label={label} onSubmit={submit}>
      {error ? (
        <p class="alert" role="alert" tabIndex={-1}>
          {error}
        </p>
      ) : null}
      {stale ? (
        <div class="alert" role="alert" tabIndex={-1}>
          <p>The file changed on disk, so nothing was saved. What you typed is still here.</p>
          {current ? <Button label="Load the current one" onClick={load} /> : null}
        </div>
      ) : null}
      {unplaced.length > 0 ? (
        <div class="alert" role="alert" tabIndex={-1}>
          {unplaced.map((p, i) => (
            <p key={i}>{p.message}</p>
          ))}
        </div>
      ) : null}
      {file ? (
        <p class="note">
          File: <code>{file}</code>
        </p>
      ) : null}
      {hidden > 0 ? <p class="note">This mission has {hidden} hidden characters.</p> : null}
      {(file || proposed) && 'fields' in draft ? <p class="note">Saving keeps only the fields shown here. Anything else in the frontmatter is removed.</p> : null}
      {drops ? <p class="note">{drops}</p> : null}
      {'text' in draft ? (
        <Field label="File text">{(a) => <textarea {...a} rows={16} value={draft.text} autocapitalize="off" spellcheck={false} onInput={(e) => setDraft({ text: (e.currentTarget as HTMLTextAreaElement).value })} />}</Field>
      ) : (
        <Fields f={draft.fields} named={named} at={at} change={change} />
      )}
      <Actions class="crew-actions">
        <Button type="submit" variant="primary" label="Save" busy={busy} />
        <Button local label={cancelLabel} onClick={onCancel} />
      </Actions>
    </form>
  );
}

function Fields({ f, named, at, change }: { f: MissionFields; named: boolean; at: (k: FieldKey) => string | undefined; change: (f: MissionFields, ...keys: FieldKey[]) => void }) {
  const text = (label: string, k: Exclude<FieldKey, 'task-force'>) => (
    <Field label={label} error={at(k)}>
      {(a) => <input {...a} type="text" value={f[k]} autocapitalize={k === 'name' ? 'off' : undefined} autocomplete="off" spellcheck={k !== 'name'} onInput={(e) => change({ ...f, [k]: (e.currentTarget as HTMLInputElement).value }, k)} />}
    </Field>
  );
  const choice = (label: string, k: 'builder' | 'checker', roles: string[]) => (
    <Field label={label} error={at(k)}>
      {(a) => (
        <select {...a} value={f[k]} onChange={(e) => change(withForce({ ...f, [k]: (e.currentTarget as HTMLSelectElement).value }, f['task-force']), k)}>
          <option value="">Choose one</option>
          {roles.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
      )}
    </Field>
  );
  const forceError = at('task-force');
  return (
    <>
      {named ? text('Name', 'name') : null}
      {text('Pick me when', 'pick-me-when')}
      {text('Source of truth', 'source-of-truth')}
      <fieldset class="mission-roles" aria-describedby={forceError ? 'mission-force-error' : undefined}>
        <legend>Task force</legend>
        {ROLES.map((role) => (
          <label key={role} class="check">
            <input type="checkbox" checked={f['task-force'].includes(role)} onChange={() => change(withForce(f, f['task-force'].includes(role) ? f['task-force'].filter((r) => r !== role) : [...f['task-force'], role]), 'task-force')} />
            {role}
          </label>
        ))}
        {forceError ? (
          <p id="mission-force-error" class="note error">
            {forceError}
          </p>
        ) : null}
      </fieldset>
      {choice('Builder', 'builder', f['task-force'])}
      {choice('Checker', 'checker', [...f['task-force'].filter((r) => r !== f.builder), ENGINEER])}
      {text('Stop rule', 'stop-rule')}
      {text('Delivery', 'delivery')}
      <Field label="Procedure" error={at('procedure')}>
        {(a) => <textarea {...a} rows={10} value={f.procedure} onInput={(e) => change({ ...f, procedure: (e.currentTarget as HTMLTextAreaElement).value }, 'procedure')} />}
      </Field>
    </>
  );
}
