import { Fragment, type ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { activeFleet, activeFleetAddress, activeFleetRef, fleetPaint, fleetSearch, fleetPending, fleetSources, loaded, shownSources } from './fleets';
import { useSubscribe } from './hooks/subscribe';
import { FleetSwitcher } from './FleetSwitcher';
import { ThemeToggle } from './ThemeToggle';
import { Icon } from './Icon';
import { Preferences } from './Preferences';
import { SessionHostBanner } from './SessionHostBanner';
import { Sheet } from './Sheet';
import { groupShips, oneWorkRepo } from './shipList';
import { ShipStatusGroup } from './ShipStatusGroup';
import { useNow } from './useNow';
import { Button } from './Button';
import { LaunchForm } from './LaunchDialog';
import { forYouLinkText } from './orderDetail';
import { watchPresence } from './presence';
import { ToastRegion } from './ToastRegion';
import { fleetApi, fleetRef } from './fleetAddress';
import { offlineStation, ships, shipsLoaded } from './shipsLink';
import { ShellOverlays } from './ShellOverlays';
import { call, iconSrc, type Ship } from './api';
import { CrewPage } from './CrewPage';
import { MissionsPage } from './MissionsPage';
import { RoutinesPage } from './RoutinesPage';
import { StandingOrdersPage } from './StandingOrdersPage';
import { holdFire } from './holdFireLink';
import { holdFireBanner } from './routines';
import { campaignOf, crewOf, go, loc, missionOf, moduleOf, modulePath, routineCreating, routineOf, standingOrdersTab, surfaceOf } from './router';
import { resolveModule } from './modules';
import { ModulePage, ModuleSkeleton } from './ModulePage';
import { WaitingBadge } from './WaitingBadge';
import { InboxBadge } from './InboxBadge';
import { CampaignPage, CampaignsList, CampaignsNav } from './CampaignPage';
import { Link } from './NavLink';
import { ChatPanel } from './ChatPanel';
import { OfflineFleet } from './StationPill';
import { NeedsYouBadge, OrdersPanel, needsYouCount } from './OrdersScreen';
import { InboxPanel } from './InboxPanel';
import { watchAttention } from './attention';
import { watchPush } from './pushLink';
import { parseBuildStamp } from './buildCheck';
import { ShipView } from './ShipView';
import { tabBarHidden } from './tabBar';
import { CommodoreBadge } from './CommodoreBadge';
import { UpdateBadge } from './UpdateBadge';
import { emptyLine, moreItems, navItems, PHONE_TABS, SURFACES, surfaceById, type NavItem, type Surface } from './surfaces';
import { canTellLocal, shipAddressOf, shipPath, thisStation } from './shipAddress';
import { stationName, watchStations } from './stations';
import { useWatch } from './hooks/watch';

type ModuleItem = Extract<NavItem, { kind: 'module' }>;
interface ModuleView {
  station?: string;
  key: string;
  name: string;
  /** The route isn't settled yet: draw the skeleton and fetch nothing. */
  pending: boolean;
}

const PHONE_QUERY = '(max-width: 640px)';

function usePhone() {
  const [mq] = useState(() => matchMedia(PHONE_QUERY));
  const [phone, setPhone] = useState(mq.matches);
  useSubscribe(mq, 'change', () => setPhone(mq.matches));
  return phone;
}

function ModuleLink({ item, class: cls, size, onNavigate }: { item: ModuleItem; class: string; size: number; onNavigate?: () => void }) {
  const current = !surfaceOf(loc.value.path) && moduleOf(loc.value.path)?.key === item.key;
  const search = fleetSearch.value;
  const href = modulePath(item.key);
  // An offline station is asked for nothing, and an icon is a request too.
  const icon = offlineStation(item.station) ? '' : iconSrc(item.icon_url, item.station);
  return (
    <a
      class={cls}
      href={href + search}
      aria-current={current ? 'page' : undefined}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(href, search);
        onNavigate?.();
      }}
    >
      {icon ? <img src={icon} alt="" width={size} height={size} /> : <Icon name="orders" size={size} />}
      {item.name}
      <WaitingBadge count={item.waiting} />
    </a>
  );
}

