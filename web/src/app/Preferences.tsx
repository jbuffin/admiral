import { useEffect, useState } from 'preact/hooks';
import { usePollUntil } from './hooks/poll';
import { activeFleet, fleetPaint, fleetSearch, fleets, loaded, loadRemoteConfig, remoteConfigs, remoteFleets } from './fleets';
import { Button } from './Button';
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
import { fleetAddress, fleetAddressOf, localFleet, refOf, type LocalFleet } from './fleetAddress';
import { onlyOn, stationName, stationsSettled } from './stations';

const TITLES: Record<PreferencesPage, string> = { fleet: 'Fleet', admiralbot: 'AdmiralBot', github: 'GitHub', sources: 'Plugin sources', capabilities: 'Harness capabilities', usage: 'Usage', 'all-usage': 'Usage', ships: 'Ships', remote: 'Remote access', stations: 'Stations', install: 'Install app', notifications: 'Notifications', limits: 'Limits and quiet hours', 'allow-rules': 'Allow rules' };

// A fleet's settings are only this station's.
const isOwn = (f: Fleet): f is Fleet & LocalFleet => localFleet(fleetAddress(f)) !== null;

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

// A page of another station's fleet that this build cannot open yet: shown, and says why on a tap.
function NavOnlyThere({ station, children }: { station: string; children: string }) {
  const [asked, setAsked] = useState(false);
  return (
    <>
      <a class="nav-link" role="link" tabIndex={0} aria-disabled="true" onClick={() => setAsked(true)} onKeyDown={(e) => (e.key === 'Enter' ? setAsked(true) : undefined)}>
        {children}
      </a>
      {asked ? (
        <span role="tooltip" class="menu-tip">
          {onlyOn(station)}
        </span>
      ) : null}
    </>
  );
}

// The fleet groups the nav lists: this station's, then the other station's fleet being shown.
function navFleets(ref: string | null): Fleet[] {
  const away = [activeFleet.value, remoteFleets.value.find((f) => refOf(f) === ref)].filter((f): f is NonNullable<typeof f> => !!f && !!f.station && !isOwn(f));
  return [...fleets.value.filter(isOwn), ...away.filter((f, i) => away.findIndex((x) => refOf(x) === refOf(f)) === i)];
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
      {navFleets(current).map((f) => {
        const ref = refOf(f);
        const own = isOwn(f);
        const here = ref === current;
        return (
          <div key={ref} role="group" aria-labelledby={`prefs-${ref}`}>
            <div class="sec" id={`prefs-${ref}`}>
              <span class="dot" style={{ background: fleetPaint(f).fill }} aria-hidden="true" />
              {f.name} fleet
            </div>
            <NavLink path={fleetPath(ref)} current={here && page === 'fleet'}>
              Fleet
            </NavLink>
            <NavLink path={chatSettingsPath(ref)} current={here && page === 'admiralbot'}>
              AdmiralBot
            </NavLink>
            {own ? (
              <NavLink path={githubPath(f.key)} current={here && page === 'github'} dot={needsSignIn(githubSource(f.key)) ? { label: 'not signed in' } : undefined}>
                GitHub
              </NavLink>
            ) : (
              <NavOnlyThere station={f.station!}>GitHub</NavOnlyThere>
            )}
            <NavLink path={sourcesPath(ref)} current={here && page === 'sources'}>
              Plugin sources
            </NavLink>
            {own ? (
              <>
                <NavLink path={capabilitiesPath(f.key)} current={here && page === 'capabilities'}>
                  Harness capabilities
                </NavLink>
              </>
            ) : (
              ['Harness capabilities'].map((label) => (
                <NavOnlyThere key={label} station={f.station!}>
                  {label}
                </NavOnlyThere>
              ))
            )}
            <NavLink path={usagePath(ref)} current={here && page === 'usage'}>
              Usage
            </NavLink>
            <NavLink path={limitsPath(ref)} current={here && page === 'limits'}>
              Limits and quiet hours
            </NavLink>
            <NavLink path={allowRulesPath(ref)} current={here && page === 'allow-rules'}>
              Allow rules
            </NavLink>
          </div>
        );
      })}
    </nav>
  );
}

