import type { ComponentChildren } from 'preact';
import { OnlyThere } from './OnlyThere';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { FindingsSheet } from './FindingsSheet';
import { Icon } from './Icon';
import { activeFleet, canOpenSettings, configRead, fleetGone, fleetPaint, fleetSearch } from './fleets';
import { fleetAddress, fleetRef, type FleetAddress, isLocalFleet, refOf } from './fleetAddress';
import { probeChatSession, type Fleet, type Result } from './api';
import { computed } from '@preact/signals';
import { chatTerminalReason } from './stations';
import { ships, shipsLink } from './shipsLink';
import { OfflineLine } from './StationPill';
import { shipLinkSet, shipsOfLinkSet } from './shipLinkSet';
import { StatusGlyph } from './StatusGlyph';
import { GROUP_TITLES } from './shipList';
import { fetchLaunchState, launchCardView, promoteLaunch, stopShip, undoLaunch } from './launchCard';
import { useBridgeTerminal } from '../useBridgeTerminal';
import { KEYS, touchKeyboard } from '../keys';
import { commitmentCardView, launchLineView, needsTerminal, shipCardView, shipMessageView, shipTurnsView, messageStatus, questionEyebrow, resetLabel, threadOf, timedBubbles, youAnswered, type ThreadItem, type ThreadMessage } from './chat';
import { MessageTime } from './MessageTime';
import { useInboxQueue, usePeekEntry, useStacked } from './InboxPanel';
import { chatOrder, inboxOrder, toggleChatOrder } from './inboxOrder';
import { OrderToggle } from './OrderToggle';
import { InboxRail } from './InboxRail';
import { MuteRule } from './MuteRule';
import { ReviewerNoteView } from './ReviewerNoteView';
import { campaignPath, go, loc, chatMessageOf, chatSettingsPath, chatTerminalOf, chatTerminalPath } from './router';
import { safeHref } from './makeCampaign';
import { ContextView } from './ContextView';
import { MarkdownView } from './MarkdownView';
import { NeedCardView } from './NeedCards';
import { PeekQuestions } from './PeekQuestions';
import { useChat } from './useChat';
import { MessageField } from './Composer';
import { MenuItem, MoreMenu } from './MoreMenu';
import { isPending } from './busy';
import { useHideTabBar } from './tabBar';
import { workingLabel } from './turns';
import type { Surface } from './surfaces';
import { blankDraft } from '../questions';
import { chatBridgeSocketPath, chatPeekPath, chatPeekOf, shipKey, shipPath } from './shipAddress';

type Chat = ReturnType<typeof useChat>;

function QuestionCard({ item, chat }: { item: Extract<ThreadItem, { kind: 'question' }>; chat: Chat }) {
  const { card } = item;
  if (item.state === 'open') {
    const draft = chat.drafts[card.id] ?? blankDraft();
    return (
      <div class="convo-card chat-card">
        <p class="chat-card-eyebrow">{questionEyebrow(card.id)}</p>
        {card.context ? <ContextView src={card.context} class="line" /> : null}
        <PeekQuestions questions={card.question?.questions ?? []} draft={draft} edit={(fn) => chat.editDraft(card.id, fn)} onSend={(b) => void chat.answer(card.id, b)} />
      </div>
    );
  }
  return (
    <div class="convo-card chat-card quiet">
      <p class="convo-card-title">{card.title}</p>
      <p class="line">{item.answer ? youAnswered(item.answer) : item.kept !== undefined ? `You answered: ${item.kept}` : 'This question expired or was dismissed.'}</p>
    </div>
  );
}