function EmptyState({ surface, title, children }: { surface: Surface; title: boolean; children?: ComponentChildren }) {
  const fleet = activeFleet.value;
  return (
    <main class="panel">
      {title ? <h1>{surface.title}</h1> : null}
      <p class="line">{emptyLine(surface, loaded.value && !fleetPending.value, !!fleet)}</p>
      {surface.scoped && fleet ? (
        <p class="fleet-label">
          <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />
          {fleet.name}
        </p>
      ) : null}
      {children}
    </main>
  );
}

function ShipsPanel({ surface, title }: { surface: Surface; title: boolean }) {
  const now = useNow();
  const fleet = activeFleet.value;
  const groups = fleet ? groupShips(ships.value, fleet.key, fleet.station ?? thisStation.value) : [];
  const byRepo = !oneWorkRepo(groups.flatMap((g) => g.ships));
  const fleetKey = fleet?.key;
  // Fire and forget: the poller pushes the new chips over the ships socket.
  const shownRef = activeFleetRef.value;
  useEffect(() => {
    const address = activeFleetAddress.value;
    if (fleetKey && address) void call('POST', fleetApi(address, '/moored/refresh'));
  }, [fleetKey, shownRef]);
  const [launching, setLaunching] = useState(false);
  const lost = fleet?.unavailable;
  const launch = fleet && (fleet.docks.length > 0 || lost) ? (
    <Button variant="primary" class="launch-open" label="Launch" disabled={!!lost} onClick={() => setLaunching(true)} />
  ) : null;
  const form = launching && fleet && !lost ? <LaunchForm key={activeFleetRef.value} fleet={fleet} onClose={() => setLaunching(false)} onLaunched={(session, station) => go(shipPath({ station, session }), fleetSearch.value)} /> : null;
  const forYouText = forYouLinkText(needsYouCount());
  const forYouLink = forYouText ? (
    <a
      class="for-you-link"
      href={'/app/orders' + fleetSearch.value}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go('/app/orders', fleetSearch.value);
      }}
    >
      {forYouText}
    </a>
  ) : null;
  // Until this station's id is known a home fleet can't tell its own ships from another station's, so an empty list proves nothing.
  const sure = fleet?.station !== undefined || canTellLocal(ships.value);
  if (shipsLoaded.value && groups.length === 0 && sure) {
    return (
      <>
        <EmptyState surface={surface} title={title}>
          {lost ? <p class="line">{lost}</p> : null}
          {launch}
          {forYouLink}
        </EmptyState>
        {form}
      </>
    );
  }
  return (
    <>
      <main class="panel">
        <div class="panel-head">
          {title ? <h1>{surface.title}</h1> : null}
          {launch}
        </div>
        {fleet ? (
          <p class="fleet-label">
            <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />
            {fleet.name}
          </p>
        ) : null}
        {lost ? <p class="line">{lost}</p> : null}
        {forYouLink}
        {groups.map((g) => (
          <ShipStatusGroup key={g.status} group={g} bar={fleetPaint(fleet!).fill} now={now} byRepo={byRepo} />
        ))}
      </main>
      {form}
    </>
  );
}

