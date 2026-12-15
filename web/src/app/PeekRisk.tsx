import { useState } from 'preact/hooks';
import { call } from './api';
import { Actions, Button } from './Button';
import type { Entry, InboxItem } from './inbox';
import { REMOVED_FOLD } from './itemActions';
import { type Acting, itemKey } from './PeekItem';
import { RiskSheet, riskStation } from './RiskSheet';
import { inboxItems } from './shipsLink';
import { itemApi } from './shipAddress';

// The inbox socket carries this Admiral's items and every paired station's; a local refetch replaces only the local ones.
async function refetchInbox() {
  const r = await call<{ items: InboxItem[] }>('GET', '/inbox');
  if (r.ok) inboxItems.value = [...(r.data.items ?? []), ...inboxItems.value.filter((i) => i.station)];
}

/** A launch refused for unaccepted risks: Accept… opens the sheet, Dismiss closes the item. */
export function RiskUnacceptedBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState('');
  const risk = entry.item?.risk_unaccepted;
  if (!risk) return null;
  const proposal = risk.proposal;
  const onAccepted = async () => {
    if (!proposal) return refetchInbox();
    const r = await call('POST', itemApi({ session: '_admiral', station: entry.station }, proposal, '/launch'));
    await refetchInbox();
    setOpen(false);
    if (!r.ok) setError(r.error);
  };
  return (
    <div class="routine-proposal">
      <p class="line">{entry.item?.body}</p>
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="peek-actions">
        <Button label="Accept…" variant="primary" pending={itemKey(entry, 'accept')} disabled={acting.locked} onClick={() => setOpen(true)} />
        <Button label="Dismiss" pending={itemKey(entry, 'remove')} disabled={acting.locked} onClick={() => acting.run('remove', undefined, () => REMOVED_FOLD)} />
      </Actions>
      {open ? (
        <RiskSheet
          refusal={{ fleet: risk.fleet, harness: risk.harness, platform: risk.platform }}
          fleetName={entry.item?.fleet_name ?? entry.fleet?.name}
          what={risk.what}
          inbox={{ at: risk.at, proposal }}
          stationName={riskStation(entry)}
          onAccepted={onAccepted}
          onClose={() => setOpen(false)}
        />
      ) : null}
    </div>
  );
}