function CommitmentCard({ item, fleet }: { item: Extract<ThreadItem, { kind: 'commitment' }>; fleet: FleetAddress }) {
  const v = commitmentCardView(item, fleet);
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">{v.eyebrow}</p>
      <MarkdownView src={v.text} class="line" />
      {v.childLabel ? <p class="line">{v.childLabel}</p> : null}
      {v.reason ? <MarkdownView src={v.reason} class="line" /> : null}
      {v.shipHref ? (
        <Button
          label={`Open ship ${item.card.ship}`}
          href={v.shipHref + fleetSearch.value}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            go(v.shipHref, fleetSearch.value);
          }}
        >
          {item.card.ship}
        </Button>
      ) : null}
      {v.settingsHref && canOpenSettings(fleet) ? (
        <Button
          label="Review in Preferences"
          href={v.settingsHref + fleetSearch.value}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            go(v.settingsHref, fleetSearch.value);
          }}
        />
      ) : null}
      {item.card.outcome === 'aged' && fleet.station && !canOpenSettings(fleet) ? <OnlyThere label="Review in Preferences" station={fleet.station} /> : null}
    </div>
  );
}

function CampaignDraftCardView({ item }: { item: Extract<ThreadItem, { kind: 'campaign_draft' }> }) {
  const { title, url, created, failed } = item.card;
  const href = created ? safeHref(url ?? '') : undefined;
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">{created ? 'Campaign created' : 'Draft thrown away'}</p>
      <p class="line">{title}</p>
      {href ? <Button label="Open the campaign issue" href={href} external /> : null}
      {failed ? <p class="line">{failed}</p> : null}
    </div>
  );
}

function FollowingCardView({ item }: { item: Extract<ThreadItem, { kind: 'following' }> }) {
  const href = campaignPath(item.card.campaign_id);
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">Following</p>
      <p class="line">{item.card.title}</p>
      <Button
        label="Open the campaign"
        href={href + fleetSearch.value}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(href, fleetSearch.value);
        }}
      />
    </div>
  );
}

function ShipCardView({ item, station }: { item: Extract<ThreadItem, { kind: 'ship' }>; station?: string }) {
  const v = shipCardView(item, ships.value, station);
  const [showFindings, setShowFindings] = useState(false);
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">{v.eyebrow}</p>
      <p class="line">{v.result}</p>
      {v.shipHref ? (
        <Button
          label={`Open ship ${v.name}`}
          href={v.shipHref + fleetSearch.value}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            go(v.shipHref, fleetSearch.value);
          }}
        >
          {v.name}
        </Button>
      ) : (
        <p class="line">{v.name}</p>
      )}
      {v.title ? <p class="line">{v.title}</p> : null}
      {v.branch ? <p class="line"><code>{v.branch}</code></p> : null}
      {v.prs.map((p) => (p.href ? <Button key={p.url} label={p.label} href={p.href} external /> : <p key={p.url} class="line">{p.url}</p>))}
      {v.findings ? <Button label="Findings" onClick={() => setShowFindings(true)} /> : null}
      {showFindings ? <FindingsSheet ship={{ station, session: item.card.ship }} firstLaunched={item.card.first_launched} onClose={() => setShowFindings(false)} /> : null}
    </div>
  );
}

/** A ship's name, linking to its page while there is one to open. */
function ShipName({ name, shipHref }: { name: string; shipHref: string }) {
  if (!shipHref) return <span class="launch-name">{name}</span>;
  return (
    <Button
      variant="link"
      class="launch-name"
      label={`Open ship ${name}`}
      href={shipHref + fleetSearch.value}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(shipHref, fleetSearch.value);
      }}
    >
      {name}
    </Button>
  );
}

// The words are the ship's, so this is a card and never a bubble of the engineer or AdmiralBot.
function ShipMessageView({ item, station }: { item: Extract<ThreadItem, { kind: 'ship_message' }>; station?: string }) {
  const v = shipMessageView(item, ships.value, station);
  return (
    <div class="convo-card chat-card ship-message" data-message-id={item.id}>
      <div class="ship-message-head">
        <span class="chat-card-eyebrow">Ship message</span>
        <ShipName name={v.name} shipHref={v.shipHref} />
      </div>
      <MarkdownView src={item.text} variant="restricted" />
    </div>
  );
}

