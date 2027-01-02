import { useEffect, useRef, useState } from 'preact/hooks';
import { answerChatQuestion, answerNeedCard, fetchChatSession, interruptChat, newChatSession, sendChatMessage, startChat, type Result } from './api';
import type { ChatSnapshot } from './chat';
import { fleetRef, type FleetAddress } from './fleetAddress';
import { chats, shipsLink } from './shipsLink';
import { type AnswerBody, type Draft, blankDraft } from '../questions';

// A failed request with no status never reached Admiral; the browser's own text for it names nothing useful.
const failure = (r: { error: string; status?: number }) => (r.status === undefined ? "Admiral isn't reachable. Your message is kept." : r.error);

type Reply = { text: string; sending: boolean; error: string };
const blankReply: Reply = { text: '', sending: false, error: '' };

const clean = (s: ChatSnapshot): ChatSnapshot => ({ ...s, messages: s.messages ?? [], questions: s.questions ?? [] });

/** One fleet's chat: its snapshot, the composer's text, each question's draft and the actions. Opening it starts the session; the server leaves a running one alone. */
export function useChat(address: FleetAddress) {
  const ref = fleetRef(address);
  const [snap, setSnap] = useState<ChatSnapshot | null>(null);
  const [error, setError] = useState('');
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [replies, setReplies] = useState<Record<string, Reply>>({});
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const alive = useRef(true);

  const reread = async () => {
    const r = await fetchChatSession<ChatSnapshot>(address);
    if (!r.ok) return undefined;
    const next = clean(r.data);
    if (alive.current) setSnap(next);
    return next;
  };

  useEffect(() => {
    alive.current = true;
    void (async () => {
      await reread();
      const r = await startChat(address);
      if (alive.current && !r.ok) setError(failure(r));
      await reread();
    })();
    return () => {
      alive.current = false;
    };
  }, [ref]);

  const pushed = chats.value[ref];
  useEffect(() => {
    if (pushed) setSnap(clean(pushed));
  }, [pushed]);

  useEffect(() => {
    if (shipsLink.value === 'open') setError('');
  }, [shipsLink.value]);

  const send = async () => {
    const typed = text;
    if (!typed.trim() || sending) return;
    setSending(true);
    setError('');
    const r = await sendChatMessage(address, { text: typed });
    setSending(false);
    if (!r.ok) return setError(failure(r));
    // Keep only what was typed while the request was out, so a second Enter doesn't send the text again.
    setText((now) => (now.startsWith(typed) ? now.slice(typed.length) : now));
  };

  /** A reply in words under a need card: its own text, busy and error, apart from the composer and the card's answer draft. */
  const replyNeed = async (id: string) => {
    const d = replies[id];
    const typed = d?.text ?? '';
    if (!typed.trim() || d?.sending) return;
    const edit = (fn: (r: Reply) => Reply) => setReplies((all) => ({ ...all, [id]: fn(all[id] ?? blankReply) }));
    edit((r) => ({ ...r, sending: true, error: '' }));
    const r = await sendChatMessage(address, { text: typed, need_card: id });
    // A 409 or 404 means the card closed or went; the reread says which.
    const next = r.ok || r.status === 409 || r.status === 404 ? await reread() : undefined;
    const gone = !r.ok && !!next && !next.messages.some((m) => m.id === id && m.kind === 'need_card' && (m.card as { state?: string } | undefined)?.state === 'open');
    if (gone) {
      // The card is closed and its box goes with it, so the words move to the composer, after anything already there.
      setText((now) => (now.trim() ? `${now}\n${typed}` : typed));
      setError('That card was already answered, so your words are in the message box to send as a plain message.');
      edit((x) => ({ text: x.text.startsWith(typed) ? x.text.slice(typed.length) : x.text, sending: false, error: '' }));
      return;
    }
    edit((x) => ({ text: r.ok && x.text.startsWith(typed) ? x.text.slice(typed.length) : x.text, sending: false, error: r.ok ? '' : failure(r) }));
  };
  const editReply = (id: string, text: string) => setReplies((all) => ({ ...all, [id]: { ...(all[id] ?? blankReply), text } }));

  const interrupt = async () => {
    setError('');
    const r = await interruptChat(address);
    if (!r.ok) setError(r.status === undefined ? "Admiral isn't reachable." : r.error);
  };

  const newChat = async () => {
    if (resetting) return;
    setResetting(true);
    setError('');
    const r = await newChatSession(address);
    setResetting(false);
    if (!r.ok) return setError(failure(r));
    setText('');
    setDrafts({});
    setReplies({});
    await reread();
  };

  const editDraft = (id: string, fn: (d: Draft) => Draft) => setDrafts((all) => ({ ...all, [id]: fn(all[id] ?? blankDraft()) }));

  const answer = async (id: string, body: AnswerBody) => {
    if (drafts[id]?.sending) return;
    editDraft(id, (d) => ({ ...d, sending: true, error: '' }));
    const r = await answerChatQuestion(address, id, body);
    // A 409 or 404 means the question was answered elsewhere, expired or dismissed; the snapshot says which, and the socket doesn't push for it.
    if (r.ok || r.status === 409 || r.status === 404) await reread();
    editDraft(id, (d) => ({ ...d, sending: false, error: r.ok ? '' : failure(r) }));
  };

  /** `own` leaves the failure to the caller's form, which shows it where the engineer is looking. */
  const answerNeed = async (id: string, body: unknown, own = false): Promise<Result<unknown>> => {
    if (drafts[id]?.sending) return { ok: false, error: 'Already sending.' };
    editDraft(id, (d) => ({ ...d, sending: true, error: '' }));
    const card = snap?.messages.find((m) => m.id === id && m.kind === 'need_card')?.card as { station?: string } | undefined;
    const r = await answerNeedCard(address, id, body, card?.station);
    // A refusal that says the item moved on, or a campaign create that filed its parent, changes the card; the reread says how.
    const grown = !r.ok && r.status === 400 && /^(card .+ has no decision|the item has no card .+)$/.test(r.error);
    const changed = r.ok || r.status === 409 || r.status === 404 || !!(!r.ok && r.parent) || grown;
    const next = changed ? await reread() : undefined;
    // A reread that failed leaves the card as it was: open.
    const open = !next || next.messages.some((m) => m.id === id && m.kind === 'need_card' && (m.card as { state?: string } | undefined)?.state === 'open');
    // A 409 that leaves the card open means the item is busy elsewhere, so the server's message is the answer.
    const hide = r.ok || grown || (r.status === 409 && !open) || own;
    editDraft(id, (d) => ({ ...d, sending: false, error: hide ? '' : failure(r) }));
    return r;
  };

  return { snap, error, text, setText, sending, resetting, drafts, editDraft, replies, editReply, replyNeed, send, interrupt, newChat, answer, answerNeed };
}
