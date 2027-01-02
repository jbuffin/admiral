import type { ComponentChildren } from 'preact';
import { useRef, useState } from 'preact/hooks';
import { acceptRisks, fetchRiskAcceptance, type HeldResult, type Result, type RiskAcceptanceEntry } from './api';
import { Actions, Button } from './Button';
import { Flag } from './Flag';
import { fleets } from './fleets';
import { useWatch } from './hooks/watch';
import { harnessName } from './harnessName';
import { renderRestrictedInline } from './markdown';
import { Sheet } from './Sheet';
import { otherStation, thisStation } from './shipAddress';
import { relayReason, stationName as nameOf } from './stations';

/** Which fleet, harness and platform a 409 `risk_unaccepted` refused. */
export interface RiskRefusal {
  fleet: string;
  harness: string;
  platform: string;
}

/** The ID of the station that owns a ship or fleet, or undefined when it is this one's. */
export const riskStation = (a: { station?: string }): string | undefined => (thisStation.value ? otherStation(a) : undefined);

/** The refusal a result carries, or null for any other answer. */
export const riskRefusal = (r: Result<unknown>): RiskRefusal | null => (!r.ok && r.cause === 'risk_unaccepted' && r.fleet && r.harness && r.platform ? { fleet: r.fleet, harness: r.harness, platform: r.platform } : null);

export interface RiskSheetProps {
  refusal: RiskRefusal;
  /** The fleet's name when the shell's fleet list doesn't hold it. */
  fleetName?: string;
  /** The held launch, for the first-launch lead. */
  what?: string;
  /** Set for the Inbox lead: when the held launch was refused, the launches held (a few named, the rest counted) and the wakes that wait. */
  inbox?: { at?: string; held?: string[]; held_more?: number; waiting?: string[]; not_retried?: string[] };
  /** Opened from Settings with no held launch: button "Accept", the first-time lead. */
  from?: 'settings';
  /** The ID of the other station that owns the fleet, which holds its record. */
  station?: string;
  /** Runs after the risks are recorded; the sheet stays up until it settles. */
  onAccepted: (held?: HeldResult[]) => void | Promise<void>;
  onClose: () => void;
}

const PLACE: Record<string, string> = { darwin: 'the Mac', windows: 'Windows', linux: 'Linux' };
const OS: Record<string, string> = { darwin: 'macOS', windows: 'Windows', linux: 'Linux' };
export const place = (platform: string) => PLACE[platform] ?? platform;

const heldCount = (inbox: RiskSheetProps['inbox']) => (inbox?.held?.length ?? 0) + (inbox?.held_more ?? 0);

/** What a held launch's replay came to, in one line. */
const outcomeLine = (r: HeldResult) => {
  switch (r.outcome) {
    case 'started':
      return `${r.what}: started${r.ship ? ` as ${r.ship}` : ''}`;
    case 'already_started':
      return `${r.what}: already started`;
    case 'dropped':
      return `${r.what}: not launched${r.message ? `, ${r.message}` : ''}`;
    default:
      return `${r.what}: refused and still held${r.message ? `, ${r.message}` : ''}`;
  }
};

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const day = (iso: string | undefined) => {
  const d = iso ? new Date(iso) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) : '';
};

function Lead({ entry, name, what, inbox, from, station }: { entry: RiskAcceptanceEntry | undefined; name: string; what?: string; inbox?: RiskSheetProps['inbox']; from?: 'settings'; station?: string }) {
  const h = harnessName(entry?.harness ?? '');
  const p = place(entry?.platform ?? '');
  const grew = !!entry?.record && entry.new.length > 0;
  if (grew)
    return (
      <p class="hr-lead">
        You accepted {h}'s risks on {p} on {day(entry.record!.date)}. Admiral has found {entry.new.length === 1 ? 'one more' : `${entry.new.length} more`} since. Until you accept {entry.new.length === 1 ? 'it' : 'them'}, {h} ships in the{' '}
        {name} fleet don't launch on {p}. Ships already running keep running.
      </p>
    );
  if (inbox) {
    const n = heldCount(inbox);
    if (entry?.record && entry.counts && n > 0)
      return (
        <p class="hr-lead">
          You accepted {h}'s risks on {p}, so nothing is refused now. {n > 1 ? `${n} launches are` : 'One launch is'} still held and nothing has launched them. Accept again to launch {n > 1 ? 'them' : 'it'}.
        </p>
      );
    // Every held launch or wake is named, so an item naming none is a crew boat refused outright: nothing replays it.
    if (n === 0 && !inbox.waiting?.length && !inbox.not_retried?.length)
      return (
        <p class="hr-lead">
          A crew boat was refused, not held{day(inbox.at) ? `, on ${day(inbox.at)}` : ''}: nobody has accepted {h}'s risks on {p} in this fleet. Accepting lets the next crew boat launch. It doesn't relaunch this one.
        </p>
      );
    return (
      <p class="hr-lead">
        {n > 1 ? `${n} launches were` : <>{what ? <span class="hr-what">{sentence(what)}</span> : 'A launch'} was</>} held
        {day(inbox.at) ? ` on ${day(inbox.at)}` : ''}: nobody has accepted {h}'s risks on {p} in this fleet.{' '}
        {n > 0 ? `Accept them and Admiral launches ${n > 1 ? 'them' : 'it'} now.` : 'Accept them once for the fleet, and the held launch can go ahead.'}
      </p>
    );
  }
  return (
    <p class="hr-lead">
      {h} is less safe than Claude in the ways below. Accept them once for the {name} fleet on {p}, and Admiral launches {h} ships and crew boats {station ? `on ${nameOf(station)}` : 'here'}, on autopilot too, without asking again.{from === 'settings' ? null : station ? ` You can withdraw this in Settings on ${nameOf(station)}.` : ' You can withdraw this in Settings.'}
      {what ? (
        <>
          {' '}
          Held until you decide: <span class="hr-what">{what}</span>.
        </>
      ) : null}
    </p>
  );
}

