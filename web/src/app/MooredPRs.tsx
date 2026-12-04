import type { Ship } from './api';
import { prChips, prLabel, staleNote } from './moored';
import { webUrl } from './ShipOrder';

export function MooredPRs({ ship, now }: { ship: Ship; now: number }) {
  const note = staleNote(ship, now);
  return (
    <>
      {(ship.prs ?? []).map((pr) => (
        <span key={pr.url} class="ship-pr">
          {webUrl(pr.url) ? (
            <a class="pr-link" href={pr.url} target="_blank" rel="noreferrer">
              {prLabel(pr.url)}
            </a>
          ) : (
            <span>{prLabel(pr.url)}</span>
          )}
          {prChips(pr).map((c) => (
            <span key={c.text} class={`chip chip-${c.tone}`}>
              {c.text}
            </span>
          ))}
        </span>
      ))}
      {note ? <span class="ship-tail">{note}</span> : null}
    </>
  );
}
