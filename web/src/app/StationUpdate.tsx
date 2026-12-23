import { useRef, useState } from 'preact/hooks';
import { fetchStationUpdate, fetchStationUpgrade, restartStation, startStationUpgrade, type Result, type StationStatus, type UpdateStatus, type UpgradeStatus } from './api';
import { Button } from './Button';
import { CopyCommand } from './CopyCommand';
import { usePollUntil } from './hooks/poll';
import { Sheet, useCancelFocus } from './Sheet';
import { lacks } from './stations';
import { scrollToEnd, UpdateSheet } from './UpdateBadge';

type OnResult = (r: Result<unknown>) => void;

const PROGRESS_MS = 1_000;
// How long a restart may take before the row says the station hasn't come back.
const RETURN_MS = 2 * 60_000;

/** A POST that may have reached the other station although no answer says so. */
const unanswered = (status?: number) => !status || status === 502 || status === 504;

// One function for every render: it is a dependency of the sheet's poll.
const reloadPage = () => location.reload();

// Characters that reorder or hide what is shown, so that it reads unlike what it is.
const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;
const shown = (text: unknown) => (typeof text === 'string' && !HIDDEN.test(text) ? text : '');

/** The commands a station sends for itself, to show and copy: all of them or none. */
function safeSteps(info: UpdateStatus | null) {
  const sent: unknown = info?.upgrade_commands;
  const list: { label?: unknown; command?: unknown }[] = Array.isArray(sent) ? sent : [];
  // One line of printable ASCII, so what is pasted is what was read.
  const usable = list.every((c) => typeof c?.command === 'string' && /^[ -~]+$/.test(c.command));
  const commands = usable ? list.map((c) => ({ label: shown(c.label), command: c.command as string })) : [];
  return { commands, note: commands.length ? shown(info?.restart_note) : '' };
}

/** Reads once for each answer of the station list, while the station is online. Returns the latest `read`, for other polls. */
function useEachListing(read: (isLive?: () => boolean) => Promise<unknown>, listed: number, online: boolean) {
  // A ref, so the polls don't restart on every render.
  const latest = useRef(read);
  latest.current = read;
  usePollUntil(
    async (isLive) => {
      await latest.current(isLive);
      // A row exists only once the list has answered, so each answer reads once.
      return listed > 0;
    },
    [listed],
    { everyMs: PROGRESS_MS, active: online },
  );
  return latest;
}

