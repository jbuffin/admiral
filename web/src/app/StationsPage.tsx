import { useRef, useState } from 'preact/hooks';
import { addStation, fetchDiscovered, fetchRemote, fetchStations, mintPairingCode,renameStation, saveHomeStation, type DiscoveredMac, type PairedStation, type PairingCode, type RemoteView, type Result, type StationStatus, type StationsView } from './api';
import { Button } from './Button';
import { fleetSearch, homeStation, loadFleets, setFleetsView } from './fleets';
import { usePollUntil } from './hooks/poll';
import { useWatch } from './hooks/watch';
import { LinkedFleets } from './LinkedFleets';
import { expiryState, formatCode, signedOutLine } from './remoteAccess';
import { RemoveStation } from './RemoveStation';
import { go, remotePath } from './router';
import { StationFigures } from './StationFigures';
import { OwnStationUpdate, StationUpdate } from './StationUpdate';
import { missingLabels, offlineDetail } from './stations';
import { useStationFigures } from './useStationFigures';
import { platformNoun, these, thisCap } from './platform';

type OnResult = (r: Result<unknown>) => void;

// A GET asks every paired station and can take seconds, so reloads are far apart.
const RELOAD_MS = 30_000;

function statusLine(s: StationStatus | PairedStation): string {
  if (s.online) return 'Online';
  return `Offline · ${offlineDetail({ seen: 'lastSeen' in s ? s.lastSeen : undefined, reason: s.reason })}`;
}

function tailnetHost(remote: RemoteView | null): string {
  return remote?.tailscale && remote.url ? new URL(remote.url).hostname : '';
}

// A paired station chooses its own tailnet name, so invisible or reordering characters must not show.
const dnsShaped = (name: string) => (/^[A-Za-z0-9.-]+$/.test(name) ? name : '');

interface RowProps {
  station: StationStatus | PairedStation;
  thisMac?: boolean;
  tailnetName: string;
  others: StationStatus[];
  listed: number;
  onRenamed: (id: string, name: string) => void;
  onResult: OnResult;
  reload: () => Promise<void>;
}

function StationRow({ station, thisMac, tailnetName, others, listed, onRenamed, onResult, reload }: RowProps) {
  const figures = useStationFigures(station, !!thisMac, listed, onResult);
  const [name, setName] = useState(station.name);
  const [error, setError] = useState<string | null>(null);
  // Not an effect: a late one would overwrite what was typed meanwhile.
  const [shown, setShown] = useState(station.name);
  if (shown !== station.name) {
    setShown(station.name);
    setName(station.name);
  }

  const commit = async () => {
    const next = name.trim();
    if (!next) return setError('Enter a name');
    if (next === station.name) return (setName(station.name), setError(null));
    const holder = others.find((o) => o.name.toLowerCase() === next.toLowerCase());
    if (holder) return setError(`${holder.name} already has that name`);
    const r = await renameStation(station.id, next);
    onResult(r);
    if (!r.ok) return setError(r.error);
    setError(null);
    onRenamed(station.id, r.data.name);
  };
  const home = homeStation.value === station.id;
  const makeHome = async () => {
    setError(null);
    const r = await saveHomeStation(station.id);
    onResult(r);
    if (!r.ok) return setError(r.error);
    setFleetsView(r.data);
  };

  return (
    <li class={`set station${station.online ? '' : ' offline'}`} aria-label={station.name}>
      <div class="t">
        <input
          type="text"
          aria-label="Station name"
          value={name}
          onInput={(e) => setName(e.currentTarget.value)}
          onBlur={() => void commit()}
          onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
        />
        <span class="station-facts">
          {thisMac ? <strong>{thisCap()}</strong> : null}
          {home ? <strong>Home</strong> : null}
          {tailnetName ? <span class="station-tailnet">{tailnetName}</span> : null}
        </span>
        <span class="station-facts">
          <span>{statusLine(station)}</span>
          {station.version ? <span>Version {station.version}</span> : null}
          <span>
            {station.ships} {station.ships === 1 ? 'ship' : 'ships'}
          </span>
          {station.fleets.length ? <span>Fleets: {station.fleets.map((f) => f.name).join(', ')}</span> : null}
        </span>
        {missingLabels(station.missing).length ? <span class="station-update">Needs update: {missingLabels(station.missing).join(', ')}</span> : null}
        {error ? (
          <span class="note error-text" role="alert">
            {error}
          </span>
        ) : null}
      </div>
      {home ? null : <Button label="Make home station" onClick={makeHome} />}
      {thisMac && !others.length ? null : <RemoveStation station={station} leave={!!thisMac} onResult={onResult} reload={reload} />}
      <StationFigures figures={figures} />
      {thisMac ? (
        <OwnStationUpdate station={station} listed={listed} onResult={onResult} />
      ) : (
        <StationUpdate station={station} host={tailnetName} listed={listed} onResult={onResult} />
      )}
    </li>
  );
}

