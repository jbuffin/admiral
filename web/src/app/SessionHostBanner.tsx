import { useState } from 'preact/hooks';
import { restartSessionHost, type SessionHost } from './api';
import { Button } from './Button';
import { fleets } from './fleets';
import { Sheet, useCancelFocus } from './Sheet';
import { sessionHost } from './shipsLink';

// Both buttons share it, so the banner stays held if the shell remounts it.
const KEY = ['session-host', 'restart'];

const running = (n: number) => (n === 0 ? 'No ships are running.' : n === 1 ? '1 ship is running.' : `${n} ships are running.`);
const ending = (n: number) =>
  n === 1 ? '1 ship will end and then show as lost. Most lost ships can be resumed.' : `${n} ships will end and then show as lost. Most can be resumed.`;

export function SessionHostBanner() {
  const host = sessionHost.value;
  // Mounted only while outdated, so that nothing asked or refused outlasts that host.
  if (host?.state === 'not_answering') return <NotAnswering host={host} />;
  return host?.state === 'outdated' ? <Outdated host={host} /> : null;
}

const serverName = (key?: string) => (key ? `The ${fleets.value.find((f) => f.key === key)?.name || key} Fleet tmux server` : 'The Station tmux server');

function NotAnswering({ host }: { host: SessionHost }) {
  return (
    <div class="holdfire-banner host-banner" role="status">
      <span>
        {(host.not_answering ?? [])
          .map((s) => `${serverName(s.fleet)} has stopped answering. Its ships are kept and may still be running.`)
          .join(' ')}{' '}
        Admiral reconnects by itself once it answers.
      </span>
    </div>
  );
}

function Outdated({ host }: { host: SessionHost }) {
  const [asking, setAsking] = useState(false);
  const [failed, setFailed] = useState('');
  useCancelFocus(asking);

  const restart = async () => {
    setAsking(false);
    setFailed('');
    const r = await restartSessionHost();
    if (!r.ok) setFailed(r.error);
  };

  return (
    <>
      <div class="holdfire-banner host-banner" role="status">
        <span>
          Admiral was updated, and its session host is still from the older version{host.version ? ` (${host.version})` : ''}. Nothing new can start until you
          restart it. {running(host.ships)}
        </span>
        <Button label="Restart session host" pending={KEY} onClick={() => setAsking(true)} />
        {failed ? (
          <p class="note error-text" role="alert">
            {failed}
          </p>
        ) : null}
      </div>
      {asking ? (
        <Sheet label="Restart the session host?" onClose={() => setAsking(false)} kind="launch-backdrop stop-backdrop">
          {host.ships ? <p class="sheet-sub">{ending(host.ships)}</p> : null}
          <p class="sheet-sub">A running chat, crew boat or setup terminal ends{host.ships ? ' too' : ''}.</p>
          <div class="launch-foot">
            <Button label="Cancel" onClick={() => setAsking(false)} />
            <Button label="Restart session host" variant="danger" pending={KEY} onClick={restart} />
          </div>
        </Sheet>
      ) : null}
    </>
  );
}
