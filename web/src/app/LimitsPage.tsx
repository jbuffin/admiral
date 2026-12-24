import { useEffect, useState } from 'preact/hooks';
import { fetchRoutines, saveFleet, type Fleet } from './api';
import { fleetAddress } from './fleetAddress';
import { capabilitiesOf, loadCapabilities } from './capabilities';
import { Actions, Button } from './Button';
import { adoptFleets, reloadFleets } from './fleets';
import { errorTarget, fieldMessage } from './fleetSettings';
import { LEVELS, limitsBody, normalizeLimits, reconcileLimits, type Ceiling, type Level, type Limits, type Restricted, type Window } from './limitsForm';
import { saveFailure } from './standingOrders';
import { loc, limitsFieldOf } from './router';
import { Switch } from './RoutinesPage';
import type { Routine } from './routines';
import { thisOne } from './platform';

type Num = { id: string; label: string; hint: string; min: number; max: number; get: (l: Limits) => number; set: (l: Limits, v: number) => Limits };

const LEVEL_NAME: Record<Level, string> = { A0: 'A0 Report only', A1: 'A1 Propose', A3: 'A3 Restricted ship', A4: 'A4 Ship', A5: 'A5 Commodore team' };
const WEEKDAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const TIERS: { id: 't1' | 't2' | 't3' | 'fleet'; label: string; hint: string }[] = [
  { id: 't1', label: 'You (T1)', hint: 'An event on the GitHub source from your own GitHub login.' },
  { id: 't2', label: 'Allowed senders (T2)', hint: 'An event from someone on the Allowed senders list.' },
  { id: 't3', label: 'Everyone else (T3)', hint: 'An event from anyone else. Never more than A1, a proposal.' },
  { id: 'fleet', label: 'Any sender', hint: 'The most this fleet does for any event, whatever its tier.' },
];

const rate = (id: 'launches_per_hour' | 'launches_per_sender_per_day' | 'concurrent', label: string, hint: string, max: number): Num => ({
  id: `rates.${id}`,
  label,
  hint,
  min: 1,
  max,
  get: (l) => l.rates[id],
  set: (l, v) => ({ ...l, rates: { ...l.rates, [id]: v } }),
});

const NUMS: Num[] = [
  rate('launches_per_hour', 'Routine launches an hour', 'Every routine launch in the last hour counts, scheduled ones included. Past it, new events become proposals; scheduled runs still run. 1 to 1000.', 1000),
  rate('launches_per_sender_per_day', 'Event ships per sender a day', 'Counted per sender since midnight. Past it, that sender’s events become proposals. 1 to 1000.', 1000),
  rate('concurrent', 'Event ships at once', 'Event ships still running, not counting accepted proposals. Past it, new events become proposals. The station’s Autopilot ships at once is a separate cap. 1 to 100.', 100),
  { id: 'wall_clock_minutes', label: 'Event ship time limit, minutes', hint: 'An event ship still running after this long is stopped. Accepted proposals and other ships are not. 1 to 1440.', min: 1, max: 1440, get: (l) => l.wall_clock_minutes, set: (l, v) => ({ ...l, wall_clock_minutes: v }) },
];

const QUOTA: Num = { id: 'quota_hold_percent', label: 'Quota hold, percent', hint: 'While any plan window of the harness login is at this share or more, unattended work holds: event and scheduled runs become proposals, and commitments and review wakes wait. Hand and chat launches never wait. 1 to 100.', min: 1, max: 100, get: (l) => l.quota_hold_percent, set: (l, v) => ({ ...l, quota_hold_percent: v }) };

/** A number field keeps what was typed and tells the form only a number that parses. */
function NumberInput({ id, label, value, min, max, disabled, onChange }: { id?: string; label: string; value: number; min: number; max: number; disabled: boolean; onChange: (n: number) => void }) {
  const [text, setText] = useState(String(value));
  useEffect(() => {
    if (Number(text) !== value) setText(String(value));
  }, [value]);
  return (
    <input
      id={id}
      type="text"
      inputMode="numeric"
      aria-label={label}
      title={`${min} to ${max}`}
      value={text}
      disabled={disabled}
      onInput={(e) => {
        const v = (e.target as HTMLInputElement).value;
        setText(v);
        const n = Number(v);
        if (v.trim() !== '' && Number.isFinite(n)) onChange(n);
      }}
    />
  );
}

