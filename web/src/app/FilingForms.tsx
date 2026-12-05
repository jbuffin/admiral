import { useEffect, useRef, useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { draftRoutine, draftStandingOrders, fetchStandingOrders, saveFleet, saveStandingOrders, type Fleet } from './api';
import { fleetAddress, localFleet, type FleetAddress } from './fleetAddress';
import { capabilitiesOf, loadCapabilities } from './capabilities';
import { confirmFailure, confirmLabel, confirmOrdersBody, draftedCheckIndex, draftFailure, draftingOff, fieldWords, loosenedLines, joinGuidance, keptLimits, proseError, remainingLoosens, routineProblem, type Kept, type OrdersDraft } from './filing';
import { fleets, loadFleets } from './fleets';
import { errorTarget, fieldMessage } from './fleetSettings';
import { go, limitsPath } from './router';
import { onlyOn } from './stations';
import { canAddCheck, checkTooLong, guidanceTooLong, MAX_CHECK_RUNES, MAX_GUIDANCE_RUNES, ordersErrorTarget, ordersMessage, runes, saveFailure, type Sentence, type StandingOrdersFields } from './standingOrders';
import type { RoutineField, RoutineForm } from './routines';
import { formOfRoutine, type Routine } from './routines';

/** A drafted routine as the editor opens it: unsaved, with its first problem on its field. */
export function openedDraft(a: { draft: Omit<Routine, 'id'>; problems: { field: string; message: string }[] | null }): [RoutineForm, { field: RoutineField; message: string } | undefined] {
  const first = a.problems?.[0];
  return [formOfRoutine({ ...a.draft, id: '' }), first ? routineProblem(first) : undefined];
}

interface OrdersAnswer {
  draft: OrdersDraft;
  sentences: Sentence[];
  changes: Sentence[];
  loosens: string[];
  problems: { field: string; message: string }[];
}

type Failure = { message: string; raw: string; status?: number; part: 'limits' | 'orders' };

/** The drafted value of one changed setting, in plain words. */
function settingChange(limits: OrdersDraft['limits'], field: string): string {
  let at: unknown = limits;
  for (const part of field.split('.')) at = at !== null && typeof at === 'object' ? (at as Record<string, unknown>)[part] : undefined;
  const text = at === null ? 'back to the preset' : typeof at === 'string' || typeof at === 'number' ? String(at) : JSON.stringify(at);
  return `${fieldWords(field)}: ${text}`;
}

const linkTo = (path: string) => (e: MouseEvent) => {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  go(path, '');
};

/** The input under the intro: Draft files prose through the drafter; with no judge it is a plain form that saves the text as a Check or Guidance. */
export function NewStandingOrder({ fleet, shown, unsaved, onFiled }: { fleet: Fleet; shown: StandingOrdersFields; unsaved: boolean; onFiled: (kept: Kept) => void }) {
  const [prose, setProse] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [offReason, setOffReason] = useState<string | null>(null);
  const [answer, setAnswer] = useState<OrdersAnswer | null>(null);
  const [removed, setRemoved] = useState<string[]>([]);
  const [checks, setChecks] = useState<string[]>([]);
  const [guidance, setGuidance] = useState('');
  const [armed, setArmed] = useState(false);
  const armedAt = useRef(0);
  const [limitsSaved, setLimitsSaved] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [kind, setKind] = useState<'check' | 'guidance' | 'limit'>('check');
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, [fleet.key]);

  const judge = capabilitiesOf(fleetAddress(fleet))?.judge;
  const { station } = fleetAddress(fleet);
  const plain = draftingOff(judge, offReason !== null);
  const reason = judge?.reason ?? offReason ?? '';

  const draft = async () => {
    const refused = proseError(prose);
    if (refused) return setError(refused);
    const key = fleet.key;
    setBusy(true);
    setError('');
    const r = await draftStandingOrders<OrdersAnswer>(fleetAddress(fleet), prose);
    // A late answer belongs to the fleet it was asked for.
    if (!live.current || key !== fleet.key) return;
    setBusy(false);
    if (r.ok) {
      setAnswer({ ...r.data, changes: r.data.changes ?? [], loosens: r.data.loosens ?? [], problems: r.data.problems ?? [], sentences: r.data.sentences ?? [] });
      setRemoved([]);
      setChecks(r.data.draft.checks ?? []);
      setGuidance(r.data.draft.guidance ?? '');
      setArmed(false);
      setLimitsSaved(false);
      setFailure(null);
      return;
    }
    if (r.status === 409) {
      setOffReason(r.reason ?? r.error);
      void loadCapabilities();
      return;
    }
    setError(draftFailure(r));
  };

  const discard = () => {
    setAnswer(null);
    setFailure(null);
    setArmed(false);
    setLimitsSaved(false);
  };

  const finish = (kept: Kept) => {
    setAnswer(null);
    setProse('');
    setFailure(null);
    setArmed(false);
    onFiled(kept);
  };

  // The orders replace the whole list, so they are built from what is stored now plus the kept draft.
  const storedOrders = async (address: FleetAddress): Promise<StandingOrdersFields> => {
    const r = await fetchStandingOrders<StandingOrdersFields>(address);
    return r.ok ? { checks: r.data.checks ?? [], guidance: r.data.guidance ?? '' } : shown;
  };

  const tapConfirm = () => {
    if (!answer) return;
    const loosening = remainingLoosens(answer.loosens, removed).length;
    if (loosening > 0 && !armed) {
      armedAt.current = Date.now();
      setArmed(true);
      return;
    }
    // A double tap on the first Confirm only arms it.
    if (armed && Date.now() - armedAt.current < 400) return;
    return confirm(answer);
  };

  const confirm = async (answer: OrdersAnswer) => {
    const address = fleetAddress(fleet);
    const local = localFleet(address);
    const limits = keptLimits(answer.draft.limits, removed, answer.changes.map((c) => c.field));
    // Limits are written only on this station.
    if (limits && !local) return;
    const kept = { checks, guidance: guidance.trim() === '' ? '' : guidance };
    setSaving(true);
    setFailure(null);
    let saved = limitsSaved;
    if (limits && local) {
      const r = await saveFleet(local, { limits });
      if (!r.ok) {
        if (!live.current) return;
        setSaving(false);
        const raw = r.status === undefined ? "Couldn't reach Admiral." : r.error;
        return setFailure({ message: confirmFailure('limits', false, raw), raw, status: r.status, part: 'limits' });
      }
      fleets.value = r.data;
      saved = true;
      if (live.current) setLimitsSaved(true);
    }
    if (kept.checks.length > 0 || kept.guidance !== '') {
      const body = confirmOrdersBody(await storedOrders(address), kept);
      const r = await saveStandingOrders(address, body);
      if (!live.current) return;
      if (!r.ok) {
        setSaving(false);
        // The Limits are stored; a retry must not send them again.
        if (limits) {
          setAnswer({ ...answer, draft: { ...answer.draft, limits: null }, changes: [], loosens: [] });
          onFiled({ checks: [], guidance: '' });
        }
        const raw = r.status === undefined ? "Couldn't reach Admiral." : r.error;
        return setFailure({ message: confirmFailure('orders', saved, raw), raw, status: r.status, part: 'orders' });
      }
    }
    if (!live.current) return;
    setSaving(false);
    setLimitsSaved(false);
    finish(kept);
  };

  const plainSave = async () => {
    const text = prose.trim();
    if (!text) return setError('Write what you want first.');
    const address = fleetAddress(fleet);
    const kept = kind === 'check' ? { checks: [text], guidance: '' } : { checks: [], guidance: text };
    setBusy(true);
    setError('');
    const r = await saveStandingOrders(address, confirmOrdersBody(await storedOrders(address), kept));
    if (!live.current) return;
    setBusy(false);
    if (!r.ok) return setError(ordersMessage(saveFailure(r)));
    setProse('');
    onFiled(kept);
  };

  const input = (
    <textarea
      rows={3}
      aria-label="New standing order"
      placeholder="Write a standing order, e.g. never touch the payments-api migrations folder"
      value={prose}
      disabled={busy || !!answer}
      onInput={(e) => {
        setProse((e.target as HTMLTextAreaElement).value);
        setError('');
      }}
    />
  );
  const proseRunes = runes(prose);

  if (plain) {
    const tooLong = kind === 'check' ? checkTooLong(prose.trim()) || !canAddCheck(shown.checks.length) : guidanceTooLong(joinGuidance(shown.guidance, prose.trim()));
    return (
      <form
        class="orders-new"
        aria-label="New standing order"
        onSubmit={(e) => {
          e.preventDefault();
          if (kind !== 'limit') void plainSave();
        }}
      >
        <p class="note">Drafting is off{reason ? `: ${reason}` : ''}. Save the text as a Check or Guidance, or use Check again to turn drafting back on.</p>
        {input}
        <fieldset class="seg" role="radiogroup">
          <legend>Save it as</legend>
          {([['check', 'Check'], ['guidance', 'Guidance'], ['limit', "It's a Limit"]] as const).map(([k, label]) => (
            <label key={k} class={kind === k ? 'seg-opt on' : 'seg-opt'}>
              <input type="radio" name="orders-kind" checked={kind === k} onChange={() => setKind(k)} />
              {label}
            </label>
          ))}
        </fieldset>
        {kind === 'check' ? (
          <span class={tooLong ? 'note error' : 'note'}>
            {runes(prose.trim())}/{MAX_CHECK_RUNES}
            {!canAddCheck(shown.checks.length) ? ' The fleet already holds the most Checks.' : ''}
          </span>
        ) : null}
        {kind === 'guidance' ? (
          <span class={tooLong ? 'note error' : 'note'}>
            Added after the stored Guidance. {runes(joinGuidance(shown.guidance, prose.trim()))}/{MAX_GUIDANCE_RUNES}
          </span>
        ) : null}
        {error ? (
          <p class="note error" role="alert">
            {error}
          </p>
        ) : null}
        <div class="routine-actions">
          {kind === 'limit' ? (
            station ? (
              <>
                <Button label="Open Limits" disabled />
                <span class="note">{onlyOn(station)}</span>
              </>
            ) : (
              <Button label="Open Limits" href={limitsPath(fleet.key)} onClick={linkTo(limitsPath(fleet.key))} />
            )
          ) : (
            <Button label="Save" variant="primary" type="submit" busy={busy} disabled={!prose.trim() || tooLong} />
          )}
        </div>
      </form>
    );
  }

  const loosens = answer ? remainingLoosens(answer.loosens, removed) : [];
  const keptChecks = checks;
  const nothing = !answer || (keptLimits(answer.draft.limits, removed) === undefined && keptChecks.length === 0 && guidance.trim() === '');
  const limitsElsewhere = !!station && !!answer && !!keptLimits(answer.draft.limits, removed, answer.changes.map((c) => c.field));
  const problemsOf = (field: string) => (answer?.problems ?? []).filter((p) => p.field === field);
  const limitsFailure = failure?.part === 'limits' && failure.status !== 409 ? errorTarget(failure.raw, fleet.key) : null;
  const ordersTarget = failure?.part === 'orders' ? ordersErrorTarget(failure.raw) : null;
  const draftedIndex = failure?.part === 'orders' ? draftedCheckIndex(failure.raw, shown.checks.length) : null;
  const inline = (m: string) => <p class="note error" role="alert">{m}</p>;
  const hasGuidance = answer?.draft.guidance != null;

  return (
    <div class="orders-new" role="group" aria-label="Draft a standing order">
      <div class="orders-row">
        {input}
        {!answer ? (
          <Button label="Draft" variant="primary" busy={busy} disabled={!prose.trim()} onClick={() => void draft()} />
        ) : null}
      </div>
      <span class={proseRunes > 4000 ? 'note error' : 'note'}>{proseRunes}/4000</span>
      {error ? (
        <p class="note error" role="alert">
          {error}
        </p>
      ) : null}
      {!answer ? null : (
        <section class="set draft-review" aria-label="Draft review">
          <h3 class="section-title">Drafted from your text</h3>
          {answer.changes.length === 0 && checks.length === 0 && !guidance && answer.problems.length === 0 ? <p class="note">Nothing in that text changes a Limit, adds a Check or adds Guidance.</p> : null}

          {answer.changes.length > 0 ? (
            <div class="orders-group" role="group" aria-label="Drafted Limits">
              <h4 class="section-title">Limits</h4>
              <ul class="limit-list">
                {answer.changes.filter((c) => !removed.includes(c.field)).map((c) => (
                  <li key={c.field} class="row-field">
                    <span>{c.sentence}</span>
                    <span class="note">{settingChange(answer.draft.limits, c.field)}</span>
                    <Button
                      label={`Remove change: ${c.sentence}`}
                      disabled={saving}
                      onClick={() => {
                        setRemoved([...removed, c.field]);
                        setArmed(false);
                      }}
                    >
                      Remove
                    </Button>
                    {limitsFailure?.limit === c.field && failure ? inline(fieldMessage(failure.raw, fleet.key)) : null}
                  </li>
                ))}
              </ul>
              <p class="note">
                To change a value,{' '}
                {station ? (
                  <>
                    <Button variant="link" label="open the Limits page" disabled /> ({onlyOn(station)})
                  </>
                ) : (
                  <a class="touch-link" href={limitsPath(fleet.key)} onClick={linkTo(limitsPath(fleet.key))}>
                    open the Limits page
                  </a>
                )}
                .
              </p>
              {problemsOf('limits').map((p, i) => <p key={i} class="note error">{p.message}</p>)}
            </div>
          ) : problemsOf('limits').length > 0 ? (
            <div class="orders-group">
              <h4 class="section-title">Limits</h4>
              {problemsOf('limits').map((p, i) => <p key={i} class="note error">{p.message}</p>)}
            </div>
          ) : null}

          {checks.length > 0 || problemsOf('checks').length > 0 ? (
            <div class="orders-group" role="group" aria-label="Drafted Checks">
              <h4 class="section-title">Checks</h4>
              <ul class="limit-list">
                {checks.map((c, i) => (
                  <li key={i} class="row-field">
                    <input type="text" aria-label={`Drafted Check ${i + 1}`} value={c} disabled={saving} onInput={(e) => setChecks(checks.map((x, j) => (j === i ? (e.target as HTMLInputElement).value : x)))} />
                    <span class={checkTooLong(c) ? 'note error' : 'note'}>
                      {runes(c)}/{MAX_CHECK_RUNES}
                    </span>
                    <Button label={`Remove drafted Check ${i + 1}`} disabled={saving} onClick={() => setChecks(checks.filter((_, j) => j !== i))}>
                      Remove
                    </Button>
                    {draftedIndex === i && failure ? inline(ordersMessage(failure.raw)) : null}
                  </li>
                ))}
              </ul>
              {problemsOf('checks').map((p, i) => <p key={i} class="note error">{p.message}</p>)}
            </div>
          ) : null}

          {hasGuidance || problemsOf('guidance').length > 0 ? (
            <div class="orders-group" role="group" aria-label="Guidance to add">
              <h4 class="section-title">Guidance</h4>
              <p class="note">Added after the stored Guidance, with a blank line between.</p>
              {hasGuidance ? (
                <>
                  <textarea aria-label="Drafted Guidance" rows={4} value={guidance} disabled={saving} onInput={(e) => setGuidance((e.target as HTMLTextAreaElement).value)} />
                  <span class={guidanceTooLong(joinGuidance(shown.guidance, guidance)) ? 'note error' : 'note'}>
                    {runes(joinGuidance(shown.guidance, guidance))}/{MAX_GUIDANCE_RUNES}
                  </span>
                </>
              ) : null}
              {ordersTarget?.kind === 'guidance' && failure ? inline(ordersMessage(failure.raw)) : null}
              {problemsOf('guidance').map((p, i) => <p key={i} class="note error">{p.message}</p>)}
            </div>
          ) : null}

          {problemsOf('').length > 0 ? problemsOf('').map((p, i) => <p key={i} class="note error">{p.message}</p>) : null}

          {loosens.length > 0 ? (
            <div class="note warning" role="group" aria-label="Loosening">
              <p>These Limits would loosen:</p>
              <ul class="limit-list">
                {loosenedLines(loosens, answer.sentences).map((s) => (
                  <li key={s}>{s}</li>
                ))}
              </ul>
              <p>{armed ? 'Tap again to accept the loosening.' : 'Confirm needs a second tap.'}</p>
            </div>
          ) : null}
          {unsaved ? <p class="note">Your unsaved edits to the Checks and Guidance below stay unsaved and are kept; Confirm saves only the stored text and this draft.</p> : null}
          {failure ? (
            <p class="note error" role="alert">
              {failure.message}{' '}
              {failure.status === 409 ? (
                <Button label="Reload" onClick={() => { setFailure(null); void loadFleets(); }} />
              ) : null}
            </p>
          ) : null}
          <Actions class="routine-actions">
            <Button label={confirmLabel(armed ? loosens.length : 0)} variant="primary" disabled={limitsElsewhere || nothing || checks.some(checkTooLong) || guidanceTooLong(joinGuidance(shown.guidance, guidance))} pending={['fleet', fleet.key, 'confirm-draft']} onClick={tapConfirm} />
            <Button label="Discard draft" onClick={discard} />
          </Actions>
          {limitsElsewhere ? <p class="note">Limits: {onlyOn(station!)}. Remove them to confirm the rest.</p> : null}
        </section>
      )}
    </div>
  );
}