function AdmiralBotMessageView({ item, station }: { item: Extract<ThreadItem, { kind: 'admiralbot_message' }>; station?: string }) {
  const v = shipMessageView(item, ships.value, station);
  return (
    <div class="convo-card chat-card ship-message" data-message-id={item.id}>
      <div class="ship-message-head">
        <span class="chat-card-eyebrow">Sent to</span>
        <ShipName name={v.name} shipHref={v.shipHref} />
        <span class="chat-card-eyebrow">{messageStatus(item.card)}</span>
      </div>
      <MarkdownView src={item.text} variant="restricted" />
    </div>
  );
}

function LaunchLineView({ item, station }: { item: Extract<ThreadItem, { kind: 'launch_line' }>; station?: string }) {
  const v = launchLineView(item, ships.value, station);
  const [open, setOpen] = useState(false);
  return (
    <div class="convo-card chat-card launch-line">
      <div class="launch-row">
        <span class="chat-card-eyebrow launch-sentence">{v.sentence}</span>
        <ShipName name={v.name} shipHref={v.shipHref} />
        {v.title ? <span class="launch-title">{v.title}</span> : null}
        {v.text ? (
          <button type="button" class="tool-head" aria-expanded={open} onClick={() => setOpen(!open)}>
            <span class={`fold-chevron${open ? ' open' : ''}`}>
              <Icon name="chevron" size={14} />
            </span>
            Launch text
          </button>
        ) : null}
      </div>
      {v.text && open ? <p class="line launch-text">{v.text}</p> : null}
    </div>
  );
}

function ShipTurnsView({ item, station, flash }: { item: Extract<ThreadItem, { kind: 'ship_turns' }>; station?: string; flash: boolean }) {
  const v = shipTurnsView(item, ships.value, station);
  return (
    <div class={`convo-card chat-card launch-line${v.quiet ? ' quiet' : ''}${flash ? ' flash' : ''}`} data-message-id={item.id}>
      <div class="launch-row">
        <ShipName name={v.name} shipHref={v.shipHref} />
        {v.needsYou ? (
          <span class="launch-sentence group-needs_you">
            <StatusGlyph status="needs_you" />
            {GROUP_TITLES.needs_you}
          </span>
        ) : null}
        <span class="launch-title">
          {[v.words, v.nudged].filter(Boolean).join(' · ')}
          {v.tail ? (
            <>
              {v.words || v.nudged ? ' · ' : ''}
              <MarkdownView variant="approval" tag="span" class="need-tail" copy={false} src={v.tail} />
            </>
          ) : null}
        </span>
      </div>
    </div>
  );
}

function EventCardView({ item, fleet }: { item: Extract<ThreadItem, { kind: 'event' }>; fleet: FleetAddress }) {
  const c = item.card;
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">
        {c.routine_name ?? 'Routine'} · Untrusted
      </p>
      <p class="line">{item.text}</p>
      {c.sender ? <p class="line">From {c.sender}</p> : null}
      {c.tier ? <p class="line">Tier {c.tier}</p> : null}
      <ReviewerNoteView r={c} />
      {c.link?.startsWith('https://') ? (
        <a href={c.link} target="_blank" rel="noopener noreferrer">
          {c.link} ↗
        </a>
      ) : null}
      <MuteRule target={{ fleet, routine: c.routine, sender: c.sender, dedupe_key: c.dedupe_key, mute_by: c.mute_by }} />
    </div>
  );
}

