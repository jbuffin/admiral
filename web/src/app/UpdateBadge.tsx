import { useEffect, useRef, useState } from 'preact/hooks';
import { usePollUntil } from './hooks/poll';
import { fetchUpdateStatus, fetchUpgradeStatus, restartAdmiral, startUpgrade, type UpdateStatus, type UpgradeStatus } from './api';
import { CopyCommand } from './CopyCommand';
import { Button } from './Button';
import { Sheet } from './Sheet';

const REFRESH_MS = 5 * 60_000;
// The first check comes about a minute after Admiral starts, so ask again soon until one has landed, but only for a while: a check that fails waits 12 hours for its retry.
const UNCHECKED_MS = 5_000;
const UNCHECKED_WINDOW_MS = 2 * 60_000;
// How often the sheet asks how the upgrade, or the restart, is going.
const PROGRESS_MS = 1_000;

// One function for every render, so the log is scrolled when it appears and not again.
export const scrollToEnd = (el: HTMLElement | null) => {
  if (el) el.scrollTop = el.scrollHeight;
};

/** Beside the build version: shown only while the server says a newer public release is out. */
export function UpdateBadge({ reload = () => location.reload() }: { reload?: () => void } = {}) {
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    let live = true;
    let last: UpdateStatus | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const started = Date.now();
    const load = () =>
      void fetchUpdateStatus().then((s) => {
        if (!live) return;
        if (s) {
          last = s;
          setStatus(s);
        }
        const waiting = !last || (last.enabled && !last.checked_at);
        timer = setTimeout(load, waiting && Date.now() - started < UNCHECKED_WINDOW_MS ? UNCHECKED_MS : REFRESH_MS);
      });
    load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, []);
  if (!status?.update_available || !status.latest_version) return null;
  return (
    <>
      <button type="button" class="update-badge" onClick={() => setOpen(true)}>
        Update available
      </button>
      {open ? <UpdateSheet status={status} reload={reload} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

export function UpdateSheet({ status, reload, onClose }: { status: UpdateStatus; reload: () => void; onClose: () => void }) {
  const homebrew = status.install_method === 'homebrew';
  const [job, setJob] = useState<UpgradeStatus | null>(null);
  const [refused, setRefused] = useState('');
  const [restarting, setRestarting] = useState(false);
  const running = job?.state === 'running';

  // Brew runs on the server: read its state on open, then ask every second until it leaves "running".
  usePollUntil(
    async (live) => {
      const s = await fetchUpgradeStatus();
      if (!live()) return true;
      if (s) setJob(s);
      return s !== null && s.state !== 'running';
    },
    [],
    { everyMs: PROGRESS_MS, active: homebrew && (!job || running) },
  );

  // The new Admiral has a new merge token, so the page reloads once it answers. The old one may still answer at first: the new one is known by another
  // version, by having been unreachable, or by no longer holding the finished upgrade, which a restart can be too quick to show any other way.
  const wentDown = useRef(false);
  usePollUntil(
    async (live) => {
      const [s, upgrade] = await Promise.all([fetchUpdateStatus(), fetchUpgradeStatus()]);
      if (!live()) return true;
      if (!s) {
        wentDown.current = true;
        return false;
      }
      const old = !wentDown.current && s.current_version === status.current_version && (!upgrade || upgrade.state === 'succeeded');
      if (old) return false;
      reload();
      return true;
    },
    [status.current_version, reload],
    { everyMs: PROGRESS_MS, active: restarting },
  );

  const update = async () => {
    setRefused('');
    const r = await startUpgrade();
    if (r.ok) setJob(r.data);
    else setRefused(r.error);
  };
  const restart = async () => {
    setRefused('');
    const r = await restartAdmiral();
    if (r.ok) setRestarting(true);
    else setRefused(r.error);
  };
  const failure = refused || (job?.state === 'failed' || job?.kind ? job.error : '');
  const done = job?.state === 'succeeded';

  return (
    <Sheet label="Update available" onClose={onClose} wide kind="update-sheet">
      <p class="sheet-sub">
        Admiral {status.latest_version} is out. You are running {status.current_version}.
      </p>
      {done ? null : (
        <>
          <p class="sheet-sub">Upgrade with these steps, in order:</p>
          <ol class="update-steps">
            {status.upgrade_commands.map((c) => (
              <li key={c.command}>
                <span class="update-step-label">{c.label}</span>
                <CopyCommand command={c.command} />
              </li>
            ))}
          </ol>
          <p class="sheet-sub">{status.restart_note}</p>
        </>
      )}
      <p class="sheet-sub">
        Admiral is running from <code>{status.executable_path}</code>.
      </p>
      {running ? (
        <p class="sheet-sub" role="status">
          Upgrading Admiral with Homebrew…
        </p>
      ) : null}
      {done && !restarting ? (
        <p class="sheet-sub" role="status">
          The upgrade finished. Restart Admiral to run the new version; your ships keep running.
        </p>
      ) : null}
      {restarting ? (
        <p class="sheet-sub" role="status">
          Restarting Admiral…
        </p>
      ) : null}
      {failure ? (
        <p class="sheet-sub update-error" role="alert">
          {failure}
        </p>
      ) : null}
      {job?.state === 'failed' && job.output ? (
        <pre class="update-output" ref={scrollToEnd}>
          {job.output}
        </pre>
      ) : null}
      <div class="launch-foot">
        <Button label="View the release on GitHub" href={status.release_url} external />
        {homebrew && !done ? // Its own instance while the job runs: a button that just sent the request is busy, and a busy button is not disabled.
          <Button key={running ? 'running' : 'ready'} label="Update" disabled={running} onClick={update} /> : null}
        {homebrew && done ? <Button label="Restart Admiral" variant="primary" disabled={restarting} onClick={restart} /> : null}
        <Button label="Close" variant={homebrew && done ? undefined : 'primary'} onClick={onClose} />
      </div>
    </Sheet>
  );
}