function Panel({ surface, title, phone }: { surface: Surface; title: boolean; phone?: boolean }) {
  const ship = shipAddressOf(loc.value.path);
  if (ship) return <ShipView address={ship} title={title} phone={!!phone} />;
  if (surface.id === 'inbox') return <InboxPanel surface={surface} title={title} phone={!!phone} />;
  if (surface.id === 'chat') return <ChatPanel surface={surface} title={title} phone={!!phone} />;
  if (surface.id === 'ships') return <ShipsPanel surface={surface} title={title} />;
  if (surface.id === 'orders' && activeFleet.value) {
    return (
      <OfflineFleet name="Orders" title={title}>
        <OrdersPanel key={activeFleetRef.value} phone={!!phone} title={title} />
      </OfflineFleet>
    );
  }
  if (surface.id === 'campaigns') {
    const id = campaignOf(loc.value.path);
    return id ? (
      <OfflineFleet name="Campaigns" title={title}>
        <CampaignPage key={id} id={id} title={title} />
      </OfflineFleet>
    ) : activeFleet.value?.unavailable ? (
      <OfflineFleet name="Campaigns" title={title}>{null}</OfflineFleet>
    ) : (
      <CampaignsList phone={!!phone} title={title} />
    );
  }
  if (surface.id === 'routines') {
    const fleet = activeFleet.value;
    if (fleet && standingOrdersTab(loc.value.path)) return <StandingOrdersPage key={activeFleetRef.value} fleet={fleet} title={title} />;
    if (fleet) {
      return (
        <OfflineFleet name="Routines" title={title}>
          <RoutinesPage key={activeFleetRef.value} fleet={fleet} id={routineOf(loc.value.path)} creating={routineCreating(loc.value.path)} title={title} phone={!!phone} />
        </OfflineFleet>
      );
    }
  }
  if (surface.id === 'crew') {
    const fleet = activeFleet.value;
    if (fleet?.unavailable) return <OfflineFleet name="Crew" title={title}>{null}</OfflineFleet>;
    if (fleet) return <CrewPage key={activeFleetRef.value} fleet={fleet} name={crewOf(loc.value.path)} title={title} phone={!!phone} />;
  }
  if (surface.id === 'missions') {
    const fleet = activeFleet.value;
    if (fleet) return <MissionsPage key={activeFleetRef.value} fleet={fleet} name={missionOf(loc.value.path)} title={title} phone={!!phone} />;
  }
  return <EmptyState surface={surface} title={title} />;
}

function HoldFireBanner() {
  const fleet = activeFleet.value;
  const b = fleet && holdFire.value?.fleet === activeFleetRef.value ? holdFireBanner(holdFire.value.state, fleet.name, new Date(), fleet.station && stationName(fleet.station)) : null;
  if (!b) return null;
  return (
    <div class="holdfire-banner" role="status">
      <span>{b.text}</span>
      <Button
        label="Routines"
        href={'/app/routines' + fleetSearch.value}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go('/app/routines', fleetSearch.value);
        }}
      />
    </div>
  );
}

function Stage({ surface, mod, title, phone }: { surface: Surface; mod: ModuleView | null; title: boolean; phone?: boolean }) {
  return (
    <div class="stage">
      <SessionHostBanner />
      <HoldFireBanner />
      {mod ? (
        <OfflineFleet name={mod.name} title={title}>
          {mod.pending ? <ModuleSkeleton name={mod.name} title={title} phone={phone} /> : <ModulePage key={fleetRef({ station: mod.station, key: mod.key })} sourceKey={mod.key} station={mod.station} title={title} phone={phone} />}
        </OfflineFleet>
      ) : surface.id === 'preferences' ? <Preferences phone={!!phone} /> : <Panel surface={surface} title={title} phone={phone} />}
    </div>
  );
}

function MoreSheet({ onClose }: { onClose: () => void }) {
  return (
    <Sheet label="More" onClose={onClose}>
      {moreItems(fleetSources.value, activeFleetAddress.value).map((item) =>
        item.kind === 'module' ? (
          <ModuleLink key={`module:${item.key}`} item={item} class="menu-item" size={15} onNavigate={onClose} />
        ) : (
          <Link key={item.id} surface={surfaceById(item.id)} class="menu-item" onNavigate={onClose}>
            <Icon name={item.id} />
            {surfaceById(item.id).title}
          </Link>
        ),
      )}
    </Sheet>
  );
}