function LaunchCardView({ item, fleet }: { item: Extract<ThreadItem, { kind: 'launch' }>; fleet: FleetAddress }) {
  const ref = fleetRef(fleet);
  const { station } = fleet;
  const c = item.card;
  const [undone, setUndone] = useState(false);
  const [promotedShip, setPromotedShip] = useState('');
  const [confirming, setConfirming] = useState<'' | 'undo' | 'promote'>('');
  const [error, setError] = useState('');
  useEffect(() => {
    let live = true;
    void fetchLaunchState({ station: fleet.station, key: fleet.key }, c.routine, item.id).then((st) => {
      if (!live || !st) return;
      if (st.undone) setUndone(true);
      if (st.promotedShip) setPromotedShip(st.promotedShip);
    });
    return () => {
      live = false;
    };
  }, [fleet.station, fleet.key, c.routine, item.id]);
  const v = launchCardView(item, { ships: ships.value, station, undone, promotedShip });
  const shipHref = station ? shipPath({ station, session: c.ship }) : v.shipHref;
  const promotedHref = station && v.promotedShip ? shipPath({ station, session: v.promotedShip }) : v.promotedHref;
  const run = async <T,>(act: () => Promise<Result<T>>, then?: (data: T | null) => void) => {
    setError('');
    const r = await act();
    setError(r.ok ? '' : r.error);
    if (r.ok) then?.(r.data);
  };
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">{v.eyebrow}</p>
      <p class="line">{v.text}</p>
      {c.sender ? <p class="line">From {c.sender}</p> : null}
      {c.tier ? <p class="line">Tier {c.tier}</p> : null}
      {c.link?.startsWith('https://') ? (
        <a href={c.link} target="_blank" rel="noopener noreferrer">
          {c.link} ↗
        </a>
      ) : null}
      <p class="line">
        <a
          href={shipHref + fleetSearch.value}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            go(shipHref, fleetSearch.value);
          }}
        >
          {v.ship}
        </a>
        {v.status ? ` · ${v.status}` : ''}
      </p>
      {v.promotedShip ? (
        <p class="line">
          Promoted to{' '}
          <a
            href={promotedHref + fleetSearch.value}
            onClick={(e) => {
              if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              go(promotedHref, fleetSearch.value);
            }}
          >
            {v.promotedShip}
          </a>
        </p>
      ) : v.notice ? (
        <p class="line">{v.notice}</p>
      ) : null}
      {confirming ? (
        <div class="confirm" role="group" aria-label={confirming === 'undo' ? 'Undo' : 'Promote'}>
          <p class="line">{confirming === 'undo' ? v.undoConfirm : v.promoteConfirm}</p>
          <Actions class="confirm-actions">
          {confirming === 'undo' ? (
            <Button variant="danger" label="Confirm undo" pending={['launch', ref, c.routine, item.id, 'undo']} onClick={() => run(() => undoLaunch(fleet, c.routine, item.id), () => { setUndone(true); setConfirming(''); })} />
          ) : (
            <Button variant="danger" label="Confirm promote" pending={['launch', ref, c.routine, item.id, 'promote']} onClick={() => run(() => promoteLaunch(fleet, c.routine, item.id), (d) => { setPromotedShip(d?.promoted_ship ?? ''); setConfirming(''); })} />
          )}
          <Button label="Cancel" onClick={() => setConfirming('')} />
          </Actions>
        </div>
      ) : null}
      {error ? <p class="inbox-error" role="alert">{error}</p> : null}
      <Actions class="peek-actions">
        {v.actions.stop && !confirming ? <Button label="Stop" busyLabel="Stopping" pending={['ship', shipKey({ station, session: c.ship }), 'stop']} onClick={() => run(() => stopShip({ station, session: c.ship }))} /> : null}
        {v.actions.promote && !confirming ? <Button label="Promote" onClick={() => setConfirming('promote')} /> : null}
        {v.actions.undo && !confirming ? <Button label="Undo" onClick={() => setConfirming('undo')} /> : null}
        {v.actions.mute ? <MuteRule target={{ fleet, routine: c.routine, sender: c.sender, dedupe_key: c.dedupe_key, mute_by: c.mute_by }} /> : null}
      </Actions>
    </div>
  );
}

