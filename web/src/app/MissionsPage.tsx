import { useMemo, useRef, useState } from 'preact/hooks';
import { call, relayBudget, type Fleet, type Result } from './api';
import { Actions, Button } from './Button';
import { fleetAddress, type FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { usePollUntil } from './hooks/poll';
import { BackLink, Confirm, DockPicker, Field, Warnings } from './ListPage';
import { MarkdownView } from './MarkdownView';
import { DROPS_UNKNOWN, MissionEditor, type Draft } from './MissionEditor';
import { emptyMission, missionsApi, normalizeMissions, stemOf, type BrokenMission, type Mission, type MissionData, type MissionFields } from './missions';
import { go, loc, missionPath } from './router';
import { Sheet } from './Sheet';
import { offlineReason, needsUpdate, needsUpdateReason, stationName, stationsSettled } from './stations';
import { offlineStation } from './shipsLink';

interface Where {
  fleet: FleetAddress;
  harness: string;
}

const api = ({ fleet, harness }: Where, tail = '') => missionsApi(fleet, harness, tail);
const one = (name: string) => `/${encodeURIComponent(name)}`;
const brokenTail = (file: string) => `/broken/${encodeURIComponent(file)}`;
const send = (method: string, path: string, body: unknown, at: Where) => call<{ name: string }>(method, path, body, undefined, relayBudget(at.fleet));

const CHANGED = 'The file changed on disk, so nothing was changed. The page now shows the current one.';

function Row({ m, current }: { m: Mission; current: boolean }) {
  const search = fleetSearch.value;
  return (
    <li class="crew-item">
      <a
        class="crew-row"
        href={missionPath(m.name) + search}
        aria-current={current ? 'page' : undefined}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(missionPath(m.name), search);
        }}
      >
        <span class="crew-main">
          <span class="crew-name">{m.name}</span>
          <span class="crew-pick">{m['pick-me-when']}</span>
        </span>
      </a>
    </li>
  );
}

function Group({ id, title, empty, missions, selected }: { id: string; title: string; empty: string; missions: Mission[]; selected: string | null }) {
  return (
    <section class="crew-group" aria-labelledby={id}>
      <h2 id={id} class="group-head">
        {title} <span class="count">{missions.length}</span>
      </h2>
      {missions.length === 0 ? (
        empty ? <p class="muted">{empty}</p> : null
      ) : (
        <ul class="ship-list">
          {missions.map((m) => (
            <Row key={m.name} m={m} current={m.name === selected} />
          ))}
        </ul>
      )}
    </section>
  );
}

function RenameSheet({ mission, at, drops, reload, onClose, onRenamed }: { mission: Mission; at: Where; drops: boolean; reload: () => Promise<unknown>; onClose: () => void; onRenamed: (to: string) => Promise<void> }) {
  const [to, setTo] = useState(mission.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    const r = await send('POST', api(at, `${one(mission.name)}/rename`), { to: to.trim(), revision: mission.revision }, at);
    if (r.ok) return onRenamed(r.data.name);
    if (r.code === 'stale') await reload();
    setError(r.code === 'stale' ? CHANGED : r.error);
    setBusy(false);
  };
  return (
    <Sheet label={`Rename ${mission.name}`} onClose={onClose}>
      <form class="crew-form mission-form" onSubmit={submit}>
        <Field label="New name">{(a) => <input {...a} type="text" value={to} autocapitalize="none" autocomplete="off" onInput={(e) => setTo((e.currentTarget as HTMLInputElement).value)} />}</Field>
        {drops ? <p class="note">{DROPS_UNKNOWN}</p> : null}
        {error ? (
          <p class="alert" role="alert">
            {error}
          </p>
        ) : null}
        <Actions class="crew-actions">
          <Button type="submit" variant="primary" label="Rename" busy={busy} disabled={!to.trim() || to.trim() === mission.name} />
          <Button label="Cancel" onClick={onClose} />
        </Actions>
      </form>
    </Sheet>
  );
}

