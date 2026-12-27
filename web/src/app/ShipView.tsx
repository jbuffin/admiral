import { useEffect, useRef, useState } from 'preact/hooks';
import { probeShipList, type CrewBoat, type Ship } from './api';
import { isRunning, runningFor } from './shipList';
import { useNow } from './useNow';
import { ShipOrder, ShipRepo, webUrl } from './ShipOrder';
import { followConversation, type Conversation } from './conversation';
import { cardFor } from './answerCard';
import { ConversationView } from './ConversationView';
import { CrewTerminalWaits } from './TerminalWaiting';
import { hasConversationAdapter } from './conversationGate';
import { ShipInboxCue, ShipInboxRail } from './ShipInboxRail';
import { DraftingLine } from './DraftingLine';
import { Composer, InterruptButton, useComposer, type Target } from './Composer';
import { boatBoxState, chipState, flotilla } from './flotilla';
import { AccessStrip } from './AccessStrip';
import { Flag } from './Flag';
import { harnessName } from './harnessName';
import { Icon } from './Icon';
import { AutoMergeRow, PRTab } from './ShipPRs';
import { AgentsTab } from './AgentsTab';
import { runningAgents } from './agents';
import { openCount, prSummary } from './prTab';
import { LostBadge, ReadyToMerge } from './StatusGlyph';
import { useSeenOnLeave } from './seen';
import { autoMergeInHead, NO_RESUME_NOTE, prLabel, reviews } from './moored';
import { usageRow, watchUsage, type ShipUsage } from './shipUsage';
import { boxState } from './messageBox';
import { handAction, handFailure, unsentNote } from './hand';
import { ShipHeadActions } from './ShipHeadActions';
import { lostGoneTitle, LostNotes } from './lostActions';
import { OpenInVSCodeNote, useEditors } from './OpenInVSCode';
import { useHideTabBar } from './tabBar';
import { fleetSearch } from './fleets';
import { crewFromSearch } from './peekLink';
import { go, loc, surfacePath } from './router';
import { offlineStation, probeRemoteShip, ships, shipsLink, shipsLoaded } from './shipsLink';
import { signedOut as signedOutSignal } from './session';
import { SURFACES } from './surfaces';
import { useBridgeTerminal } from '../useBridgeTerminal';
import { atSea } from '../crew';
import { KEYS, touchKeyboard } from '../keys';
import { bridgeSocketPath, shipKey, shipPath, type ShipAddress, canTellLocal, isLocal, localShip } from './shipAddress';
import { StationPill } from './StationPill';
import { SandboxWarning } from './SandboxWarning';
import { offlineDetail, offlineReason, relayReason } from './stations';
import { MooredPRs } from './MooredPRs';
import { reasonWords } from './inboxRow';
import { relativeTime } from './prSections';
import { GROUP_TITLES, type VisibleStatus } from './shipList';


const TABS = ['Conversation', 'Terminal', 'PR', 'Agents'] as const;
type Tab = (typeof TABS)[number];

const shipsSurface = SURFACES.find((s) => s.id === 'ships')!;
const back = () => go(surfacePath(shipsSurface), fleetSearch.value);

function BackLink({ label }: { label: string }) {
  return (
    <a
      class="back-link"
      href={surfacePath(shipsSurface) + fleetSearch.value}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        back();
      }}
    >
      {label}
    </a>
  );
}

function SessionTerminal({ ship, boat, remote }: { ship: Ship; boat?: CrewBoat; remote: boolean }) {
  const open = boat ? boat.status !== 'anchored' : atSea(ship);
  const { host, link, linkState, activity } = useBridgeTerminal({
    session: ship.session,
    crew: boat?.name,
    open,
    gone: () => {},
    path: bridgeSocketPath(ship, boat?.name),
    probe: () => (remote ? probeRemoteShip(ship, boat?.name) : probeShipList(boat?.name)),
    signedOut: () => {
      shipsLink.value = 'signed-out';
      signedOutSignal.value = true;
    },
  });
  const canType = open && linkState === 'open';
  const input = (data: string) => {
    activity.current();
    link.current?.send({ type: 'input', data });
  };
  return (
    <>
      <div class={linkState === 'reconnecting' ? 'term-body dim' : 'term-body'}>
        <div class="term-host" ref={host} />
      </div>
      {!open && (boat || ship.status === 'anchored') ? (
        <div class="term-keys">
          <span class="term-note">{boat ? 'This boat exited. This is its last screen.' : 'The harness exited. This is its last screen.'}</span>
        </div>
      ) : (
        open &&
        touchKeyboard() && (
          <div class="term-keys">
            {KEYS.map(([name, label, bytes]) => (
              <button key={name} type="button" class="term-key" aria-label={`Send ${name}`} disabled={!canType} onClick={() => input(bytes)}>
                {label}
              </button>
            ))}
          </div>
        )
      )}
    </>
  );
}

