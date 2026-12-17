import { useState } from 'preact/hooks';
import type { CrewBoat } from './api';
import { LaunchDetail, accessSummary, accessView, boatState, gaps } from './crewAccess';
import { Flag } from './Flag';
import { chipLabel } from './flotilla';
import { harnessName } from './harnessName';
import { Icon } from './Icon';
import { relativeTime } from './prSections';
import { useNow } from './useNow';

function BoatRow({ boat, now, open, toggle }: { boat: CrewBoat; now: number; open: boolean; toggle: () => void }) {
  const expandable = !!boat.launch_args?.length || gaps(boat).length > 0;
  const access = accessView(boat);
  const state = boatState(boat);
  const label = chipLabel(boat);
  const who = (
    <>
      <strong>{label}</strong>
      {boat.name !== label ? <span class="roster-sub">{boat.name}</span> : null}
    </>
  );
  // The roles are explicit because Safari drops table semantics once the rows are stacked on a phone.
  return (
    <>
      <tr role="row" class={`roster-row${access.flagged ? ' flagged' : ''}${expandable ? ' expandable' : ''}`} onClick={expandable ? toggle : undefined}>
        <td role="cell">
          {expandable ? (
            <button type="button" class="roster-who" aria-expanded={open}>
              <span class={`fold-chevron${open ? ' open' : ''}`}>
                <Icon name="chevron" size={14} />
              </span>
              <span>{who}</span>
            </button>
          ) : (
            <div class="roster-who">
              <span>{who}</span>
            </div>
          )}
        </td>
        <td role="cell">
          <span class="roster-harness">
            <Flag harness={boat.harness} size="row" />
            {harnessName(boat.harness)}
          </span>
        </td>
        <td role="cell">
          <span class={`roster-access${access.readOnly ? ' readonly' : ''}`}>{access.word}</span>
          <span class="roster-sub">{access.how}</span>
        </td>
        <td role="cell">
          <span class="roster-state">
            <span class={`roster-dot ${state.tone}`} />
            <span>{state.words}</span>
          </span>
          {boat.last_activity ? (
            <time class="roster-sub" dateTime={boat.last_activity}>
              {relativeTime(boat.last_activity, now)}
            </time>
          ) : null}
        </td>
      </tr>
      {open && expandable ? (
        <tr role="row" class="roster-detail">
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
  const warnings = crew.filter((b) => accessView(b).flagged).length;
  return (
    <div class="roster">
      <p class="roster-summary">
        {accessSummary(crew)}
        {warnings ? <span class="roster-pill">{`${warnings} flagged`}</span> : null}
      </p>
      <table role="table" class="roster-table" aria-label="Crew boats">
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
