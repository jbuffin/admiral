import { useCallback, useMemo, useRef, useState } from 'preact/hooks';
import { call, relayBudget, type Fleet, type Result } from './api';
import { Actions, Button } from './Button';
import { CrewImport } from './CrewImport';
import { ConnectGitHubNote, DetachedNote, DetachQuestion, MakeMineQuestion, MISSION_FILES, PublishedError, SharePanel, SharingMarks, UnpublishConfirm, type SharingView } from './CrewShare';
import { fleetAddress, fleetRef, type FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { useExpire } from './hooks/expire';
import { usePollUntil } from './hooks/poll';
import { CrewUpdate } from './CrewUpdate';
import type { UpdateStates } from './crew';
import { useUpdateCheck } from './hooks/updates';
import { BackLink, Confirm, DockPicker, Field, Warnings } from './ListPage';
import { MissionDraft } from './MissionDraft';
import { MissionFacts } from './MissionFacts';
import { DROPS_ON_CHANGE, DROPS_UNKNOWN, MissionEditor, type Draft as EditorDraft, type Loaded } from './MissionEditor';
import { DroppedDetail, DroppedFailure, DroppedGroup, loadDropped, type Dropped } from './MissionsDropped';
import { emptyMission, follows, missionsApi, missionWords, normalizeMissions, stemOf, type BrokenMission, type Mission, type MissionData, type MissionFields } from './missions';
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

const changed = (reloaded: unknown) => `The file changed on disk, so nothing was changed.${reloaded ? ' The page now shows the current one.' : ''}`;

function Row({ m, current, states }: { m: Mission; current: boolean; states: UpdateStates | null }) {
  const search = fleetSearch.value;
  const pill = missionWords(m, states) ?? (m.shared ? `Shared by ${m.shared.owner}` : m.published ? 'Published' : null);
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
          <span class="crew-title">
            <span class="crew-name">{m.name}</span>
            {pill ? <span class="pill">{pill}</span> : null}
          </span>
          <span class="crew-pick">{m['pick-me-when']}</span>
        </span>
      </a>
    </li>
  );
}

