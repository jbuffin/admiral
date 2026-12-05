import { useState } from 'preact/hooks';
import { onlyOn } from './stations';

/** A control only the fleet's own station can use: shown disabled, saying why on a tap. */
export function OnlyThere({ label, station, class: cls = 'btn' }: { label: string; station: string; class?: string }) {
  const [asked, setAsked] = useState(false);
  return (
    <span class="only-there">
      <button type="button" class={cls} aria-disabled="true" onClick={() => setAsked(true)}>
        {label}
      </button>
      {asked ? (
        <span role="tooltip" class="menu-tip">
          {onlyOn(station)}
        </span>
      ) : null}
    </span>
  );
}
