import { Button } from './Button';
import type { FleetAddress } from './fleetAddress';
import { checkKey, checking, recheck } from './capabilities';
import { harnessName } from './harnessName';

/**
 * One line saying which capability a feature lacks on which harness, with a way to check again.
 * `reason` replaces the line when the server already worded it, and `id` names it for aria-describedby.
 * `settled` drops the button for a platform limit no re-check can lift.
 */
export function MissingCapability({ fleet, harness, capability, reason, id, settled }: {
  fleet: FleetAddress;
  harness: string;
  capability?: string;
  reason?: string;
  id?: string;
  settled?: boolean;
}) {
  const busy = !!checking.value[checkKey(fleet, harness)];
  const name = harnessName(harness);
  return (
    <p class="missing" role="note">
      <span id={id}>
        {reason ?? (
          <>
            <strong>{capability}</strong> failed on {name}.
          </>
        )}
      </span>
      {settled ? null : (
        <Button label={`Check again ${capability ? `${capability} on ` : ''}${name}`} busy={busy} onClick={() => void recheck(fleet, harness)}>
          Check again
        </Button>
      )}
    </p>
  );
}
