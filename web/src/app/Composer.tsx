import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { call, relayBudget } from './api';
import { Button } from './Button';
import type { Conversation } from './conversation';
import { boatRoutes } from './flotilla';
import { Icon } from './Icon';
import { bubblesShowing, snapshotOf, type BoxState, type Send } from './messageBox';
import { touchKeyboard } from '../keys';
import { useReleaseFocusWhen } from './hooks/focus';
import { editable, usePrimaryPaste } from './hooks/primaryPaste';
import { acceptSkill, matchSkills, skillQuery, type SkillList } from './skillMenu';
import { otherStation, shipApi, shipKey, type ShipAddress } from './shipAddress';
import { riskStation, useRiskGate } from './RiskSheet';
import { relayReason } from './stations';

/** What the box talks to: the ship, or one of its boats when `crew` is set. */
export interface Target extends ShipAddress {
  crew?: string;
  state: BoxState;
  /** Whether Interrupt shows: the ship is underway, or the boat is working. */
  interruptible: boolean;
  /** Whether a transcript is there or still to come, so a sent bubble waits for the record and not just the answer. */
  hasConversation: boolean;
  /** Who the box speaks to in a refusal: "This ship" or "This boat". */
  subject: string;
  /** A moored ship: a message wakes it with the text, there is no conversation for a bubble to wait on. */
  wake?: boolean;
  /** When the ship moored: a change means it woke and moored again, so the wake that was out is over. */
  mooredAt?: string;
}

interface Box {
  text: string;
  sends: Send[];
  error: string;
  // A send is out: the box keeps its text, read-only, until the answer.
  sending: boolean;
  waking: boolean;
  // Images Claude Code holds in its input, as the pane showed them at the last paste; they go with the next message.
  images: number;
  attaching: boolean;
}
const EMPTY: Box = { text: '', sends: [], error: '', sending: false, waking: false, images: 0, attaching: false };
const keyOf = (t: Pick<Target, 'session' | 'crew'>) => t.crew ?? '';

