import { useRef, useState } from 'preact/hooks';
import { fleetAddress, isLocalFleet, refOf } from './fleetAddress';
import { activeFleet, activeFleetRef, canOpenSettings, chooseFleet, fleetPaint, fleetPending, fleetSearch, listedFleets, loaded } from './fleets';
import { MenuItem } from './MoreMenu';
import { StationChip } from './StationPill';
import { offlineStation } from './shipsLink';
import { loadStations, needsUpdate, needsUpdateReason, offlineReason, onlyOn, stationName } from './stations';
import { isLocal } from './shipAddress';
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
  // The disabled fleet whose reason was asked for.
  const [why, setWhy] = useState('');
  const away = active && !isLocalFleet(fleetAddress(active)) ? active.station : undefined;

  const close = (refocus = true) => {
    setOpen(false);
    setSetup(false);
    setWhy('');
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
    go(fleetPath(refOf(active)), fleetSearch.value);
  };

  const items = (
    <>
      {listedFleets.value.map((f) => {
        const ref = refOf(f);
        const station = isLocal(f) ? undefined : f.station;
        const stale = station !== undefined && needsUpdate(station, 'openFleet');
        return (
          <div key={ref} role="none">
            <button
              type="button"
              role="menuitemradio"
              aria-checked={ref === activeFleetRef.value}
              aria-disabled={stale ? 'true' : undefined}
              class="menu-item"
              onClick={() => (stale ? setWhy(ref) : pick(ref))}
            >
              <Dot fleet={f} />
              <span class="menu-name">{f.name}</span>
              {station ? <StationChip station={station} /> : null}
            </button>
            {stale && why === ref ? (
              <p role="tooltip" class="menu-tip">
                {needsUpdateReason(stationName(station))}
              </p>
            ) : null}
          </div>
        );
      })}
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
        <MenuItem
          icon={<Icon name="preferences" size={14} />}
          label={`${active.name} fleet settings`}
          onSelect={openSettings}
          disabled={!canOpenSettings(fleetAddress(active))}
          reason={away ? (offlineStation(away) ? offlineReason(away) : needsUpdate(away, 'openFleet') ? needsUpdateReason(stationName(away)) : onlyOn(away)) : undefined}
        />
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
        onClick={() => {
          if (!open) void loadStations();
          setOpen(!open);
        }}
      >
        {active ? <Dot fleet={active} /> : null}
        <span class="switcher-name">{active ? active.name : loaded.value && !fleetPending.value ? 'No fleets' : '\u00a0'}</span>
        {away ? <StationChip station={away} /> : null}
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
