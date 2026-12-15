import { useCallback, useState } from 'preact/hooks';
import { fetchCommodoreStatus, type CommodoreDock } from './api';
import { CommodoreSheet, REFRESH_MS } from './CommodoreSheet';
import { usePollUntil } from './hooks/poll';
import { commodoreReady } from './launchForm';

/** Beside the build version: shown while a dock of this station has no Commodore, or an old one. */
export function CommodoreBadge() {
  const [docks, setDocks] = useState<CommodoreDock[] | null>(null);
  const [open, setOpen] = useState(false);
  const reload = useCallback(
    () =>
      fetchCommodoreStatus().then((d) => {
        if (d) setDocks(d);
      }),
    [],
  );
  usePollUntil(
    async (isLive) => {
      const d = await fetchCommodoreStatus();
      if (d && isLive()) setDocks(d);
    },
    [],
    { everyMs: REFRESH_MS },
  );
  // A dock with no executable here can never install Commodore, so it would keep the badge up for good.
  const usable = docks?.filter((d) => d.executable_found) ?? [];
  const label = usable.some((d) => d.state === 'missing') ? 'Commodore not installed' : usable.some((d) => !commodoreReady(d.state)) ? 'Commodore update' : null;
  return (
    <>
      {label ? (
        <button type="button" class="commodore-badge" onClick={() => setOpen(true)}>
          {label}
        </button>
      ) : null}
      {open ? <CommodoreSheet docks={usable} reload={reload} onClose={() => setOpen(false)} /> : null}
    </>
  );
}
