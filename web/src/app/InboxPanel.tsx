import { useEffect, useRef, useState } from 'preact/hooks';
import { refIn } from './fleetAddress';
import { fleetSearch, listedFleets } from './fleets';
import { syncSharedQueue, queueRev } from './attention';
import { sharedInboxQueue, type Entry, type InboxQueue } from './inbox';
import { call } from './api';
import { Button } from './Button';
import { isPending, runPending } from './busy';
import { offlineFactsOf, offlineLine } from './offlineLine';
import { Icon } from './Icon';
import { useSubscribe } from './hooks/subscribe';
import { InboxTitle } from './InboxTitle';
import { MarkdownView } from './MarkdownView';
import { isChatSession, Peek, peekKeys } from './Peek';
import { pinnedPeek } from './riskPin';
import { REMOVED_FOLD } from './itemActions';
import { bridgeSearch } from './peekLink';
import { keyAction, keyHint } from './peekKeys';
import { peekKey } from './peekLink';
import { entryAge, fleetLabel, rowShip, rowShipTitle, rowTitle, rowVerb, rowVia, stopWait, titleLines } from './inboxRow';
import { openShipTerminal, TerminalWaiting } from './TerminalWaiting';
import { go, loc, surfacePath } from './router';
import { inboxItems, inboxLoaded, offlineStation, ships, shipsLoaded } from './shipsLink';
import { orderLabel } from './moored';
import { emptyLine, type Surface } from './surfaces';
import { relayReason } from './stations';
import { tidyOnly } from './crewItems';
import { shipPath, peekPath, peekOf, itemApi, shipKey, type PeekTarget, shipAt, isLocal } from './shipAddress';
import { StationPill } from './StationPill';
import { answerOrder, inboxOrder, reviewOrder, toggleAnswerOrder, toggleReviewOrder } from './inboxOrder';
import { OrderToggle } from './OrderToggle';

// Below this width (a portrait iPad) the shell's sidebar, the list and a usable Peek no longer fit side by side.
export const STACKED_QUERY = '(max-width: 1099px)';

export function useStacked(phone: boolean) {
  const [mq] = useState(() => matchMedia(STACKED_QUERY));
  const [narrow, setNarrow] = useState(mq.matches);
  useSubscribe(mq, 'change', () => setNarrow(mq.matches));
  return phone || narrow;
}

const targetOf = (e: Entry) => ({ station: e.station, session: e.session, ...(e.type === 'lost' ? { lost: true as const } : e.type === 'merge' ? { merge: true as const } : e.type === 'rereview' ? { rereview: true as const } : e.type === 'item' ? { item: e.id } : e.crew ? { crew: e.crew.name } : {}) });