/** What another station says about its update, and the upgrade and restart this page asked it for. */
function useStationUpdate(station: StationStatus, listed: number, onResult: OnResult) {
  const [info, setInfo] = useState<UpdateStatus | null>(null);
  const [job, setJob] = useState<UpgradeStatus | null>(null);
  const [refused, setRefused] = useState('');
  const [starting, setStarting] = useState(false);
  const [restart, setRestart] = useState<'sending' | 'waiting' | 'late' | null>(null);
  const [updatedTo, setUpdatedTo] = useState('');
  // The station dropped an upgrade this page started.
  const [lost, setLost] = useState(false);
  const version = useRef('');
  // The version the watched update started from.
  const from = useRef('');
  // Set only by a press here, so no other page's finished upgrade is ever restarted by this one.
  const mine = useRef(false);
  const upgrading = useRef(false);
  // Presses so far: an answer to a read begun before the latest one is stale.
  const presses = useRef(0);
  const restartedAt = useRef(0);
  // Whether the latest read since the restart was an answer on the version it started from.
  const answeredOld = useRef(false);
  const restarting = useRef(false);
  restarting.current = restart === 'sending' || restart === 'waiting';

  const take = (next: UpgradeStatus) => {
    setJob(next);
    if (next.state !== 'idle') setLost(false);
    if (next.state === 'running') setRefused('');
    if (next.state === 'running' || next.state === 'succeeded') from.current ||= version.current;
    // Only a restart whose POST went unanswered still waits here.
    if (next.kind === 'restart_failed') setRestart((r) => (r === 'waiting' ? null : r));
    if (next.state === 'failed') mine.current = false;
    if (next.state === 'succeeded' && !next.kind && mine.current) void sendRestart();
  };

  const read = async (isLive = () => true) => {
    // The upgrade's own answer says where the job stands.
    if (upgrading.current) return;
    const press = presses.current;
    const withJob = !lacks(station.missing, 'stationUpdate');
    const [update, upgrade] = await Promise.all([fetchStationUpdate(station.id), withJob ? fetchStationUpgrade(station.id) : null]);
    if (!isLive() || press !== presses.current || upgrading.current) return;
    onResult(update);
    answeredOld.current = update.ok;
    if (update.ok) {
      setInfo(update.data);
      version.current = update.data.current_version;
      if (from.current && from.current !== version.current) {
        from.current = '';
        mine.current = false;
        setUpdatedTo(version.current);
        setJob(null);
        setRefused('');
        setLost(false);
        setRestart(null);
        return;
      }
      // It answers on the old version after the wait, so the job's own state says what is left to do.
      setRestart((r) => (r === 'late' ? null : r));
    }
    if (!upgrade?.ok) return;
    if (upgrade.data.state === 'idle') {
      // A job is idle while its station restarts.
      if (restarting.current) return;
      if (mine.current) setLost(true);
      mine.current = false;
      // One that can't say its version may be restarting, so what it updated from is kept.
      if (!update.ok) return;
      from.current = '';
    }
    take(upgrade.data);
  };

  const sendRestart = async () => {
    const press = ++presses.current;
    mine.current = false;
    from.current ||= version.current;
    restartedAt.current = Date.now();
    answeredOld.current = false;
    setRefused('');
    setLost(false);
    setRestart('sending');
    restarting.current = true;
    const r = await restartStation(station.id);
    if (press !== presses.current) return;
    onResult(r);
    if (r.ok || unanswered(r.status)) return setRestart((now) => (now === 'sending' ? 'waiting' : now));
    setRestart(null);
    // Not left to the next render: the read below can answer before it.
    restarting.current = false;
    if (r.kind !== 'restart_failed') setRefused(r.error);
    // Refused because the upgrade still runs.
    else if (r.status === 409) setJob({ state: 'running' });
    else setJob({ state: 'succeeded', kind: r.kind, error: r.error, output: r.output });
    // Another page may have changed where the job stands.
    void read();
  };

  const sendUpgrade = async () => {
    const press = ++presses.current;
    mine.current = true;
    upgrading.current = true;
    from.current = version.current;
    setRefused('');
    setLost(false);
    setUpdatedTo('');
    setJob(null);
    setStarting(true);
    let r: Result<UpgradeStatus> = await startStationUpgrade(station.id);
    if (!r.ok && unanswered(r.status)) {
      const now = await fetchStationUpgrade(station.id);
      // Only the poll, which stops with the row, acts on how far the job got.
      if (now.ok && now.data.state !== 'idle') r = { ok: true, data: { state: 'running' } };
    }
    if (press !== presses.current) return;
    upgrading.current = false;
    setStarting(false);
    onResult(r);
    if (r.ok) return take(r.data);
    mine.current = false;
    setRefused(r.error);
  };

  const latest = useEachListing(read, listed, station.online);
  usePollUntil((isLive) => latest.current(isLive), [latest], { everyMs: PROGRESS_MS, active: restart === 'waiting' || (!restart && job?.state === 'running') });
  // Apart from the poll above, where one read can hang for longer than a tick.
  usePollUntil(
    () => {
      if (Date.now() - restartedAt.current >= RETURN_MS) setRestart(answeredOld.current ? null : 'late');
    },
    [],
    { everyMs: PROGRESS_MS, active: restart === 'sending' || restart === 'waiting' },
  );

  return { info, job, refused, starting, restart, updatedTo, lost, sendUpgrade, sendRestart };
}

function Commands({ commands }: { commands: UpdateStatus['upgrade_commands'] }) {
  return (
    <ol class="update-steps">
      {commands.map((c) => (
        <li key={c.command}>
          {c.label ? <span class="update-step-label">{c.label}</span> : null}
          <CopyCommand command={c.command} />
        </li>
      ))}
    </ol>
  );
}

/** How to update a station from the station itself. */
function ByHand({ commands, note }: ReturnType<typeof safeSteps>) {
  return (
    <>
      {commands.length ? <Commands commands={commands} /> : null}
      {note ? <p class="note">{note}</p> : null}
    </>
  );
}

/** The line for a station that has nothing to update, or can't say. */
function checkedLine(name: string, info: UpdateStatus) {
  if (!info.enabled) return <p class="note">Update checks are off on {name}</p>;
  if (!info.latest_version) return <p class="note">Hasn't checked for updates yet</p>;
  return <p class="note">Up to date</p>;
}

interface Props {
  station: StationStatus;
  listed: number;
  onResult: OnResult;
}

