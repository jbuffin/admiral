import { useState } from 'preact/hooks';
import { saveDefaultFleet, saveFleet, type Fleet } from './api';
import { Button } from './Button';
import { Flag } from './Flag';
import { adoptFleets, defaultFleet, fleetPaint, fleets, reloadFleets, remoteConfigs, remoteDefaults, setFleetsView, setRemoteConfig } from './fleets';
import { isLocal } from './shipAddress';
import { stationName } from './stations';
import { errorTarget, fieldMessage, saveBody, validShareRepo, type FleetFields } from './fleetSettings';
import { fleetAddress } from './fleetAddress';

const fieldsOf = (f: Fleet): FleetFields => ({ search_roots: f.search_roots, owners: f.owners, wake_reviewers: f.wake_reviewers, clone_root: f.clone_root, color: f.color, share_repo: f.crew_sharing?.share_repo ?? '' });

function ListField({ id, legend, item, add, values, errors, disabled, onChange }: {
  id: string;
  legend: string;
  item: string;
  add: string;
  values: string[];
  errors: Map<number, string>;
  disabled: boolean;
  onChange: (next: string[]) => void;
}) {
  return (
    <div class="rows list-field" role="group" aria-labelledby={`${id}-legend`}>
      <span class="legend" id={`${id}-legend`}>
        {legend}
      </span>
      {values.map((v, i) => {
        const err = errors.get(i);
        return (
          <div class="row-field" key={i}>
            <input
              type="text"
              aria-label={`${item} ${i + 1}`}
              value={v}
              disabled={disabled}
              aria-invalid={err ? true : undefined}
              aria-describedby={err ? `${id}-${i}-err` : undefined}
              onInput={(e) => onChange(values.map((x, j) => (j === i ? (e.target as HTMLInputElement).value : x)))}
            />
            <Button label={`Remove ${item.toLowerCase()} ${i + 1}`} disabled={disabled} onClick={() => onChange(values.filter((_, j) => j !== i))}>
              Remove
            </Button>
            {err ? (
              <p class="note error" role="alert" id={`${id}-${i}-err`}>
                {err}
              </p>
            ) : null}
          </div>
        );
      })}
      <Button label={add} disabled={disabled} onClick={() => onChange([...values, ''])} />
    </div>
  );
}