/** The text of a report, ship message or answer turn Admiral typed, closed until the engineer asks for it; plain text, never markdown. */
function ReportSent({ item, flash }: { item: ThreadMessage; flash: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <div class={flash ? 'report-sent flash' : 'report-sent'} data-message-id={item.id}>
      <Button label={item.text.startsWith('[Ship message: ') ? 'Ship message sent to AdmiralBot' : item.text.startsWith('[Answer: ') ? 'Answer sent to AdmiralBot' : 'Report sent to AdmiralBot'} expanded={open} onClick={() => setOpen(!open)} />
      {open ? <p class="report-text">{item.text}</p> : null}
    </div>
  );
}

// The server opens a reply under a need card with a header line the engineer never typed.
const NEED_HEADER = /^\[Need card: [^\n]*\]\n\n/;

// A report row is Admiral's own turn, not a bubble.
const bubbleOf = (i: ThreadItem | ThreadMessage) => (i.kind === 'message' && !i.report ? { sender: i.role, at: i.at } : null);

const replies = (thread: ThreadMessage[]) => {
  const timed = timedBubbles(thread, bubbleOf);
  return thread.map((m, n) => [m, timed[n]] as const);
};

function MessageView({ item, linkShips, fleet, flash, timed }: { item: ThreadMessage; linkShips: ReturnType<typeof shipsOfLinkSet>; fleet: string; flash: boolean; timed: boolean }) {
  const cls = flash ? ' flash' : '';
  if (item.report) return <ReportSent item={item} flash={flash} />;
  return item.role === 'user' ? (
    <div class={`msg user${cls}`} data-message-id={item.id}>
      <span class="msg-text">{item.text.replace(NEED_HEADER, '')}</span>
      {timed ? <MessageTime at={item.at} /> : null}
    </div>
  ) : (
    <div class={`msg assistant${cls}`} data-message-id={item.id}>
      <MarkdownView src={item.text} links={{ ships: linkShips, fleet, at: item.at, search: fleetSearch.value }} />
      {timed ? <MessageTime at={item.at} /> : null}
    </div>
  );
}

/** The id the entry holding a message is drawn under. */
const rowId = (items: ThreadItem[], id: string) => items.find((i) => i.kind === 'ship_turns' && i.members.some((m) => m.id === id))?.id ?? id;

/** Scrolls to the message a push or toast named once the thread has it, and lights it for a moment. It keeps looking as items render until the engineer scrolls off the bottom or the route changes; a message that has left the window leaves the chat at the bottom. */
function useFocusMessage(scroller: { current: HTMLDivElement | null }, pinned: { current: boolean }, focusId: string | null, items: ThreadItem[]) {
  const [flashId, setFlashId] = useState<string | null>(null);
  const done = useRef<string | null>(null);
  const started = useRef<string | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => {
    if (!focusId || items.length === 0 || done.current === focusId) return;
    if (started.current === focusId && !pinned.current) {
      done.current = focusId;
      return;
    }
    started.current = focusId;
    const id = rowId(items, focusId);
    const el = Array.from(scroller.current?.querySelectorAll('[data-message-id]') ?? []).find((e) => e.getAttribute('data-message-id') === id);
    if (!el) return;
    done.current = focusId;
    pinned.current = false;
    el.scrollIntoView({ block: 'center' });
    setFlashId(focusId);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setFlashId(null), 2500);
  }, [focusId, items]);
  useEffect(() => () => clearTimeout(timer.current), []);
  return flashId;
}

