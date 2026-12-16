import { CrewAccessPrototype } from './CrewAccessPrototype';
import { computed } from '@preact/signals';
import { useWatch } from './hooks/watch';
import { InstallSheet, installSheetOpen } from './InstallPrompts';
import { watchInboxViewed } from './inboxViewed';
import { PairScreen } from './PairScreen';
import { gateOf } from './pairing';
import { signedOut } from './session';
import { shipsLink } from './shipsLink';
import { Unreachable } from './Unreachable';

const gate = computed(() => (signedOut.value ? 'pair' : gateOf(shipsLink.value)));
// The phone's More sheet is left out: the Inbox still counts as on screen behind it.
const covered = computed(() => gate.value !== 'shell' || installSheetOpen.value);

/** What can cover the whole shell, and the watch that must know when something does. */
export function ShellOverlays() {
  useWatch(() => watchInboxViewed(covered));
  return (
    <>
      {import.meta.env.DEV && new URLSearchParams(location.search).has('variant') ? <CrewAccessPrototype /> : null}
      {gate.value === 'unreachable' ? <Unreachable /> : null}
      {gate.value === 'pair' ? <PairScreen /> : null}
      {shipsLink.value === 'open' ? <InstallSheet /> : null}
    </>
  );
}