export function Preferences({ phone }: { phone: boolean }) {
  const ref = preferencesFleet(loc.value.path);
  const address = ref ? fleetAddressOf(ref) : null;
  const station = address?.station;
  const page = preferencesPage(loc.value.path);
  // Another station's fleet shows only once that station has sent its config, so a Save never writes the listing's blanks over it.
  const away = station ? remoteFleets.value.find((f) => refOf(f) === ref) : undefined;
  const awayRead = !!station && !!remoteConfigs.value[station]?.some((f) => f.key === address!.key);
  const fleet = station ? (awayRead ? away : undefined) : fleets.value.filter(isOwn).find((f) => refOf(f) === ref);

  const awayListed = !!away;
  const [failure, setFailure] = useState<{ ref: string; text: string } | null>(null);
  const failed = failure?.ref === ref ? failure.text : null;
  usePollUntil(
    async () => {
      const why = await loadRemoteConfig(station!, true);
      if (why) setFailure({ ref: ref!, text: `Could not read ${stationName(station!)}'s settings (${why}).` });
      return true;
    },
    [station, ref],
    { everyMs: 0, active: !!station && awayListed && !awayRead && !failed },
  );

  // On a phone the bare path is the list; otherwise bare and unknown paths open the active fleet's sources, else Remote access; signals are read at run time because a render can see the config half-loaded.
  useEffect(() => {
    const open = activeFleet.value;
    if (!loaded.value || (phone && preferencesBare(loc.value.path)) || page === 'ships' || page === 'remote' || page === 'stations' || page === 'all-usage' || page === 'install' || page === 'notifications' || (address && (station ? !stationsSettled.value || away : fleets.value.filter(isOwn).some((f) => refOf(f) === ref)))) return;
    // Settings are this station's, so another station's active fleet opens this one's first.
    const own = open && isOwn(open) ? open : fleets.value.find(isOwn);
    go(own ? sourcesPath(own.key) : remotePath, fleetSearch.value, true);
  }, [loaded.value, fleets.value, ref, page, stationsSettled.value, awayListed]);

  const list = phone && preferencesBare(loc.value.path);
  const Title = phone ? 'h2' : 'h1';
  return (
    <main class={`panel prefs${phone ? (list ? ' prefs-list' : ' prefs-open') : ''}`}>
      {!(phone && !list) && <PreferencesNav current={fleet ? refOf(fleet) : (away ? refOf(away) : '')} page={page} />}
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
              {page === 'fleet' ? <FleetPage key={refOf(fleet)} fleet={fleet} /> : page === 'admiralbot' ? <ChatSettingsPage key={refOf(fleet)} fleet={fleet} /> : page === 'limits' ? <LimitsPage key={refOf(fleet)} fleet={fleet} /> : page === 'usage' ? <FleetUsagePage key={refOf(fleet)} fleet={fleetAddress(fleet)} phone={phone} /> : page === 'allow-rules' ? <AllowRulesPage key={refOf(fleet)} fleet={fleet} /> : page === 'sources' ? <OrderSources key={refOf(fleet)} fleet={fleet} /> : !isOwn(fleet) ? <p class="line">{onlyOn(fleet.station!)}.</p> : page === 'capabilities' ? <HarnessCapabilities key={fleet.key} fleet={fleet} /> : page === 'github' ? <GitHubPage key={fleet.key} fleet={fleet} /> : <OrderSources key={fleet.key} fleet={fleet} />}
            </>
          ) : away ? (
            <>
              <Title>{TITLES[page]}</Title>
              <p class="fleet-label">
                <span class="dot" style={{ background: fleetPaint(away).fill }} aria-hidden="true" />
                {away.name} fleet
              </p>
              {failed ? (
                <>
                  <p class="note error" role="alert">
                    {failed}
                  </p>
                  <Button
                    label="Retry"
                    onClick={() => setFailure(null)}
                  />
                </>
              ) : (
                <p class="line" role="status">
                  Loading {away.name}…
                </p>
              )}
            </>
          ) : null}
        </div>
      )}
    </main>
  );
}