export function Row({ e, now, phone, selected, fold, peekHref, open: openPeek }: { e: Entry; now: number; phone: boolean; selected: boolean; fold: (text: string) => void; peekHref?: (t: PeekTarget) => string | null; open?: (t: PeekTarget) => void }) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState('');
  const dismiss = async () => {
    setError('');
    const r = await call('POST', itemApi(e, e.id!, '/remove'));
    if (r.ok) return fold(REMOVED_FOLD);
    setError(r.error);
  };
  const fleet = fleetLabel(e, listedFleets.value);
  const notice = e.item?.kind === 'notice';
  const ship = e.ship ?? shipAt(ships.value, e);
  // An item whose ship is gone still says which station it is on.
  const on = ship ?? (e.station && !isLocal(e) ? e : undefined);
  const shipTitle = rowShipTitle(e);
  const wait = stopWait(e, ship);
  const title = rowTitle(e);
  const age = entryAge(e, now);
  const search = fleetSearch.value;
  const target: PeekTarget = targetOf(e);
  const href = peekHref?.(target) ?? peekPath(target);
  const seen = (e.type === 'stop' || e.type === 'standing_by') && !e.crew && e.ship?.seen === true;
  const dim = offlineStation(e.station) ? ' offline' : '';
  const body = (
    <>
      {fleet && phone ? <span class="ship-bar" style={{ background: fleet.fill }} aria-hidden="true" /> : null}
      <div class="ship-main">
        <span class="inbox-who">
          <span class="ship-name">{rowShip(e)}</span> {on ? <StationPill ship={on} /> : null}<span class="inbox-verb">{rowVerb(e)}</span>
          {rowVia(e) ? <span class="muted"> via {rowVia(e)}</span> : null}
        </span>
        {titleLines(e, title, shipTitle).map((t, i) => (
          <span key={i} class="inbox-title"><InboxTitle entry={e} text={t} /> </span>
        ))}
        {e.type === 'standing_by' && e.ship?.tail ? <span class="inbox-title inbox-tail">{e.ship.tail} </span> : null}
        {ship?.order_id ? <span class="ship-order mono">{orderLabel(ship.order_id)} </span> : null}
        {fleet ? (
          <span class="inbox-fleet">
            {phone ? null : <span class="dot" style={{ background: fleet.fill }} aria-hidden="true" />}
            {fleet.name}{' '}
          </span>
        ) : null}
      </div>
      {age ? <span class="inbox-age">{age}</span> : null}
      {seen ? <span class="visually-hidden">, seen</span> : null}
    </>
  );
  // Only this station writes an offline line, so a relayed or malformed one stays a plain notice.
  const offlineFacts = notice && isLocal(e) && e.session === '_admiral' ? offlineFactsOf(e.item?.notice?.offline) : undefined;
  if (e.folded === null && offlineFacts) {
    const text = offlineLine(offlineFacts, new Date(now));
    const key = ['item', shipKey(e), e.id!, 'remove'] as const;
    const busy = isPending(key);
    return (
      <li class="ship-row inbox-row">
        <button type="button" class="ship-link inbox-link" aria-label={`Clear: ${text}`} aria-busy={busy ? 'true' : undefined} onClick={() => (busy ? undefined : void runPending(key, dismiss))}>
          <div class="ship-main">
            <span class="inbox-who">{text}</span>
          </div>
          {busy ? <span class="spinner" aria-hidden="true" /> : null}
        </button>
        {error ? (
          <p class="inbox-error inbox-body" role="alert">
            {error}
          </p>
        ) : null}
      </li>
    );
  }
  if (e.folded !== null) {
    return (
      <li class={`ship-row inbox-row inbox-folded${dim}`}>
        <span class="ship-name">{rowShip(e)}</span> {on ? <StationPill ship={on} /> : null}{shipTitle ? <span class="inbox-title">{shipTitle} </span> : null}<span class="inbox-confirm" role="status">{e.folded}</span>
        {fleet ? <span class="inbox-fleet">{fleet.name}</span> : null}
      </li>
    );
  }
  return (
    <li class={`ship-row inbox-row${selected ? ' selected' : ''}${dim}`}>
      {notice ? (
        <>
          <button type="button" class="ship-link inbox-link" aria-expanded={open} onClick={() => setOpen(!open)}>
            {body}
          </button>
          {open ? (
            <>
              <MarkdownView src={e.item?.notice?.body ?? ''} class="inbox-body" />
              <div class="inbox-send-row inbox-body">
                <Button label="Dismiss" reason={relayReason(e.station)} pending={['item', shipKey(e), e.id!, 'remove']} onClick={dismiss} />
              </div>
              {error ? (
                <p class="inbox-error inbox-body" role="alert">
                  {error}
                </p>
              ) : null}
            </>
          ) : null}
        </>
      ) : (
        <a
          class={seen ? 'ship-link inbox-link inbox-seen' : 'ship-link inbox-link'}
          href={href + search}
          aria-current={selected ? 'true' : undefined}
          onClick={(ev) => {
            if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
            ev.preventDefault();
            if (openPeek) openPeek(target);
            else go(href, search);
          }}
        >
          {body}
        </a>
      )}
      {wait ? (
        <div class="inbox-body">
          <TerminalWaiting wait={wait} openTerminal={() => openShipTerminal(ship!, e.crew?.name)} />
        </div>
      ) : null}
    </li>
  );
}

/** The shared inbox queue as the Inbox page and the ship rail list it (the page's group orders): its folds time out on the tick `watchAttention` runs. */
export function useInboxQueue() {
  const queue = sharedInboxQueue();
  syncSharedQueue(inboxItems.value, ships.value);
  void queueRev.value;
  const groups = inboxOrder(queue.entries());
  const entries = [...groups.answer, ...groups.review];
  const [now, setNow] = useState(Date.now());

  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);
  return { queue, groups, entries, now, rerender: () => queueRev.value++ };
}

/** The entry a Peek path opens, and the fold that closes it. */
export function usePeekEntry(peek: PeekTarget | null, entries: Entry[], queue: InboxQueue, rerender: () => void, leave: () => void) {
  const key = peek ? peekKey(peek) : '';
  const open = peek ? entries.find((e) => e.key === key) : undefined;
  const ready = peek ? (peek.item !== undefined ? inboxLoaded.value : shipsLoaded.value) : false;
  // The entry as last seen: an answer's push can reach the page before its response, and the fold still needs the entry.
  const seen = useRef<Entry | undefined>(undefined);
  if (open) seen.current = open;
  const known = seen.current?.key === key ? seen.current : undefined;
  // Peek closes as soon as its entry folds or leaves the queue, and the list shows the fold. A path whose entry never arrived stays open.
  // A sheet open in it pins it, so results the item's closing would hide stay up until the sheet closes.
  // A chat question that leaves (expired, dismissed or answered elsewhere) stays open on a notice: only the person's own answer or Dismiss closes it.
  // A tidy that finds nothing takes its item away with no answer, so its page stays; removed elsewhere looks the same.
  const chat = peek !== null && isChatSession(peek.session);
  const stays = chat || (known?.item?.kind === 'crew_notes' && tidyOnly(known.item.crew_notes));
  const gone = stays && ready && !open && known !== undefined;
  const pinned = pinnedPeek.value === key && known !== undefined;
  const closing = peek !== null && ready && !pinned && (open ? open.folded !== null : known !== undefined && !stays);
  useEffect(() => {
    if (closing) leave();
  }, [closing]);
  const foldKey = (k: string, text: string, own?: Entry) => {
    queue.fold(k, text, Date.now(), own?.key === k ? own : known?.key === k ? known : undefined);
    rerender();
  };
  return { open: gone || pinned ? known : open, closing, gone, foldKey };
}

