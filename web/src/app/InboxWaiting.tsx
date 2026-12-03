import { fleetSearch } from './fleets';
import { useInboxQueue } from './InboxPanel';
import { go } from './router';
import { peekPath, shipKey, type ShipAddress } from './shipAddress';

/** The row above a ship's chat box that says the ship waits on an Inbox item and links to it. */
export function InboxWaiting({ ship }: { ship: ShipAddress }) {
  const { entries } = useInboxQueue();
  const who = shipKey(ship);
  const open = entries.filter((e) => e.type === 'item' && e.folded === null && e.item && shipKey(e.item) === who);
  if (open.length === 0) return null;
  const first = open.reduce((a, b) => ((b.item?.created ?? '') < (a.item?.created ?? '') ? b : a));
  // Never spread `ship`: a whole ship record carries a `crew` list that peekPath would read as a boat.
  const href = peekPath({ station: ship.station, session: ship.session, item: first.id });
  const search = fleetSearch.value;
  return (
    <div class="inbox-waiting">
      <span class="inbox-waiting-text">
        {open.length > 1 ? `Waiting on ${open.length} Inbox items` : 'Waiting on the Inbox'}
        <span class="inbox-waiting-title"> · {first.item?.title}</span>
      </span>
      <a
        class="btn inbox-waiting-go"
        href={href + search}
        onClick={(ev) => {
          if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
          ev.preventDefault();
          go(href, search);
        }}
      >
        Go to Inbox
      </a>
    </div>
  );
}
