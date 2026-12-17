import type { Ship } from './api';
import { agentRows } from './agents';
import { clockTime } from './chat';
import { CrewRoster } from './CrewRoster';

const Stamp = ({ at }: { at: string }) => (
  <time dateTime={at}>{clockTime(at) || at}</time>
);

/** The ship's crew roster, then its subagents, teammates and background tasks as plain rows. */
export function AgentsTab({ ship }: { ship: Ship }) {
  const rows = agentRows(ship);
  if (rows.length === 0) return <p class="agents-empty">No crew, subagents or background tasks yet</p>;
  const others = rows.filter((r) => !r.key.startsWith('boat:'));
  const boats = rows.flatMap((r) => ship.crew?.find((b) => r.key === `boat:${b.name}`) ?? []);
  return (
    <div class="agents-tab">
      {boats.length ? <CrewRoster crew={boats} /> : null}
      {others.length ? (
        <ul class="agents-list">
          {others.map((r) => (
            <li key={r.key} class={`agent-row ${r.state}`}>
              <span class="agent-kind">{r.kindLabel}</span>
              <span class="agent-name">{r.name}</span>
              {r.type ? <span class="agent-type">{r.type}</span> : null}
              <span class="agent-state">{r.state === 'running' ? 'running' : 'finished'}</span>
              {r.start ? (
                <span class="agent-times">
                  <Stamp at={r.start} />
                  {r.end ? (
                    <>
                      {' to '}
                      <Stamp at={r.end} />
                    </>
                  ) : null}
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
