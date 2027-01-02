import { useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { Actions, Button, ReasonContext } from './Button';
import { AllowRulesBody } from './PeekAllowRules';
import { blankReview, CampaignDraftBody, Failure, FindingsBody, ReviewBody, RoutineProposalBody, useFindings, type Acting } from './PeekItem';
import { PeekQuestions } from './PeekQuestions';
import { markHidden } from './crewItems';
import { fleetSearch, openableFleets } from './fleets';
import { go } from './router';
import { shipPath, thisStation } from './shipAddress';
import { ships, inboxItems } from './shipsLink';
import { blankDraft } from '../questions';
import type { Entry, InboxItem } from './inbox';
import { ANSWERED_WORDS, SETTLED_WORDS, type NeedCard, type ThreadItem } from './chat';
import type { useChat } from './useChat';
import { otherStation, shipAt } from './shipAddress';
import { StationPill } from './StationPill';
import { relayReason, stationName } from './stations';
import { fleetRef, type FleetAddress, refOf } from './fleetAddress';

type Chat = ReturnType<typeof useChat>;
type Need = Extract<ThreadItem, { kind: 'need' }>;

const FLEET_EYEBROW: Record<string, string> = { routine_proposal: 'Routine proposal', allow_rules: 'Allow rules', campaign_draft: 'Campaign draft' };
const noFold = () => '';

// The Inbox routes take an empty body for these verbs; the card route names the choice.
const cardBody = (verb: string, body: unknown) => (verb === 'launch' || verb === 'dismiss' || verb === 'discard' ? { [verb]: true } : body);

/** The Inbox bodies' Acting seam, answering through the card's route in place of the Inbox's. */
function useNeedActing(id: string, chat: Chat): Acting {
  const d = chat.drafts[id];
  return {
    busy: !!d?.sending,
    error: d?.error ?? '',
    note: '',
    locked: false,
    clear: () => chat.editDraft(id, (x) => ({ ...x, error: '' })),
    run: async (verb, body) => void (await chat.answerNeed(id, cardBody(verb, body))),
  };
}

/** The Inbox item the card stands for: the joined one, else what the card itself carries. */
function itemOf(card: NeedCard, joined: InboxItem | undefined, fleet: string): InboxItem {
  const base = { id: card.item, session: 'ship' in card ? card.ship : '_admiral' };
  // The card's own rules are refreshed by the server on every read; the joined item can lag a push behind.
  if (joined) return card.item_kind === 'allow_rules' ? ({ ...joined, allow_rules: { ...joined.allow_rules, cards: card.cards } } as InboxItem) : joined;
  switch (card.item_kind) {
    case 'review':
      return { ...base, kind: 'review', review: { pr_url: card.pr_url, summary: '' } } as InboxItem;
    case 'findings':
      return { ...base, kind: 'findings', findings: { cards: card.cards } } as InboxItem;
    case 'routine_proposal':
      return { ...base, kind: 'routine_proposal', routine_proposal: { action: card.action, reason: card.reason, expires_at: card.expires_at, routine_name: card.routine_name } } as InboxItem;
    case 'allow_rules':
      return { ...base, kind: 'allow_rules', allow_rules: { fleet, cards: card.cards } } as InboxItem;
    case 'campaign_draft':
      return { ...base, kind: 'campaign_draft', campaign_draft: { fleet, repo: card.repo, title: card.title, body: card.body } } as InboxItem;
    default:
      return base as InboxItem;
  }
}

function ReviewCardBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const [ui, setUi] = useState(blankReview);
  return <ReviewBody entry={entry} ui={ui} set={(p) => setUi((r) => ({ ...r, ...p }))} acting={acting} submit={() => acting.run('submit', { event: ui.event, edited: ui.edited }, noFold)} discard={() => acting.run('discard', {}, noFold)} />;
}

function FindingsCardBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  return <FindingsBody entry={entry} acting={acting} state={useFindings(entry)} />;
}

