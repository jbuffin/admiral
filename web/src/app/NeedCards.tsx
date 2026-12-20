import { useMemo, useRef, useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { AllowRulesBody } from './PeekAllowRules';
import { blankReview, CampaignDraftBody, Failure, FindingsBody, ReviewBody, RoutineProposalBody, useFindings, type Acting } from './PeekItem';
import { MarkdownView } from './MarkdownView';
import { PeekQuestions } from './PeekQuestions';
import { markHidden } from './crewItems';
import { fleetSearch, openableFleets } from './fleets';
import { go } from './router';
import { shipPath } from './shipAddress';
import { ships, inboxItems } from './shipsLink';
import { blankDraft } from '../questions';
import type { Entry, InboxItem } from './inbox';
import type { NeedCard, ThreadItem } from './chat';
import type { useChat } from './useChat';
import { otherStation, shipAt } from './shipAddress';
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

type StopCard = Extract<NeedCard, { item_kind: 'permission' | 'stop' | 'not_started' }>;

function StopCardBody({ id, card, chat, name }: { id: string; card: StopCard; chat: Chat; name: string }) {
  const [text, setText] = useState('');
  const error = chat.drafts[id]?.error;
  const busy = chat.drafts[id]?.sending === true;
  const held = busy || text.trim() === '';
  const send = () => chat.answerNeed(id, { text });
  if (card.item_kind === 'not_started') return <p class="line">It has not started: answer it in its Terminal tab.</p>;
  if (!card.answerable) return <p class="line">Answer this one in the terminal.</p>;
  return (
    <>
      {card.item_kind === 'permission' ? (
        <Actions class="inbox-send-row">
          <Button disabled={busy} onClick={() => void chat.answerNeed(id, { choice: 'allow' })} label="Allow once" variant="primary" />
          <Button disabled={busy} onClick={() => void chat.answerNeed(id, { choice: 'deny' })} label="Deny" />
        </Actions>
      ) : (
        <div class="need-prompt">
          <input
            class="inbox-input"
            type="text"
            value={text}
            placeholder={`Next prompt for ${name}`}
            aria-label={`Next prompt for ${name}`}
            onInput={(e) => setText((e.currentTarget as HTMLInputElement).value)}
            onKeyDown={(e) => {
              if (e.isComposing || e.keyCode === 229 || e.repeat) return;
              if (e.key === 'Enter' && !held) void send();
            }}
          />
          <Button disabled={held} onClick={() => void send()} label="Send" variant="primary" />
        </div>
      )}
      {error ? <p class="line error" role="alert">{error}</p> : null}
    </>
  );
}

/** A reply in words under the card, for the engineer to talk it over with AdmiralBot before acting on the card's buttons. */
function ReplyBox({ id, chat, placeholder }: { id: string; chat: Chat; placeholder: string }) {
  const r = chat.replies[id] ?? { text: '', sending: false, error: '' };
  return (
    <div class="chat-card-reply">
      <textarea class="inbox-note" value={r.text} rows={2} placeholder={placeholder} aria-label="Reply to AdmiralBot" onInput={(e) => chat.editReply(id, (e.currentTarget as HTMLTextAreaElement).value)} />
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
  const reply = repliable(card) ? <ReplyBox id={item.id} chat={chat} placeholder={card.item_kind === 'stop' ? 'Or ask AdmiralBot about it' : 'Reply to AdmiralBot'} /> : null;
  const acting = useNeedActing(item.id, chat);
  const session = 'ship' in card ? card.ship : '_admiral';
  // The same session on another station is another ship, so items and ships match by station too.
  const joined = inboxItems.value.find((i) => otherStation(i) === otherStation({ station }) && i.session === session && i.id === card.item);
  const fleetName = openableFleets.value.find((f) => refOf(f) === ref)?.name || key;
  // A reread serves a new object for the same card; the body keeps its decisions only while the item it reads is the same one.
  const held = useRef(card);
  if (JSON.stringify(held.current) !== JSON.stringify(card)) held.current = card;
  const stable = held.current;
  const entry = useMemo<Entry>(() => ({ key: `need:${item.id}`, type: 'item', station, session, id: stable.item, item: itemOf(stable, joined, key), folded: null, since: 0, fleet: { key, name: fleetName, color: '' } }), [item.id, station, key, session, stable, joined, fleetName]);
  const title = markHidden(item.text).text;
  const listed = shipAt(ships.value, { station, session });
  const name = listed?.name || session;
  const eyebrow = FLEET_EYEBROW[card.item_kind] ?? name;
  const details = (card.item_kind === 'review' || card.item_kind === 'findings') && !joined;
  if (card.item_kind === 'permission' || card.item_kind === 'stop' || card.item_kind === 'not_started') {
    const stop = card.item_kind === 'stop';
    const tail = stop ? listed?.tail?.trim() : '';
    const open = listed ? (
      <Button
        label={`Open ship ${name}`}
        href={shipPath({ station, session }) + fleetSearch.value}
        onClick={(e) => {
          if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(shipPath({ station, session }), fleetSearch.value);
        }}
      >
        Open ship
      </Button>
    ) : null;
    const line = `${title}${card.tool && !title.includes(card.tool) ? ` (${card.tool})` : ''}`;
    return (
      <div class="convo-card chat-card">
        {stop ? (
          <div class="need-head">
            <p class="line">{line}</p>
            {open}
          </div>
        ) : (
          <>
            <p class="chat-card-eyebrow">{eyebrow}</p>
            <p class="line">{line}</p>
            {open}
          </>
        )}
        {tail ? <div class="need-tail"><MarkdownView variant="approval" tag="span" copy={false} src={tail} /></div> : null}
        <StopCardBody id={item.id} card={card} chat={chat} name={name} />
        {stop ? null : reply}
      </div>
    );
  }
  if (card.item_kind === 'question') {
    const draft = chat.drafts[item.id] ?? blankDraft();
    return (
      <div class="convo-card chat-card">
        <p class="chat-card-eyebrow">{eyebrow}</p>
        {card.questions.length === 1 && item.text.trim() === card.questions[0].text.trim() ? null : <p class="line">{title}</p>}
        <PeekQuestions questions={card.questions} draft={draft} edit={(fn) => chat.editDraft(item.id, fn)} onSend={(b) => void chat.answerNeed(item.id, b)} />
        {reply}
      </div>
    );
  }
  return (
    <div class="convo-card chat-card">
      <p class="chat-card-eyebrow">{eyebrow}</p>
      <p class="line">{title}</p>
      {details ? <p class="inbox-hint">Details are in the Inbox</p> : null}
      {card.item_kind === 'review' ? (
        <ReviewCardBody entry={entry} acting={acting} />
      ) : card.item_kind === 'findings' ? (
        <FindingsCardBody key={joined ? 'joined' : 'bare'} entry={entry} acting={acting} />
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

const WORDS = { removed: 'Removed', moved_on: 'Moved on', settled_terminal: 'Settled in the terminal' } as const;
const ANSWERED = { inbox: 'Answered in the Inbox', admiralbot: 'Answered via AdmiralBot', chat: 'Answered in the chat' } as const;

export function NeedCardView({ item, chat, fleet }: { item: Need; chat: Chat; fleet: FleetAddress }) {
  const { card } = item;
  if (card.state === 'open') return <OpenNeedCard item={item} chat={chat} fleet={fleet} />;
  const words = card.state === 'answered' ? ANSWERED[card.answered_in ?? 'chat'] : WORDS[card.state];
  const name = 'ship' in card ? shipAt(ships.value, { station: fleet.station, session: card.ship })?.name || card.ship : '';
  return (
    <div class="convo-card chat-card quiet">
      <p class="convo-card-title">{markHidden(item.text).text}</p>
      <p class="line">{name ? `${name} · ${words}` : words}</p>
    </div>
  );
}