const target = (e: Event) => e.target as HTMLInputElement & HTMLSelectElement;

function Row({ id, label, hint, sentence, overridden, reset, onReset, error, children }: {
  id: string;
  label: string;
  hint?: string;
  sentence?: string;
  overridden: boolean;
  reset: boolean;
  onReset: (on: boolean) => void;
  error?: string;
  children: preact.ComponentChildren;
}) {
  return (
    <div class="set limit-row" role="group" aria-labelledby={`${id}-label`}>
      <div class="t">
        <span class="label" id={`${id}-label`}>
          {label}
        </span>
        {sentence ? <span>{sentence}</span> : null}
        {hint ? <span class="hint">{hint}</span> : null}
        {overridden && !reset ? <span class="changed">Changed from the preset</span> : null}
        {reset ? <span class="changed">Goes back to the preset on Save</span> : null}
        {error ? (
          <p class="note error" role="alert">
            {error}
          </p>
        ) : null}
      </div>
      <div class="control">
        {children}
        {overridden ? (
          <Button label={reset ? `Keep my ${label}` : `Reset ${label} to the preset`} onClick={() => onReset(!reset)}>
            {reset ? 'Keep mine' : 'Reset to preset'}
          </Button>
        ) : null}
      </div>
    </div>
  );
}

function LevelSelect({ id, label, value, levels, noRestricted, disabled, onChange }: { id?: string; label: string; value: Level; levels: Level[]; noRestricted: boolean; disabled: boolean; onChange: (l: Level) => void }) {
  return (
    <select id={id} aria-label={label} value={value} disabled={disabled} onChange={(e) => onChange(target(e).value as Level)}>
      {levels.map((l) => (
        <option key={l} value={l} disabled={noRestricted && l === 'A3'}>
          {LEVEL_NAME[l]}
        </option>
      ))}
    </select>
  );
}

function RestrictedSelect({ label, value, disabled, onChange }: { label: string; value: Restricted; disabled: boolean; onChange: (r: Restricted) => void }) {
  return (
    <select aria-label={label} value={value} disabled={disabled} onChange={(e) => onChange(target(e).value as Restricted)}>
      <option value="investigate">Investigate</option>
      <option value="draft_fix">Draft fix</option>
    </select>
  );
}

function CeilingControl({ id, tier, label, value, noRestricted, disabled, onChange }: { id: string; tier: string; label: string; value: Ceiling; noRestricted: boolean; disabled: boolean; onChange: (c: Ceiling) => void }) {
  const levels = tier === 't3' ? LEVELS.filter((l) => l === 'A0' || l === 'A1') : LEVELS;
  const withLevel = (level: Level): Ceiling => {
    const { restricted: _r, ...rest } = value;
    return level === 'A3' ? { ...rest, level, restricted: value.restricted ?? 'investigate' } : { ...rest, level };
  };
  return (
    <>
      <LevelSelect id={id} label={`${label} ceiling`} value={value.level} levels={levels} noRestricted={noRestricted} disabled={disabled} onChange={(l) => onChange(withLevel(l))} />
      {value.level === 'A3' ? <RestrictedSelect label={`${label} restricted ship`} value={value.restricted ?? 'investigate'} disabled={disabled} onChange={(r) => onChange({ ...value, restricted: r })} /> : null}
      {tier === 't1' ? (
        <span class="inline-switch">
          Commodore asks first <Switch label="Commodore asks first" on={!!value.asks_first} busy={disabled} onToggle={() => onChange({ ...value, asks_first: !value.asks_first })} />
        </span>
      ) : null}
    </>
  );
}

function Rows({ id, item, add, values, notes, disabled, onEdit, onRemove, onAdd }: {
  id: string;
  item: string;
  add: string;
  values: string[];
  notes?: (string | undefined)[];
  disabled: boolean;
  onEdit: (i: number, v: string) => void;
  onRemove: (i: number) => void;
  onAdd: () => void;
}) {
  return (
    <div class="rows list-field">
      {values.map((v, i) => (
        <div class="row-field" key={i}>
          <input id={i === 0 ? id : undefined} type="text" aria-label={`${item} ${i + 1}`} value={v} disabled={disabled} onInput={(e) => onEdit(i, target(e).value)} />
          {notes?.[i] ? <span class="hint">{notes[i]}</span> : null}
          <Button label={`Remove ${item.toLowerCase()} ${i + 1}`} disabled={disabled} onClick={() => onRemove(i)}>
            Remove
          </Button>
        </div>
      ))}
      <Button label={add} id={values.length === 0 ? id : undefined} disabled={disabled} onClick={onAdd} />
    </div>
  );
}