/** The Accept sheet: one numbered list of a harness's risks on a platform, and the button that records them. */
export function RiskSheet({ refusal, fleetName, what, inbox, from, station, onAccepted, onClose }: RiskSheetProps) {
  const [list, setList] = useState<{
    platform: string;
    entries: RiskAcceptanceEntry[];
  } | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  // The held launches' results, or how many the other station was still launching when the wait ran out.
  const [done, setDone] = useState<HeldResult[] | { stillLaunching: number } | null>(null);
  const here = useRef(true);

  const load = async () => {
    const r = await fetchRiskAcceptance(refusal.fleet, station);
    if (!here.current) return;
    if (r.ok) setList(r.data);
    else setError(r.error);
  };
  useWatch(() => {
    here.current = true;
    void load();
    return () => void (here.current = false);
  });

  const entry = list?.entries.find((e) => e.fleet === refusal.fleet && e.harness === refusal.harness && e.platform === refusal.platform);
  // Another station's fleet can share a key with one here, so only this station's own list names a local fleet.
  const name = (station ? undefined : fleets.value.find((f) => f.key === refusal.fleet)?.name) ?? fleetName ?? refusal.fleet;
  const h = harnessName(refusal.harness);
  const grew = !!entry?.record && entry.new.length > 0;
  const readOnly = !!list && list.platform !== refusal.platform;
  const title = grew ? `${h} on ${place(refusal.platform)} has ${entry!.new.length === 1 ? 'a new risk' : 'new risks'}` : `Accept ${h}'s risks on ${place(refusal.platform)}?`;
  const shown = entry ? (grew ? entry.risks.filter((r) => entry.new.includes(r.id)) : entry.risks) : [];
  const folded = entry && grew ? entry.risks.filter((r) => !entry.new.includes(r.id)) : [];
  const held = from === 'settings' ? 0 : heldCount(inbox);
  const verb = from === 'settings' ? 'Accept' : inbox ? (held > 1 ? 'Accept and launch the held ships' : held ? 'Accept and launch the held ship' : 'Accept') : 'Accept and launch';

  const accept = async () => {
    if (!entry) return;
    setBusy(true);
    setError('');
    const r = await acceptRisks(
      { key: refusal.fleet, station },
      refusal.harness,
      refusal.platform,
      entry.risks.map((x) => x.id),
      { launchHeld: held > 0 },
    );
    const slow = !r.ok && !!station && (r.status === 504 || !!r.timedOut);
    // The other station records first and launches after, so a timeout says nothing about the record.
    const recorded = slow && (await recordedThere());
    if (!r.ok && !recorded) {
      if (r.status === 400) await load();
      if (!here.current) return;
      setError(slow ? `${nameOf(station!)} did not answer in time` : r.error);
      return setBusy(false);
    }
    await onAccepted(r.ok ? r.data.held : undefined);
    if (!here.current) return;
    setBusy(false);
    if (inbox) setDone(r.ok ? (r.data.held ?? []) : { stillLaunching: held });
  };

  const recordedThere = async () => {
    const r = await fetchRiskAcceptance(refusal.fleet, station);
    return r.ok && r.data.entries.some((e) => e.fleet === refusal.fleet && e.harness === refusal.harness && e.platform === refusal.platform && e.counts);
  };

  // Waiting for the list keeps the title from changing under the engineer and Accept from meaning nothing.
  if (!list && !error) return null;

  return (
    <Sheet label={title} kind="launch-backdrop stop-backdrop risk-backdrop" wide onClose={() => !busy && onClose()}>
      <div class="hr-head">
        <Flag harness={refusal.harness} size="header" />
        <p class="sheet-sub">{[`${name} fleet`, [h, entry?.version].filter(Boolean).join(' '), OS[refusal.platform] ?? refusal.platform].join(' · ')}</p>
      </div>
      {done ? (
        <>
          <p class="hr-lead">
            {Array.isArray(done)
              ? done.length
                ? 'Accepted.'
                : 'Accepted. Admiral launches nothing now.'
              : `Accepted on ${nameOf(station!)}.${done.stillLaunching ? ` The held ship${done.stillLaunching > 1 ? 's are' : ' is'} still launching there.` : ''}`}
            {inbox?.waiting?.length ? ` ${inbox.waiting.join(', ')} ${inbox.waiting.length > 1 ? 'run' : 'runs'} on ${inbox.waiting.length > 1 ? 'their' : 'its'} own at the next check.` : ''}
            {inbox?.not_retried?.length ? ` ${inbox.not_retried.join(', ')} ${inbox.not_retried.length > 1 ? 'are' : 'is'} not retried; wake ${inbox.not_retried.length > 1 ? 'them' : 'it'} again after accepting.` : ''}
          </p>
          {Array.isArray(done) && done.length ? (
            <ul class="hr-results">
              {done.map((r) => (
                <li key={r.key}>{outcomeLine(r)}</li>
              ))}
            </ul>
          ) : null}
        </>
      ) : (
        <>
          <Lead
            entry={
              entry ?? {
                ...refusal,
                risks: [],
                record: null,
                counts: false,
                new: [],
              }
            }
            name={name}
            what={what}
            inbox={inbox}
            from={from}
            station={station}
          />
          {shown.length ? (
            <ol class="hr-list">
              {shown.map((r) => (
                <li key={r.id}>
                  <span class="hr-title">
                    {r.title}
                    {grew ? <span class="hr-new">New</span> : null}
                  </span>
                  <span
                    class="hr-detail"
                    dangerouslySetInnerHTML={{
                      __html: renderRestrictedInline(r.wording),
                    }}
                  />
                </li>
              ))}
            </ol>
          ) : list && !error ? (
            <p class="line">
              Admiral has no risk list for {h} on {place(refusal.platform)}.
            </p>
          ) : null}
          {folded.length ? (
            <details class="hr-old">
              <summary>{`${folded.length} you already accepted on ${day(entry!.record!.date)}`}</summary>
              <ul>
                {folded.map((r) => (
                  <li key={r.id}>{r.title}</li>
                ))}
              </ul>
            </details>
          ) : null}
          {readOnly ? (
            <p class="line">{station ? `No station in this group can accept these from here: ${nameOf(station)} records risks for ${place(list!.platform)} only.` : "Accept these on that station's own Admiral page"}</p>
          ) : null}
        </>
      )}
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        {done ? (
          <Button label="Close" variant="primary" local onClick={onClose} />
        ) : (
          <>
            <Button label="Cancel" local disabled={busy} onClick={onClose} />
            {readOnly ? null : <Button label={verb} variant="primary" reason={relayReason(station)} busy={busy} disabled={!entry} onClick={() => void accept()} />}
          </>
        )}
      </Actions>
    </Sheet>
  );
}