/** The update part of another station's row; `host` is its tailnet name, or '' when that is not a host name. */
export function StationUpdate({ station, host, listed, onResult }: Props & { host: string }) {
  const { info, job, refused, starting, restart, updatedTo, lost, sendUpgrade, sendRestart } = useStationUpdate(station, listed, onResult);
  // What the sheet opened with.
  const [asking, setAsking] = useState<UpdateStatus | null>(null);
  useCancelFocus(!!asking);
  const { name } = station;
  const steps = safeSteps(info);
  const open = host ? <Button label={`Open ${name}`} href={`https://${host}/`} external /> : null;
  const stopped = lost && job?.state === 'idle' && info?.update_available ? `The update on ${name} stopped before it finished.` : '';
  const failed = refused || stopped || (job?.state === 'failed' || job?.kind === 'restart_failed' ? job.error : '');

  const body = () => {
    if (restart === 'late') {
      // The restart is always the last step.
      const command = steps.commands.at(-1)?.command;
      return (
        <>
          <p class="note error-text" role="alert">
            {name} hasn't come back. Its ships are still running. {command ? `To start Admiral again, run this on ${name}:` : ''}
          </p>
          {command ? <CopyCommand command={command} /> : null}
          {steps.note ? <p class="note">{steps.note}</p> : null}
          {open}
        </>
      );
    }
    if (restart)
      return (
        <p class="note" role="status">
          Restarting Admiral on {name}…
        </p>
      );
    const running = (
      <p class="note" role="status">
        Updating {name} with Homebrew…
      </p>
    );
    if (starting) return running;
    if (!station.online) return <p class="note">{name} is offline, so update it when it is back online.</p>;
    if (lacks(station.missing, 'stationUpdate'))
      return (
        <>
          <p class="note">
            {name} is too old to be updated from here. Update it on {name} itself.
          </p>
          <ByHand {...steps} />
          {open}
        </>
      );
    if (job?.state === 'running') return running;
    if (failed)
      return (
        <>
          <p class="note error-text" role="alert">
            {failed}
          </p>
          {!refused && job?.output ? (
            <pre class="update-output" ref={scrollToEnd}>
              {job.output}
            </pre>
          ) : null}
          <Button label="Try again" onClick={job?.state === 'succeeded' ? sendRestart : sendUpgrade} />
          {open}
        </>
      );
    if (job?.state === 'succeeded')
      return (
        <>
          <p class="note" role="status">
            The upgrade finished. Restart Admiral to run the new version; the ships on {name} keep running.
          </p>
          <Button label="Restart Admiral" variant="primary" onClick={sendRestart} />
        </>
      );
    if (info?.update_available)
      return (
        <>
          <p class="note">Admiral {info.latest_version} is out</p>
          {info.install_method === 'homebrew' ? (
            <Button label="Update" variant="primary" onClick={() => setAsking(info)} />
          ) : (
            <>
              <p class="note">
                Admiral on {name} wasn't installed with Homebrew, so it can't update itself.{steps.commands.length ? ` Run these on ${name}:` : ''}
              </p>
              <ByHand {...steps} />
              {open}
            </>
          )}
        </>
      );
    if (updatedTo)
      return (
        <p class="note" role="status">
          Updated to {updatedTo}
        </p>
      );
    return info ? checkedLine(name, info) : null;
  };

  return (
    <>
      <div class="station-upd">{body()}</div>
      {asking ? (
        <Sheet label={`Update ${name}?`} onClose={() => setAsking(null)} kind="launch-backdrop stop-backdrop">
          <p class="sheet-sub">
            Admiral on {name} goes from {asking.current_version} to {asking.latest_version}, using Homebrew.
          </p>
          <p class="sheet-sub">
            Its ships keep running. {name} goes offline for a moment while Admiral restarts, and terminals open here reconnect.
          </p>
          <div class="launch-foot">
            <Button label="Cancel" onClick={() => setAsking(null)} />
            <Button
              label="Update"
              variant="primary"
              onClick={() => {
                setAsking(null);
                void sendUpgrade();
              }}
            />
          </div>
        </Sheet>
      ) : null}
    </>
  );
}

/** The update part of the opened station's own row, which hands over to the app's update sheet. */
export function OwnStationUpdate({ station, listed, onResult }: Props) {
  const [info, setInfo] = useState<UpdateStatus | null>(null);
  useEachListing(
    async (isLive = () => true) => {
      const r = await fetchStationUpdate(station.id);
      if (!isLive()) return;
      onResult(r);
      if (r.ok) setInfo(r.data);
    },
    listed,
    station.online,
  );
  // What the sheet opened with: a later read must not take it away while it restarts Admiral.
  const [sheet, setSheet] = useState<UpdateStatus | null>(null);
  return (
    <>
      <div class="station-upd">
        {info?.update_available ? (
          <>
            <p class="note">Admiral {info.latest_version} is out</p>
            <Button label={info.install_method === 'homebrew' ? 'Update' : 'How to update'} variant="primary" onClick={() => setSheet(info)} />
          </>
        ) : info ? (
          checkedLine(station.name, info)
        ) : null}
      </div>
      {sheet ? <UpdateSheet status={sheet} reload={reloadPage} onClose={() => setSheet(null)} /> : null}
    </>
  );
}