/** The box's state. It lives in the ship view, above the tabs and the boat picked, so a draft, a pending message and a late answer survive a switch of either. */
export function useComposer(target: Target, conv: Conversation) {
  const [boxes, setBoxes] = useState<Record<string, Box>>({});
  const gate = useRiskGate();
  const latest = useRef({ conv, key: keyOf(target) });
  latest.current = { conv, key: keyOf(target) };
  const nextId = useRef(0);
  const waiting = useRef<(() => void)[]>([]);
  const key = keyOf(target);

  useEffect(() => {
    if (conv.state !== 'loading') waiting.current.splice(0).forEach((go) => go());
  }, [conv.state, key]);

  const patch = (k: string, fn: (b: Box) => Partial<Box>) => setBoxes((all) => ({ ...all, [k]: { ...(all[k] ?? EMPTY), ...fn(all[k] ?? EMPTY) } }));

  const post = async (t: Target, body: string) => {
    const k = keyOf(t);
    const here = () => latest.current.key === k;
    // A send before the first page waits for it, or the message could be in the page and never look new.
    while (here() && latest.current.conv.state === 'loading') await new Promise<void>((go) => waiting.current.push(go));
    // The view moved to another boat meanwhile: what this one holds is unknown, so any user line there counts as the reply.
    const snapshot = here() ? snapshotOf(latest.current.conv.state === 'ok' ? latest.current.conv.items : []) : { ids: [] };
    const r = await call('POST', boatRoutes(t, t.crew).messages, { text: body });
    if (r.ok) {
      const id = nextId.current++;
      return patch(k, (b) => ({ sending: false, text: '', images: 0, sends: [...b.sends, { id, text: body, snapshot, answered: true }] }));
    }
    patch(k, () => ({ sending: false, error: r.status === 409 ? `${t.subject} is not taking messages.` : r.error }));
  };

  const box = boxes[key] ?? EMPTY;
  // Once the ship is underway the wake is over, and so when it has moored again between two pushes.
  useEffect(() => {
    patch(key, () => ({ waking: false }));
  }, [target.wake, target.mooredAt, key]);

  /** Wakes the moored ship. A typed text goes with it and stays in the box until the ship answers; success leaves the box off until the ships push shows the ship underway. */
  const wake = async (body?: string) => {
    const t = target;
    const k = key;
    patch(k, () => ({ waking: true, error: '', ...(body === undefined ? {} : { sending: true }) }));
    const r = await gate.guard(() => call('POST', shipApi(t, '/wake'), body === undefined ? undefined : { text: body }, undefined, relayBudget(t)), { station: riskStation(t) });
    if (r?.ok) return patch(k, () => (body === undefined ? {} : { sending: false, text: '' }));
    patch(k, () => ({ waking: false, sending: false, error: r ? r.error : '' }));
  };

  const send = () => {
    if (!target.state.enabled || box.waking || box.sending || box.attaching || !box.text.trim()) return;
    if (target.wake) return wake(box.text);
    patch(key, () => ({ error: '', sending: true }));
    return post(target, box.text);
  };

  /** Presses Ctrl-V in the pane, as the Terminal tab would: Claude Code attaches the image on its computer's clipboard to the input the message joins. */
  const pasteImage = async () => {
    const t = target;
    const k = key;
    if (box.attaching) return;
    if (otherStation(t) || t.wake) return patch(k, () => ({ error: otherStation(t) ? 'Paste images on the computer this ship runs on.' : 'Wake the ship before pasting an image.' }));
    patch(k, () => ({ error: '', attaching: true }));
    const r = await call<{ images: number }>('POST', boatRoutes(t, t.crew).pasteImage);
    patch(k, () => (r.ok ? { attaching: false, images: r.data.images } : { attaching: false, error: r.error }));
  };

  const interrupt = async () => {
    const t = target;
    patch(key, () => ({ error: '' }));
    const r = await call('POST', boatRoutes(t, t.crew).interrupt);
    patch(key, () => ({ error: r.ok ? '' : r.error }));
  };

  const bubbles = bubblesShowing(box.sends, conv.items, target.hasConversation);
  return { waking: box.waking, wake, text: box.text, setText: (text: string) => patch(key, () => ({ text })), bubbles, error: box.error, sending: box.sending, send, interrupt, images: box.images, attaching: box.attaching, pasteImage, riskSheet: gate.sheet };
}

// Skills change rarely, so a list is reused for a minute across boxes and remounts.
const skillCache = new Map<string, { at: number; list: Promise<SkillList | null> }>();
function loadSkills(route: string) {
  const hit = skillCache.get(route);
  if (hit && Date.now() - hit.at < 60_000) return hit.list;
  const list = call<SkillList>('GET', route).then((r) => (r.ok ? r.data : null));
  skillCache.set(route, { at: Date.now(), list });
  return list;
}

/** The skills of the box's ship or boat, asked for once the box starts with a mark either harness types. */
function useSkillList(route: string | undefined, wanted: boolean) {
  const [list, setList] = useState<{ route: string; list: SkillList } | null>(null);
  useEffect(() => {
    if (!route || !wanted) return;
    let live = true;
    void loadSkills(route).then((l) => {
      if (live && l) setList({ route, list: l });
    });
    return () => {
      live = false;
    };
  }, [route, wanted]);
  return list && list.route === route ? list.list : null;
}

let menuIds = 0;

