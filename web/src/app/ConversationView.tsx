import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { call as request, conversationUrl, relayBudget, shipUrl, SLOW_TIMEOUT_MS, type ConversationPage, type Item } from './api';
import type { AnswerCard } from './answerCard';
import { TerminalWaiting } from './TerminalWaiting';
import { answerTo, setAnswerState, startAnswer } from './answerState';
import { usePollUntil } from './hooks/poll';
import { hasConversationAdapter } from './conversationGate';
import { Actions, Button } from './Button';
import { Icon } from './Icon';
import type { Conversation } from './conversation';
import { MarkdownView } from './MarkdownView';
import { QuestionCall } from './QuestionCall';
import { shipKey, type ShipAddress } from './shipAddress';
import { relayReason } from './stations';
import { resetLabel, timedBubbles } from './chat';
import { MessageTime } from './MessageTime';
import { blocksOf, capOutput, roundLabel, roundNote, toolRowLabel, workingLabel } from './turns';

function Output({ text, error }: { text: string; error?: boolean }) {
  const [all, setAll] = useState(false);
  const shown = capOutput(text, all);
  return (
    <div class={`tool-output${error ? ' error' : ''}`}>
      <pre>{shown.text}</pre>
      {shown.total !== undefined ? (
        <Button local label={`Show all ${shown.total} lines`} onClick={() => setAll(true)} />
      ) : null}
    </div>
  );
}

function ToolCall({ item, open: initial }: { item: Item; open: boolean }) {
  const [open, setOpen] = useState(initial);
  const tool = item.tool;
  if (!tool) return null;
  return (
    <div class="tool-call">
      <button type="button" class="tool-head" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span class={`tool-dot${tool.done ? '' : ' running'}${tool.error ? ' error' : ''}`} aria-hidden="true" />
        <span class="tool-name">{tool.name}</span>
        {tool.summary ? <span class="tool-summary">{tool.summary}</span> : null}
      </button>
      {open ? tool.output ? <Output text={tool.output} error={tool.error} /> : <p class="muted tool-empty">{tool.done ? 'No output' : 'Running…'}</p> : null}
    </div>
  );
}

function FoldedTools({ calls, durationMs }: { calls: Item[]; durationMs: number }) {
  const [open, setOpen] = useState(false);
  return (
    <div class="tools-folded">
      <button type="button" class="fold-head" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span class={`fold-chevron${open ? ' open' : ''}`}>
          <Icon name="chevron" size={14} />
        </span>
        {toolRowLabel(durationMs, calls.map((c) => c.tool?.name ?? ''))}
      </button>
      {open ? calls.map((c) => <ToolCall key={c.id} item={c} open />) : null}
    </div>
  );
}

// One stretch of what the ship was given: AdmiralBot's words in its card, anyone else's in a bubble.
function Prompted({ text, from, at }: { text: string; from?: Item['from']; at?: string }) {
  if (from === 'admiralbot')
    return (
      <div class="msg from-admiralbot">
        <div class="from-head">
          <img src="/favicon.svg" alt="" width="20" height="20" />
          <span>AdmiralBot</span>
        </div>
        <MarkdownView src={text} variant="restricted" />
        {at === undefined ? null : <MessageTime at={at} />}
      </div>
    );
  return (
    <div class="msg user">
      <span class="msg-text">{text}</span>
      {at === undefined ? null : <MessageTime at={at} />}
    </div>
  );
}

function Message({ item, timed }: { item: Item; timed: boolean }) {
  if (item.kind === 'user') {
    const parts = item.parts ?? [{ text: item.text ?? '', from: item.from }];
    return (
      <>
        {parts.map((p, i) => (
          <Prompted key={i} text={p.text} from={p.from} at={timed && i === parts.length - 1 ? item.at : undefined} />
        ))}
      </>
    );
  }
  if (item.kind === 'assistant')
    return (
      <div class="msg assistant">
        <MarkdownView src={item.text ?? ''} />
        {timed ? <MessageTime at={item.at} /> : null}
      </div>
    );
  if (item.kind === 'compaction')
    return (
      <div class="compaction" role="separator">
        <span>Conversation compacted</span>
      </div>
    );
  if (item.kind === 'interrupted')
    return (
      <div class="compaction" role="separator">
        <span>{resetLabel(item.text ?? '', item.at)}</span>
      </div>
    );
  if (item.kind === 'round') {
    const note = roundNote(item.state);
    return (
      <>
        <div class="compaction" role="separator">
          <span>{roundLabel(item)}</span>
        </div>
        {note ? <p class="muted round-note">{note}</p> : null}
      </>
    );
  }
  if (item.kind === 'notice') return item.meta ? null : <div class="msg note">{item.text}</div>;
  return null;
}

