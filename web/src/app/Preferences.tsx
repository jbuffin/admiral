import { useEffect } from 'preact/hooks';
import { activeFleet, fleetPaint, fleetSearch, fleets, loaded } from './fleets';
import { InstallPage } from './InstallPrompts';
import { allowRulesPath, capabilitiesPath, chatSettingsPath, fleetPath, githubPath, go, installPath, limitsPath, loc, notificationsPath, preferencesBare, preferencesFleet, preferencesPath, preferencesPage, remotePath, shipsSettingsPath, sourcesPath, stationsSettingsPath, usageAllPath, usagePath, type PreferencesPage } from './router';
import { ShipsPage } from './ShipsPage';
import { AllUsagePage, FleetUsagePage } from './UsagePage';
import { NotificationsPage } from './NotificationsPage';
import { RemoteAccess } from './RemoteAccessPage';
import { Stations } from './StationsPage';
import { ChatSettingsPage } from './ChatSettingsPage';
import { FleetPage } from './FleetPage';
import { HarnessCapabilities } from './HarnessCapabilities';
import { LimitsPage } from './LimitsPage';
import { AllowRulesPage } from './AllowRulesPage';
import { OrderSources } from './OrderSources';
import { GitHubPage, githubSource } from './GitHubPage';
import { needsSignIn } from './githubViews';
import type { Fleet } from './api';
import { fleetAddress, localFleet, type LocalFleet } from './fleetAddress';

const TITLES: Record<PreferencesPage, string> = { fleet: 'Fleet', admiralbot: 'AdmiralBot', github: 'GitHub', sources: 'Plugin sources', capabilities: 'Harness capabilities', usage: 'Usage', 'all-usage': 'Usage', ships: 'Ships', remote: 'Remote access', stations: 'Stations', install: 'Install app', notifications: 'Notifications', limits: 'Limits and quiet hours', 'allow-rules': 'Allow rules' };

// A fleet's settings are only this station's.
const isOwn = (f: Fleet & { station?: string }): f is Fleet & LocalFleet => localFleet(fleetAddress(f)) !== null;

function NavLink({ path, current, children, dot }: { path: string; current: boolean; children: string; dot?: { label: string } }) {
  const search = fleetSearch.value;
  return (
    <a
      class="nav-link"
      href={path + search}
      aria-current={current ? 'page' : undefined}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(path, search);
      }}
    >
      {children}
      {dot ? <span class="dot err" role="img" aria-label={dot.label} /> : null}
    </a>
  );
}

function PreferencesNav({ current, page }: { current: string; page: PreferencesPage }) {
  return (
    <nav class="prefs-nav" aria-label="Preferences">
      <div role="group" aria-labelledby="admiral-global-prefs">
        <div class="sec" id="admiral-global-prefs">
          Admiral · all fleets
        </div>
        <NavLink path={notificationsPath} current={page === 'notifications'}>
          Notifications
        </NavLink>
        <NavLink path={remotePath} current={page === 'remote'}>
          Remote access
        </NavLink>
        <NavLink path={stationsSettingsPath} current={page === 'stations'}>
          Stations
        </NavLink>
        <NavLink path={shipsSettingsPath} current={page === 'ships'}>
          Ships
        </NavLink>
        <NavLink path={usageAllPath} current={page === 'all-usage'}>
          Usage
        </NavLink>
        <NavLink path={installPath} current={page === 'install'}>
          Install app
        </NavLink>
      </div>
      {fleets.value.filter(isOwn).map((f) => (
        <div key={f.key} role="group" aria-labelledby={`prefs-${f.key}`}>
          <div class="sec" id={`prefs-${f.key}`}>
            <span class="dot" style={{ background: fleetPaint(f).fill }} aria-hidden="true" />
            {f.name} fleet
          </div>
          <NavLink path={fleetPath(f.key)} current={f.key === current && page === 'fleet'}>
            Fleet
          </NavLink>
          <NavLink path={chatSettingsPath(f.key)} current={f.key === current && page === 'admiralbot'}>
            AdmiralBot
          </NavLink>
          <NavLink path={githubPath(f.key)} current={f.key === current && page === 'github'} dot={needsSignIn(githubSource(f.key)) ? { label: 'not signed in' } : undefined}>
            GitHub
          </NavLink>
          <NavLink path={sourcesPath(f.key)} current={f.key === current && page === 'sources'}>
            Plugin sources
          </NavLink>
          <NavLink path={capabilitiesPath(f.key)} current={f.key === current && page === 'capabilities'}>
            Harness capabilities
          </NavLink>
          <NavLink path={usagePath(f.key)} current={f.key === current && page === 'usage'}>
            Usage
          </NavLink>
          <NavLink path={limitsPath(f.key)} current={f.key === current && page === 'limits'}>
            Limits and quiet hours
          </NavLink>
          <NavLink path={allowRulesPath(f.key)} current={f.key === current && page === 'allow-rules'}>
            Allow rules
          </NavLink>
        </div>
      ))}
    </nav>
  );
}

