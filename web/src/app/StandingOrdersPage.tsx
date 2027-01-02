import { useEffect, useRef, useState } from 'preact/hooks';
import { Actions, Button, ReasonContext } from './Button';
import { copyStandingOrders, fetchStandingOrders, saveStandingOrders, type Fleet } from './api';
import { fleetAddress, fleetRef, localFleet, refOf } from './fleetAddress';
import { capabilitiesOf, loadCapabilities } from './capabilities';
import { NewStandingOrder } from './FilingForms';
import { joinGuidance, type Kept } from './filing';
import { fleetGone, fleets, fleetSearch, loadFleets, loadRemoteConfig, remoteFleets, settingsReason, type ShownFleet } from './fleets';
import { harnessName } from './harnessName';
import { JudgeLine } from './HarnessCapabilities';
import { MissingCapability } from './MissingCapability';
import { RoutineTabs } from './RoutineTabs';
import { OfflineLine } from './StationPill';
import { relayReason } from './stations';
import { go, limitsLink } from './router';
import { canAddCheck, checkTooLong, guidanceTooLong, judgeGap, judgeOff, loosenedSentences, MAX_CHECKS, MAX_CHECK_RUNES, MAX_GUIDANCE_RUNES, NEEDS_JUDGE, ordersErrorTarget, ordersMessage, ordersPatch, runes, saveFailure, type Sentence } from './standingOrders';

interface Orders {
  checks: string[];
  guidance: string;
  preset: string;
  sentences: Sentence[];
  overridden: string[];
}

const PRESET: Record<string, string> = { work: 'Work', home: 'Home' };
function NeedsJudge({ fleet }: { fleet: Fleet }) {
  const current = capabilitiesOf(fleetAddress(fleet));
  return (
    <section class="orders-group needs-judge" aria-label="Needs the judge">
      <p class="line">These stay off until a harness is proven safe for judge calls.</p>
      <ul class="set-list off-features">
        {NEEDS_JUDGE.map((f) => (
          <li key={f} class="muted">
            {f}
          </li>
        ))}
      </ul>
      {fleet.docks.map((d) => {
        const gap = judgeGap(current?.harnesses.find((h) => h.harness === d.harness));
        const name = harnessName(d.harness);
        if (gap?.status === 'failed') return <MissingCapability key={d.harness} fleet={fleetAddress(fleet)} harness={d.harness} capability={gap.capability} />;
        const reason = gap ? `${gap.capability} has not been checked on ${name}.` : `Judge calls are not proven on ${name}.`;
        return <MissingCapability key={d.harness} fleet={fleetAddress(fleet)} harness={d.harness} reason={reason} />;
      })}
    </section>
  );
}