interface Asking {
  refusal: RiskRefusal;
  what?: string;
  station?: string;
  resend: () => Promise<Result<unknown>>;
  settle: (r: Result<unknown> | null) => void;
}

/** Sends a request that may be refused for unaccepted risks. A refusal opens the Accept sheet; Accept sends the request once more, and `guard` answers with that result, or null when the engineer cancelled. Render `sheet`. */
export function useRiskGate(): {
  guard: <T>(send: () => Promise<Result<T>>, opts?: { what?: string; station?: string }) => Promise<Result<T> | null>;
  sheet: ComponentChildren;
} {
  const [asking, setAsking] = useState<Asking | null>(null);
  const guard = async <T,>(send: () => Promise<Result<T>>, opts: { what?: string; station?: string } = {}): Promise<Result<T> | null> => {
    const first = await send();
    const refusal = riskRefusal(first);
    if (!refusal) return first;
    return new Promise<Result<T> | null>((resolve) =>
      setAsking({
        refusal,
        ...opts,
        resend: send,
        settle: (r) => resolve(r as Result<T> | null),
      }),
    );
  };
  const close = (r: Result<unknown> | null) => {
    asking?.settle(r);
    setAsking(null);
  };
  const sheet = asking ? <RiskSheet refusal={asking.refusal} what={asking.what} station={asking.station} onAccepted={async () => close(await asking.resend())} onClose={() => close(null)} /> : null;
  return { guard, sheet };
}