export function Preferences({ phone }: { phone: boolean }) {
  const key = preferencesFleet(loc.value.path);
  const fleet = fleets.value.filter(isOwn).find((f) => f.key === key);
  const page = preferencesPage(loc.value.path);

  // On a phone the bare path is the list; otherwise bare and unknown paths open the active fleet's sources, else Remote access; signals are read at run time because a render can see the config half-loaded.
  useEffect(() => {
    const open = activeFleet.value;
    if (!loaded.value || (phone && preferencesBare(loc.value.path)) || page === 'ships' || page === 'remote' || page === 'stations' || page === 'all-usage' || page === 'install' || page === 'notifications' || fleets.value.filter(isOwn).some((f) => f.key === key)) return;
    // Settings are this station's, so another station's active fleet opens this one's first.
    const own = open && isOwn(open) ? open : fleets.value.find(isOwn);
    go(own ? sourcesPath(own.key) : remotePath, fleetSearch.value, true);
  }, [loaded.value, fleets.value, key, page]);

  const list = phone && preferencesBare(loc.value.path);
  const Title = phone ? 'h2' : 'h1';
  return (
    <main class={`panel prefs${phone ? (list ? ' prefs-list' : ' prefs-open') : ''}`}>
      {!(phone && !list) && <PreferencesNav current={fleet?.key ?? ''} page={page} />}
      {!list && (
        <div class="prefs-page">
          {phone && (
            <a
              class="back-link"
              href={preferencesPath + fleetSearch.value}
              onClick={(e) => {
                if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                go(preferencesPath, fleetSearch.value);
              }}
            >
              Back to Preferences
            </a>
          )}
          {page === 'notifications' ? (
            <>
              <Title>{TITLES.notifications}</Title>
              <NotificationsPage />
            </>
          ) : page === 'remote' ? (
            <>
              <Title>{TITLES.remote}</Title>
              <p class="fleet-label">All fleets</p>
              <RemoteAccess />
            </>
          ) : page === 'stations' ? (
            <>
              <Title>{TITLES.stations}</Title>
              <p class="fleet-label">All stations</p>
              <Stations />
            </>
          ) : page === 'ships' ? (
            <>
              <Title>{TITLES.ships}</Title>
              <p class="fleet-label">All fleets</p>
              <ShipsPage />
            </>
          ) : page === 'all-usage' ? (
            <>
              <Title>{TITLES.usage}</Title>
              <p class="fleet-label">All fleets</p>
              <AllUsagePage phone={phone} />
            </>
          ) : page === 'install' ? (
            <>
              <Title>{TITLES.install}</Title>
              <p class="fleet-label">This device</p>
              <InstallPage />
            </>
          ) : fleet ? (
            <>
              <Title>{TITLES[page]}</Title>
              <p class="fleet-label">
                <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />
                {fleet.name} fleet
              </p>
              {page === 'fleet' ? <FleetPage key={fleet.key} fleet={fleet} /> : page === 'admiralbot' ? <ChatSettingsPage key={fleet.key} fleet={fleet} /> : page === 'usage' ? <FleetUsagePage key={fleet.key} fleet={fleet} phone={phone} /> : page === 'capabilities' ? <HarnessCapabilities key={fleet.key} fleet={fleet} /> : page === 'limits' ? <LimitsPage key={fleet.key} fleet={fleet} /> : page === 'allow-rules' ? <AllowRulesPage key={fleet.key} fleet={fleet} /> : page === 'github' ? <GitHubPage key={fleet.key} fleet={fleet} /> : <OrderSources key={fleet.key} fleet={fleet} />}
            </>
          ) : null}
        </div>
      )}
    </main>
  );
}