type StopCard = Extract<NeedCard, { item_kind: 'permission' | 'not_started' }>;

function StopCardBody({ id, card, chat }: { id: string; card: StopCard; chat: Chat }) {
  const error = chat.drafts[id]?.error;
  const busy = chat.drafts[id]?.sending === true;
  if (card.item_kind === 'not_started') return <p class="line">It has not started: answer it in its Terminal tab.</p>;
  if (!card.answerable) return <p class="line">Answer this one in the terminal.</p>;
  return (
    <>
      <Actions class="inbox-send-row">
        <Button disabled={busy} onClick={() => void chat.answerNeed(id, { choice: 'allow' })} label="Allow once" variant="primary" />
        <Button disabled={busy} onClick={() => void chat.answerNeed(id, { choice: 'deny' })} label="Deny" />
      </Actions>
      {error ? <p class="line error" role="alert">{error}</p> : null}
    </>
  );
}

/** A reply in words under the card, for the engineer to talk it over with AdmiralBot before acting on the card's buttons. */
function ReplyBox({ id, chat }: { id: string; chat: Chat }) {
  const r = chat.replies[id] ?? { text: '', sending: false, error: '' };
  return (
    <div class="chat-card-reply">
      <textarea class="inbox-note" value={r.text} rows={2} placeholder="Reply to AdmiralBot" aria-label="Reply to AdmiralBot" onInput={(e) => chat.editReply(id, (e.currentTarget as HTMLTextAreaElement).value)} />
      <Actions class="inbox-send-row">
        <Button disabled={r.sending || r.text.trim() === ''} onClick={() => void chat.replyNeed(id)} label="Send reply" />
      </Actions>
      {r.error ? <p class="line error" role="alert">{r.error}</p> : null}
    </div>
  );
}

/** Whether the card has a reply: every open card except one the engineer answers only in the terminal. */
const repliable = (card: NeedCard) => card.item_kind !== 'not_started' && !(card.item_kind === 'permission' && !card.answerable);