function HomeStationRow({ view, onResult }: { view: StationsView; onResult: OnResult }) {
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  // Also redraws after a save that changed nothing, which puts the select back on the stored value.
  const [busy, setBusy] = useState(false);
  const id = homeStation.value;
  const listed = id === view.self.id || view.stations.some((s) => s.id === id);
  const choose = async (next: string) => {
    // A change event can still be dispatched to a disabled select.
    if (busy) return;
    setError(null);
    setBusy(true);
    const r = await saveHomeStation(next);
    setBusy(false);
    onResult(r);
    if (!r.ok) return setError({ message: r.error, status: r.status });
    setFleetsView(r.data);
  };
  return (
    <div class="box station-home">
      <div class="set">
        <div class="t">
          <span class="label">Home station</span>
          {id ? null : <span>No home station is set, so each hand launch runs on the station it's opened on.</span>}
          {error ? (
            <p class="note error" role="alert">
              {error.status === 409 ? 'The config file changed or is invalid, so nothing was saved. ' : ''}
              {error.message}{' '}
              {error.status === 409 ? (
                <Button
                  label="Reload"
                  onClick={() => {
                    setError(null);
                    void loadFleets();
                  }}
                />
              ) : null}
            </p>
          ) : null}
        </div>
        <select aria-label="Home station" value={id} disabled={busy} onChange={(e) => void choose(e.currentTarget.value)}>
          <option value="">None</option>
          <option value={view.self.id}>{thisCap()}</option>
          {view.stations.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
          {id && !listed ? <option value={id}>{id}</option> : null}
        </select>
      </div>
    </div>
  );
}

function Join({ onResult }: { onResult: OnResult }) {
  const [code, setCode] = useState<PairingCode | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [now, setNow] = useState(Date.now());

  const mint = async () => {
    const r = await mintPairingCode();
    onResult(r);
    setCode(r.ok ? r.data : null);
    setError(r.ok ? null : r.error);
    setNow(Date.now());
  };
  usePollUntil(() => setNow(Date.now()), [], { everyMs: 1000, active: code !== null });

  const state = code ? expiryState(code.expires, now) : null;
  return (
    <div class="station-join">
      {code && state ? (
        <div class="box pairing-box">
          {state.expired ? (
            <p class="line">This code expired.</p>
          ) : (
            <div class="pairing-text">
              <code class="station-code">{formatCode(code.code)}</code>
              <span class="note">Expires in {state.remaining}. The code works one time.</span>
              <span class="note">Enter it on a station already in the group: Settings → Stations → Add a station.</span>
            </div>
          )}
          <Button label="New code" onClick={mint} />
        </div>
      ) : (
        <Button label="Join stations" onClick={mint} />
      )}
      {error ? (
        <p class="note error-text" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

function RemoteAccessLink() {
  const search = fleetSearch.value;
  return (
    <p class="note">
      Turn Tailscale mode on in{' '}
      <a
        class="station-link"
        href={remotePath + search}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(remotePath, search);
        }}
      >
        Remote access
      </a>
      .
    </p>
  );
}

function OnlyTailscale() {
  return <p class="note">Stations pair only over Tailscale.</p>;
}

// `tailscale` is undefined until Remote access has answered.
function AddPanel({ tailscale, onClose, onAdded, onResult }: { tailscale: boolean | undefined; onClose: () => void; onAdded: (warnings: string[]) => void; onResult: OnResult }) {
  const [found, setFound] = useState<Result<DiscoveredMac[]> | null>(null);
  const [name, setName] = useState('');
  const [code, setCode] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);

  useWatch(() => {
    let live = true;
    void fetchDiscovered().then((r) => {
      if (!live) return;
      onResult(r);
      setFound(r);
    });
    return () => {
      live = false;
    };
  });

  const add = async (e: Event) => {
    e.preventDefault();
    setError(null);
    setAdding(true);
    const r = await addStation(name.trim(), code.trim());
    setAdding(false);
    onResult(r);
    if (!r.ok) return setError(r.error);
    onAdded(r.data.warnings ?? []);
  };

  if (tailscale === false)
    return (
      <div class="box station-panel" role="group" aria-label="Add a station">
        <OnlyTailscale />
        <RemoteAccessLink />
        <Button label="Cancel" onClick={onClose} />
      </div>
    );

  return (
    <div class="box station-panel" role="group" aria-label="Add a station">
      {!found ? (
        <p class="line" role="status">
          Looking for {these()}…
        </p>
      ) : !found.ok ? (
        <>
          <p class="note error-text">{found.error}</p>
          {tailscale ? null : <RemoteAccessLink />}
        </>
      ) : found.data.length === 0 ? (
        <p class="line">No {these()} were found. Type a tailnet name instead.</p>
      ) : (
        <div class="station-picks">
          {found.data.map((m) => (
            <Button key={m.dnsName} label={m.shortName} class="station-pick" disabled={!m.ok} pressed={name === m.dnsName} onClick={() => setName(m.dnsName)}>
              <span>{m.shortName}</span>
              <span class="station-tailnet">{m.dnsName}</span>
              {m.ok ? null : <span class="station-reason">{m.reason}</span>}
              {m.warning ? <span class="station-reason">{m.warning}</span> : null}
            </Button>
          ))}
        </div>
      )}
      {found?.ok ? <p class="note">A computer missing from this list may not be running Admiral with Tailscale mode on.</p> : null}
      <form class="set-add station-add" onSubmit={(e) => void add(e)}>
        <input type="text" aria-label="Tailnet name" placeholder="Tailnet name" autocapitalize="none" autocorrect="off" spellcheck={false} value={name} onInput={(e) => setName(e.currentTarget.value)} />
        <input type="text" aria-label="Code" placeholder={`Code from that ${platformNoun()}`} autocapitalize="characters" autocorrect="off" spellcheck={false} value={code} onInput={(e) => setCode(e.currentTarget.value)} />
        <Button label="Add station" type="submit" variant="primary" busy={adding} />
        <Button label="Cancel" disabled={adding} onClick={onClose} />
      </form>
      {error ? (
        <p class="note error-text" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

export function Stations() {
  const [view, setView] = useState<StationsView | null>(null);
  const [listed, setListed] = useState(0);
  const [listError, setListError] = useState<string | null>(null);
  const [signedOut, setSignedOut] = useState<string | null>(null);
  const [remote, setRemote] = useState<RemoteView | null>(null);
  // A failed read leaves `remote` null, so this tells it from one still on its way.
  const [remoteAnswered, setRemoteAnswered] = useState(false);
  const [adding, setAdding] = useState(false);
  // Held here, since the panel closes on the add that warns.
  const [warnings, setWarnings] = useState<string[]>([]);

  const onResult: OnResult = (r) => {
    const line = signedOutLine(r);
    if (line) setSignedOut(line);
  };
  const latest = useRef(0);
  // Kept so that reloads called by hand are dropped after unmount too.
  const pollLive = useRef<() => boolean>(() => true);
  const reload = async (isLive = pollLive.current) => {
    pollLive.current = isLive;
    const seq = ++latest.current;
    const r = await fetchStations();
    if (!isLive() || seq !== latest.current) return;
    onResult(r);
    if (r.ok) {
      setView(r.data);
      setListed((n) => n + 1);
      setListError(null);
    } else setListError(r.error);
  };
  useWatch(() => {
    let live = true;
    void fetchRemote().then((r) => {
      if (!live) return;
      onResult(r);
      if (r.ok) setRemote(r.data);
      setRemoteAnswered(true);
    });
    return () => {
      live = false;
    };
  });
  usePollUntil(reload, [], { everyMs: RELOAD_MS, active: !signedOut });

  if (signedOut)
    return (
      <p class="line" role="status">
        {signedOut}
      </p>
    );

  // The new name shows from the rename's answer, since the reload can take seconds.
  const renamed = (id: string, name: string) => {
    const apply = <T extends StationStatus>(s: T): T => (s.id === id ? { ...s, name } : s);
    setView((v) => v && { ...v, self: apply(v.self), stations: v.stations.map(apply) });
    void reload();
  };
  const all: StationStatus[] = view ? [view.self, ...view.stations] : [];
  const noStations = view?.stations.length === 0;
  const off = remote?.tailscale === false;

  return (
    <>
      {listError ? (
        <p class="note error-text station-list-error" role="alert">
          {listError}
        </p>
      ) : null}
      {view?.self.removed ? (
        <p class="line">
          Removed from the group by {view.self.removed.by} on {new Date(view.self.removed.at).toLocaleDateString([], { month: 'short', day: 'numeric' })}.
        </p>
      ) : null}
      {view ? <HomeStationRow view={view} onResult={onResult} /> : null}
      {view ? (
        <ul class="box devices" aria-label="Stations">
          {all.map((s) => (
            <StationRow
              key={s.id}
              station={s}
              thisMac={s.id === view.self.id}
              tailnetName={s.id === view.self.id ? tailnetHost(remote) : dnsShaped((s as PairedStation).node)}
              others={all.filter((o) => o.id !== s.id)}
              listed={listed}
              onRenamed={renamed}
              onResult={onResult}
              reload={() => reload()}
            />
          ))}
        </ul>
      ) : listError ? null : (
        <p class="line">Reading stations…</p>
      )}
      {noStations && remoteAnswered && !(off && adding) ? (
        off ? (
          <div class="station-join">
            <OnlyTailscale />
            <RemoteAccessLink />
          </div>
        ) : (
          <Join onResult={onResult} />
        )
      ) : null}
      {warnings.length ? (
        <div class="note warning" role="status">
          {warnings.map((w) => (
            <p key={w}>{w}</p>
          ))}
          <div class="note-actions">
            <Button label="Dismiss" onClick={() => setWarnings([])} />
          </div>
        </div>
      ) : null}
      {adding ? (
        <AddPanel tailscale={remote?.tailscale} onClose={() => setAdding(false)} onAdded={(w) => (setAdding(false), setWarnings(w), void reload())} onResult={onResult} />
      ) : noStations && off ? null : (
        <Button label="Add a station" onClick={() => setAdding(true)} />
      )}
      {view ? <LinkedFleets view={view} onResult={onResult} reload={() => reload()} /> : null}
    </>
  );
}
