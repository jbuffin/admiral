import { useRef, useState } from 'preact/hooks';
import { addStation, fetchDiscovered, fetchOwnLoad, fetchRemote, fetchStationLoad, fetchStations, mintPairingCode,renameStation, type DiscoveredMac, type PairedStation, type PairingCode, type RemoteView, type Result, type StationStatus, type StationsView } from './api';
import { Button } from './Button';
import { fleetSearch } from './fleets';
import { usePollUntil } from './hooks/poll';
import { useWatch } from './hooks/watch';
import { LinkedFleets } from './LinkedFleets';
import { relativeTime } from './prSections';
import { expiryState, formatCode, signedOutLine } from './remoteAccess';
import { go, remotePath } from './router';
import { StationFigures, type Figures } from './StationFigures';

type OnResult = (r: Result<unknown>) => void;

// A GET asks every paired station and can take seconds, so reloads are far apart.
const RELOAD_MS = 30_000;
const LOAD_MS = 5_000;

// `listed` counts the list's answers: a station that refused is asked again only after a newer one.
function useStationFigures(station: StationStatus, thisMac: boolean, listed: number, onResult: OnResult): Figures {
  const [figures, setFigures] = useState<Figures>({ state: 'ok', load: {} });
  const [refusedAt, setRefusedAt] = useState<number | null>(null);
  const lacks = station.missing.includes('station-load');
  // This Mac's own refusal lasts as long as the page.
  const refused = refusedAt !== null && (thisMac || refusedAt === listed);
  // A ref, so a new list or render does not restart the poll.
  const latest = useRef({ thisMac, listed, onResult });
  latest.current = { thisMac, listed, onResult };
  usePollUntil(
    async (isLive) => {
      const r = await (latest.current.thisMac ? fetchOwnLoad() : fetchStationLoad(station.id));
      if (!isLive()) return;
      latest.current.onResult(r);
      if (r.ok) setFigures({ state: 'ok', load: r.data });
      else if (r.status !== 501) setFigures({ state: 'failed' });
      else {
        setFigures({ state: 'no-load' });
        setRefusedAt(latest.current.listed);
        return true;
      }
    },
    [station.id],
    { everyMs: LOAD_MS, active: station.online && !lacks && !refused },
  );
  if (!station.online) return { state: 'failed' };
  return lacks ? { state: 'no-load' } : figures;
}

function statusLine(s: StationStatus | PairedStation): string {
  if (s.online) return 'Online';
  const lastSeen = 'lastSeen' in s ? s.lastSeen : '';
  // Go's zero time parses to before 1970.
  return Date.parse(lastSeen) > 0 ? `Offline · seen ${relativeTime(lastSeen, Date.now())}` : 'Offline · never seen';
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
}

function StationRow({ station, thisMac, tailnetName, others, listed, onRenamed, onResult }: RowProps) {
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
          {thisMac ? <strong>This Mac</strong> : null}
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
        {station.missing.length ? <span class="station-update">Needs update: {station.missing.join(', ')}</span> : null}
        {error ? (
          <span class="note error-text" role="alert">
            {error}
          </span>
        ) : null}
      </div>
      <StationFigures figures={figures} />
    </li>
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

// `tailscale` is undefined until Remote access has answered.
function AddPanel({ tailscale, onClose, onAdded, onResult }: { tailscale: boolean | undefined; onClose: () => void; onAdded: () => void; onResult: OnResult }) {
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
    onAdded();
  };

  // Stations pair only over Tailscale.
  if (tailscale === false)
    return (
      <div class="box station-panel" role="group" aria-label="Add a station">
        <RemoteAccessLink />
        <Button label="Cancel" onClick={onClose} />
      </div>
    );

  return (
    <div class="box station-panel" role="group" aria-label="Add a station">
      {!found ? (
        <p class="line" role="status">
          Looking for Macs…
        </p>
      ) : !found.ok ? (
        <>
          <p class="note error-text">{found.error}</p>
          {tailscale ? null : <RemoteAccessLink />}
        </>
      ) : found.data.length === 0 ? (
        <p class="line">No Macs were found. Type a tailnet name instead.</p>
      ) : (
        <div class="station-picks">
          {found.data.map((m) => (
            <Button key={m.dnsName} label={m.shortName} class="station-pick" disabled={!m.ok} pressed={name === m.dnsName} onClick={() => setName(m.dnsName)}>
              <span>{m.shortName}</span>
              <span class="station-tailnet">{m.dnsName}</span>
              {m.ok ? null : <span class="station-reason">{m.reason}</span>}
            </Button>
          ))}
        </div>
      )}
      <form class="set-add station-add" onSubmit={(e) => void add(e)}>
        <input type="text" aria-label="Tailnet name" placeholder="Tailnet name" autocapitalize="none" autocorrect="off" spellcheck={false} value={name} onInput={(e) => setName(e.currentTarget.value)} />
        <input type="text" aria-label="Code" placeholder="Code from that Mac" autocapitalize="characters" autocorrect="off" spellcheck={false} value={code} onInput={(e) => setCode(e.currentTarget.value)} />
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
            />
          ))}
        </ul>
      ) : listError ? null : (
        <p class="line">Reading stations…</p>
      )}
      {noStations && remoteAnswered ? (
        off ? (
          <div class="station-join">
            <RemoteAccessLink />
          </div>
        ) : (
          <Join onResult={onResult} />
        )
      ) : null}
      {adding ? (
        <AddPanel tailscale={remote?.tailscale} onClose={() => setAdding(false)} onAdded={() => (setAdding(false), void reload())} onResult={onResult} />
      ) : noStations && off ? null : (
        <Button label="Add a station" onClick={() => setAdding(true)} />
      )}
      {view ? <LinkedFleets view={view} onResult={onResult} reload={() => reload()} /> : null}
    </>
  );
}
