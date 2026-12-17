import { useState } from 'preact/hooks';
import type { CrewBoat } from './api';
import { flagged } from './agents';
import { ACCESS, LaunchDetail, accessOf, boatState, gaps } from './crewAccess';
import { Flag } from './Flag';
import { chipLabel } from './flotilla';
import { harnessName } from './harnessName';
import { Icon } from './Icon';
import { relativeTime } from './prSections';
import { useNow } from './useNow';

function summary(crew: CrewBoat[]): string {
  const access = crew.map(accessOf);
  const writers = access.filter((a) => a === 'writer').length;
  const unknown = access.filter((a) => a === 'unknown').length;
  const parts = [`${crew.length} crew ${crew.length === 1 ? 'boat' : 'boats'}`, `${crew.length - writers - unknown} read-only`, `${writers} can write`];
  if (unknown) parts.push(`${unknown} unknown`);
  return parts.join(' · ');
}

function BoatRow({ boat, now, open, toggle }: { boat: CrewBoat; now: number; open: boolean; toggle: () => void }) {
  const expandable = !!boat.launch_args?.length || gaps(boat).length > 0;
  const warn = flagged(boat);
  const access = ACCESS[accessOf(boat)];
  const state = boatState(boat);
  const label = chipLabel(boat);
  const who = (
    <>
      <strong>{label}</strong>
      {boat.name !== label ? <span class="crew-sub">{boat.name}</span> : null}
    </>
  );
  // The roles are explicit because Safari drops table semantics once the rows are stacked on a phone.
  return (
    <>
      <tr role="row" class={`crew-row${warn ? ' flagged' : ''}${expandable ? ' expandable' : ''}`} onClick={expandable ? toggle : undefined}>
        <td role="cell">
          {expandable ? (
            <button type="button" class="crew-who" aria-expanded={open}>
              <span class={`fold-chevron${open ? ' open' : ''}`}>
                <Icon name="chevron" size={14} />
              </span>
              <span>{who}</span>
            </button>
          ) : (
            <div class="crew-who">
              <span>{who}</span>
            </div>
          )}
        </td>
        <td role="cell">
          <span class="crew-harness">
            <Flag harness={boat.harness} size="row" />
            {harnessName(boat.harness)}
          </span>
        </td>
        <td role="cell">
          <span class="crew-access">{access.word}</span>
          <span class="crew-sub">{warn ? `a ${boat.role} launched as a writer` : access.how}</span>
        </td>
        <td role="cell">
          <span class={`crew-dot ${state.tone}`} />
          {state.words}
          {boat.last_activity ? (
            <time class="crew-sub" dateTime={boat.last_activity}>
              {relativeTime(boat.last_activity, now)}
            </time>
          ) : null}
        </td>
      </tr>
      {open && expandable ? (
        <tr role="row" class="crew-detail">
          <td role="cell" colSpan={4}>
            <LaunchDetail boat={boat} />
          </td>
        </tr>
      ) : null}
    </>
  );
}

/** One row per crew boat: its harness, what it may write and how it is doing. */
export function CrewRoster({ crew }: { crew: CrewBoat[] }) {
  const [open, setOpen] = useState<string | null>(null);
  const now = useNow();
  const warnings = crew.filter(flagged).length;
  return (
    <div class="crew-roster">
      <p class="crew-summary">
        {summary(crew)}
        {warnings ? <span class="crew-pill">{`${warnings} flagged`}</span> : null}
      </p>
      <table role="table" class="crew-table" aria-label="Crew boats">
        <thead role="rowgroup">
          <tr role="row">
            {['Boat', 'Harness', 'Access', 'State'].map((h) => (
              <th key={h} role="columnheader" scope="col">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {crew.map((b) => (
            <BoatRow key={b.name} boat={b} now={now} open={open === b.name} toggle={() => setOpen(open === b.name ? null : b.name)} />
          ))}
        </tbody>
      </table>
    </div>
  );
}