// A moored or lost ship has no session, so there is no bridge to join.
function TerminalTab({ ship, boat, remote }: { ship: Ship; boat?: CrewBoat; remote: boolean }) {
  if (ship.status === 'moored')
    return (
      <div class="term-keys">
        <span class="term-note">A moored ship has no session until it's woken.</span>
      </div>
    );
  if (ship.status === 'lost')
    return (
      <div class="term-keys">
        <span class="term-note">A lost ship has no session.</span>
      </div>
    );
  return <SessionTerminal ship={ship} boat={boat} remote={remote} />;
}

/** The ship's tokens and money, read on open, every USAGE_POLL_MS and when the page becomes visible again. */
export function UsageRow({ ship }: { ship: ShipAddress }) {
  const [usage, setUsage] = useState<ShipUsage | null>(null);
  const [open, setOpen] = useState(false);
  const who = shipKey(ship);
  const held = useRef(ship);
  held.current = ship;
  useEffect(() => {
    setUsage(null);
    return watchUsage(held.current, setUsage);
  }, [who]);
  const row = usageRow(usage);
  if (!row) return null;
  const figures = (
    <>
      {row.tokens ? <span class="ship-usage-tokens">{row.tokens.headline}</span> : null}
      {row.money ? (
        <span class="ship-usage-money">
          {row.money.text}
          {row.money.premium ? `, ${row.money.premium}` : ''}
          {row.money.incomplete ? ' (incomplete)' : ''}
        </span>
      ) : null}
      <span class="ship-usage-fresh">{row.fresh}</span>
    </>
  );
  if (!row.tokens)
    return (
      <div class="ship-usage" role="group" aria-label="Usage">
        <div class="ship-usage-line">{figures}</div>
      </div>
    );
  return (
    <div class="ship-usage" role="group" aria-label="Usage">
      <details onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}>
        <summary class="ship-usage-line">
          <span class={`fold-chevron${open ? ' open' : ''}`}>
            <Icon name="chevron" size={14} />
          </span>
          {figures}
        </summary>
        <dl>
          {row.tokens.classes.map((c) => (
            <div key={c.label}>
              <dt>{c.label}</dt>
              <dd>{c.value}</dd>
            </div>
          ))}
        </dl>
      </details>
    </div>
  );
}