export function InboxPanel({ surface, title, phone }: { surface: Surface; title: boolean; phone: boolean }) {
  const stacked = useStacked(phone);
  const { queue, groups: ordered, entries, now, rerender } = useInboxQueue();

  const groups = [
    { id: 'answer', title: 'Needs an answer', rows: ordered.answer },
    { id: 'review', title: 'To review', rows: ordered.review },
  ].filter((g) => g.rows.length > 0);

  const peek = peekOf(loc.value.path);
  const search = fleetSearch.value;
  const { open, closing, gone, foldKey } = usePeekEntry(peek, entries, queue, rerender, () => go(surfacePath(surface), search, true));
  const detail = open && !closing ? <Peek key={open.key} entry={open} gone={gone} fold={(text) => foldKey(open.key, text)} primary /> : null;

  // Rows that open a Peek, in the order the list shows them.
  const peekable = groups.flatMap((g) => g.rows).filter((e) => e.folded === null && e.item?.kind !== 'notice');
  const onKey = useRef<(e: KeyboardEvent) => void>(() => {});
  onKey.current = (ev) => {
    // A modal sheet or dialog over the Inbox owns its keys.
    if (ev.defaultPrevented || (ev.target instanceof Element && ev.target.closest('[aria-modal="true"]'))) return;
    const a = keyAction(ev, open?.type);
    if (!a) return;
    if (a.kind === 'bridge') {
      // On a button or link Enter is that control's own action.
      if (ev.target instanceof Element && ev.target.closest('button, a[href], summary')) return;
      if (!open) return;
      const ship = shipAt(ships.value, open);
      if (!ship) return;
      ev.preventDefault();
      go(shipPath(ship), bridgeSearch(refIn({ station: open.station, fleet: open.fleet?.key ?? ship.fleet })));
    } else if (a.kind === 'move') {
      if (peekable.length === 0) return;
      ev.preventDefault();
      const at = peekable.findIndex((e) => e.key === open?.key);
      const next = at < 0 ? peekable[a.by === 1 ? 0 : peekable.length - 1] : peekable[at + a.by];
      if (!next) return;
      go(peekPath(targetOf(next)), search);
    } else if (open && !closing) {
      peekKeys.current?.(a);
    }
  };
  useSubscribe(window, 'keydown', (ev) => onKey.current(ev as KeyboardEvent));

  // A Peek kept open (a chat's notice, a sheet's results) shows even when nothing else is left in the queue.
  if (entries.length === 0 && !detail) {
    return (
      <main class="panel">
        {title ? <h1>{surface.title}</h1> : null}
        <p class="line">{emptyLine(surface, false, false)}</p>
      </main>
    );
  }
  if (stacked && detail) return <main class="panel peek-panel">{detail}</main>;
  const list = (
    <main class={phone ? 'panel' : 'panel inbox-list'}>
      {title ? <h1>{surface.title}</h1> : null}
      {groups.map((g) => (
        <section key={g.id} class="ship-group" aria-labelledby={`inbox-${g.id}`}>
          <div class="group-bar">
            <h2 id={`inbox-${g.id}`} class="group-head">
              {g.title} <span class="count">{g.rows.length}</span>
            </h2>
            <OrderToggle label={g.title} order={g.id === 'answer' ? answerOrder.value : reviewOrder.value} onClick={g.id === 'answer' ? toggleAnswerOrder : toggleReviewOrder} />
          </div>
          <ul class="ship-list">
            {g.rows.map((e) => (
              <Row key={e.key} e={e} now={now} phone={phone} selected={open?.key === e.key && !closing} fold={(text) => foldKey(e.key, text, e)} />
            ))}
          </ul>
        </section>
      ))}
      {phone ? <p class="line">Every fleet.</p> : <p class="key-hint">{keyHint(open?.type)}</p>}
    </main>
  );
  if (stacked) return list;
  return (
    <div class="inbox-split">
      {list}
      <div class="panel peek-panel">{detail}</div>
    </div>
  );
}
