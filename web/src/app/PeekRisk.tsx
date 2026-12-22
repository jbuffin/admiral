import { useRef, useState } from 'preact/hooks';
import { call, type HeldResult } from './api';
import { Actions, Button } from './Button';
import type { Entry, InboxItem } from './inbox';
import { REMOVED_FOLD } from './itemActions';
import { type Acting, itemKey } from './PeekItem';
import { pinnedPeek, useReleasePin } from './riskPin';
import { RiskSheet, riskStation } from './RiskSheet';
import { isLocal } from './shipAddress';
import { inboxItems } from './shipsLink';

// The inbox socket carries this Admiral's items and every paired station's; a local refetch replaces only the local ones.
// Another station's item is updated by its push, and /inbox never lists it.
async function refetchInbox(station?: string) {
  if (!isLocal({ station })) return;
  const r = await call<{ items: InboxItem[] }>('GET', '/inbox');
  if (r.ok) inboxItems.value = [...(r.data.items ?? []), ...inboxItems.value.filter((i) => i.station)];
}

/** A launch refused for unaccepted risks: Accept… opens the sheet, Dismiss closes the item and drops the launches it held. */
export function RiskUnacceptedBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const [open, setOpen] = useState(false);
  const stale = useRef(false);
  const risk = entry.item?.risk_unaccepted;
  useReleasePin(entry.key);
  if (!risk) return null;
  // The item closes once the held launches are settled; the pin keeps this row mounted so the results stay up until the sheet closes.
  const onAccepted = async (held?: HeldResult[]) => {
    if (held?.length) stale.current = true;
    else await refetchInbox(entry.station);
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
      void refetchInbox(entry.station);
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
          station={riskStation(entry)}
          onAccepted={onAccepted}
          onClose={onClose}
        />
      ) : null}
    </div>
  );
}
