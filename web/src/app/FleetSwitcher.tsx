import { useRef, useState } from 'preact/hooks';
import { fleetAddress, fleetRef } from './fleetAddress';
import { activeFleet, activeFleetRef, chooseFleet, fleetPaint, fleetSearch, fleets, loaded } from './fleets';
import type { Fleet } from './api';
import { Icon } from './Icon';
import { fleetPath, go } from './router';
import { Sheet, useListKeys } from './Sheet';
import { useOutsidePress } from './useOutsidePress';

const LINE = 'The inbox and shared resources span fleets.';

function Dot({ fleet }: { fleet: Fleet }) {
  return <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />;
}

export function FleetSwitcher({ sheet }: { sheet: boolean }) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const active = activeFleet.value;
  const [setup, setSetup] = useState(false);

  const close = (refocus = true) => {
    setOpen(false);
    setSetup(false);
    if (refocus) trigger.current?.focus();
  };

  useListKeys(panel, open && !sheet, () => close());
  // The desktop menu has no backdrop: a tap anywhere else closes it.
  useOutsidePress(open && !sheet, [panel, trigger], () => close(false));

  const pick = (ref: string) => {
    chooseFleet(ref);
    close();
  };

  const openSettings = () => {
    if (!active) return;
    close(false);
    go(fleetPath(active.key), fleetSearch.value);
  };

  const items = (
    <>
      {fleets.value.map((f) => (
        <button
          key={fleetRef(fleetAddress(f))}
          type="button"
          role="menuitemradio"
          aria-checked={fleetRef(fleetAddress(f)) === activeFleetRef.value}
          class="menu-item"
          onClick={() => pick(fleetRef(fleetAddress(f)))}
        >
          <Dot fleet={f} />
          <span class="menu-name">{f.name}</span>
        </button>
      ))}
      <p class="menu-note">{LINE}</p>
      <button type="button" role="menuitem" class="menu-item" onClick={() => setSetup(true)}>
        <Icon name="plus" size={14} />
        <span class="menu-name">New fleet…</span>
      </button>
      {setup ? (
        <p class="menu-note" role="status">
          Run <code>admiral setup</code> in a terminal to add a fleet.
        </p>
      ) : null}
      {active ? (
        <button type="button" role="menuitem" class="menu-item" onClick={openSettings}>
          <Icon name="preferences" size={14} />
          <span class="menu-name">{active.name} fleet settings</span>
        </button>
      ) : null}
    </>
  );

  return (
    <div class={sheet ? 'switcher switcher-sheet' : 'switcher'}>
      <button
        ref={trigger}
        type="button"
        class="switcher-trigger"
        aria-haspopup={sheet ? 'dialog' : 'menu'}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {active ? <Dot fleet={active} /> : null}
        <span class="switcher-name">{active ? active.name : loaded.value ? 'No fleets' : ' '}</span>
        <Icon name="chevron" />
      </button>
      {open && !sheet ? (
        <div ref={panel} class="menu" role="menu" aria-label="Switch fleet">
          {items}
        </div>
      ) : null}
      {open && sheet ? (
        <Sheet label="Fleets" onClose={() => close()}>
          {items}
        </Sheet>
      ) : null}
    </div>
  );
}