function CopyTo({ fleet, onCopied }: { fleet: Fleet; onCopied: () => void }) {
  const { station } = fleetAddress(fleet);
  const others = station ? remoteFleets.value.filter((f) => f.station === station && f.key !== fleet.key) : fleets.value.filter((f) => f.key !== fleet.key);
  const [open, setOpen] = useState(false);
  const [to, setTo] = useState(others[0]?.key ?? '');
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  const [done, setDone] = useState<{ name: string; loosened: string[] } | null>(null);
  if (others.length === 0) return null;
  const target = others.find((f) => f.key === to) ?? others[0]!;
  const copy = async () => {
    setBusy(true);
    setError(null);
    const r = await copyStandingOrders<Orders & { loosens?: string[] }>(fleetAddress(fleet), { to: target.key });
    setBusy(false);
    setConfirm(false);
    if (!r.ok) return setError({ message: saveFailure(r), status: r.status });
    setOpen(false);
    setDone({ name: target.name, loosened: loosenedSentences(r.data.loosens ?? [], r.data.sentences) });
    void (station ? loadRemoteConfig(station) : loadFleets());
    onCopied();
  };
  return (
    <div class="orders-copy">
      {!open && !confirm ? (
        <Button local label="Copy to another fleet" onClick={() => { setOpen(true); setDone(null); }} />
      ) : null}
      {open && !confirm ? (
        <div class="row-field">
          <label class="field">
            <span>Copy to</span>
            <select aria-label="Copy to" value={target.key} onChange={(e) => setTo((e.target as HTMLSelectElement).value)}>
              {others.map((f) => (
                <option key={f.key} value={f.key}>
                  {f.name}
                </option>
              ))}
            </select>
          </label>
          <Button local label="Copy" onClick={() => setConfirm(true)} />
          <Button local label="Cancel" onClick={() => setOpen(false)} />
        </div>
      ) : null}
      {confirm ? (
        <div class="set confirm" role="group" aria-label={`Copy to ${target.name}`}>
          <p class="note">Copying replaces {target.name}’s Checks, Guidance, preset and Limits with this fleet’s.</p>
          <Actions class="routine-actions">
            <Button label={`Replace ${target.name}’s`} variant="danger" pending={['fleet', fleetRef(fleetAddress(fleet)), 'copy-orders']} onClick={copy} />
            <Button local label="Cancel" onClick={() => setConfirm(false)} />
          </Actions>
        </div>
      ) : null}
      {error ? (
        <p class="note error" role="alert">
          {error.status === 409 ? 'The config file changed or is invalid, so nothing was copied. ' : ''}
          {error.message}{' '}
          {error.status === 409 ? (
            <Button label="Reload" onClick={() => { setError(null); void (station ? loadRemoteConfig(station) : loadFleets()); onCopied(); }} />
          ) : null}
        </p>
      ) : null}
      {done ? (
        <div role="status">
          <p class="note">Copied to {done.name}.</p>
          {done.loosened.length > 0 ? (
            <>
              <p class="note">These Limits are now looser there:</p>
              <ul class="limit-list">
                {done.loosened.map((s) => (
                  <li key={s}>{s}</li>
                ))}
              </ul>
            </>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/** The Routines screen's Standing orders tab: the active fleet's Limits as sentences, its Checks and its Guidance. */
export function StandingOrdersPage({ fleet, title }: { fleet: ShownFleet; title: boolean }) {
  const [shown, setShown] = useState<Orders | null>(null);
  const [checks, setChecks] = useState<string[]>([]);
  const [guidance, setGuidance] = useState('');
  const [newCheck, setNewCheck] = useState('');
  const [failed, setFailed] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const lost = fleet.unavailable;
  const held = !!lost;
  const off = busy || held;

  const adopt = (o: Orders, keep?: Partial<{ checks: boolean; guidance: boolean }>) => {
    setShown(o);
    if (!keep?.checks) setChecks(o.checks);
    if (!keep?.guidance) setGuidance(o.guidance);
  };
  // Read when a load is answered, so that what is typed while it runs still counts as unsaved.
  const stored = useRef(shown);
  stored.current = shown;
  const checksEdited = (o: Orders, edited: string[]) => ordersPatch({ checks: o.checks, guidance: o.guidance }, { checks: edited, guidance: o.guidance }, 'checks').checks !== undefined;
  const gone = !!fleetGone.value;
  // An answer to an older load, or to one sent before the station dropped, must not replace the draft.
  const latest = useRef(0);
  // A load not yet adopted is asked again on return.
  const owed = useRef(true);
  const load = async () => {
    const mine = ++latest.current;
    owed.current = true;
    setFailed('');
    if (fleetGone.value || lost) return;
    const r = await fetchStandingOrders<Orders>(fleetAddress(fleet));
    if (mine !== latest.current) return;
    if (!r.ok) return setFailed(r.error);
    owed.current = false;
    const base = stored.current;
    setShown({ ...r.data, checks: r.data.checks ?? [], sentences: r.data.sentences ?? [], overridden: r.data.overridden ?? [] });
    setChecks((c) => (base && checksEdited(base, c) ? c : (r.data.checks ?? [])));
    setGuidance((g) => (base && g !== base.guidance ? g : r.data.guidance));
  };
  const filed = (kept: Kept) => {
    // The station has stored these, so a later save must hold them even if the load never answers.
    const add = (c: string[]) => [...c, ...kept.checks];
    const join = (g: string) => (kept.guidance ? joinGuidance(g, kept.guidance) : g);
    setShown((o) => o && { ...o, checks: add(o.checks), guidance: join(o.guidance) });
    setChecks(add);
    setGuidance(join);
    void load();
  };
  useEffect(() => {
    if (gone || held) return;
    if (owed.current) void load();
    void loadCapabilities(fleet.station);
    const loads = latest;
    return () => void loads.current++;
  }, [fleet.key, fleet.station, gone, held]);

  const judge = capabilitiesOf(fleetAddress(fleet))?.judge;
  const save = async (only: 'checks' | 'guidance', nextChecks: string[], nextGuidance: string) => {
    if (!shown) return;
    const body = ordersPatch({ checks: shown.checks, guidance: shown.guidance }, { checks: nextChecks, guidance: nextGuidance }, only);
    if (Object.keys(body).length === 0) return;
    setBusy(true);
    setError('');
    const r = await saveStandingOrders<Orders>(fleetAddress(fleet), body);
    setBusy(false);
    if (r.ok) {
      // A load still running would put back the list from before this save.
      latest.current++;
      owed.current = false;
      setFailed('');
      // A key the person did not send keeps what they typed.
      adopt({ ...r.data, checks: r.data.checks ?? [], sentences: r.data.sentences ?? [], overridden: r.data.overridden ?? [] }, { checks: !('checks' in body), guidance: !('guidance' in body) });
      if ('checks' in body) setNewCheck('');
    } else setError(saveFailure(r));
  };

  const target = error ? ordersErrorTarget(error, checks.length) : null;
  const message = error ? ordersMessage(error) : '';
  const checksDirty = shown ? checksEdited(shown, checks) : false;
  const guidanceDirty = shown ? guidance !== shown.guidance : false;
  const adding = newCheck.trim();
  const sentences = shown?.sentences ?? [];
  const blocked = settingsReason(fleetAddress(fleet));
  const linkSearch = localFleet(fleetAddress(fleet)) ? '' : fleetSearch.value;
  const link = (field: string) => limitsLink(refOf(fleet), field, linkSearch);

  return (
    <ReasonContext.Provider value={relayReason(fleet.station)}>
      <main class="panel crew routines standing-orders">
        <div class="routines-head">
          {title ? <h1>Routines</h1> : null}
          <span class="pill">{fleet.name} fleet only</span>
        </div>
        <RoutineTabs current="standing-orders" />
        {lost ? <p class="line">{lost}</p> : <OfflineLine />}
        <p class="line">Standing orders apply only to work started by outside events: a Limit Admiral enforces, a Check a reviewer judges, or Guidance added to a ship’s prompt.</p>
        {judge ? <JudgeLine judge={judge} /> : null}
        {judgeOff(capabilitiesOf(fleetAddress(fleet))) ? <NeedsJudge fleet={fleet} /> : null}
        {failed && !gone && !lost ? (
          <p class="alert" role="alert">
            {failed}
          </p>
        ) : null}
        {error && !target ? (
          <p class="alert" role="alert">
            {message}
          </p>
        ) : null}
        {!shown && !failed && !gone && !lost ? <p class="line">Loading…</p> : null}
        {shown ? (
          <>
            {lost ? null : <NewStandingOrder key={fleet.key} fleet={fleet} shown={shown} unsaved={checksDirty || guidanceDirty} onFiled={filed} />}
            <section class="orders-group" aria-labelledby="orders-limits">
              <h2 id="orders-limits" class="section-title">
                Limits
              </h2>
              <p class="note">
                Admiral enforces these. {PRESET[shown.preset] ?? shown.preset} preset.
              </p>
              <ul class="limit-list">
                {sentences.map((s, i) => (
                  <li key={`${s.field}-${i}`}>
                    {s.field && blocked ? (
                      <Button local variant="link" label={s.sentence} disabled />
                    ) : s.field ? (
                      <a
                        href={link(s.field).href}
                        onClick={(e) => {
                          if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                          e.preventDefault();
                          const to = link(s.field);
                          go(to.path, to.search);
                        }}
                      >
                        {s.sentence}
                      </a>
                    ) : (
                      s.sentence
                    )}
                    {s.field && shown.overridden.includes(s.field) ? <span class="changed"> Changed from the preset</span> : null}
                  </li>
                ))}
              </ul>
              {blocked && !gone && !lost && sentences.some((s) => s.field) ? <p class="note">{blocked}</p> : null}
            </section>

            <section class="orders-group" aria-labelledby="orders-checks">
              <h2 id="orders-checks" class="section-title">
                Checks
              </h2>
              <p class="note">A reviewer agent checks each action. {checks.length} of {MAX_CHECKS}.</p>
              {target?.kind === 'checks' ? (
                <p class="note error" role="alert">
                  {message}
                </p>
              ) : null}
              <ul class="limit-list">
                {checks.map((c, i) => (
                  <li key={i} class="row-field">
                    <input type="text" aria-label={`Check ${i + 1}`} value={c} disabled={off} onInput={(e) => setChecks(checks.map((x, j) => (j === i ? (e.target as HTMLInputElement).value : x)))} />
                    <span class={checkTooLong(c) ? 'note error' : 'note'}>
                      {runes(c)}/{MAX_CHECK_RUNES}
                    </span>
                    <Button label={`Remove Check ${i + 1}`} disabled={off} pending={['fleet', fleet.key, 'remove-check', c]} onClick={() => save('checks', checks.filter((_, j) => j !== i), guidance)}>
                      Remove
                    </Button>
                    {target?.kind === 'check' && target.index === i ? (
                      <p class="note error" role="alert">
                        {message}
                      </p>
                    ) : null}
                  </li>
                ))}
              </ul>
              {checksDirty ? (
                <Button label="Save Checks" variant="primary" disabled={off || checks.some(checkTooLong)} pending={['fleet', fleet.key, 'save-checks']} onClick={() => save('checks', checks, guidance)} />
              ) : null}
              <div class="row-field">
                <input type="text" aria-label="New Check" value={newCheck} disabled={off} onInput={(e) => setNewCheck((e.target as HTMLInputElement).value)} />
                <span class={checkTooLong(newCheck) ? 'note error' : 'note'}>
                  {runes(newCheck)}/{MAX_CHECK_RUNES}
                </span>
                {target?.kind === 'new' ? (
                  <p class="note error" role="alert">
                    {message}
                  </p>
                ) : null}
                <Button label="Add" disabled={off || !adding || checkTooLong(newCheck) || !canAddCheck(checks.length)} pending={['fleet', fleet.key, 'add-check']} onClick={() => save('checks', [...checks, adding], guidance)} />
              </div>
            </section>

            <section class="orders-group" aria-labelledby="orders-guidance">
              <h2 id="orders-guidance" class="section-title">
                Guidance
              </h2>
              <p class="note">Added to the prompts of ships launched for outside events.</p>
              <textarea aria-label="Guidance" rows={5} value={guidance} disabled={off} onInput={(e) => setGuidance((e.target as HTMLTextAreaElement).value)} />
              <span class={guidanceTooLong(guidance) ? 'note error' : 'note'}>
                {runes(guidance)}/{MAX_GUIDANCE_RUNES}
              </span>
              {target?.kind === 'guidance' ? (
                <p class="note error" role="alert">
                  {message}
                </p>
              ) : null}
              <div class="routine-actions">
                <Button label="Save" variant="primary" disabled={off || !guidanceDirty || guidanceTooLong(guidance)} pending={['fleet', fleet.key, 'save-guidance']} onClick={() => save('guidance', checks, guidance)} />
              </div>
            </section>

            {lost ? null : <CopyTo fleet={fleet} onCopied={() => void load()} />}
          </>
        ) : null}
      </main>
    </ReasonContext.Provider>
  );
}