const callId = (id: string) => id.split('#')[0];

// True for the first question item of its call among the blocks.
const callOf = (blocks: ReturnType<typeof blocksOf>, at: number, item: Item) => !blocks.slice(0, at).some((b) => b.kind === 'item' && b.item.kind === 'question' && callId(b.item.id) === callId(item.id));

function useTick(ms: number) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [ms]);
  return now;
}

function Card({ title, why, children }: { title: string; why?: string; children?: preact.ComponentChildren }) {
  return (
    <div class="convo-card">
      <p class="convo-card-title">{title}</p>
      {why ? <p class="muted q-note" role="alert">{why}</p> : null}
      {children}
    </div>
  );
}

const CHECK_MS = 3000;

const OUTCOMES: Record<string, string> = {
  answered_in_terminal: 'Answered in the terminal',
  unconfirmed: "Sent, but Copilot didn't confirm it. Check the terminal.",
};

/** What a reply says beyond "answered", or nothing when the card just waits for the ship to move on. */
function answerNote(reply: { sent?: string; outcome?: string; fallback?: string } | null, hadFeedback: boolean) {
  if (reply?.outcome) return OUTCOMES[reply.outcome];
  if (reply?.fallback) return `Sent as keys: ${reply.fallback}${hadFeedback ? "; your feedback wasn't sent" : ''}`;
  if (reply?.sent === 'keys' && hadFeedback) return "Sent as keys; your feedback wasn't sent.";
}