function Thread({ items, working, chat, fleet }: { items: ThreadItem[]; working: boolean; chat: Chat; fleet: FleetAddress }) {
  const ref = fleetRef(fleet);
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const target = chatMessageOf(loc.value.path);
  const flashId = useFocusMessage(scroller, pinned, target?.fleet === ref ? target.message : null, items);
  const linkSet = useMemo(() => computed(() => shipLinkSet(ships.value, ref)), [ref]).value;
  const linkShips = useMemo(() => shipsOfLinkSet(linkSet), [linkSet]);
  // A fold that grows is a new entry too, though the thread gets no longer.
  const entries = items.reduce((n, i) => n + (i.kind === 'ship_turns' ? i.members.length : 1), 0);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [entries, working]);
  // A fold that moves down takes its node with it, which blurs a focused link in it.
  const focused = scroller.current?.contains(document.activeElement) ? (document.activeElement as HTMLElement) : null;
  useLayoutEffect(() => {
    if (focused?.isConnected && document.activeElement === document.body) focused.focus({ preventScroll: true });
  });
  const timed = timedBubbles(items, bubbleOf);
  return (
    <div
      class="convo"
      ref={scroller}
      onScroll={(e) => {
        const el = e.currentTarget;
        pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
      }}
    >
      {items.length === 0 && !working ? <p class="line">No messages yet.</p> : null}
      {items.map((i, idx) =>
        i.kind === 'reset' || i.kind === 'interrupted' ? (
          <div key={i.id} class="compaction" role="separator">
            <span>{resetLabel(i.text, i.at)}</span>
          </div>
        ) : i.kind === 'stall' ? (
          <div key={i.id} class="convo-card chat-card" role="note">
            <span class="chat-card-eyebrow">Ship stalled</span>
            <p class="line">{i.text}</p>
          </div>
        ) : i.kind === 'question' ? (
          <QuestionCard key={i.id} item={i} chat={chat} />
        ) : i.kind === 'event' ? (
          <EventCardView key={i.id} item={i} fleet={fleet} />
        ) : i.kind === 'launch' ? (
          <LaunchCardView key={i.id} item={i} fleet={fleet} />
        ) : i.kind === 'commitment' ? (
          <CommitmentCard key={i.id} item={i} fleet={fleet} />
        ) : i.kind === 'launch_line' ? (
          <LaunchLineView key={i.id} item={i} station={fleet.station} />
        ) : i.kind === 'ship' && i.thread?.length ? (
          <div key={i.id} class="report-thread" data-thread={i.id}>
            <ShipCardView item={i} station={fleet.station} />
            {replies(i.thread).map(([m, timed]) => (
              <MessageView key={m.id} item={m} linkShips={linkShips} fleet={ref} flash={flashId === m.id} timed={timed} />
            ))}
          </div>
        ) : i.kind === 'ship_turns' ? (
          <ShipTurnsView key={i.id} item={i} station={fleet.station} flash={flashId !== null && rowId(items, flashId) === i.id} />
        ) : i.kind === 'admiralbot_message' ? (
          <AdmiralBotMessageView key={i.id} item={i} station={fleet.station} />
        ) : i.kind === 'ship_message' ? (
          <ShipMessageView key={i.id} item={i} station={fleet.station} />
        ) : i.kind === 'ship' ? (
          <ShipCardView key={i.id} item={i} station={fleet.station} />
        ) : i.kind === 'campaign_draft' ? (
          <CampaignDraftCardView key={i.id} item={i} />
        ) : i.kind === 'following' ? (
          <FollowingCardView key={i.id} item={i} />
        ) : i.kind === 'need' ? (
          <NeedCardView key={i.id} item={i} chat={chat} fleet={fleet} />
        ) : (
          <MessageView key={i.id} item={i} linkShips={linkShips} fleet={ref} flash={flashId === i.id} timed={timed[idx]} />
        ),
      )}
      {working ? <p class="working">{workingLabel([], Date.now())}</p> : null}
    </div>
  );
}

