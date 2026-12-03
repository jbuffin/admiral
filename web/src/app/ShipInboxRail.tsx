import { useState } from 'preact/hooks';
import type { Ship } from './api';
import { fleetSearch } from './fleets';
import { useInboxQueue, usePeekEntry, useStacked } from './InboxPanel';
import { InboxRail } from './InboxRail';
import { shipKey, shipPath, type PeekTarget } from './shipAddress';

/** The ship's Inbox entries, and whether the bridge shows them: only while one is a question, folded or not. */
export function useShipRail(ship: Ship, phone: boolean) {
  const stacked = useStacked(phone);
  const inbox = useInboxQueue();
  const who = shipKey(ship);
  const entries = inbox.entries.filter((e) => e.type === 'item' && e.item && shipKey(e.item) === who);
  return { ...inbox, entries, shown: !stacked && entries.some((e) => e.item?.kind === 'question') };
}

export function ShipInboxRail({ ship, phone }: { ship: Ship; phone: boolean }) {
  const rail = useShipRail(ship, phone);
  return rail.shown ? <BridgeRail ship={ship} rail={rail} /> : null;
}

// Its own component so the open item is forgotten when the rail leaves.
function BridgeRail({ ship, rail: { queue, entries, now, rerender } }: { ship: Ship; rail: ReturnType<typeof useShipRail> }) {
  const [target, setTarget] = useState<PeekTarget | null>(null);
  const leave = () => setTarget(null);
  const peek = usePeekEntry(target, entries, queue, rerender, leave);
  return (
    <InboxRail
      title={`Inbox · ${ship.name} · oldest first`}
      entries={entries}
      now={now}
      peek={peek}
      back={{ href: shipPath(ship) + fleetSearch.value, go: leave }}
      rowOpen={setTarget}
      onBridge
    />
  );
}