export function AnswerCardView({ card, ship, crew, openTerminal }: { card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void }) {
  const answer = card.kind === 'permission' ? answerTo(card, ship, crew) : undefined;
  const state = answer?.state;
  const held = state?.at === 'held' ? state : undefined;
  // Only a later read that still shows this very call waiting offers the answer again.
  const asked = answer?.card.call?.id;
  const conversation = conversationUrl(ship, undefined, crew);
  const waited = useRef<object | undefined>(undefined);
  usePollUntil(
    async (isLive) => {
      // Not at once: an answer that landed takes a moment to show.
      if (waited.current !== held) {
        waited.current = held;
        return false;
      }
      const res = await request<ConversationPage>('GET', conversation);
      if (!isLive()) return true;
      if (!res.ok) return false;
      if (res.data.items?.some((i) => i.id === asked && !i.tool?.done && (!held!.approving || i.tool?.approving))) setAnswerState(answer!, { at: 'failed', error: held!.error });
      return true;
    },
    [held, answer, asked, conversation],
    { everyMs: CHECK_MS, active: !!held && !!asked },
  );
  // Typed text belongs to one prompt, so another call or ship starts with an empty box.
  const slot = `${shipKey(ship)}/${crew ?? ''}/${(card.kind === 'permission' && card.call?.id) || asked || ''}`;
  const [draft, setDraft] = useState({ slot: '', text: '' });
  // A form is answered on its own transcript card.
  if (card.kind === 'none' || card.kind === 'form' || state?.at === 'refused') return null;
  if (card.kind === 'not_started')
    return (
      <Card title="This session hasn't started">
        <p class="line">
          It is waiting before its first step in <code>{card.dir}</code>, often at a prompt asking whether to trust the folder. Answer it in the terminal.
        </p>
        {openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null}
      </Card>
    );
  if (card.kind === 'waiting') return <TerminalWaiting wait={card.wait} openTerminal={openTerminal} />;
  if (card.kind === 'terminal')
    return (
      <Card title="Answer this in the terminal">
        {card.why ? <p class="muted q-note" role="alert">{card.why}</p> : null}
        {openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null}
      </Card>
    );
  if (card.kind === 'permission') {
    const sent = state?.at === 'sent';
    // Once sent, the card stays as it was; after a failure it follows the live call again, if it still names one.
    const shown = answer && (sent || state?.at === 'noted' || !card.call) ? answer.card : card;
    const tool = shown.call?.tool;
    const input = tool?.input;
    const server = !!tool?.answerable && !tool.done;
    const feedback = draft.slot === slot ? draft.text : (answer?.feedback ?? '');
    const send = async (choice: 'allow' | 'deny') => {
      // Read again, not from this render: a second tap can come before the next one.
      const before = answerTo(card, ship, crew)?.state.at;
      if (before && before !== 'failed') return;
      const typed = choice === 'deny' ? feedback.trim() : '';
      const settle = startAnswer({ ship, crew, card: shown, choice, feedback });
      const body = { card: 'permission', reason: shown.reason, choice, ...(shown.call ? { item: shown.call.id } : {}), ...(typed && server ? { feedback: typed } : {}) };
      const res = await request<Parameters<typeof answerNote>[0]>('POST', `${shipUrl(ship, crew)}/answer`, body, undefined, relayBudget(ship, { timeoutMs: SLOW_TIMEOUT_MS }));
      if (res.ok) {
        const note = answerNote(res.data, !!typed);
        if (note) settle({ at: 'noted', note });
        return;
      }
      // These two refusals typed nothing at a prompt still waiting; any other 409 says the pane has left it.
      if (res.status === 409) settle(res.code === 'answer_in_terminal' ? { at: 'failed', error: res.error } : { at: 'refused' });
      else settle({ at: 'held', error: res.error, approving: !!shown.call?.tool?.approving });
    };
    const button = (choice: 'allow' | 'deny', label: string) => (
      <Button label={label} reason={relayReason(ship.station)} disabled={!!held} busy={sent && answer!.choice === choice} pending={['ship', shipKey(ship), choice, crew ?? '', shown.call?.id ?? '']} onClick={() => send(choice)} />
    );
    const error = state?.at === 'held' || state?.at === 'failed' ? state.error : '';
    return (
      <Card title={`${shown.tool} needs your permission`}>
        {input ? <pre class="approve-input">{input}</pre> : null}
        {tool && (input ? tool.summary && tool.summary !== input : true) ? <p class="muted approve-note">{tool.summary ?? tool.name}</p> : null}
        {/* The form card's shape for an outcome: only one that needs checking alerts and offers the terminal. */}
        {state?.at === 'noted' ? (
          <div class="card-actions">
            <p class="muted q-note approve-note" role={state.note === OUTCOMES.unconfirmed ? 'alert' : 'status'}>
              {state.note}
            </p>
            {state.note === OUTCOMES.unconfirmed && openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null}
          </div>
        ) : (
          <>
            {error ? <p class="alert" role="alert">{error}</p> : null}
            {held ? <p class="muted approve-note">The answer may have landed, so check the terminal before trying again.</p> : null}
            {error && openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null}
            {server ? (
              <label class="approve-feedback">
                <span class="muted">Reason for denying (optional)</span>
                <textarea class="inbox-note" rows={2} maxLength={2000} value={feedback} disabled={sent} onInput={(e) => setDraft({ slot, text: e.currentTarget.value })} />
              </label>
            ) : null}
            <Actions class="card-actions">
              {button('allow', 'Allow once')}
              {button('deny', 'Deny')}
            </Actions>
          </>
        )}
      </Card>
    );
  }
  // A question is answered on its own transcript card.
  return null;
}