function ChatComposer({ chat, fleet, phone }: { chat: Chat; fleet: FleetAddress; phone: boolean }) {
  const hideTabBar = useHideTabBar(phone);
  const { text, setText, send, sending, error, snap, interrupt } = chat;
  const running = snap?.state === 'working' || snap?.state === 'waiting';
  return (
    <div class="msg-box">
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {running ? (
        <div class="msg-tools">
          <Button label="Interrupt" variant="quiet" disabled={sending} pending={['fleet', fleetRef(fleet), 'interrupt']} onClick={interrupt} />
        </div>
      ) : null}
      <MessageField label="Message AdmiralBot" placeholder="Ask AdmiralBot" text={text} setText={setText} send={() => void send()} disabled={false} canSend={!sending && text.trim() !== ''} primary onFocusChange={hideTabBar} />
    </div>
  );
}

const openTerminal = (fleet: FleetAddress) => go(chatTerminalPath(fleetRef(fleet)), fleetSearch.value);

function OpenTerminal({ fleet }: { fleet: FleetAddress }) {
  return <Button label="Open terminal" reason={chatTerminalReason(fleet.station)} onClick={() => openTerminal(fleet)} />;
}

/** The fleet's chat session through the bridge, in place of its conversation. */
function ChatTerminal({ fleet, head }: { fleet: FleetAddress; head: (buttons: ComponentChildren, items?: ComponentChildren, busy?: boolean) => ComponentChildren }) {
  const back = () => go('/app/chat', fleetSearch.value);
  const { host, link, linkState, activity } = useBridgeTerminal({
    session: `_chat-${fleet.key}`,
    open: true,
    gone: () => go('/app/chat', fleetSearch.value, true),
    path: chatBridgeSocketPath(fleet.station, fleet.key),
    probe: () => probeChatSession(fleet),
    signedOut: () => (shipsLink.value = 'signed-out'),
  });
  const canType = linkState === 'open';
  const input = (data: string) => {
    activity.current();
    link.current?.send({ type: 'input', data });
  };
  return (
    <>
      {head(<Button label="Back to chat" onClick={back} />, <MenuItem label="Back to chat" onSelect={back} />)}
      <section class={linkState === 'reconnecting' ? 'term-body dim' : 'term-body'}>
        <div class="term-host" ref={host} />
      </section>
      <div class="term-keys">
        {linkState === 'reconnecting' ? <span class="term-note">Reconnecting…</span> : null}
        {touchKeyboard()
          ? KEYS.map(([name, label, bytes]) => (
              <button key={name} type="button" class="term-key" aria-label={`Send ${name}`} disabled={!canType} onClick={() => input(bytes)}>
                {label}
              </button>
            ))
          : null}
      </div>
    </>
  );
}

function Conversation({ fleet, phone, head }: { fleet: FleetAddress; phone: boolean; head: (buttons: ComponentChildren, items?: ComponentChildren, busy?: boolean) => ComponentChildren }) {
  const chat = useChat(fleet);
  const ref = fleetRef(fleet);
  const { snap } = chat;
  const items = snap ? threadOf(snap) : [];
  return (
    <>
      {head(
        <>
          {snap?.running ? <OpenTerminal fleet={fleet} /> : null}
          <Button label="New chat" busy={chat.resetting} pending={['fleet', ref, 'new-chat']} onClick={() => chat.newChat()} />
        </>,
        <>
          {snap?.running ? (
            <MenuItem label="Open terminal" onSelect={() => openTerminal(fleet)} disabled={chatTerminalReason(fleet.station) !== undefined} reason={chatTerminalReason(fleet.station)} />
          ) : null}
          <MenuItem label="New chat" onSelect={() => chat.newChat()} />
        </>,
        chat.resetting || isPending(['fleet', ref, 'new-chat']),
      )}
      {snap?.error ? (
        <p class="msg-note">
          {snap.error} {snap.running && needsTerminal(snap) ? <OpenTerminal fleet={fleet} /> : null}
        </p>
      ) : null}
      {snap ? <Thread items={items} working={snap.state === 'working'} chat={chat} fleet={fleet} /> : <p class="line">Loading…</p>}
      <ChatComposer chat={chat} fleet={fleet} phone={phone} />
    </>
  );
}