function QuietHours({ id, windows, disabled, onChange }: { id: string; windows: Window[]; disabled: boolean; onChange: (w: Window[]) => void }) {
  const edit = (i: number, patch: Partial<Window>) => onChange(windows.map((w, j) => (j === i ? { ...w, ...patch } : w)));
  return (
    <div class="rows list-field">
      {windows.map((w, i) => (
        <div class="row-field window" role="group" aria-label={`Quiet hours window ${i + 1}`} key={i}>
          <input id={i === 0 ? id : undefined} type="time" aria-label={`Window ${i + 1} start`} value={w.start} disabled={disabled} onInput={(e) => edit(i, { start: target(e).value })} />
          <input type="time" aria-label={`Window ${i + 1} end`} value={w.end} disabled={disabled} onInput={(e) => edit(i, { end: target(e).value })} />
          <span class="weekdays">
            {WEEKDAYS.map((d) => (
              <label key={d} class="weekday">
                <input type="checkbox" checked={w.weekdays.includes(d)} disabled={disabled} onChange={() => edit(i, { weekdays: w.weekdays.includes(d) ? w.weekdays.filter((x) => x !== d) : WEEKDAYS.filter((x) => x === d || w.weekdays.includes(x)) })} />
                {d}
              </label>
            ))}
          </span>
          <Button label={`Remove window ${i + 1}`} disabled={disabled} onClick={() => onChange(windows.filter((_, j) => j !== i))}>
            Remove
          </Button>
        </div>
      ))}
      <Button label="Add a window" id={windows.length === 0 ? id : undefined} disabled={disabled} onClick={() => onChange([...windows, { start: '22:00', end: '07:00', weekdays: [...WEEKDAYS] }])} />
    </div>
  );
}