function Group({ id, title, empty, missions, selected, states }: { id: string; title: string; empty: string; missions: Mission[]; selected: string | null; states: UpdateStates | null }) {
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
            <Row key={m.name} m={m} current={m.name === selected} states={states} />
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
    setError(r.code === 'stale' ? changed(await reload()) : r.error);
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

interface Sharing {
  enabled: boolean;
  repo: string;
  view?: SharingView;
  onRepo: (repo: string) => void;
}

function Detail({ name, mission, builtIn, at, sharing, drops, states, reload, afterUpdate, onDuplicate, onRenamed, onDeleted }: { name: string; mission?: Mission; builtIn: boolean; at: Where; sharing: Sharing; drops: boolean; states: UpdateStates | null; reload: () => Promise<MissionData | null>; afterUpdate: () => Promise<void>; onDuplicate: () => void; onRenamed: (to: string) => Promise<void>; onDeleted: () => Promise<void> }) {
  // The mission as the open editor found it: a reloaded list without it must not close the editor.
  const [editing, setEditing] = useState<Mission | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [detaching, setDetaching] = useState(false);
  const [makingMine, setMakingMine] = useState(false);
  const [sharingOpen, setSharingOpen] = useState(false);
  const [unpublishing, setUnpublishing] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [error, setError] = useState('');
  if (!mission && !editing) return <p class="line">Mission not found.</p>;
  const remove = async () => {
    setError('');
    const r = await send('DELETE', api(at, one(name)), { revision: mission?.revision }, at);
    if (r.ok) return onDeleted();
    setConfirming(false);
    setError(r.code === 'stale' ? changed(await reload()) : r.error);
  };
  const shared = mission?.shared;
  const words = mission ? missionWords(mission, states) : null;
  const attached = !!mission && follows(mission);
  // A sidecar, readable or not, marks the mission as somebody else's.
  const imported = !!shared || !!mission?.sidecar_unreadable;
  const canShare = !builtIn && !imported && sharing.enabled;
  const makeMine = async () => {
    setError('');
    const r = await send('POST', api(at, `${one(name)}/make-mine`), undefined, at);
    setMakingMine(false);
    if (r.ok) return void (await reload());
    setError(r.error);
  };
  const unpublished = async () => {
    setUnpublishing(false);
    await reload();
  };
  return (
    <article class="crew-detail">
      <header class="crew-head">
        <h2>{name}</h2>
        {builtIn ? <span class="pill">built-in</span> : null}
        {mission ? <SharingMarks kind={MISSION_FILES} item={mission} repo={sharing.repo} /> : null}
        {words ? <span class="pill">{words}</span> : null}
      </header>
      <DetachedNote shared={shared} />
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {mission ? (
        <Actions class="crew-actions">
          {builtIn ? null : (
            <>
              {attached && words === 'Update available' ? <Button label="Update" disabled={updating} onClick={() => setUpdating(true)} /> : null}
              <Button label="Edit" disabled={!!editing || detaching} onClick={() => (attached ? setDetaching(true) : setEditing(mission))} />
              <Button label="Rename" onClick={() => setRenaming(true)} />
            </>
          )}
          <Button variant={builtIn ? 'primary' : undefined} label="Duplicate" onClick={onDuplicate} />
          {canShare && sharing.view?.connected ? <Button label="Share" disabled={!!editing} onClick={() => setSharingOpen(true)} /> : null}
          {mission.published ? <Button label="Unpublish" disabled={unpublishing} onClick={() => setUnpublishing(true)} /> : null}
          {imported ? <Button label="Make mine" disabled={makingMine} onClick={() => setMakingMine(true)} /> : null}
          {builtIn ? null : <Button variant="danger" label="Delete" disabled={confirming} onClick={() => setConfirming(true)} />}
        </Actions>
      ) : null}
      {confirming && mission ? <Confirm question={`Delete ${name}? This can't be undone.`} answer={{ variant: 'danger', label: 'Confirm delete', onClick: remove }} onCancel={() => setConfirming(false)} /> : null}
      {canShare && mission && sharing.view && !sharing.view.connected ? (
        <ConnectGitHubNote fleet={at.fleet} />
      ) : null}
      {unpublishing ? <UnpublishConfirm kind={MISSION_FILES} name={name} fleet={at.fleet} harness={at.harness} onCancel={() => setUnpublishing(false)} onDone={unpublished} onGone={unpublished} /> : null}
      {detaching && shared && mission ? (
        <DetachQuestion
          kind={MISSION_FILES}
          shared={shared}
          onContinue={() => {
            setDetaching(false);
            setEditing(mission);
          }}
          onCancel={() => setDetaching(false)}
        />
      ) : null}
      {updating && attached ? <CrewUpdate kind={MISSION_FILES} name={name} fleet={at.fleet} harness={at.harness} reload={async () => void (await reload())} onApplied={afterUpdate} onClose={() => setUpdating(false)} /> : null}
      {makingMine ? <MakeMineQuestion kind={MISSION_FILES} shared={shared} pending={['mission', fleetRef(at.fleet), name, 'make-mine']} onConfirm={makeMine} onCancel={() => setMakingMine(false)} /> : null}
      {builtIn ? null : <p class="note">Editing it affects later runs only.</p>}
      {editing ? (
        <MissionEditor
          label={`Edit ${name}`}
          initial={{ fields: editing }}
          revision={editing.revision}
          named={false}
          drops={drops ? (follows(editing) ? DROPS_ON_CHANGE : DROPS_UNKNOWN) : undefined}
          save={(d, revision) => send('PUT', api(at, one(name)), { ...(d as { fields: MissionFields }).fields, revision }, at)}
          current={async () => {
            const data = await reload();
            if (!data) return undefined;
            const now = data.missions.find((m) => m.name === name);
            if (now) return { fields: now, revision: now.revision ?? null };
            const bad = data.broken.find((b) => b.file === `${name}.md`);
            return bad ? `It can't be loaded now: ${bad.message}` : 'The file is gone.';
          }}
          onSaved={async () => {
            await reload();
            setEditing(null);
          }}
          onCancel={() => setEditing(null)}
        />
      ) : sharingOpen ? (
        <SharePanel kind={MISSION_FILES} name={name} dropsUnknown={drops} fleet={at.fleet} harness={at.harness} repo={sharing.repo} login={sharing.view?.login ?? ''} onRepo={sharing.onRepo} onPublished={async () => void (await reload())} onClose={() => setSharingOpen(false)} />
      ) : (
        <MissionFacts m={mission!} />
      )}
      {renaming && mission ? (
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

const draftOf = (b: BrokenMission): Loaded | null => {
  const problems = [{ field: b.field ?? '', message: b.message }];
  if (b.fields) return { fields: { ...b.fields, name: b.fields.name || stemOf(b.file) }, revision: b.revision, problems };
  return b.text === null ? null : { text: b.text, revision: b.revision, problems };
};

function BrokenNotice({ broken, at, reload, onEdit, onDeleted }: { broken: BrokenMission[]; at: Where; reload: () => Promise<unknown>; onEdit: (file: string, draft: Loaded) => void; onDeleted: (file: string) => void }) {
  const [confirming, setConfirming] = useState('');
  const [error, setError] = useState('');
  if (broken.length === 0) return null;
  const remove = async (b: BrokenMission) => {
    setError('');
    const r = await send('DELETE', api(at, brokenTail(b.file)), { revision: b.revision }, at);
    setConfirming('');
    if (r.ok) {
      onDeleted(b.file);
      await reload();
      return;
    }
    setError(r.code === 'stale' ? changed(await reload()) : r.error);
  };
  return (
    <div class="alert mission-notice" role="alert">
      {broken.some((b) => !b.ignored) ? <p>Commodore can't find any mission in this fleet until this is fixed.</p> : null}
      {error ? <p>{error}</p> : null}
      <ul class="mission-broken">
        {broken.map((b) => (
          <li key={b.file}>
            <code>{b.file}</code> <span>{b.code === 'builtin-name' ? "Commodore ignores it because it has a built-in mission's name." : b.message}</span>
            <Actions class="crew-actions">
              {draftOf(b) ? <Button label="Edit" onClick={() => onEdit(b.file, draftOf(b)!)} /> : null}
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
  // Held here: a station going offline unmounts everything below.
  const described = useRef('');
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
  return <OwnMissions {...props} at={fleet} described={described} />;
}

function OwnMissions({ fleet, at: address, name, title, phone, described }: MissionsProps & { at: FleetAddress; described: { current: string } }) {
  const [data, setData] = useState<MissionData | null>(null);
  const [failed, setFailed] = useState('');
  const [harness, setHarness] = useState('');
  // What the New mission form starts from, a duplicate or a blank one; until then Add mission asks for a description.
  const [seed, setSeed] = useState<MissionFields | null>(null);
  const [importing, setImporting] = useState(false);
  // The station that turned out to have no import route.
  const [cannotImport, setCannotImport] = useState('');
  const onMissing = useCallback(() => setCannotImport(address.station ?? ''), [address]);
  // The broken file being fixed as it was when opened, and the row selected then: picking another row leaves it.
  const [fixing, setFixing] = useState<{ file: string; on: string | null; draft: Loaded } | null>(null);
  // Null until asked.
  const [list, setDropped] = useState<Dropped[] | string | null>(null);
  const dropped = Array.isArray(list) ? list : null;
  const droppedError = typeof list === 'string' ? list : '';
  // The dropped entry as it was when Restore was pressed: a reloaded list without it must not close the editor.
  const [restoring, setRestoring] = useState<Dropped | null>(null);
  const [view, setView] = useState<SharingView | undefined>();
  // A repo created here is newer than the fleet prop and the view.
  const [made, setMade] = useState('');
  const sharingOn = !!fleet.crew_sharing?.enabled;
  const seq = useRef(0);
  const droppedSeq = useRef(0);
  const search = fleetSearch.value;
  const at: Where = { fleet: address, harness };
  const updates = useUpdateCheck(MISSION_FILES, address, harness);

  const load = async (where: Where = at, shares = sharingOn): Promise<MissionData | null> => {
    const mine = ++seq.current;
    // Sharing asks the station's gh, which can take longer than the list, so the list doesn't wait for it.
    if (shares) {
      void call<SharingView>('GET', api(where, '/sharing'), undefined, undefined, relayBudget(address)).then((v) => {
        if (mine === seq.current) setView(v.ok ? v.data : undefined);
      });
    } else setView(undefined);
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
  const reloadDropped = async () => {
    const mine = ++droppedSeq.current;
    const next = await loadDropped(address);
    if (mine === droppedSeq.current) setDropped(next);
  };
  const loader = useRef(load);
  loader.current = load;
  const droppedLoader = useRef(reloadDropped);
  droppedLoader.current = reloadDropped;
  usePollUntil(
    async () => {
      void droppedLoader.current();
      await loader.current({ fleet: address, harness }, sharingOn);
      return true;
    },
    [address, harness, sharingOn],
    { everyMs: 1000 },
  );

  const query = new URLSearchParams(loc.value.search);
  const adding = name === null && query.get('add') === '1';
  const droppedId = name === null && !adding ? query.get('dropped') : null;
  // What the pane shows; picking something else leaves a broken file's editor.
  const on = name ?? (droppedId && `?${droppedId}`);
  useExpire(!!fixing && fixing.on !== on, () => setFixing(null));
  useExpire(!!restoring && restoring.id !== droppedId, () => setRestoring(null));
  const toList = (replace = false) => go('/app/missions', search, replace);
  const openAdd = (from: MissionFields | null) => {
    setSeed(from);
    setImporting(false);
    setFixing(null);
    go('/app/missions', `${search}${search ? '&' : '?'}add=1`);
  };
  const open = async (to: string, replace = false) => {
    await load();
    go(missionPath(to), search, replace);
  };
  const saveNew = (d: EditorDraft) => send('POST', api(at), (d as { fields: MissionFields }).fields, at);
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

  const fixed = fixing && fixing.on === on ? fixing : null;
  const own = data.missions.find((m) => m.name === name);
  const selected = own ?? data.built_in.find((m) => m.name === name);
  const showDetail = name !== null || adding || !!droppedId || !!fixed;
  const tooOld = !!address.station && cannotImport === address.station;
  const held = restoring && restoring.id === droppedId ? restoring : null;
  const entry = held ?? dropped?.find((d) => d.id === droppedId);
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
      {showList ? <BrokenNotice broken={data.broken} at={at} reload={load} onEdit={(file, draft) => setFixing({ file, on, draft })} onDeleted={(file) => setFixing((f) => (f?.file === file ? null : f))} /> : null}
      <PublishedError view={view} />
      <Warnings warnings={data.warnings} />
      <div class={`crew-grid${showList && showDetail ? ' split' : ''}`}>
        {showList ? (
          <div class="crew-list">
            <div class="crew-toolbar">
              {dock}
              <div class="crew-toolbar-actions">
                <Button
                  label="Add mission"
                  onClick={() => {
                    // Reopening would remount a blank form over what was typed in it.
                    if (!(adding && seed && !seed.name && !fixed)) openAdd(null);
                  }}
                />
              </div>
            </div>
            <p class="muted">
              A repo can add its own missions in <code>.commodore/missions/</code>.
            </p>
            {updates.checking && data.missions.some(follows) ? <p class="muted">Checking for updates</p> : null}
            <Group id="missions-fleet" title="Fleet" empty="No fleet missions yet." missions={data.missions} selected={name} states={updates.states} />
            <Group id="missions-built-in" title="Built-in" empty={data.built_in_reason ?? 'No built-in missions.'} missions={data.built_in} selected={name} states={updates.states} />
            {droppedError ? <DroppedFailure error={droppedError} retry={reloadDropped} /> : <DroppedGroup dropped={dropped ?? []} selected={droppedId} />}
          </div>
        ) : null}
        {showDetail ? (
          <div class="crew-pane">
            {fixed ? (
              <MissionEditor
                key={fixed.file}
                label={`Edit ${stemOf(fixed.file)}`}
                initial={fixed.draft}
                revision={fixed.draft.revision}
                named
                file={fixed.file}
                found={fixed.draft.problems}
                save={(d, revision) => send('PUT', api(at, brokenTail(fixed.file)), 'fields' in d ? { ...d.fields, revision } : { text: d.text, revision }, at)}
                current={async () => {
                  const loaded = await load();
                  if (!loaded) return undefined;
                  const now = loaded.broken.find((b) => b.file === fixed.file);
                  if (now) return draftOf(now) ?? now.message;
                  const fine = loaded.missions.find((m) => m.name === stemOf(fixed.file));
                  return fine ? { fields: fine, revision: fine.revision ?? null } : 'The file is gone.';
                }}
                onSaved={async (to) => {
                  setFixing(null);
                  updates.forget(stemOf(fixed.file));
                  updates.forget(to);
                  await open(to);
                }}
                onCancel={() => setFixing(null)}
              />
            ) : adding && importing && !tooOld ? (
              <CrewImport
                key={fleetRef(address)}
                kind={MISSION_FILES}
                fleet={address}
                harness={harness}
                // The latest load: an answer can arrive after the fleet has changed.
                reload={async () => void (await loader.current())}
                onImported={(to) => {
                  setImporting(false);
                  go(missionPath(to), fleetSearch.value);
                }}
                onWritten={updates.forget}
                onMissing={onMissing}
                onClose={() => setImporting(false)}
              />
            ) : adding && seed ? (
              <MissionEditor
                key={`seed:${seed.name}`}
                label="New mission"
                initial={{ fields: { ...seed, name: '' } }}
                named
                save={saveNew}
                onSaved={(to) => {
                  // A duplicate has a name; only the form written instead of drafting uses the description up.
                  if (!seed.name) described.current = '';
                  return open(to);
                }}
                onCancel={() => toList()}
              />
            ) : adding ? (
              <>
                {tooOld ? <p class="note">{needsUpdateReason(stationName(address.station!))}</p> : null}
                <MissionDraft
                  fleet={address}
                  harness={harness}
                  described={described.current}
                  onDescribe={(description) => {
                    described.current = description;
                  }}
                  save={saveNew}
                  onSaved={(to) => open(to)}
                  onWrite={() => setSeed(emptyMission())}
                  onImport={tooOld ? undefined : () => setImporting(true)}
                  onClose={() => toList()}
                />
              </>
            ) : droppedId ? (
              <>
                {phone || !entry ? <BackLink href={'/app/missions' + search} label="Back to missions" onBack={() => toList()} /> : null}
                {entry ? (
                  <DroppedDetail
                    key={entry.id}
                    dropped={entry}
                    at={address}
                    restoring={!!held}
                    setRestoring={(open) => setRestoring(open ? entry : null)}
                    onRestored={async (to) => {
                      await Promise.all([load(), reloadDropped()]);
                      go(missionPath(to), search);
                    }}
                  />
                ) : !droppedError ? (
                  <p class="line">{dropped ? 'Dropped mission not found.' : 'Loading…'}</p>
                ) : phone ? (
                  <DroppedFailure error={droppedError} retry={reloadDropped} />
                ) : null}
              </>
            ) : (
              <>
                {phone || !selected ? <BackLink href={'/app/missions' + search} label="Back to missions" onBack={() => toList()} /> : null}
                {name !== null ? (
                  <Detail
                    key={name}
                    name={name}
                    mission={selected}
                    builtIn={!!selected && !own}
                    at={at}
                    sharing={{ enabled: sharingOn, repo: made || (view?.crew_sharing.share_repo ?? fleet.crew_sharing?.share_repo ?? ''), view, onRepo: setMade }}
                    drops={!!own && data.warnings.some((w) => w.code === 'unknown-field' && w.file === `${own.name}.md`)}
                    states={updates.states}
                    reload={() => load()}
                    afterUpdate={async () => {
                      await load();
                      updates.recheck();
                    }}
                    onDuplicate={() => openAdd(selected!)}
                    onRenamed={async (to) => {
        updates.forget(name);
        updates.forget(to);
        updates.recheck();
        await open(to, true);
      }}
                    onDeleted={async () => {
                      updates.forget(name);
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
