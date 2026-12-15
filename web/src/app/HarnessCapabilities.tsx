import { useEffect, useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { Flag } from './Flag';
import { useWatch } from './hooks/watch';
import { harnessName } from './harnessName';
import { MissingCapability } from './MissingCapability';
import { fetchRiskAcceptance, withdrawRisks, type Capability, type Fleet, type HarnessCapabilities as Harness, type JudgeHarness, type RiskAcceptanceEntry } from './api';
import { RiskSheet, day } from './RiskSheet';
import { Sheet } from './Sheet';
import { isLocal } from './shipAddress';
import { ships } from './shipsLink';
import { capabilitiesFailed, capabilitiesLoaded, capabilities, checkErrors, checkKey, checking, loadCapabilities, recheck } from './capabilities';

const STATUS: Record<Capability['status'], string> = { passed: 'passed', failed: 'failed', not_checked: 'not checked' };

const PLACE: Record<string, string> = { darwin: 'the Mac', windows: 'Windows' };
const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function Withdraw({ fleet, entry, running, onDone, onClose }: { fleet: string; entry: RiskAcceptanceEntry; running: number; onDone: () => Promise<void>; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const h = harnessName(entry.harness);
  const where = PLACE[entry.platform] ?? entry.platform;
  const go = async () => {
    setBusy(true);
    setError('');
    const r = await withdrawRisks({ key: fleet }, entry.harness, entry.platform);
    if (!r.ok) {
      setError(r.error);
      return setBusy(false);
    }
    await onDone();
    onClose();
  };
  return (
    <Sheet label={`Withdraw ${h} on ${where}?`} kind="launch-backdrop stop-backdrop" onClose={() => !busy && onClose()}>
      <p class="hr-lead">{running ? `${plural(running, `${h} ship is`, `${h} ships are`)} running under it on ${where}. They keep running.` : `No ${h} ships are running on ${where}.`}</p>
      <p class="hr-lead">New launches and resumes on {h} will ask you to accept again. Unattended launches go to your Inbox.</p>
      {error ? <p class="launch-error" role="alert">{error}</p> : null}
      <Actions class="launch-foot">
        <Button label="Cancel" local disabled={busy} onClick={onClose} />
        <Button label="Withdraw" variant="danger" local busy={busy} onClick={() => void go()} />
      </Actions>
    </Sheet>
  );
}

/** This station's acceptance of a harness's risks in a fleet, with Show and Withdraw, or Review and accept. */
function AcceptedRow({ fleet, entry, reload }: { fleet: string; entry: RiskAcceptanceEntry; reload: () => Promise<void> }) {
  const [shown, setShown] = useState(false);
  const [sheet, setSheet] = useState<'withdraw' | 'accept' | null>(null);
  const h = harnessName(entry.harness);
  const where = PLACE[entry.platform] ?? entry.platform;
  const running = ships.value.filter((s) => isLocal(s) && s.fleet === fleet && s.harness === entry.harness && (s.status === 'underway' || s.status === 'needs_you')).length;
  const record = entry.counts ? entry.record : null;
  const titles = record ? entry.risks.filter((r) => record.ids.includes(r.id)).map((r) => r.title) : [];
  const grew = !!entry.record && !entry.counts;
  return (
    <li class="set risk-row">
      <div class="set-text">
        {record ? (
          <span>
            {plural(titles.length, 'risk', 'risks')} accepted {day(record.date)} on {[h, record.version].filter(Boolean).join(' ')}
            {running ? ` · ${plural(running, 'ship', 'ships')} running` : ''}
          </span>
        ) : grew ? (
          <span>Not accepted: Admiral has found {plural(entry.new.length, 'more risk', 'more risks')} since {day(entry.record!.date)}. Asks at the next launch on {where}.</span>
        ) : (
          <span>Not accepted. Asks at the first launch on {where}.</span>
        )}
        {shown ? (
          <ul>
            {titles.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ul>
        ) : null}
      </div>
      <div class="link-actions">
        {record ? (
          <>
            <Button label={shown ? 'Hide' : 'Show'} local onClick={() => setShown(!shown)} />
            <Button label="Withdraw" local onClick={() => setSheet('withdraw')} />
          </>
        ) : (
          <Button label="Review and accept" local onClick={() => setSheet('accept')} />
        )}
      </div>
      {sheet === 'withdraw' ? <Withdraw fleet={fleet} entry={entry} running={running} onDone={reload} onClose={() => setSheet(null)} /> : null}
      {sheet === 'accept' ? (
        <RiskSheet
          refusal={{ fleet, harness: entry.harness, platform: entry.platform }}
          from="settings"
          onAccepted={async () => {
            await reload();
            setSheet(null);
          }}
          onClose={() => setSheet(null)}
        />
      ) : null}
    </li>
  );
}

function HarnessBox({ fleet, h, risk, reload }: { fleet: string; h: Harness; risk?: RiskAcceptanceEntry; reload: () => Promise<void> }) {
  const key = checkKey(fleet, h.harness);
  const busy = !!checking.value[key];
  const error = checkErrors.value[key];
  const id = `cap-${fleet}-${h.harness}`;
  return (
    <div class="box" role="group" aria-labelledby={id}>
      <div class="harness-head">
        <Flag harness={h.harness} size="header" />
        <h2 id={id}>{harnessName(h.harness)}</h2>
        <span class="muted">{h.version ? `version ${h.version}` : 'version not detected'}</span>
        <span class="muted" aria-live="polite">{busy ? 'Checking…' : ''}</span>
        <Button label={`Check again ${harnessName(h.harness)}`} busy={busy} onClick={() => void recheck(fleet, h.harness)}>
          Check again
        </Button>
      </div>
      {error ? <p class="alert" role="alert">{error}</p> : null}
      {h.features.map((f) => (
        <div key={f.id} class="feature">
          <h3>{f.label}</h3>
          <ul class="set-list">
            {f.capabilities.map((c) => (
              <li key={c.id} class="set">
                <div class="set-text">
                  <strong>{c.label}</strong>
                  {c.detail ? <span class="muted">{c.detail}</span> : null}
                  {c.status === 'failed' ? <MissingCapability fleet={fleet} harness={h.harness} capability={c.label} /> : null}
                </div>
                <span class={`status status-${c.status}`}>{STATUS[c.status]}</span>
              </li>
            ))}
          </ul>
        </div>
      ))}
      {risk ? (
        <div class="feature">
          <h3>Accepted risks</h3>
          <ul class="set-list">
            <AcceptedRow fleet={fleet} entry={risk} reload={reload} />
          </ul>
        </div>
      ) : null}
    </div>
  );
}

/** Judge calls stay visible when off, grayed out with the reason. */
export function JudgeLine({ judge }: { judge: JudgeHarness }) {
  if (judge.harness) {
    return <p class="line judge-line">Judge calls: {harnessName(judge.harness)} ({judge.lookout_model} / {judge.strong_model})</p>;
  }
  return (
    <p class="line judge-line off">
      Judge calls: off{judge.reason ? `. ${judge.reason}` : ''}
    </p>
  );
}

/** A fleet's harnesses and what each was probed to do. */
export function HarnessCapabilities({ fleet }: { fleet: Fleet }) {
  useEffect(() => {
    void loadCapabilities();
    const on = () => document.visibilityState === 'visible' && void loadCapabilities();
    document.addEventListener('visibilitychange', on);
    return () => document.removeEventListener('visibilitychange', on);
  }, []);
  const [risks, setRisks] = useState<{ platform: string; entries: RiskAcceptanceEntry[] } | null>(null);
  const reloadRisks = async () => {
    const r = await fetchRiskAcceptance();
    if (r.ok) setRisks(r.data);
  };
  useWatch(() => {
    void reloadRisks();
    return () => {};
  });
  const current = capabilities.value.find((f) => f.key === fleet.key);
  const harnesses = current?.harnesses ?? [];
  return (
    <section class="caps" aria-label="Harness capabilities">
      <p class="line">What each harness was probed to do in this fleet. Features that need a capability stay off until it passes.</p>
      {capabilitiesFailed.value ? <p class="alert" role="alert">Couldn't reach Admiral. Try again.</p> : null}
      {!capabilitiesLoaded.value ? <p class="line">Loading…</p> : null}
      {capabilitiesLoaded.value && !capabilitiesFailed.value && harnesses.length === 0 ? <p class="line">No harnesses set up in this fleet.</p> : null}
      {current?.judge ? <JudgeLine judge={current.judge} /> : null}
      {harnesses.map((h) => (
        <HarnessBox key={h.harness} fleet={fleet.key} h={h} risk={risks?.entries?.find((e) => e.fleet === fleet.key && e.harness === h.harness && e.platform === risks.platform)} reload={reloadRisks} />
      ))}
    </section>
  );
}
