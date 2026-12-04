import { useState } from 'preact/hooks';
import { changeLink, linkFleets, unlink, type FleetLink, type LinkedFleet, type Result, type StationStatus, type StationsView } from './api';
import { Button } from './Button';

// A 500 may have saved the change, so the list is read again instead of keeping what was asked for.
const mayHaveSaved = (r: { status?: number }) => r.status === 500;

function names(all: StationStatus[], { station, fleet }: LinkedFleet) {
  const s = all.find((x) => x.id === station);
  return { station: s?.name ?? station, fleet: s?.fleets.find((f) => f.key === fleet)?.name ?? fleet };
}

interface Actions {
  onResult: (r: Result<unknown>) => void;
  /** The server may have saved it: reload and say what it answered. */
  onUnsure: (error: string) => void;
  reload: () => Promise<void>;
}

interface PanelProps extends Actions {
  link: FleetLink | null;
  all: StationStatus[];
  links: FleetLink[];
  onClose: () => void;
}

function LinkPanel({ link, all, links, onClose, onResult, onUnsure, reload }: PanelProps) {
  const [chosen, setChosen] = useState<Record<string, string>>(() => Object.fromEntries((link?.fleets ?? []).map((f) => [f.station, f.fleet])));
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // A station that left the list can't be chosen for, so its fleet is sent back as it was.
  const fixed = (link?.fleets ?? []).filter((f) => !all.some((s) => s.id === f.station));
  const fleets = [...all.flatMap((s) => (chosen[s.id] ? [{ station: s.id, fleet: chosen[s.id]! }] : [])), ...fixed];
  const taken = (station: string, fleet: string) => links.some((l) => l.id !== link?.id && l.fleets.some((f) => f.station === station && f.fleet === fleet));

  const save = async () => {
    setError(null);
    setSaving(true);
    const r = link ? await changeLink(link.id, fleets) : await linkFleets(fleets);
    setSaving(false);
    onResult(r);
    if (!r.ok && !mayHaveSaved(r)) return setError(r.error);
    onClose();
    if (!r.ok) onUnsure(r.error);
    await reload();
  };

  return (
    <div class="box station-panel" role="group" aria-label={link ? 'Change link' : 'Link fleets'}>
      {all.map((s) => {
        const own = link?.fleets.find((f) => f.station === s.id)?.fleet;
        // A linked or chosen fleet its station no longer reports still has to show, so it can be taken out.
        const unreported = [...new Set([own, chosen[s.id]])].flatMap((key) => (key && !s.fleets.some((f) => f.key === key) ? [{ key, name: key }] : []));
        const offered = [...s.fleets, ...unreported];
        const pick = (key: string) => setChosen((c) => ({ ...c, [s.id]: key }));
        return (
          <div key={s.id} class="link-station" role="group" aria-label={s.name}>
            <bdi class="link-station-name">{s.name}</bdi>
            <div class="link-picks">
              <Button label="None" class="station-pick" disabled={saving} pressed={!chosen[s.id]} onClick={() => pick('')} />
              {offered.map((f) => {
                const linked = taken(s.id, f.key);
                return (
                  <Button key={f.key} label={f.name} class="station-pick" disabled={saving || linked} pressed={chosen[s.id] === f.key} onClick={() => pick(f.key)}>
                    <bdi>{f.name}</bdi>
                    {linked ? <span class="station-reason">Already linked</span> : null}
                  </Button>
                );
              })}
            </div>
            {s.fleets.length ? null : <span class="note">Its fleets aren't known yet.</span>}
          </div>
        );
      })}
      {fixed.map((f) => (
        <p key={f.station} class="note link-fixed">
          <bdi>{f.station}</bdi> · <bdi>{f.fleet}</bdi> stays in the link: that station isn't in the list.
        </p>
      ))}
      <div class="link-actions">
        <Button label="Save" variant="primary" busy={saving} disabled={fleets.length < 2} onClick={save} />
        <Button label="Cancel" disabled={saving} onClick={onClose} />
      </div>
      {error ? (
        <p class="note error-text" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

interface RowProps extends Actions {
  link: FleetLink;
  all: StationStatus[];
  onChange: (() => void) | null;
  panelOpen: boolean;
  onStart: () => void;
}

function LinkRow({ link, all, onChange, panelOpen, onStart, onResult, onUnsure, reload }: RowProps) {
  const [confirming, setConfirming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const remove = async () => {
    onStart();
    setError(null);
    setRemoving(true);
    const r = await unlink(link.id);
    onResult(r);
    if (!r.ok && !mayHaveSaved(r)) {
      setRemoving(false);
      return setError(r.error);
    }
    if (!r.ok) onUnsure(r.error);
    await reload();
    // Only a link that was not removed is still here to reset.
    setRemoving(false);
    setConfirming(false);
  };

  return (
    <li class="set link-row">
      <div class="t">
        {link.fleets.map((f) => {
          const n = names(all, f);
          return (
            <span key={f.station} class="station-facts">
              <bdi>{n.station}</bdi> · <bdi>{n.fleet}</bdi>
            </span>
          );
        })}
        {confirming ? <span class="note">Unlink these fleets? Ships already launched are not touched. This only stops new launches across them.</span> : null}
        {error ? (
          <span class="note error-text" role="alert">
            {error}
          </span>
        ) : null}
      </div>
      <div class="link-actions">
        {confirming ? (
          <>
            <Button label="Confirm unlink" variant="danger" busy={removing} onClick={remove} />
            <Button label="Cancel" disabled={removing} onClick={() => (setConfirming(false), setError(null))} />
          </>
        ) : (
          <>
            {onChange ? <Button label="Change" disabled={panelOpen} onClick={onChange} /> : null}
            <Button label="Unlink" onClick={() => setConfirming(true)} />
          </>
        )}
      </div>
    </li>
  );
}

export function LinkedFleets({ view, onResult, reload }: { view: StationsView; onResult: (r: Result<unknown>) => void; reload: () => Promise<void> }) {
  // The link as it was when Change was pressed: one removed meanwhile is refused on Save, in the panel.
  const [editing, setEditing] = useState<{ link: FleetLink | null } | null>(null);
  const [unsure, setUnsure] = useState<string | null>(null);
  const all = [view.self, ...view.stations];
  const paired = view.stations.length > 0;
  const actions: Actions = { onResult, onUnsure: setUnsure, reload };
  const edit = (link: FleetLink | null) => (setUnsure(null), setEditing({ link }));

  return (
    <section>
      <h2 class="h2" id="linked-fleets">
        Linked fleets
      </h2>
      {view.links.length ? (
        <ul class="box devices" aria-labelledby="linked-fleets">
          {view.links.map((l) => (
            <LinkRow key={l.id} link={l} all={all} onChange={paired ? () => edit(l) : null} panelOpen={editing !== null} onStart={() => setUnsure(null)} {...actions} />
          ))}
        </ul>
      ) : paired ? (
        <p class="line">No fleets are linked.</p>
      ) : null}
      {unsure ? (
        <p class="note error-text" role="alert">
          {unsure}
        </p>
      ) : null}
      {editing ? (
        <LinkPanel key={editing.link?.id ?? ''} link={editing.link} all={all} links={view.links} onClose={() => setEditing(null)} {...actions} />
      ) : paired ? (
        <Button label="Link fleets" onClick={() => edit(null)} />
      ) : (
        <p class="line">Pair a station to link fleets.</p>
      )}
    </section>
  );
}
