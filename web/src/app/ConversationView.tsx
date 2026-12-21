import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { call as request, conversationUrl, relayBudget, shipUrl, SLOW_TIMEOUT_MS, type ConversationPage, type Item } from './api';
import type { AnswerCard } from './answerCard';
import { usePollUntil } from './hooks/poll';
import { hasConversationAdapter } from './conversationGate';
import { Actions, Button } from './Button';
import { Icon } from './Icon';
import type { Conversation } from './conversation';
import { MarkdownView } from './MarkdownView';
import { QuestionCall } from './QuestionCall';
import { shipKey, type ShipAddress } from './shipAddress';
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
        <Button label={`Show all ${shown.total} lines`} onClick={() => setAll(true)} />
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

function Message({ item, timed }: { item: Item; timed: boolean }) {
  if (item.kind === 'user')
    return (
      <div class="msg user">
        <span class="msg-text">{item.text}</span>
        {timed ? <MessageTime at={item.at} /> : null}
      </div>
    );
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

const cardKey = (c: AnswerCard) => (c.kind === 'permission' ? `p:${c.reason}:${c.call?.id ?? ''}` : c.kind === 'question' ? `q:${c.reason}:${c.item}` : c.kind);

type PermissionCard = Extract<AnswerCard, { kind: 'permission' }>;

export function AnswerCardView({ card, ship, crew, openTerminal }: { card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void }) {
  // Which button was tapped; it stays busy until the card goes or the answer fails.
  const [tapped, setTapped] = useState<string | null>(null);
  const [gone, setGone] = useState<string | null>(null);
  const [error, setError] = useState('');
  // After a failure the answer may have landed, and the owner would take a second one for whatever prompt came next.
  // `approving` is whether the call was flagged as waiting when the answer was tapped.
  const [held, setHeld] = useState<{ approving: boolean; waited: boolean } | null>(null);
  const [feedback, setFeedback] = useState('');
  // The prompt as it was answered: answering closes its handle and can drop its call, and neither may change the card or offer it again.
  const [taken, setTaken] = useState<{ who: string; card: PermissionCard; note?: string } | null>(null);
  // Set before the first re-render, so a double tap sends once.
  const sending = useRef(false);
  // A reply to an earlier tap must not unlock or relabel the one in flight now.
  const attempt = useRef(0);
  const key = cardKey(card);
  const who = `${shipKey(ship)}/${crew ?? ''}`;
  const answered = card.kind === 'permission' && taken?.who === who && card.reason === taken.card.reason && (!card.call || card.call.id === taken.card.call?.id) ? taken : null;
  // A ref, so that letting go of the answered prompt after a failure does not itself reset the card.
  const keeping = useRef(false);
  keeping.current = !!answered;
  // A refused card must not hide the next prompt, which can share its key.
  useEffect(() => {
    if (keeping.current) return;
    sending.current = false;
    setTapped(null);
    setGone(null);
    setError('');
    setHeld(null);
    setFeedback('');
    setTaken(null);
  }, [key, who]);
  // Only a later read that still shows this very call waiting offers the answer again.
  const asked = card.kind === 'permission' ? card.call?.id : undefined;
  const conversation = conversationUrl(ship, undefined, crew);
  usePollUntil(
    async (isLive) => {
      // Not at once: an answer that landed takes a moment to show.
      if (!held!.waited) {
        held!.waited = true;
        return false;
      }
      const res = await request<ConversationPage>('GET', conversation);
      if (!isLive()) return true;
      if (!res.ok) return false;
      if (res.data.items?.some((i) => i.id === asked && !i.tool?.done && (!held!.approving || i.tool?.approving))) {
        sending.current = false;
        setHeld(null);
      }
      return true;
    },
    [held, asked, conversation],
    { everyMs: CHECK_MS, active: !!held && !!asked },
  );
  // A form is answered on its own transcript card.
  if (card.kind === 'none' || card.kind === 'form' || gone === key) return null;
  if (card.kind === 'not_started')
    return (
      <Card title="This session hasn't started">
        <p class="line">
          It is waiting before its first step in <code>{card.dir}</code>, often at a prompt asking whether to trust the folder. Answer it in the terminal.
        </p>
        {openTerminal ? <Button label="Open terminal" onClick={openTerminal} /> : null}
      </Card>
    );
  if (card.kind === 'terminal')
    return (
      <Card title="Answer this in the terminal">
        {card.why ? <p class="muted q-note" role="alert">{card.why}</p> : null}
        {openTerminal ? <Button label="Open terminal" onClick={openTerminal} /> : null}
      </Card>
    );
  const send = async (choice: string, body: object) => {
    if (sending.current) return;
    sending.current = true;
    const mine = ++attempt.current;
    setTapped(choice);
    setError('');
    if (card.kind === 'permission' && card.call) setTaken({ who, card });
    const res = await request<Parameters<typeof answerNote>[0]>('POST', `${shipUrl(ship, crew)}/answer`, body, undefined, relayBudget(ship, { timeoutMs: SLOW_TIMEOUT_MS }));
    if (attempt.current !== mine) return;
    if (res.ok) {
      const note = answerNote(res.data, 'feedback' in body);
      if (note) setTaken((t) => t && { ...t, note });
      return;
    }
    setTaken(null);
    // A 409 says the pane has left this prompt; after any other failure it may still be waiting.
    if (res.status === 409) {
      sending.current = false;
      setTapped(null);
      return setGone(key);
    }
    setTapped(null);
    setError(res.error);
    setHeld({ approving: card.kind === 'permission' && !!card.call?.tool?.approving, waited: false });
  };
  if (card.kind === 'permission') {
    const shown = answered?.card ?? card;
    const tool = shown.call?.tool;
    const input = tool?.input;
    const server = !!tool?.answerable && !tool.done;
    const answer = (choice: 'allow' | 'deny') => {
      const reason = choice === 'deny' && server ? feedback.trim() : '';
      send(choice, { card: 'permission', reason: shown.reason, choice, ...(shown.call ? { item: shown.call.id } : {}), ...(reason ? { feedback: reason } : {}) });
    };
    return (
      <Card title={`${shown.tool} needs your permission`}>
        {input ? <pre class="approve-input">{input}</pre> : null}
        {tool && (input ? tool.summary && tool.summary !== input : true) ? <p class="muted approve-note">{tool.summary ?? tool.name}</p> : null}
        {answered?.note ? (
          <p class="muted approve-note">{answered.note}</p>
        ) : (
          <>
            {error ? <p class="alert" role="alert">{error}</p> : null}
            {held ? <p class="muted approve-note">The answer may have landed, so check the terminal before trying again.</p> : null}
            {held && openTerminal ? <Button label="Open terminal" onClick={openTerminal} /> : null}
            {server ? (
              <label class="approve-feedback">
                <span class="muted">Reason for denying (optional)</span>
                <textarea class="inbox-note" rows={2} maxLength={2000} value={feedback} disabled={!!tapped} onInput={(e) => setFeedback(e.currentTarget.value)} />
              </label>
            ) : null}
            <Actions class="card-actions">
              <Button label="Allow once" disabled={!!held} busy={tapped === 'allow'} pending={['ship', shipKey(ship), 'allow', crew ?? '']} onClick={() => answer('allow')} />
              <Button label="Deny" disabled={!!held} busy={tapped === 'deny'} pending={['ship', shipKey(ship), 'deny', crew ?? '']} onClick={() => answer('deny')} />
            </Actions>
          </>
        )}
      </Card>
    );
  }
  // A question is answered on its own transcript card.
  return null;
}

function ConversationBody({ conv, harness, why, anchored = false, working, noneTitle, footer, card, ship, crew, openTerminal, loadOlder }: { conv: Conversation; harness: string; why?: string; anchored?: boolean; working: boolean; noneTitle?: string; footer?: preact.ComponentChildren; card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void; loadOlder: () => void }) {
  const now = useTick(15_000);
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const count = conv.items.length;

  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [count, working, conv.state]);

  if (conv.state === 'loading') return <p class="line">Loading…</p>;
  const terminal = openTerminal ? <Button label="Open terminal" onClick={openTerminal} /> : null;
  if (conv.state === 'none')
    return noneTitle ? (
      <Card title={noneTitle} why={why}>{terminal}</Card>
    ) : !hasConversationAdapter(harness) ? (
      <Card title="No conversation for this harness" why={why}>{terminal}</Card>
    ) : anchored ? (
      <Card title="No conversation recorded" why={why}>{terminal}</Card>
    ) : null;
  if (conv.state === 'unreadable') return <Card title="Admiral can't read this conversation" why={why}>{terminal}</Card>;
  if (conv.state === 'gone') return <Card title="Conversation no longer available" />;

  const blocks = blocksOf(conv.items);
  const timed = timedBubbles(blocks, (b) => (b.kind === 'item' && (b.item.kind === 'user' || b.item.kind === 'assistant') ? { sender: b.item.kind, at: b.item.at } : null));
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
export function ConversationView(props: { conv: Conversation; harness: string; anchored?: boolean; working: boolean; noneTitle?: string; footer?: preact.ComponentChildren; card: AnswerCard; ship: ShipAddress; crew?: string; openTerminal?: () => void; loadOlder: () => void }) {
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
      <ConversationBody conv={props.conv} harness={props.harness} why={why} anchored={props.anchored} working={props.working} noneTitle={shown.kind === 'not_started' ? undefined : props.noneTitle} footer={props.footer} card={shown} ship={ship} crew={crew} openTerminal={openTerminal} loadOlder={props.loadOlder} />
      <AnswerCardView card={below} ship={ship} crew={crew} openTerminal={openTerminal} />
    </>
  );
}