/** The input at the top of the Routines tab's list: Draft files prose as an unsaved routine in the editor. */
export function DescribeRoutine({ fleet, onDrafted }: { fleet: Fleet; onDrafted: (form: RoutineForm, problem?: { field: RoutineField; message: string }) => void }) {
  const [prose, setProse] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, [fleet.key]);

  const draft = async () => {
    const refused = proseError(prose);
    if (refused) return setError(refused);
    const key = fleet.key;
    setBusy(true);
    setError('');
    const r = await draftRoutine<{ draft: Omit<Routine, 'id'>; problems: { field: string; message: string }[] | null }>(fleetAddress(fleet), prose);
    if (!live.current || key !== fleet.key) return;
    setBusy(false);
    if (!r.ok) {
      if (r.status === 409) void loadCapabilities();
      return setError(draftFailure(r));
    }
    const [form, problem] = openedDraft(r.data);
    onDrafted(form, problem);
    setProse('');
  };

  return (
    <div class="orders-new">
      <div class="orders-row">
      <input
        type="text"
        aria-label="Describe a routine"
        placeholder="Describe a routine, e.g. every Friday, list stale PRs"
        value={prose}
        disabled={busy}
        onInput={(e) => {
          setProse((e.target as HTMLInputElement).value);
          setError('');
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !busy) void draft();
        }}
      />
      <Button label="Draft" busy={busy} disabled={!prose.trim()} onClick={() => void draft()} />
      </div>
      {error ? (
        <p class="note error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