function Facts({ m }: { m: Mission }) {
  const facts: [string, string][] = [
    ['Pick me when', m['pick-me-when']],
    ['Source of truth', m['source-of-truth']],
    ['Task force', m['task-force'].join(', ')],
    ['Builder', m.builder],
    ['Checker', m.checker],
    ['Stop rule', m['stop-rule']],
    ['Delivery', m.delivery],
  ];
  return (
    <dl class="crew-facts">
      {facts.map(([term, value]) => (
        <>
          <dt key={term}>{term}</dt>
          <dd>{value}</dd>
        </>
      ))}
      <dt>Procedure</dt>
      <dd>
        <MarkdownView src={m.procedure} class="crew-instructions" />
      </dd>
    </dl>
  );
}

function Detail({ mission, builtIn, at, drops, reload, onDuplicate, onRenamed, onDeleted }: { mission: Mission; builtIn: boolean; at: Where; drops: boolean; reload: () => Promise<MissionData | null>; onDuplicate: () => void; onRenamed: (to: string) => Promise<void>; onDeleted: () => Promise<void> }) {
  const [editing, setEditing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState('');
  const remove = async () => {
    setError('');
    const r = await send('DELETE', api(at, one(mission.name)), { revision: mission.revision }, at);
    if (r.ok) return onDeleted();
    setConfirming(false);
    if (r.code === 'stale') await reload();
    setError(r.code === 'stale' ? CHANGED : r.error);
  };
  return (
    <article class="crew-detail">
      <header class="crew-head">
        <h2>{mission.name}</h2>
        {builtIn ? <span class="pill">built-in</span> : null}
      </header>
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="crew-actions">
        {builtIn ? null : (
          <>
            <Button label="Edit" disabled={editing} onClick={() => setEditing(true)} />
            <Button label="Rename" onClick={() => setRenaming(true)} />
          </>
        )}
        <Button variant={builtIn ? 'primary' : undefined} label="Duplicate" onClick={onDuplicate} />
        {builtIn ? null : <Button variant="danger" label="Delete" disabled={confirming} onClick={() => setConfirming(true)} />}
      </Actions>
      {confirming ? <Confirm question={`Delete ${mission.name}? This can't be undone.`} answer={{ variant: 'danger', label: 'Confirm delete', onClick: remove }} onCancel={() => setConfirming(false)} /> : null}
      {builtIn ? null : <p class="note">Editing it affects later runs only.</p>}
      {editing ? (
        <MissionEditor
          label={`Edit ${mission.name}`}
          initial={{ fields: mission }}
          revision={mission.revision}
          named={false}
          drops={drops}
          save={(d, revision) => send('PUT', api(at, one(mission.name)), { ...(d as { fields: MissionFields }).fields, revision }, at)}
          current={async () => {
            const data = await reload();
            if (!data) return undefined;
            const now = data.missions.find((m) => m.name === mission.name);
            return now ? { fields: now, revision: now.revision ?? null } : null;
          }}
          onSaved={async () => {
            await reload();
            setEditing(false);
          }}
          onCancel={() => setEditing(false)}
        />
      ) : (
        <Facts m={mission} />
      )}
      {renaming ? (
        <RenameSheet
          mission={mission}
          at={at}
          drops={drops}
          reload={reload}
          onClose={() => setRenaming(false)}
          onRenamed={async (to) => {
            setRenaming(false);
            await onRenamed(to);
          }}
        />
      ) : null}
    </article>
  );
}

const draftOf = (b: BrokenMission): (Draft & { revision: string | null }) | null => {
  if (b.fields) return { fields: { ...b.fields, name: b.fields.name || stemOf(b.file) }, revision: b.revision };
  return b.text === null ? null : { text: b.text, revision: b.revision };
};

function BrokenNotice({ broken, at, reload, onEdit }: { broken: BrokenMission[]; at: Where; reload: () => Promise<unknown>; onEdit: (file: string) => void }) {
  const [confirming, setConfirming] = useState('');
  const [error, setError] = useState('');
  if (broken.length === 0) return null;
  const remove = async (b: BrokenMission) => {
    setError('');
    const r = await send('DELETE', api(at, brokenTail(b.file)), { revision: b.revision }, at);
    setConfirming('');
    if (r.ok || r.code === 'stale') await reload();
    if (!r.ok) setError(r.code === 'stale' ? CHANGED : r.error);
  };
  return (
    <div class="alert" role="alert">
      {broken.some((b) => !b.ignored) ? <p>Commodore can't find any mission in this fleet until this is fixed.</p> : null}
      {error ? <p>{error}</p> : null}
      <ul class="mission-broken">
        {broken.map((b) => (
          <li key={b.file}>
            <code>{b.file}</code> <span>{b.ignored ? "Commodore ignores it because it has a built-in mission's name." : b.message}</span>
            <Actions class="crew-actions">
              {draftOf(b) ? <Button label="Edit" onClick={() => onEdit(b.file)} /> : null}
              <Button variant="danger" label="Delete" disabled={confirming === b.file} onClick={() => setConfirming(b.file)} />
            </Actions>
            {confirming === b.file ? <Confirm question={`Delete ${b.file}? This can't be undone.`} answer={{ variant: 'danger', label: 'Confirm delete', onClick: () => remove(b) }} onCancel={() => setConfirming('')} /> : null}
          </li>
        ))}
      </ul>
    </div>
  );
}

interface MissionsProps {
  fleet: Fleet;
  name: string | null;
  title: boolean;
  phone: boolean;
}

export function MissionsPage(props: MissionsProps) {
  const { key, station } = fleetAddress(props.fleet);
  const fleet = useMemo((): FleetAddress => (station ? { station, key } : { key }), [key, station]);
  const heading = props.title ? <h1>Missions</h1> : null;
  // Another station is asked only once its build is known to have the route.
  const off = !station ? undefined : offlineStation(station) ? offlineReason(station) : needsUpdate(station, 'missions') ? needsUpdateReason(stationName(station)) : undefined;
  if (off || (station && !stationsSettled.value)) {
    return (
      <main class="panel crew">
        {heading}
        <p class="line">{off ?? 'Loading…'}</p>
      </main>
    );
  }
  return <OwnMissions {...props} at={fleet} />;
}

function OwnMissions({ fleet, at: address, name, title, phone }: MissionsProps & { at: FleetAddress }) {
  const [data, setData] = useState<MissionData | null>(null);
  const [failed, setFailed] = useState('');
  const [harness, setHarness] = useState('');
  // The mission a duplicate starts from; Add mission starts from nothing.
  const [seed, setSeed] = useState<MissionFields | null>(null);
  // The broken file being fixed, and the row selected then: picking another row leaves it.
  const [fixing, setFixing] = useState<{ file: string; on: string | null } | null>(null);
  const seq = useRef(0);
  const search = fleetSearch.value;
  const at: Where = { fleet: address, harness };

  const load = async (where: Where = at): Promise<MissionData | null> => {
    const mine = ++seq.current;
    const r: Result<Partial<MissionData>> = await call('GET', api(where), undefined, undefined, relayBudget(address));
    if (mine !== seq.current) return null;
    if (!r.ok) {
      // A station too old for the route answers 404 before its missing capability is known.
      setFailed(address.station && r.status === 404 ? needsUpdateReason(stationName(address.station)) : r.error);
      return null;
    }
    const next = normalizeMissions(r.data ?? {});
    setData(next);
    setFailed('');
    return next;
  };
  const loader = useRef(load);
  loader.current = load;
  usePollUntil(
    async () => {
      await loader.current({ fleet: address, harness });
      return true;
    },
    [address, harness],
    { everyMs: 1000 },
  );

  const adding = name === null && new URLSearchParams(loc.value.search).get('add') === '1';
  const toList = (replace = false) => go('/app/missions', search, replace);
  const openAdd = (from: MissionFields | null) => {
    setSeed(from);
    setFixing(null);
    go('/app/missions', `${search}${search ? '&' : '?'}add=1`);
  };
  const open = async (to: string, replace = false) => {
    await load();
    go(missionPath(to), search, replace);
  };
  const heading = title ? <h1>Missions</h1> : null;

  if (!data) {
    return (
      <main class="panel crew">
        {heading}
        {failed ? (
          <>
            <p class="alert" role="alert">
              {failed}
            </p>
            <Button label="Try again" onClick={() => load()} />
          </>
        ) : (
          <p class="line">Loading…</p>
        )}
      </main>
    );
  }

  const fixed = fixing && fixing.on === name ? data.broken.find((b) => b.file === fixing.file) : undefined;
  const draft = fixed ? draftOf(fixed) : null;
  const own = data.missions.find((m) => m.name === name);
  const selected = own ?? data.built_in.find((m) => m.name === name);
  const showDetail = name !== null || adding || !!draft;
  const showList = !phone || !showDetail;
  const dock = fleet.docks.length > 1 ? <DockPicker docks={fleet.docks} value={harness || data.harness || fleet.docks[0].harness} onPick={setHarness} /> : null;

  return (
    <main class={`panel crew${showList && showDetail ? ' split' : ''}`}>
      {heading}
      {failed ? (
        <p class="alert" role="alert">
          {failed}
        </p>
      ) : null}
      {showList ? <BrokenNotice broken={data.broken} at={at} reload={load} onEdit={(file) => setFixing({ file, on: name })} /> : null}
      <Warnings warnings={data.warnings} />
      <div class={`crew-grid${showList && showDetail ? ' split' : ''}`}>
        {showList ? (
          <div class="crew-list">
            <div class="crew-toolbar">
              {dock}
              <div class="crew-toolbar-actions">
                <Button label="Add mission" onClick={() => openAdd(null)} />
              </div>
            </div>
            <p class="muted">
              A repo can add its own missions in <code>.commodore/missions/</code>.
            </p>
            <Group id="missions-fleet" title="Fleet" empty="No fleet missions yet." missions={data.missions} selected={name} />
            <Group id="missions-built-in" title="Built-in" empty={data.built_in_reason ?? 'No built-in missions.'} missions={data.built_in} selected={name} />
          </div>
        ) : null}
        {showDetail ? (
          <div class="crew-pane">
            {draft ? (
              <MissionEditor
                key={`${harness}:${fixed!.file}`}
                label={`Edit ${stemOf(fixed!.file)}`}
                initial={draft}
                revision={draft.revision}
                named
                save={(d, revision) => send('PUT', api(at, brokenTail(fixed!.file)), 'fields' in d ? { ...d.fields, revision } : { text: d.text, revision }, at)}
                current={async () => {
                  const loaded = await load();
                  if (!loaded) return undefined;
                  const now = loaded.broken.find((b) => b.file === fixed!.file);
                  return now ? draftOf(now) : null;
                }}
                onSaved={async (to) => {
                  setFixing(null);
                  await open(to);
                }}
                onCancel={() => setFixing(null)}
              />
            ) : adding ? (
              <MissionEditor
                key={harness}
                label="New mission"
                initial={{ fields: seed ? { ...seed, name: '' } : emptyMission() }}
                named
                save={(d) => send('POST', api(at), (d as { fields: MissionFields }).fields, at)}
                onSaved={(to) => open(to)}
                onCancel={() => toList()}
              />
            ) : (
              <>
                {phone || !selected ? <BackLink href={'/app/missions' + search} label="Back to missions" onBack={() => toList()} /> : null}
                {selected ? (
                  <Detail
                    key={`${harness}:${selected.name}`}
                    mission={selected}
                    builtIn={!own}
                    at={at}
                    drops={!!own && data.warnings.some((w) => w.code === 'unknown-field' && w.file === `${own.name}.md`)}
                    reload={() => load()}
                    onDuplicate={() => openAdd(selected)}
                    onRenamed={(to) => open(to, true)}
                    onDeleted={async () => {
                      await load();
                      toList();
                    }}
                  />
                ) : (
                  <p class="line">Mission not found.</p>
                )}
              </>
            )}
          </div>
        ) : null}
      </div>
    </main>
  );
}