/** One chip for the ship and one per boat. A boat's chip stays after it exits and says how it ended. */
export function Flotilla({ ship, picked, pick }: { ship: Ship; picked: string | null; pick: (crew: string | null) => void }) {
  const chips = flotilla(ship);
  const group = useRef<HTMLDivElement>(null);
  // The picked chip's "finished" or "error" word, which appears after the pick, must not sit cut off at the row's edge.
  useEffect(() => {
    group.current?.querySelector<HTMLElement>('[aria-checked=true]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [picked, chips.find((c) => c.crew === picked)?.state]);
  const move = (e: KeyboardEvent, i: number) => {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const next = chips[(i + step + chips.length) % chips.length];
    pick(next.crew);
    (e.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLElement>('[role=radio]')[chips.indexOf(next)]?.focus();
  };
  return (
    <div role="radiogroup" aria-label="Flotilla" class="flotilla" ref={group}>
      {chips.map((c, i) => {
        const harness = ship.crew.find((b) => b.name === c.crew)?.harness;
        return (
          <button key={c.crew ?? ''} type="button" role="radio" aria-checked={c.crew === picked} tabIndex={c.crew === picked ? 0 : -1} class={`chip ${c.state}`} onClick={() => pick(c.crew)} onKeyDown={(e) => move(e, i)}>
            {harness === undefined ? <Icon name="ships" size={16} /> : <Flag harness={harness} size="row" label={harnessName(harness)} />}
            <span class="chip-label">{c.label}</span>
            {c.crew !== null ? <span class="chip-name">{c.crew}</span> : null}
            {c.state === 'finished' ? <span class="chip-state">finished</span> : c.state === 'error' ? <span class="chip-state">error</span> : null}
          </button>
        );
      })}
    </div>
  );
}

/** A ship's conversation, or the picked boat's, followed while the caller stays mounted. */
export function useShipConversation(ship: Ship, boat: CrewBoat | undefined) {
  const [conv, setConv] = useState<Conversation>({ state: 'loading', items: [], more: false });
  const follow = useRef<ReturnType<typeof followConversation> | undefined>(undefined);
  const latest = useRef(ship);
  latest.current = ship;
  const boatName = boat?.name;
  const boatHasConversation = boat?.conversation ?? false;
  const moored = ship.status === 'moored';
  const lost = ship.status === 'lost';
  const who = shipKey(ship);
  useEffect(() => {
    setConv({ state: 'loading', items: [], more: false });
    if (boatName !== undefined && !boatHasConversation) {
      setConv({ state: 'none', items: [], more: false });
      follow.current = undefined;
      return;
    }
    // Only a running Claude, Codex or Copilot ship has a transcript still to come; a boat is followed once its transcript is recorded.
    const f = followConversation(latest.current, setConv, { crew: boatName, retryNone: () => boatName === undefined && hasConversationAdapter(latest.current.harness) && latest.current.status !== 'anchored' && latest.current.status !== 'moored' && latest.current.status !== 'lost' });
    follow.current = f;
    return f.stop;
  }, [who, boatName, boatHasConversation, moored, lost]);
  return { conv, loadOlder: () => void follow.current?.loadOlder() };
}

/** What the message box talks to: the picked boat, else the ship. */
export function targetFor(ship: Ship, boat: CrewBoat | undefined, conv: Conversation): Target {
  const { station, session } = ship;
  return boat
    ? { station, session, crew: boat.name, state: boatBoxState(boat), interruptible: boat.status === 'underway', hasConversation: (boat.conversation ?? false) && conv.state === 'ok', subject: 'This boat' }
    : { station, session, state: boxState(ship), interruptible: ship.status === 'underway', hasConversation: conv.state === 'ok' || (conv.state === 'none' && hasConversationAdapter(ship.harness)), subject: 'This ship', wake: ship.status === 'moored', mooredAt: ship.moored_at };
}

const OPEN_TAB: Record<string, Tab> = { terminal: 'Terminal', pr: 'PR', agents: 'Agents' };
const openTab = (tabs: readonly Tab[]): Tab => {
  const v = new URLSearchParams(loc.value.search).get('tab') ?? '';
  return Object.hasOwn(OPEN_TAB, v) && tabs.includes(OPEN_TAB[v]) ? OPEN_TAB[v] : 'Conversation';
};

// `remote` is another station's ship: what only its own station can do is left out.
function ShipTabs({ ship, title, phone, remote }: { ship: Ship; title: boolean; phone: boolean; remote: boolean }) {
  const hideTabBar = useHideTabBar(phone);
  const [tab, setTabNow] = useState<Tab>(() => openTab(TABS));
  const [crew, setCrewNow] = useState<string | null>(() => crewFromSearch(loc.value.search));
  // Boarding focuses the message box once: moving between tabs or boats afterwards is not a boarding.
  const moved = useRef(tab !== 'Conversation' || crew !== null);
  const setTab = (t: Tab) => {
    moved.current = true;
    setTabNow(t);
  };
  const setCrew = (c: string | null) => {
    moved.current = true;
    setCrewNow(c);
  };
  const editors = useEditors(!remote);
  // Read once at mount; dropping it keeps a remount from reopening Terminal.
  useEffect(() => {
    const q = new URLSearchParams(loc.value.search);
    if (!q.has('tab') && !q.has('crew')) return;
    q.delete('tab');
    q.delete('crew');
    const rest = q.toString();
    go(loc.value.path, rest ? `?${rest}` : '', true);
  }, []);
  // A boat that left the ship's list hands the view back to the ship.
  const boat = crew === null ? undefined : ship.crew.find((b) => b.name === crew);
  const boatName = boat?.name;
  // Forget a boat that left the crew, so a later boat of the same name does not take the view back.
  useEffect(() => {
    if (crew !== null && !boat) setCrew(null);
  }, [crew, boat]);
  const { conv, loadOlder } = useShipConversation(ship, boat);
  const target = targetFor(ship, boat, conv);
  const box = useComposer(target, conv);
  useSeenOnLeave(ship);
  const moored = ship.status === 'moored';
  const summary = prSummary(ship.prs, ship);
  const count = openCount(ship.prs);
  const running = runningAgents(ship);
  const Heading = title ? 'h1' : 'h2';
  const mooredCard = (
    <div class="convo-card">
      <p class="convo-card-title">{reviews(ship) ? 'Moored, waiting on the author' : 'Moored, waiting on review'}</p>
      <p class="line">Send a message or tap Wake to start the next round.</p>
    </div>
  );
  const anchored = boat ? chipState(boat) !== 'running' : ship.status === 'anchored' || ship.status === 'lost';
  return (
    <section class={`ship-view on-${tab.toLowerCase()}`}>
      <div class="ship-view-head">
        <BackLink label="Back" />
        <Heading>{ship.name}</Heading>
        <LostBadge ship={ship} />
        <StationPill ship={ship} />
        <ShipRepo ship={ship} />
        <ShipOrder ship={ship} />
        <RunningClock ship={ship} />
        {autoMergeInHead(ship, remote) ? <AutoMergeRow key={shipKey(ship)} ship={ship} compact reason={remote ? relayReason(ship.station) : undefined} say={tab !== 'Conversation'} /> : null}
        <ShipHeadActions ship={ship} editors={editors} phone={phone} wake={() => box.wake()} waking={box.waking} />
        {phone || remote ? null : <OpenInVSCodeNote ship={ship} editors={editors} />}
        <DraftingLine ship={ship} />
        {!moored && handAction(ship).show && ship.hand_refusal ? <p class="note hand-note">{ship.hand_refusal}</p> : null}
        {!moored && handFailure(ship) ? (
          <p class="note warn hand-note">{`Not handed to Commodore: ${handFailure(ship)}`}</p>
        ) : null}
        {!moored && unsentNote(ship) ? <p class="note warn hand-note">{unsentNote(ship)}</p> : null}
      </div>
      <UsageRow ship={ship} />
      <SandboxWarning ship={ship} />
      {ship.status === 'lost' ? (
        <div class="lost-notes">
          <LostNotes ship={ship} />
        </div>
      ) : null}
      {moored ? (
        <div class="moored-info">
          <p class="line">This ship is moored: its PRs are open and it has no session until it's woken.</p>
          <ReadyToMerge ship={ship} />
          {ship.no_resume ? <p class="msg-note">{NO_RESUME_NOTE}</p> : null}
          {tab !== 'Conversation' && box.error ? (
            <p class="alert" role="alert">
              {box.error}
            </p>
          ) : null}
        </div>
      ) : null}
      {summary ? (
        <button type="button" class="pr-summary" onClick={() => setTab('PR')}>
          <span class="sum-text">{summary}</span>
          <span class="sum-go">View PRs</span>
        </button>
      ) : null}
      {ship.crew.length > 0 ? <Flotilla ship={ship} picked={boatName ?? null} pick={setCrew} /> : null}
      <div class="view-tabs-row">
        <div role="tablist" class="view-tabs" aria-label={`${ship.name} views`}>
          {TABS.map((t) => (
            <button key={t} type="button" role="tab" id={`tab-${t}`} aria-selected={tab === t} aria-controls="view-panel" class="view-tab" onClick={() => setTab(t)}>
              {t}
              {t === 'PR' && count > 0 ? <span class="tab-count">{count}</span> : null}
              {t === 'Agents' && running > 0 ? <span class="tab-count">{running}</span> : null}
            </button>
          ))}
        </div>
        {target.interruptible ? <InterruptButton target={target} box={box} /> : null}
      </div>
      <div role="tabpanel" id="view-panel" aria-labelledby={`tab-${tab}`} class={`view-panel${tab === 'Terminal' ? ' terminal' : ''}`}>
        {tab === 'Conversation' ? (
          <>
            {boat ? (
              <AccessStrip boat={boat} />
            ) : ship.crew.some((b) => b.terminal) ? (
              <div class="crew-waits">
                <CrewTerminalWaits ship={ship} open={(name) => (setCrew(name), setTab('Terminal'))} />
              </div>
            ) : null}
            <div class="convo-area">
              {moored && !(conv.state === 'ok' && conv.items.length > 0) ? (
                mooredCard
              ) : (
                <ConversationView
                conv={conv}
                harness={boat ? boat.harness : ship.harness}
                card={cardFor(ship, boat, conv)}
                ship={ship}
                crew={boat?.name}
                anchored={anchored}
                working={boat ? boat.status === 'underway' : ship.status === 'underway'}
                noneTitle={boat ? 'No conversation for this boat' : undefined}
                goneTitle={lostGoneTitle(ship)}
                footer={moored ? mooredCard : undefined}
                openTerminal={() => setTab('Terminal')}
                loadOlder={loadOlder}
              />
              )}
            </div>
            <ShipInboxCue ship={ship} phone={phone} />
            <Composer target={target} box={box} interrupt={false} focus={!moved.current && !boat && !anchored && !moored && hasConversationAdapter(ship.harness)} primary onFocusChange={hideTabBar} />
          </>
        ) : tab === 'Terminal' ? (
          <TerminalTab ship={ship} boat={boat} remote={remote} />
        ) : tab === 'PR' ? (
          <PRTab ship={ship} />
        ) : (
          <AgentsTab ship={ship} />
        )}
      </div>
    </section>
  );
}

// Only what the ship list last said: anything more would have to reach the offline station.
function OfflineShip({ ship, title, gone }: { ship: Ship; title: boolean; gone: { seen?: string; reason?: string } }) {
  const now = useNow();
  const Heading = title ? 'h1' : 'h2';
  return (
    <section class="ship-view">
      <div class="ship-view-head">
        <BackLink label="Back" />
        <Heading>{ship.name}</Heading>
        <StationPill ship={ship} />
        <ShipRepo ship={ship} />
        <ShipOrder ship={ship} />
      </div>
      <div class="offline-info">
        <p class="offline-banner" role="status">{`${offlineReason(ship.station!)} · ${offlineDetail(gone)}`}</p>
        <p class="line">Last known: {GROUP_TITLES[ship.status as VisibleStatus] ?? 'Sailing off'}</p>
        {ship.prs?.length ? (
          <MooredPRs ship={ship} now={now} />
        ) : (
          ship.open_prs?.map((url) =>
            webUrl(url) ? (
              <a key={url} class="pr-link" href={url} target="_blank" rel="noreferrer">
                {prLabel(url)}
              </a>
            ) : (
              <span key={url}>{prLabel(url)}</span>
            ),
          )
        )}
        {ship.status === 'standing_by' && ship.stop_since ? <p class="line">{`Last stop: ${relativeTime(ship.stop_since, now)}`}</p> : null}
        {ship.status === 'needs_you' && ship.reason ? (
          <p class="line">
            {`Last Needs you: ${ship.terminal ? (ship.terminal.uncertain ? 'May be waiting in its terminal' : ship.terminal.permission ? 'Needs your approval in its terminal' : 'Waiting in its terminal') : ship.reason === 'crew' ? 'A crew boat is waiting on you' : reasonWords(ship.reason)}`}
            {ship.stop_since ? ` · ${relativeTime(ship.stop_since, now)}` : ''}
          </p>
        ) : null}
      </div>
    </section>
  );
}

/** One ship: Conversation, Terminal, PR and Agents. The view opens on Conversation, or on Terminal, PR or Agents when the URL says `?tab=terminal`, `?tab=pr` or `?tab=agents`. */
export function ShipView({ address, title, phone }: { address: ShipAddress; title: boolean; phone: boolean }) {
  const { station, session } = address;
  const ship = station ? ships.value.find((s) => s.station === station && s.session === session) : localShip(ships.value, session);
  // Until this station's ID is known, its own ship under a station route would be taken for another's.
  const unsure = !!ship && !isLocal(ship) && !canTellLocal(ships.value);
  if (!ship || unsure) {
    // The list or this station’s ID has not arrived yet, or the ship left: sailed off, dismissed or stopped.
    return (
      <main class="panel ship-gone">
        {!unsure && shipsLoaded.value && (station || canTellLocal(ships.value)) ? (
          <>
            <p class="convo-card-title">This ship is gone.</p>
            <BackLink label="Back" />
          </>
        ) : (
          <p class="line">Loading…</p>
        )}
      </main>
    );
  }
  const remote = !isLocal(ship);
  const gone = remote ? offlineStation(ship.station) : undefined;
  if (gone)
    return (
      <main class="panel ship-main-view">
        <OfflineShip ship={ship} title={title} gone={gone} />
      </main>
    );
  return (
    <main class="panel ship-main-view">
      <ShipTabs key={shipKey(address)} ship={ship} title={title} phone={phone} remote={remote} />
      <ShipInboxRail key={`rail-${shipKey(address)}`} ship={ship} phone={phone} />
    </main>
  );
}

function RunningClock({ ship }: { ship: Ship }) {
  const now = useNow();
  const time = isRunning(ship) ? runningFor(ship.launched, now) : '';
  if (!time) return null;
  return (
    <span class="ship-clock" title={`Running for ${time}`} aria-label={`Running for ${time}`}>
      {time}
    </span>
  );
}
