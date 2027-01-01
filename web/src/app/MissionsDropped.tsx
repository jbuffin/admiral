// The Missions page's dropped missions: the proposals a Drop or a Remove set aside, which only Restore saves.
import { useState } from 'preact/hooks';
import { call, relayBudget } from './api';
import { Button } from './Button';
import { markHidden } from './crewItems';
import type { FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { MissionEditor, type Draft, type Problem } from './MissionEditor';
import { missionsApi, readFields, type MissionFields } from './missions';
import { go } from './router';

export interface Dropped {
  id: string;
  name: string;
  ship: string;
  dropped: string;
  scope: string;
  repo: string;
  text: string;
  fields: MissionFields | null;
  problem: Problem | null;
}

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const shown = (text: string) => markHidden(text).text;

function readOne(raw: unknown): Dropped {
  const o = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const p = o.problem as { field?: unknown; message?: unknown } | null | undefined;
  return {
    id: str(o.id),
    name: str(o.name),
    ship: str(o.ship),
    dropped: str(o.dropped),
    scope: str(o.scope),
    repo: str(o.repo),
    text: str(o.text),
    fields: readFields(o.fields),
    problem: p ? { field: str(p.field), message: str(p.message) } : null,
  };
}

/** The list, or why it couldn't be loaded. A station too old to keep one has an empty list. */
export async function loadDropped(at: FleetAddress): Promise<Dropped[] | string> {
  const r = await call<{ dropped?: unknown }>('GET', missionsApi(at, '', '/dropped'), undefined, undefined, relayBudget(at));
  if (!r.ok) return at.station && r.status === 404 ? [] : r.error;
  return Array.isArray(r.data?.dropped) ? r.data.dropped.map(readOne).filter((d) => d.id) : [];
}

/** The day it was dropped, where the reader is. */
const day = (at: string) => {
  const t = new Date(at);
  if (Number.isNaN(t.getTime())) return '';
  const two = (n: number) => String(n).padStart(2, '0');
  return `${t.getFullYear()}-${two(t.getMonth() + 1)}-${two(t.getDate())}`;
};

// A query, so that a saved mission named dropped keeps its own page.
const droppedSearch = (id: string) => `${fleetSearch.value}${fleetSearch.value ? '&' : '?'}dropped=${encodeURIComponent(id)}`;

export function DroppedFailure({ error, retry }: { error: string; retry: () => unknown }) {
  return (
    <>
      <p class="alert" role="alert">
        Couldn't load dropped missions. {error}
      </p>
      <Button label="Try again" onClick={retry} />
    </>
  );
}

export function DroppedGroup({ dropped, selected }: { dropped: Dropped[]; selected: string | null }) {
  const [open, setOpen] = useState(false);
  if (dropped.length === 0) return null;
  return (
    <section class="crew-group" aria-labelledby="missions-dropped">
      <h2 id="missions-dropped" class="group-head">
        <Button local label="Dropped" class="crew-group" expanded={open} onClick={() => setOpen(!open)}>
          Dropped <span class="count">{dropped.length}</span>
        </Button>
      </h2>
      {open ? (
        <ul class="ship-list">
          {dropped.map((d) => (
            <li key={d.id} class="crew-item">
              <a
                class="crew-row"
                href={'/app/missions' + droppedSearch(d.id)}
                aria-current={d.id === selected ? 'page' : undefined}
                onClick={(e) => {
                  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                  e.preventDefault();
                  go('/app/missions', droppedSearch(d.id));
                }}
              >
                <span class="crew-main">
                  <span class="crew-name">{shown(d.name)}</span>
                  <span class="crew-pick">
                    {shown(d.ship)} · {day(d.dropped)}
                  </span>
                </span>
              </a>
            </li>
          ))}
        </ul>
      ) : null}
    </section>
  );
}

export function DroppedDetail({ dropped, at, restoring, setRestoring, onRestored }: { dropped: Dropped; at: FleetAddress; restoring: boolean; setRestoring: (open: boolean) => void; onRestored: (name: string) => Promise<void> }) {
  const text = markHidden(dropped.text);
  const save = (d: Draft) => call<{ name: string }>('POST', missionsApi(at, '', `/dropped/${encodeURIComponent(dropped.id)}/restore`), 'fields' in d ? d.fields : d, undefined, relayBudget(at));
  return (
    <article class="crew-detail">
      <header class="crew-head">
        <h2>{shown(dropped.name)}</h2>
        <span class="pill">dropped</span>
      </header>
      <p class="muted">
        From {shown(dropped.ship)}, dropped {day(dropped.dropped)}. {dropped.scope === 'repo' ? `Repo ${shown(dropped.repo)}` : 'Fleet'}.
      </p>
      <div class="crew-actions">
        <Button variant="primary" label="Restore" disabled={restoring} onClick={() => setRestoring(true)} />
      </div>
      {restoring ? (
        <MissionEditor
          label={`Restore ${shown(dropped.name)}`}
          initial={dropped.fields ? { fields: dropped.fields } : { text: dropped.text }}
          named
          proposed={dropped.text}
          refused={dropped.problem ? { problems: [{ field: dropped.problem.field, message: shown(dropped.problem.message) }], error: '' } : undefined}
          save={save}
          onSaved={onRestored}
          onCancel={() => setRestoring(false)}
        />
      ) : (
        <>
          {dropped.problem ? <p class="note error">{shown(dropped.problem.message)}</p> : null}
          {text.count > 0 ? <p class="note">This mission has {text.count} hidden characters, shown as ⟨U+…⟩.</p> : null}
          <pre class="inbox-pre inbox-definition">{text.text}</pre>
        </>
      )}
    </article>
  );
}