/** One line that grows with its text, up to a third of the screen, with Send inside it; Enter sends and Shift+Enter breaks the line. With `skills`, a box that starts with the harness's mark offers its skills above it, as the terminal does. With `onImage`, a pasted image with no text calls it. */
export function MessageField({ label, placeholder, text, setText, send, disabled, canSend, busy = false, locked = false, focus = false, primary = false, skills, onFocusChange, onImage }: { label: string; placeholder: string; text: string; setText: (t: string) => void; send: () => unknown; disabled: boolean; canSend: boolean; busy?: boolean; locked?: boolean; focus?: boolean; primary?: boolean; skills?: string; onFocusChange?: (focused: boolean) => void; onImage?: () => void }) {
  const field = useRef<HTMLTextAreaElement>(null);
  const focused = useRef(false);
  useReleaseFocusWhen(disabled, onFocusChange);
  useEffect(() => {
    if (!focus || disabled || focused.current) return;
    // A late enable must not take focus from an open sheet, which gets another try, or from a field the engineer moved to.
    if (document.querySelector('[aria-modal="true"]')) return;
    focused.current = true;
    if (!touchKeyboard() && !editable(document.activeElement)) field.current?.focus();
  }, [focus, disabled]);
  usePrimaryPaste(field, primary, (value) => {
    setText(value);
    setCaret(field.current?.selectionStart ?? 0);
  });
  const menu = useRef<HTMLUListElement>(null);
  // Where a completion put the caret, set on the commit that shows its text: any later and fast typing lands on both sides of it.
  const caretTo = useRef<number | null>(null);
  const [caret, setCaret] = useState(0);
  // The highlighted row, kept with the word it was picked for, so a new word starts at the top.
  const [active, setActive] = useState({ query: '', index: 0 });
  // Esc hides the menu for the word it was showing; typing another word brings it back.
  const [dismissed, setDismissed] = useState<string | null>(null);
  const menuId = useRef(`skill-menu-${++menuIds}`).current;
  const list = useSkillList(skills, /^[/$]/.test(text));
  const query = list ? skillQuery(text, caret, list.mark) : null;
  const matches = query === null || query === dismissed ? [] : matchSkills(list!.skills, query);
  const open = !disabled && matches.length > 0;
  const pick = open ? matches[active.query === query ? Math.min(active.index, matches.length - 1) : 0] : undefined;

  useEffect(() => {
    if (pick) document.getElementById(`${menuId}-${pick.name}`)?.scrollIntoView({ block: 'nearest' });
  }, [pick?.name]);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${el.scrollHeight}px`;
    if (caretTo.current !== null) {
      el.focus();
      el.setSelectionRange(caretTo.current, caretTo.current);
      caretTo.current = null;
    }
  }, [text]);

  const readCaret = () => setCaret(field.current?.selectionStart ?? 0);
  const accept = (name: string) => {
    if (busy || locked) return;
    const next = acceptSkill(text, list!.mark, name);
    caretTo.current = next.caret;
    setText(next.text);
    setCaret(next.caret);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (pick) {
      const n = matches.length;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        setActive({ query: query!, index: (matches.indexOf(pick) + (e.key === 'ArrowDown' ? 1 : n - 1)) % n });
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        setDismissed(query);
        return;
      }
      // Enter on a name already typed in full sends it, as the terminal runs it.
      if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey && query !== pick.name)) {
        e.preventDefault();
        if (!busy && !locked) accept(pick.name);
        return;
      }
    }
    if (e.key !== 'Enter' || e.shiftKey) return;
    e.preventDefault();
    void send();
  };

  return (
    // Send keeps the box focused, or the tab bar coming back on the blur moves the button out from under the tap.
    <div class="msg-field" onMouseDown={onFocusChange ? (e) => e.target instanceof Element && e.target.closest('button') && e.preventDefault() : undefined}>
      {open ? (
        <ul ref={menu} id={menuId} class="skill-menu" role="listbox" aria-label="Skills">
          {matches.map((s) => (
            <li
              key={s.name}
              id={`${menuId}-${s.name}`}
              role="option"
              aria-selected={s === pick}
              class="skill-option"
              // WebKit moves focus on a tap before the click, so an option takes it and the field's blur knows not to close the menu.
              tabIndex={-1}
              onPointerDown={(e) => e.preventDefault()}
              onClick={() => accept(s.name)}
            >
              <span class="skill-name">
                {list!.mark}
                {s.name}
              </span>
              {s.description ? <span class="skill-desc">{s.description}</span> : null}
            </li>
          ))}
        </ul>
      ) : null}
      <textarea
        ref={field}
        class="msg-input"
        aria-label={label}
        aria-autocomplete={skills ? 'list' : undefined}
        aria-controls={open ? menuId : undefined}
        aria-activedescendant={pick ? `${menuId}-${pick.name}` : undefined}
        rows={1}
        value={text}
        disabled={disabled}
        readOnly={busy || locked}
        placeholder={placeholder}
        onInput={(e) => {
          setText(e.currentTarget.value);
          setCaret(e.currentTarget.selectionStart);
        }}
        // Chromium (Brave) sometimes fires a paste and its beforeinput but never inserts the text, so the box inserts it itself.
        onPaste={(e) => {
          const pasted = e.clipboardData?.getData('text/plain');
          if (!pasted) {
            if (!onImage || !Array.from(e.clipboardData?.files ?? []).some((f) => f.type.startsWith('image/'))) return;
            e.preventDefault();
            if (!busy && !locked) onImage();
            return;
          }
          e.preventDefault();
          if (busy || locked) return;
          const el = e.currentTarget;
          el.setRangeText(pasted, el.selectionStart, el.selectionEnd, 'end');
          setText(el.value);
          setCaret(el.selectionStart);
        }}
        onKeyUp={readCaret}
        onClick={readCaret}
        onBlur={(e) => {
          onFocusChange?.(false);
          if (!(e.relatedTarget instanceof Node && menu.current?.contains(e.relatedTarget))) setDismissed(query);
        }}
        onFocus={() => {
          onFocusChange?.(true);
          setDismissed(null);
          field.current?.scrollIntoView({ block: 'nearest' });
        }}
        onKeyDown={onKeyDown}
      />
      <Button label="Send" variant="primary" icon round busy={busy} disabled={disabled || !canSend} onClick={send}>
        <Icon name="send" size={18} />
      </Button>
    </div>
  );
}

/** Interrupt, quiet beside the tabs or over the box: it presses Esc in the pane. */
export function InterruptButton({ target, box }: { target: Target; box: ReturnType<typeof useComposer> }) {
  return (
    <Button label="Interrupt" variant="quiet" disabled={box.sending} reason={relayReason(target.station)} pending={['ship', shipKey(target), 'interrupt', target.crew ?? '']} onClick={box.interrupt} />
  );
}

/** The box under the Conversation tab: a message to the ship or the picked boat, and a dimmed bubble per message until the conversation shows it. Interrupt goes over the box unless the view puts it beside its tabs. */
export function Composer({ target, box, interrupt = true, focus = false, primary = false, onFocusChange }: { target: Target; box: ReturnType<typeof useComposer>; interrupt?: boolean; focus?: boolean; primary?: boolean; onFocusChange?: (focused: boolean) => void }) {
  const { state } = target;
  const { text, setText, bubbles, error, send, sending, waking, images, attaching, pasteImage } = box;
  const reason = relayReason(target.station);
  return (
    <div class="msg-box">
      {box.riskSheet}
      {bubbles.map((b) => (
        <div key={b.id} class="msg user sent" role="status">
          {b.text}
        </div>
      ))}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {reason ? <p class="msg-note">{reason}</p> : state.note ? <p class="msg-note">{state.note}</p> : null}
      {attaching || images > 0 ? (
        <p class="msg-note" role="status">
          {attaching ? 'Attaching the image…' : `${images === 1 ? '1 image' : `${images} images`} attached: sent with your next message`}
        </p>
      ) : null}
      {interrupt && target.interruptible ? (
        <div class="msg-tools">
          <InterruptButton target={target} box={box} />
        </div>
      ) : null}
      <MessageField
        label="Message"
        placeholder={state.enabled && !reason ? (state.placeholder ?? `Message the ${target.crew === undefined ? 'ship' : 'boat'}`) : ''}
        text={text}
        setText={setText}
        send={send}
        disabled={!state.enabled || !!reason}
        busy={sending}
        locked={waking}
        canSend={text.trim() !== '' && !attaching}
        focus={focus}
        primary={primary}
        onFocusChange={onFocusChange}
        skills={boatRoutes(target, target.crew).skills}
        onImage={pasteImage}
      />
    </div>
  );
}