/** A fleet's preset and Limits: one control per Limit, each carrying its sentence field as its id. */
export function LimitsPage({ fleet }: { fleet: Fleet }) {
  const read = (f: Fleet) => normalizeLimits(f.limits);
  const [shown, setShown] = useState(() => read(fleet));
  const [edited, setEdited] = useState(shown);
  const [resets, setResets] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<'work' | 'home' | null>(null);
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  const [stale, setStale] = useState(false);
  // A scoped skip names its routine; null until the list arrives.
  const [routineNames, setRoutineNames] = useState<Map<string, string> | null>(null);
  const { key: fleetKey, station } = fleetAddress(fleet);
  useEffect(() => {
    let live = true;
    void loadCapabilities(station);
    void fetchRoutines<{ routines: Routine[] | null }>({ key: fleetKey, station }).then((r) => {
      if (live && r.ok) setRoutineNames(new Map((r.data.routines ?? []).map((x) => [x.id, x.name])));
    });
    return () => {
      live = false;
    };
  }, [fleetKey, station]);

  // Limits that change under an open form (a Copy into this fleet, another tab) are adopted unless the person has edits.
  useEffect(() => {
    const verdict = reconcileLimits(shown, edited, read(fleet));
    if (verdict === 'adopt' && resets.length === 0) {
      const next = read(fleet);
      setShown(next);
      setEdited(next);
    }
    setStale(verdict === 'stale' || (verdict === 'adopt' && resets.length > 0));
  }, [fleet.limits]);

  const field = limitsFieldOf(loc.value.search);
  useEffect(() => {
    const el = field ? document.getElementById(field) : null;
    el?.scrollIntoView({ block: 'center' });
    el?.focus();
  }, [field]);

  const body = limitsBody(shown, edited, resets);
  const dirty = Object.keys(body).length > 0;
  const errTarget = error ? errorTarget(error.message, fleet.key) : null;
  const topError = error && !pending && (!errTarget || errTarget.field !== 'limits') ? error : null;
  const rowError = (id: string) => (errTarget?.field === 'limits' && errTarget.limit === id && error ? fieldMessage(error.message, fleet.key).replace(/^limits\.[^:]*:\s*/, '') : undefined);
  const sentence = (id: string) => fleet.sentences.find((s) => s.field === id)?.sentence;
  const isOver = (id: string) => fleet.overridden.includes(id);
  const isReset = (id: string) => resets.includes(id);
  const toggleReset = (id: string) => setResets(isReset(id) ? resets.filter((r) => r !== id) : [...resets, id]);
  const change = (next: Limits) => {
    setError(null);
    setEdited(next);
  };
  const row = (id: string, label: string, hint: string | undefined, control: preact.ComponentChildren) => (
    <Row key={id} id={id} label={label} hint={hint} sentence={sentence(id)} overridden={isOver(id)} reset={isReset(id)} onReset={() => toggleReset(id)} error={rowError(id)}>
      {control}
    </Row>
  );

  const adopt = (list: Fleet[]) => {
    const f = list.find((x) => x.key === fleet.key);
    if (f) {
      const next = read(f);
      setShown(next);
      setEdited(next);
      setResets([]);
    }
  };
  const send = async (patch: Parameters<typeof saveFleet>[1]) => {
    const at = fleetAddress(fleet);
    setBusy(true);
    setError(null);
    const r = await saveFleet(at, patch);
    if (r.ok) {
      adoptFleets(at, r.data);
      adopt(r.data);
    }
    else setError({ message: saveFailure(r), status: r.status });
    setBusy(false);
    return r.ok;
  };
  const reload = async () => {
    adopt(await reloadFleets(fleetAddress(fleet)));
    setError(null);
    setStale(false);
  };

  // Only a station that says why can't: an older one sends no reason, and an unproven probe is no platform limit.
  const restrictedGap = capabilitiesOf(fleetAddress(fleet))?.restricted_reason;
  const ceiling = (tier: (typeof TIERS)[number]) => {
    const id = `ceilings.${tier.id}`;
    return row(id, tier.label, tier.hint, <CeilingControl id={id} tier={tier.id} label={tier.label} value={edited.ceilings[tier.id]} noRestricted={!!restrictedGap} disabled={busy || isReset(id)} onChange={(c) => change({ ...edited, ceilings: { ...edited.ceilings, [tier.id]: c } })} />);
  };
  const num = (n: Num) =>
    row(n.id, n.label, n.hint, (
      <NumberInput id={n.id} label={n.label} min={n.min} max={n.max} value={n.get(edited)} disabled={busy || isReset(n.id)} onChange={(v) => change(n.set(edited, v))} />
    ));
  const strings = (id: 'sender_allowlist' | 'repo_allowlist', label: string, hint: string, item: string, add: string) =>
    row(id, label, hint, (
      <Rows id={id} item={item} add={add} values={edited[id]} disabled={busy || isReset(id)} onEdit={(i, v) => change({ ...edited, [id]: edited[id].map((x, j) => (j === i ? v : x)) })} onRemove={(i) => change({ ...edited, [id]: edited[id].filter((_, j) => j !== i) })} onAdd={() => change({ ...edited, [id]: [...edited[id], ''] })} />
    ));
  const skip = (id: 'labels' | 'senders' | 'dedupe_keys', label: string, hint: string, item: string, add: string) => {
    const list = edited.skip[id];
    const set = (next: typeof list) => change({ ...edited, skip: { ...edited.skip, [id]: next } });
    return row(`skip.${id}`, label, hint, (
      <Rows id={`skip.${id}`} item={item} add={add} values={list.map((s) => s.value)} notes={list.map((s) => (s.routine ? `Only for ${routineNames ? (routineNames.get(s.routine) ?? 'a deleted routine') : 'one routine'}` : undefined))} disabled={busy || isReset(`skip.${id}`)} onEdit={(i, v) => set(list.map((s, j) => (j === i ? { ...s, value: v } : s)))} onRemove={(i) => set(list.filter((_, j) => j !== i))} onAdd={() => set([...list, { value: '' }])} />
    ));
  };

  const name = (p: string) => (p === 'home' ? 'Home' : 'Work');
  const topAlert = topError ? (
    <p class="note error" role="alert">
      {topError.status === 409 ? 'The config file changed or is invalid, so nothing was saved. ' : ''}
      {topError.message}{' '}
      {topError.status === 409 ? (
        <Button label="Reload" onClick={() => void reload()} />
      ) : null}
    </p>
  ) : null;

  return (
    <>
      <p class="line">These Limits apply to ships that routines start from outside events, such as a new GitHub issue or comment. Ships you start by hand or from chat, campaign commitments and review wakes are not counted or held by them, except by the quota hold at the bottom.</p>
      {topAlert}
      {stale ? (
        <p class="note warning" role="status">
          This fleet’s Limits changed elsewhere. Reload to see them; your unsaved edits will be dropped.{' '}
          <Button label="Reload" onClick={() => void reload()} />
        </p>
      ) : null}
      <div class="box">
        <div class="set">
          <div class="t">
            <span class="label" id="preset-label">
              Preset
            </span>
            <span>Every Limit starts from the preset. Quiet hours belong to this fleet and stay when the preset changes.</span>
          </div>
          <fieldset class="seg" role="radiogroup" aria-labelledby="preset-label">
            {(['work', 'home'] as const).map((p) => (
              <label key={p} class={fleet.preset === p ? 'seg-opt on' : 'seg-opt'}>
                <input type="radio" name="preset" checked={fleet.preset === p} disabled={busy} onChange={() => p !== fleet.preset && setPending(p)} />
                {name(p)}
              </label>
            ))}
          </fieldset>
        </div>
        {pending ? (
          <div class="set confirm" role="group" aria-label={`Switch to ${name(pending)}`}>
            <p class="note">Switching to {name(pending)} replaces this fleet’s Limits with {name(pending)}’s, keeping quiet hours.{dirty ? ' Your unsaved Limit edits will be dropped.' : ''}</p>
            {error ? (
              <p class="note error" role="alert">
                {error.message}
              </p>
            ) : null}
            <Actions class="routine-actions">
              <Button
                label="Switch"
                variant="danger"
                disabled={busy}
                pending={['fleet', fleet.key, 'switch-preset']}
                onClick={() =>
                  send({ preset: pending }).then((ok) => {
                    if (ok) setPending(null);
                  })
                }
              />
              <Button label="Cancel" onClick={() => setPending(null)} />
            </Actions>
          </div>
        ) : null}
      </div>

      <h2 class="section-title">Trust ceilings</h2>
      <div class="box">
        <p class="hint">Each event gets a tier from who sent it. Its ceiling is the most Admiral will do for it.</p>
        {restrictedGap ? <p class="note warning">A3 Restricted ship is not available. {restrictedGap}</p> : null}
        {TIERS.map(ceiling)}
      </div>

      <h2 class="section-title">Which events count</h2>
      <div class="box">
        {strings('sender_allowlist', 'Allowed senders', 'Logins whose events count as T2. One per row.', 'Sender', 'Add sender')}
        {strings('repo_allowlist', 'Repos', 'Exact owner/name. An event in any other repo is skipped. Empty means any repo. A new entry must be a repo under the search roots.', 'Repo', 'Add repo')}
        {skip('labels', 'Skipped labels', 'An event with one of these labels is skipped.', 'Label', 'Add label')}
        {skip('senders', 'Skipped senders', 'An event from one of these senders is skipped. Mute rules add rows here.', 'Skipped sender', 'Add skipped sender')}
        {skip('dedupe_keys', 'Skipped keys', 'An event with one of these dedupe keys is skipped. Mute rules add rows here.', 'Key', 'Add key')}
      </div>

      <h2 class="section-title">Event ships</h2>
      <div class="box">{NUMS.map(num)}</div>

      <h2 class="section-title">Quiet hours</h2>
      <div class="box">
        {row('quiet_hours', 'Quiet hours', `In ${thisOne()}’s time zone. An event inside a window becomes a proposal. Scheduled runs still run.`, <QuietHours id="quiet_hours" windows={edited.quiet_hours} disabled={busy || isReset('quiet_hours')} onChange={(w) => change({ ...edited, quiet_hours: w })} />)}
      </div>

      <h2 class="section-title">Plan usage</h2>
      <div class="box">{num(QUOTA)}</div>

      <div class="box">
        <div class="set actions">
          <Button label="Save" variant="primary" disabled={busy || !dirty} pending={['fleet', fleet.key, 'save-limits']} onClick={() => send({ limits: body })} />
        </div>
      </div>
    </>
  );
}