function ConversationBody({ conv, harness, why, anchored = false, working, noneTitle, goneTitle = 'Conversation no longer available', footer, card, ship, crew, openTerminal, loadOlder }: { conv: Conversation; harness: string; why?: string; anchored?: boolean; working: boolean; noneTitle?: string; goneTitle?: string; footer?: preact.ComponentChildren; card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void; loadOlder: () => void }) {
  const now = useTick(15_000);
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const count = conv.items.length;

  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [count, working, conv.state]);

  if (conv.state === 'loading') return <p class="line">Loading…</p>;
  const terminal = openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null;
  if (conv.state === 'none')
    return noneTitle ? (
      <Card title={noneTitle} why={why}>{terminal}</Card>
    ) : !hasConversationAdapter(harness) ? (
      <Card title="No conversation for this harness" why={why}>{terminal}</Card>
    ) : anchored ? (
      <Card title="No conversation recorded" why={why}>{terminal}</Card>
    ) : null;
  if (conv.state === 'unreadable') return <Card title="Admiral can't read this conversation" why={why}>{terminal}</Card>;
  if (conv.state === 'gone') return <Card title={goneTitle} />;

  const blocks = blocksOf(conv.items);
  const timed = timedBubbles(blocks, (b) => (b.kind === 'item' && (b.item.kind === 'user' || b.item.kind === 'assistant') ? { sender: b.item.from ?? b.item.kind, at: b.item.at } : null));
  return (
    <div
      class="convo"
      ref={scroller}
      onScroll={(e) => {
        const el = e.currentTarget;
        pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
      }}
    >
      {conv.more ? (
        <Button label="Load earlier messages" class="convo-older" onClick={loadOlder} />
      ) : null}
      {blocks.length === 0 && !working ? <p class="line">No messages yet.</p> : null}
      {blocks.map((b, i) =>
        b.kind === 'item' && b.item.kind === 'question' ? (
          // The call's first question draws the whole call; the others are drawn with it.
          callOf(blocks, i, b.item) ? (
            <QuestionCall key={b.item.id} items={conv.items.filter((x) => x.kind === 'question' && callId(x.id) === callId(b.item.id))} card={card} ship={ship} crew={crew} openTerminal={openTerminal} />
          ) : null
        ) : b.kind === 'item' ? (
          <Message key={b.item.id} item={b.item} timed={timed[i]} />
        ) : b.durationMs !== undefined ? (
          <FoldedTools key={b.calls[0].id} calls={b.calls} durationMs={b.durationMs} />
        ) : (
          <div key={b.calls[0].id ?? i} class="tools-running">
            {b.calls.map((c) => (
              <ToolCall key={c.id} item={c} open={false} />
            ))}
          </div>
        ),
      )}
      {working ? <p class="working">{workingLabel(conv.items, now)}</p> : null}
      {footer}
    </div>
  );
}

/** The conversation with the card that answers its prompt in place, always in the same position below it. */
export function ConversationView(props: { conv: Conversation; harness: string; anchored?: boolean; working: boolean; noneTitle?: string; goneTitle?: string; footer?: preact.ComponentChildren; card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void; loadOlder: () => void }) {
  const { card, ship, crew, openTerminal } = props;
  // A state that has its own Open terminal card needs no second one, but that card carries the why; a permission card needs no transcript.
  const own = card.kind === 'terminal' && props.conv.state !== 'ok';
  const shown: AnswerCard = own ? { kind: 'none' } : card;
  const why = own && card.kind === 'terminal' ? card.why : undefined;
  // An empty conversation draws nothing of its own, so the terminal card stays.
  const bare = props.conv.state === 'none' && !props.noneTitle && !props.anchored && hasConversationAdapter(props.harness);
  // An unanswerable question's own card says why, so the terminal card would repeat it.
  const repeats = shown.kind === 'terminal' && !!shown.why && props.conv.items.some((i) => i.question?.pending && i.question.unanswerable === shown.why);
  const below: AnswerCard = repeats ? { kind: 'none' } : own && bare ? card : shown;
  return (
    <>
      <ConversationBody conv={props.conv} harness={props.harness} why={why} anchored={props.anchored} working={props.working} noneTitle={shown.kind === 'not_started' ? undefined : props.noneTitle} goneTitle={props.goneTitle} footer={props.footer} card={shown} ship={ship} crew={crew} openTerminal={shown.kind === 'waiting' ? undefined : openTerminal} loadOlder={props.loadOlder} />
      <AnswerCardView card={below} ship={ship} crew={crew} openTerminal={openTerminal} />
    </>
  );
}
