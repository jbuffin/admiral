import type { ComponentChildren } from 'preact';
import { useRef, useState } from 'preact/hooks';
import { acceptRisks, fetchRiskAcceptance, type Result, type RiskAcceptanceEntry } from './api';
import { Actions, Button } from './Button';
import { Flag } from './Flag';
import { fleets } from './fleets';
import { useWatch } from './hooks/watch';
import { harnessName } from './harnessName';
import { renderRestrictedInline } from './markdown';
import { Sheet } from './Sheet';
import { otherStation, thisStation } from './shipAddress';
import { stationName as nameOf } from './stations';

/** Which fleet, harness and platform a 409 `risk_unaccepted` refused. */
export interface RiskRefusal {
  fleet: string;
  harness: string;
  platform: string;
}

/** The name of the station that owns a ship or fleet, or undefined when it is this one's: its risks are accepted on that station's own page. */
export const riskStation = (a: { station?: string }): string | undefined => {
  const id = thisStation.value ? otherStation(a) : undefined;
  return id ? nameOf(id) : undefined;
};

/** The refusal a result carries, or null for any other answer. */
export const riskRefusal = (r: Result<unknown>): RiskRefusal | null => (!r.ok && r.cause === 'risk_unaccepted' && r.fleet && r.harness && r.platform ? { fleet: r.fleet, harness: r.harness, platform: r.platform } : null);

export interface RiskSheetProps {
  refusal: RiskRefusal;
  /** The fleet's name when the shell's fleet list doesn't hold it. */
  fleetName?: string;
  /** The held launch, for the first-launch lead. */
  what?: string;
  /** Set for the Inbox lead: when the held launch was refused, and the item's proposal if it has one. */
  inbox?: { at?: string; proposal?: string; held?: string[]; held_more?: number; waiting?: string[] };
  /** Opened from Settings with no held launch: button "Accept", the first-time lead. */
  from?: 'settings';
  /** The station that owns a remote fleet: the sheet is read-only. */
  stationName?: string;
  /** Runs after the risks are recorded; the sheet stays up until it settles. */
  onAccepted: () => void | Promise<void>;
  onClose: () => void;
}

const PLACE: Record<string, string> = { darwin: 'the Mac', windows: 'Windows' };
const OS: Record<string, string> = { darwin: 'macOS', windows: 'Windows' };
export const place = (platform: string) => PLACE[platform] ?? platform;

export const day = (iso: string | undefined) => {
  const d = iso ? new Date(iso) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) : '';
};

function Lead({ entry, name, what, inbox, from }: { entry: RiskAcceptanceEntry | undefined; name: string; what?: string; inbox?: RiskSheetProps['inbox']; from?: 'settings' }) {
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
  if (inbox)
    return (
      <p class="hr-lead">
        {what ? <span class="hr-what">{what}</span> : 'A launch'} was held
        {day(inbox.at) ? ` on ${day(inbox.at)}` : ''}: nobody has accepted {h}'s risks on {p} in this fleet. {inbox.proposal ? 'Accept them and Admiral launches it now.' : 'Accept them once for the fleet, and the held launch can go ahead.'}
      </p>
    );
  return (
    <p class="hr-lead">
      {h} is less safe than Claude in the ways below. Accept them once for the {name} fleet on {p}, and Admiral launches {h} ships and crew boats here, on autopilot too, without asking again.{from === 'settings' ? null : ' You can withdraw this in Settings.'}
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
export function RiskSheet({ refusal, fleetName, what, inbox, from, stationName, onAccepted, onClose }: RiskSheetProps) {
  const [list, setList] = useState<{
    platform: string;
    entries: RiskAcceptanceEntry[];
  } | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const here = useRef(true);

  const load = async () => {
    const r = await fetchRiskAcceptance(stationName ? undefined : refusal.fleet);
    if (!here.current) return;
    if (r.ok) setList(r.data);
    else setError(r.error);
  };
  useWatch(() => {
    here.current = true;
    void load();
    return () => void (here.current = false);
  });

  // A remote fleet has no record here: the risk list is per harness and platform, so any local entry shows it.
  const found = list?.entries.find((e) => (stationName || e.fleet === refusal.fleet) && e.harness === refusal.harness && e.platform === refusal.platform);
  const entry = found && stationName ? { ...found, record: null, new: [], version: undefined } : found;
  const name = fleets.value.find((f) => f.key === refusal.fleet)?.name ?? fleetName ?? refusal.fleet;
  const h = harnessName(refusal.harness);
  const grew = !!entry?.record && entry.new.length > 0;
  const readOnly = !!stationName || (!!list && list.platform !== refusal.platform);
  const title = grew ? `${h} on ${place(refusal.platform)} has ${entry!.new.length === 1 ? 'a new risk' : 'new risks'}` : `Accept ${h}'s risks on ${place(refusal.platform)}?`;
  const shown = entry ? (grew ? entry.risks.filter((r) => entry.new.includes(r.id)) : entry.risks) : [];
  const folded = entry && grew ? entry.risks.filter((r) => !entry.new.includes(r.id)) : [];
  const verb = from === 'settings' ? 'Accept' : inbox ? (inbox.proposal ? 'Accept and launch the held ship' : 'Accept') : 'Accept and launch';

  const accept = async () => {
    if (!entry) return;
    setBusy(true);
    setError('');
    const r = await acceptRisks(
      { key: refusal.fleet },
      refusal.harness,
      refusal.platform,
      entry.risks.map((x) => x.id),
    );
    if (!r.ok) {
      if (r.status === 400) await load();
      if (!here.current) return;
      setError(r.error);
      return setBusy(false);
    }
    await onAccepted();
    if (!here.current) return;
    setBusy(false);
    if (inbox && !inbox.proposal) setDone(true);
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
        <p class="hr-lead">Accepted. The held launch runs the next time it is tried; a campaign child runs on its next tick. Admiral launches nothing now.</p>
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
          {readOnly ? <p class="line">{stationName ? `Accept these on ${stationName}'s own Admiral page` : "Accept these on that station's own Admiral page"}</p> : null}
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
            {readOnly ? null : <Button label={verb} variant="primary" local busy={busy} disabled={!entry} onClick={() => void accept()} />}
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
  const sheet = asking ? <RiskSheet refusal={asking.refusal} what={asking.what} stationName={asking.station} onAccepted={async () => close(await asking.resend())} onClose={() => close(null)} /> : null;
  return { guard, sheet };
}