function PhoneShell({ surface, mod }: { surface: Surface; mod: ModuleView | null }) {
  const [more, setMore] = useState(false);
  const moreBtn = useRef<HTMLButtonElement>(null);
  const closeMore = () => {
    setMore(false);
    moreBtn.current?.focus();
  };
  return (
    <div class="shell phone">
      {/* A ship view's own head, with Back, stands in for this one. */}
      {shipAddressOf(loc.value.path) ? null : (
        <header class="phone-header">
          <FleetSwitcher sheet />
          <h1>{mod ? mod.name : surface.title}</h1>
        </header>
      )}
      <Stage surface={surface} mod={mod} title={false} phone />
      <nav class="tabbar" aria-label="Main" hidden={tabBarHidden.value}>
        {PHONE_TABS.map((id) => (
          <Link key={id} surface={surfaceById(id)} class="tab">
            <Icon name={id} size={20} />
            {surfaceById(id).title}
            {id === 'orders' ? <NeedsYouBadge /> : id === 'inbox' ? <InboxBadge /> : null}
          </Link>
        ))}
        <button ref={moreBtn} type="button" class="tab" aria-haspopup="dialog" aria-expanded={more} onClick={() => setMore(true)}>
          <Icon name="more" size={20} />
          More
        </button>
      </nav>
      {more ? <MoreSheet onClose={closeMore} /> : null}
    </div>
  );
}

export function Shell() {
  useEffect(() => watchPresence(), []);
  const phone = usePhone();
  useEffect(() => watchAttention(), []);
  useEffect(() => watchPush(), []);
  useWatch(watchStations);
  const known = surfaceOf(loc.value.path);
  const { list, loaded: listed } = shownSources.value;
  const route = known ? null : resolveModule(loc.value.path, list, listed);
  const pendingKey = moduleOf(loc.value.path)?.key ?? '';
  const mod: ModuleView | null = route?.state === 'open' ? { key: route.source.key, station: route.source.station, name: route.source.name, pending: false } : route?.state === 'pending' ? { key: pendingKey, name: list.find((s) => s.key === pendingKey)?.name || pendingKey, pending: true } : null;
  const surface = known ?? SURFACES[0];
  // An overlay, not a replacement: a blip must not unmount a Launch sheet with typed work in it.
  return (
    <>
      {phone ? <PhoneShell surface={surface} mod={mod} /> : <DesktopShell surface={surface} mod={mod} />}
      <ToastRegion />
      <ShellOverlays />
    </>
  );
}

const build = parseBuildStamp(document.querySelector('meta[name="admiral-build"]')?.getAttribute('content') ?? null);

function DesktopShell({ surface, mod }: { surface: Surface; mod: ModuleView | null }) {
  return (
    <div class="shell">
      <nav class="side" aria-label="Main">
        <FleetSwitcher sheet={false} />
        {navItems(fleetSources.value, activeFleetAddress.value).map((item) => {
          if (item.kind === 'module') return <ModuleLink key={`module:${item.key}`} item={item} class="nav-link" size={15} />;
          const s = surfaceById(item.id);
          return (
            <Fragment key={s.id}>
              {s.id === 'campaigns' ? (
                <CampaignsNav />
              ) : (
                <Link surface={s} class="nav-link">
                  <Icon name={s.id} />
                  {s.title}
                  {s.id === 'orders' ? <NeedsYouBadge /> : s.id === 'inbox' ? <InboxBadge /> : null}
                </Link>
              )}
            </Fragment>
          );
        })}
        <div class="side-foot">
          {/* Their own row, so a long badge never pushes the theme toggle off the version's line. */}
          <div class="side-badges">
            <UpdateBadge />
            <CommodoreBadge />
          </div>
          <div class="side-foot-row">
            {build ? <span class="side-version">{build.version}</span> : null}
            <ThemeToggle />
          </div>
        </div>
      </nav>
      <Stage surface={surface} mod={mod} title />
    </div>
  );
}