/** The Inbox beside the chat; an item opened from it shows in Peek in its place, so the chat stays. */
function ChatRail({ fleet }: { fleet: Fleet }) {
  const { queue, now, rerender } = useInboxQueue();
  const groups = inboxOrder(queue.entries(), { answer: chatOrder.value, review: chatOrder.value });
  const entries = [...groups.answer, ...groups.review];
  const peek = chatPeekOf(loc.value.path);
  const search = fleetSearch.value;
  const chatHref = `/app/chat`;
  const leave = () => go(chatHref, search, true);
  const state = usePeekEntry(peek, entries, queue, rerender, leave);
  return (
    <InboxRail
      title="Inbox · All fleets"
      action={entries.length > 0 ? <OrderToggle label="Inbox" order={chatOrder.value} onClick={toggleChatOrder} /> : undefined}
      entries={entries}
      now={now}
      peek={state}
      back={{ href: chatHref + search, go: () => go(chatHref, search) }}
      rowHref={(t) => (t.item !== undefined ? chatPeekPath(refOf(fleet), t, t.item) : null)}
      empty="Nothing needs you."
    />
  );
}

function Off({ fleet }: { fleet: Fleet }) {
  const ref = refOf(fleet);
  const href = chatSettingsPath(ref) + fleetSearch.value;
  return (
    <div class="chat-off">
      {fleet.chat.off_reason ? <p class="line">{fleet.chat.off_reason}</p> : null}
      {canOpenSettings(fleetAddress(fleet)) && configRead(fleetAddress(fleet)) ? (
        <Button
          label="AdmiralBot settings"
          href={href}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            go(chatSettingsPath(ref), fleetSearch.value);
          }}
        />
      ) : (
        <OnlyThere label="AdmiralBot settings" station={fleet.station!} />
      )}
    </div>
  );
}

/** The Chat surface: the shown fleet's AdmiralBot, with the Inbox as a rail beside it when the width allows. */
export function ChatPanel({ surface, title, phone }: { surface: Surface; title: boolean; phone: boolean }) {
  const fleet = activeFleet.value;
  const stacked = useStacked(phone);
  const address = fleet && fleetAddress(fleet);
  const ref = address && fleetRef(address);
  const terminal = chatTerminalOf(loc.value.path);
  const ownTerminal = !!address && !chatTerminalReason(address.station) && terminal === ref;
  const stray = fleet !== null && terminal !== null && !ownTerminal;
  // A terminal path for another fleet, or another station's, shows this fleet's conversation, so the address says so.
  useEffect(() => {
    if (stray) go('/app/chat', fleetSearch.value, true);
  }, [stray]);
  if (!fleet || !address || !ref) return null;
  const Heading = title ? 'h1' : 'h2';
  const head = (buttons: ComponentChildren, items?: ComponentChildren, busy = false) => (
    <div class="chat-head">
      <Heading class="chat-title">
        <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />
        <span class="chat-title-text">AdmiralBot · {fleet.name} fleet</span>
      </Heading>
      <div class="chat-actions">{phone && items ? <MoreMenu busy={busy}>{() => items}</MoreMenu> : buttons}</div>
    </div>
  );
  return (
    <main class="panel chat-panel" aria-label={surface.title}>
      <div class="chat-main">
        {fleetGone.value ? (
          <>
            {head(null)}
            <OfflineLine />
          </>
        ) : fleet.chat.on && ownTerminal ? (
          <ChatTerminal key={ref} fleet={address} head={head} />
        ) : fleet.chat.on ? (
          <Conversation key={ref} fleet={address} phone={phone} head={head} />
        ) : (
          <>
            {head(null)}
            <Off fleet={fleet} />
          </>
        )}
      </div>
      {stacked ? null : <ChatRail fleet={fleet} />}
    </main>
  );
}
