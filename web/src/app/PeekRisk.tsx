import { useEffect, useRef, useState } from 'preact/hooks';
import { call, type HeldResult } from './api';
import { Actions, Button } from './Button';
import type { Entry, InboxItem } from './inbox';
import { REMOVED_FOLD } from './itemActions';
import { type Acting, itemKey } from './PeekItem';
import { pinnedPeek } from './riskPin';
import { RiskSheet, riskStation } from './RiskSheet';
import { inboxItems } from './shipsLink';

// The inbox socket carries this Admiral's items and every paired station's; a local refetch replaces only the local ones.
async function refetchInbox() {
  const r = await call<{ items: InboxItem[] }>('GET', '/inbox');
  if (r.ok) inboxItems.value = [...(r.data.items ?? []), ...inboxItems.value.filter((i) => i.station)];
}

/** A launch refused for unaccepted risks: Accept… opens the sheet, Dismiss closes the item and drops the launches it held. */
export function RiskUnacceptedBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const [open, setOpen] = useState(false);
  const stale = useRef(false);
  const risk = entry.item?.risk_unaccepted;
  // A Peek that goes while its sheet is open (Back, a route change) must not leave the next one with this item's id pinned.
  useEffect(
    () => () => {
      if (pinnedPeek.value === entry.key) pinnedPeek.value = '';
    },
    [entry.key],
  );
  if (!risk) return null;
  // The item closes once the held launches are settled; the pin keeps this row mounted so the results stay up until the sheet closes.
  const onAccepted = async (held?: HeldResult[]) => {
    if (held?.length) stale.current = true;
    else await refetchInbox();
  };
  const openSheet = () => {
    pinnedPeek.value = entry.key;
    setOpen(true);
  };
  const onClose = () => {
    if (pinnedPeek.value === entry.key) pinnedPeek.value = '';
    setOpen(false);
    if (stale.current) {
      stale.current = false;
      void refetchInbox();
    }
  };
  return (
    <div class="routine-proposal">
      <p class="line">{entry.item?.body}</p>
      <Actions class="peek-actions">
        <Button label="Accept…" variant="primary" pending={itemKey(entry, 'accept')} disabled={acting.locked} onClick={openSheet} />
        <Button label="Dismiss" pending={itemKey(entry, 'remove')} disabled={acting.locked} onClick={() => acting.run('remove', undefined, () => REMOVED_FOLD)} />
      </Actions>
      {open ? (
        <RiskSheet
          refusal={{ fleet: risk.fleet, harness: risk.harness, platform: risk.platform }}
          fleetName={entry.item?.fleet_name ?? entry.fleet?.name}
          what={risk.what}
          inbox={{ at: risk.at, held: risk.held, held_more: risk.held_more, waiting: risk.waiting, not_retried: risk.not_retried }}
          stationName={riskStation(entry)}
          onAccepted={onAccepted}
          onClose={onClose}
        />
      ) : null}
    </div>
  );
}