function OpenNeedCard({ item, chat, fleet }: { item: Need; chat: Chat; fleet: FleetAddress }) {
  const { station, key } = fleet;
  const ref = fleetRef(fleet);
  const card = item.card;
  const reply = repliable(card) ? <ReplyBox id={item.id} chat={chat} /> : null;
  const acting = useNeedActing(item.id, chat);
  const session = 'ship' in card ? card.ship : '_admiral';
  // The card names its ship's station when that is not the opened one; answers still go to the opened fleet's.
  const at = ('station' in card ? card.station : undefined) ?? station;
  // The same session on another station is another ship, so items and ships match by station too.
  const joined = inboxItems.value.find((i) => otherStation(i) === otherStation({ station: at }) && i.session === session && i.id === card.item);
  const fleetName = openableFleets.value.find((f) => refOf(f) === ref)?.name || key;
  // A reread serves a new object for the same card; the body keeps its decisions only while the item it reads is the same one.
  const held = useRef(card);
  if (JSON.stringify(held.current) !== JSON.stringify(card)) held.current = card;
  const stable = held.current;
  const entry = useMemo<Entry>(() => ({ key: `need:${item.id}`, type: 'item', station, session, id: stable.item, item: itemOf(stable, joined, key), folded: null, since: 0, fleet: { key, name: fleetName, color: '' } }), [item.id, station, key, session, stable, joined, fleetName]);
  const title = markHidden(item.text).text;
  const listed = shipAt(ships.value, { station: at, session });
  const name = listed?.name || session;
  const eyebrow = FLEET_EYEBROW[card.item_kind] ?? name;
  const details = (card.item_kind === 'review' || card.item_kind === 'findings') && !joined;
  const line = (
    <p class="chat-card-eyebrow">
      {eyebrow}
      {'ship' in card && !FLEET_EYEBROW[card.item_kind] ? <> <StationPill ship={{ station: at }} /></> : null}
    </p>
  );
  const open = listed ? (
    <Button
      label={`Open ship ${name}`}
      href={shipPath({ station: at, session }) + fleetSearch.value}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(shipPath({ station: at, session }), fleetSearch.value);
      }}
    >
      Open ship
    </Button>
  ) : null;
  // Off with the reason while the ship's station can't take the answer; the reply goes to this fleet's own AdmiralBot.
  const relayed = (controls: ComponentChildren) => <ReasonContext.Provider value={relayReason(at)}>{controls}</ReasonContext.Provider>;
  // The server refuses a third station's answer; with this station's id unknown, the controls stay and it decides.
  const runs = 'station' in card ? card.station : undefined;
  if (thisStation.value && otherStation(fleet) && runs && otherStation({ station: runs })) {
    return (
      <div class="convo-card chat-card">
        {line}
        <p class="line">{title}</p>
        {open}
        <p class="line">{`Answer this on ${stationName(runs)} or ${stationName(fleet.station!)}`}</p>
        {reply}
      </div>
    );
  }
  if (card.item_kind === 'permission' || card.item_kind === 'not_started') {
    return (
      <div class="convo-card chat-card">
        {line}
        <p class="line">{`${title}${card.tool && !title.includes(card.tool) ? ` (${card.tool})` : ''}`}</p>
        {open}
        {relayed(<StopCardBody id={item.id} card={card} chat={chat} />)}
        {reply}
      </div>
    );
  }
  if (card.item_kind === 'question') {
    const draft = chat.drafts[item.id] ?? blankDraft();
    return (
      <div class="convo-card chat-card">
        {line}
        {card.questions.length === 1 && item.text.trim() === card.questions[0].text.trim() ? null : <p class="line">{title}</p>}
        {relayed(<PeekQuestions questions={card.questions} draft={draft} edit={(fn) => chat.editDraft(item.id, fn)} onSend={(b) => void chat.answerNeed(item.id, b)} />)}
        {reply}
      </div>
    );
  }
  return (
    <div class="convo-card chat-card">
      {line}
      <p class="line">{title}</p>
      {details ? <p class="inbox-hint">Details are in the Inbox</p> : null}
      {card.item_kind === 'review' ? (
        relayed(<ReviewCardBody entry={entry} acting={acting} />)
      ) : card.item_kind === 'findings' ? (
        relayed(<FindingsCardBody key={joined ? 'joined' : 'bare'} entry={entry} acting={acting} />)
      ) : card.item_kind === 'routine_proposal' ? (
        <RoutineProposalBody entry={entry} acting={acting} />
      ) : card.item_kind === 'allow_rules' ? (
        <AllowRulesBody entry={entry} acting={acting} fleet={fleetName} />
      ) : (
        <CampaignDraftBody entry={entry} acting={acting} fold={noFold} createWith={(b) => chat.answerNeed(item.id, b, true)} />
      )}
      <Failure message={acting.error} />
      {reply}
    </div>
  );
}

export function NeedCardView({ item, chat, fleet }: { item: Need; chat: Chat; fleet: FleetAddress }) {
  const { card } = item;
  if (card.state === 'open') return <OpenNeedCard item={item} chat={chat} fleet={fleet} />;
  const words = card.state === 'answered' ? ANSWERED_WORDS[card.answered_in ?? 'chat'] : SETTLED_WORDS[card.state];
  const at = ('station' in card ? card.station : undefined) ?? fleet.station;
  const name = 'ship' in card ? shipAt(ships.value, { station: at, session: card.ship })?.name || card.ship : '';
  return (
    <div class="convo-card chat-card quiet">
      <p class="convo-card-title">{markHidden(item.text).text}</p>
      <p class="line">
        {name ? `${name} · ${words}` : words}
        {name ? <> <StationPill ship={{ station: at }} /></> : null}
      </p>
    </div>
  );
}