// Saves at once and sends only its own key, so it never rides on the form's Save and the rest of the stored object stays as it is.
function SaveSwitch({ id, label, hint, on, body, fleet, onReload }: { id: string; label: string; hint: string; on: boolean; body: Parameters<typeof saveFleet>[1]; fleet: Fleet; onReload: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  const toggle = async () => {
    const at = fleetAddress(fleet);
    setBusy(true);
    setError(null);
    const r = await saveFleet(at, body);
    if (r.ok) adoptFleets(at, r.data);
    else setError({ message: r.error, status: r.status });
    setBusy(false);
  };
  return (
    <div class="set">
      <div class="t">
        <span id={`${id}-label`} class="label">
          {label}
        </span>
        <span id={`${id}-hint`}>{hint}</span>
        {error ? (
          <p class="note error" role="alert">
            {error.status === 409 ? 'The config file changed or is invalid, so nothing was saved. ' : ''}
            {error.message}{' '}
            {error.status === 409 ? (
              <Button
                label="Reload"
                onClick={() => {
                  setError(null);
                  void onReload();
                }}
              />
            ) : null}
          </p>
        ) : null}
      </div>
      <button type="button" class="switch" role="switch" aria-checked={on} aria-labelledby={`${id}-label`} aria-describedby={`${id}-hint`} disabled={busy} onClick={() => void toggle()}>
        <span class="track" aria-hidden="true" />
      </button>
    </div>
  );
}

// Saves at once like SaveSwitch: the default is one station-wide value, so it never rides on the form's Save.
function DefaultFleetRow({ fleet, onReload }: { fleet: Fleet; onReload: () => Promise<void> }) {
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  const at = fleetAddress(fleet);
  const away = !isLocal(at) ? at.station! : null;
  const { key, fallback } = away ? (remoteDefaults.value[away] ?? { key: '', fallback: true }) : defaultFleet.value;
  const isDefault = key === fleet.key;
  const nameOf = (k: string) => (away ? (remoteConfigs.value[away] ?? []) : fleets.value).find((f) => f.key === k)?.name || k;
  const make = async () => {
    setError(null);
    const r = await saveDefaultFleet(at);
    if (r.ok) {
      if (away) setRemoteConfig(away, r.data);
      else setFleetsView(r.data);
    } else {
      setError({ message: r.error, status: r.status });
    }
  };
  return (
    <div class="set">
      <div class="t">
        <span class="label">{away ? `Default fleet on ${stationName(away)}` : 'Default fleet'}</span>
        <span>{isDefault ? `${nameOf(key)} is the default fleet.` : `The default fleet is ${nameOf(key)}.`}</span>
        {fallback ? <span>No default fleet is picked, or the picked one is gone, so the first fleet is the default.</span> : null}
        {error ? (
          <p class="note error" role="alert">
            {error.status === 409 ? 'The config file changed or is invalid, so nothing was saved. ' : ''}
            {error.message}{' '}
            {error.status === 409 ? (
              <Button
                label="Reload"
                onClick={() => {
                  setError(null);
                  void onReload();
                }}
              />
            ) : null}
          </p>
        ) : null}
      </div>
      {!isDefault || fallback ? <Button label="Make default" onClick={make} /> : null}
    </div>
  );
}

export function FleetPage({ fleet }: { fleet: Fleet }) {
  const [shown, setShown] = useState(() => fieldsOf(fleet));
  const [edited, setEdited] = useState(shown);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; status?: number } | null>(null);
  const [repoError, setRepoError] = useState('');

  const shareRepo = edited.share_repo ?? '';
  const body = saveBody(shown, { ...edited, share_repo: shareRepo.trim() });
  const target = error ? errorTarget(error.message, fleet.key) : null;
  const listErrors = (field: 'search_roots' | 'owners' | 'wake_reviewers') =>
    new Map(target?.field === field && target.index !== undefined && error ? [[target.index, fieldMessage(error.message, fleet.key)]] : []);
  const fieldError = (field: 'clone_root' | 'color') => (target?.field === field && error ? fieldMessage(error.message, fleet.key) : null);
  const topError = error && !target ? error : null;
  const set = (patch: Partial<FleetFields>) => {
    // An error names a field (and a list slot); once that field changes it no longer points at what it said.
    if (target && target.field in patch) setError(null);
    if ('share_repo' in patch) setRepoError('');
    setEdited({ ...edited, ...patch });
  };

  const reset = (f: Fleet) => {
    const next = fieldsOf(f);
    setShown(next);
    setEdited(next);
  };

  const send = async () => {
    const at = fleetAddress(fleet);
    setBusy(true);
    setError(null);
    const r = await saveFleet(at, body);
    if (r.ok) {
      adoptFleets(at, r.data);
      const f = r.data.find((x) => x.key === fleet.key);
      if (f) reset(f);
    } else {
      setError({ message: r.error, status: r.status });
    }
    setBusy(false);
  };

  // A typo is refused before the request, and without a promise so the Save button doesn't spin for it.
  const save = () => {
    if (validShareRepo(shareRepo.trim())) return send();
    setRepoError('Write the share repo as owner/repo, such as octocat/admiral-crew.');
  };

  const reload = async () => {
    const list = await reloadFleets(fleetAddress(fleet));
    const f = list.find((x) => x.key === fleet.key);
    if (f) reset(f);
    setError(null);
  };

  const colorError = fieldError('color');
  const cloneError = fieldError('clone_root');

  return (
    <>
      {topError ? (
        <p class="note error" role="alert">
          {topError.status === 409 ? 'The config file changed or is invalid, so nothing was saved. ' : ''}
          {topError.message}{' '}
          {topError.status === 409 ? (
            <Button label="Reload" onClick={() => void reload()} />
          ) : null}
        </p>
      ) : null}
      <div class="box notify-box">
        <DefaultFleetRow fleet={fleet} onReload={reload} />
        <SaveSwitch id="notify" label="Notify" hint="Push to your devices when this fleet needs you. Off silences its pushes and alerts; the Inbox still lists everything." on={fleet.notify} body={{ notify: !fleet.notify }} fleet={fleet} onReload={reload} />
        <SaveSwitch id="crew-sharing" label="Crew sharing" hint="Lets you publish this fleet's crew members and missions to a GitHub repo you own, public or private." on={fleet.crew_sharing.enabled} body={{ crew_sharing: { enabled: !fleet.crew_sharing.enabled } }} fleet={fleet} onReload={reload} />
      </div>
      <div class="box">
        <ListField id="roots" legend="Search roots" item="Search root" add="Add search root" values={edited.search_roots} errors={listErrors('search_roots')} disabled={busy} onChange={(v) => set({ search_roots: v })} />
        {!edited.search_roots.some((r) => r.trim()) ? (
          <div class="set">
            <p class="note warning" role="status">
              With no search root this fleet can’t launch ships.
            </p>
          </div>
        ) : null}
        <ListField id="owners" legend="Owners" item="Owner" add="Add owner" values={edited.owners} errors={listErrors('owners')} disabled={busy} onChange={(v) => set({ owners: v })} />
        <ListField id="wake" legend="Reviewers who can wake a ship" item="Reviewer" add="Add reviewer" values={edited.wake_reviewers} errors={listErrors('wake_reviewers')} disabled={busy} onChange={(v) => set({ wake_reviewers: v })} />
        <div class="set">
          <div class="t">
            <label for="clone-root">Clone root</label>
            <span>Where this fleet clones repositories. Absolute, or starting with ~/. Empty for none.</span>
          </div>
          <div class="control">
            <input
              id="clone-root"
              type="text"
              value={edited.clone_root}
              disabled={busy}
              aria-invalid={cloneError ? true : undefined}
              aria-describedby={cloneError ? 'clone-root-err' : undefined}
              onInput={(e) => set({ clone_root: (e.target as HTMLInputElement).value })}
            />
            {cloneError ? (
              <p class="note error" role="alert" id="clone-root-err">
                {cloneError}
              </p>
            ) : null}
          </div>
        </div>
        {fleet.crew_sharing?.enabled ? (
          <div class="set">
            <div class="t">
              <label for="share-repo">Share repo</label>
              <span>The GitHub repo, as owner/repo, that this fleet's crew members and missions are published to. Sharing one can create it.</span>
            </div>
            <div class="control">
              <input
                id="share-repo"
                type="text"
                value={edited.share_repo}
                disabled={busy}
                autocapitalize="none"
                autocomplete="off"
                aria-invalid={repoError ? true : undefined}
                aria-describedby={repoError ? 'share-repo-err' : undefined}
                onInput={(e) => set({ share_repo: (e.target as HTMLInputElement).value })}
              />
              {repoError ? (
                <p class="note error" role="alert" id="share-repo-err">
                  {repoError}
                </p>
              ) : null}
            </div>
          </div>
        ) : null}
        <div class="set">
          <div class="t">
            <label for="fleet-color">Color</label>
            <span>{edited.color === '' ? 'Saving gives this fleet its default color.' : 'Pick a color for this fleet.'}</span>
          </div>
          <div class="control color-control">
            <span
              class={edited.color === '' ? 'swatch swatch-default' : 'swatch'}
              role="img"
              aria-label={edited.color === '' ? 'Default color' : 'Fleet color'}
              style={edited.color === '' ? undefined : { background: edited.color === shown.color ? fleetPaint(fleet).fill : edited.color }}
            />
            <input id="fleet-color" type="color" value={edited.color || shown.color} disabled={busy} aria-describedby={colorError ? 'fleet-color-err' : undefined} onInput={(e) => set({ color: (e.target as HTMLInputElement).value })} />
            <Button label="Use default" disabled={busy} onClick={() => set({ color: '' })} />
            {colorError ? (
              <p class="note error" role="alert" id="fleet-color-err">
                {colorError}
              </p>
            ) : null}
          </div>
        </div>
        <div class="set actions">
          <Button label="Save" variant="primary" disabled={Object.keys(body).length === 0} pending={['fleet', fleet.key, 'save']} onClick={save} />
        </div>
      </div>

      <h2 class="section-title" id="docks-title">
        Docks
      </h2>
      <p class="line">
        Docks and env are changed in <code>admiral setup</code>
        {isLocal(fleetAddress(fleet)) ? '' : ` on ${stationName(fleet.station!)}`}.
      </p>
      <ul class="docks box" aria-label="Docks">
        {fleet.docks.map((d) => (
          <li key={d.harness} class="dock">
            <Flag harness={d.harness} size="row" />
            <div class="dock-id">
              <span class="dock-name">{d.harness}</span>
              <span class="source-meta">
                {d.executable || 'default executable'} · {d.executable_found ? 'found' : 'not found'}
              </span>
              {d.warnings.map((w) => (
                <p class="note warning" role="status" key={w}>
                  {w}
                </p>
              ))}
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}
