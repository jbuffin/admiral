// The form a new mission, an edit and a broken file share; a file with no readable fields is edited as text.
import { useState } from 'preact/hooks';
import type { Result } from './api';
import { Actions, Button } from './Button';
import { ROLES } from './crew';
import { Field } from './ListPage';
import { ENGINEER, editable, FIELD_KEYS, withForce, type FieldKey, type MissionFields } from './missions';

export const DROPS_UNKNOWN = "Saving drops the fields in this file that Commodore doesn't know.";

export type Draft = { fields: MissionFields } | { text: string };

interface Problem {
  field: string;
  message: string;
}

export function MissionEditor({
  label,
  initial,
  revision,
  named,
  drops,
  save,
  current,
  onSaved,
  onCancel,
}: {
  label: string;
  initial: Draft;
  /** The revision the editor opened with; a new mission has none. */
  revision?: string | null;
  named: boolean;
  drops?: boolean;
  save: (d: Draft, revision: string | null | undefined) => Promise<Result<{ name: string }>>;
  /** The file as it is now, null when it is gone and undefined when it couldn't be loaded. */
  current?: () => Promise<(Draft & { revision: string | null }) | null | undefined>;
  onSaved: (name: string) => Promise<void> | void;
  onCancel: () => void;
}) {
  const [draft, setDraft] = useState<Draft>(() => ('fields' in initial ? { fields: editable(initial.fields) } : initial));
  const [opened, setOpened] = useState(revision);
  const [problems, setProblems] = useState<Problem[]>([]);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);
  const [busy, setBusy] = useState(false);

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
    if (r.code === 'stale') setStale(true);
    else if (r.problems) setProblems(r.problems);
    else if (r.field) setProblems([{ field: r.field, message: r.error }]);
    else setError(r.error);
  };

  const load = async () => {
    setError('');
    const now = await current!();
    if (now === undefined) return setError("Couldn't load the current file.");
    setStale(false);
    if (!now) return setError('The file is gone.');
    setDraft('fields' in now ? { fields: editable(now.fields) } : { text: now.text });
    setOpened(now.revision);
    setProblems([]);
  };

  return (
    <form class="crew-form mission-form" aria-label={label} onSubmit={submit}>
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {stale ? (
        <div class="alert" role="alert">
          <p>The file changed on disk, so nothing was saved. What you typed is still here.</p>
          {current ? <Button label="Load the current one" onClick={load} /> : null}
        </div>
      ) : null}
      {unplaced.map((p, i) => (
        <p key={i} class="note error">
          {p.message}
        </p>
      ))}
      {drops ? <p class="note">{DROPS_UNKNOWN}</p> : null}
      {'text' in draft ? (
        <Field label="File text">{(a) => <textarea {...a} rows={16} value={draft.text} autocapitalize="off" spellcheck={false} onInput={(e) => setDraft({ text: (e.currentTarget as HTMLTextAreaElement).value })} />}</Field>
      ) : (
        <Fields f={draft.fields} named={named} at={at} change={change} />
      )}
      <Actions class="crew-actions">
        <Button type="submit" variant="primary" label="Save" busy={busy} />
        <Button label="Cancel" onClick={onCancel} />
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
