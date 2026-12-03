import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';

// A mouse lifts a card once it has moved this far; a finger once it has been held this long without straying.
const DRAG_THRESHOLD = 4;
const HOLD_MS = 300;
const HOLD_SLOP = 8;
const SETTLE = { duration: 180, easing: 'ease-out' };

interface Drag {
  id: string;
  ids: string[];
  from: number;
  to: number;
  dy: number;
  height: number;
}

const moved = (ids: string[], id: string, to: number) => {
  const rest = ids.filter((x) => x !== id);
  rest.splice(to, 0, id);
  return rest;
};

/** Whole-card drag and Alt+arrow sorting of the list items under `list`, one card per `li`, as shown. */
export function useCardDrag(commit: (ids: string[]) => void) {
  const list = useRef<HTMLUListElement>(null);
  const [drag, setDrag] = useState<Drag | null>(null);
  const live = useRef<Drag | null>(null);
  const release = useRef<(() => void) | null>(null);
  const settle = useRef<{ id: string; top: number } | null>(null);
  // The lifted card's id: the click ending its drag must not open it, and some drags get no click at all.
  const swallow = useRef('');

  const show = (d: Drag | null) => {
    live.current = d;
    setDrag(d);
  };
  const cardOf = (id: string) => list.current?.querySelector<HTMLElement>(`[data-card="${CSS.escape(id)}"]`);
  const shownIds = () => [...(list.current?.children ?? [])].map((li) => li.querySelector<HTMLElement>('[data-card]')!.dataset.card!);

  // Moving a card's list item can drop its focus.
  const refocus = useRef('');
  useLayoutEffect(() => {
    if (!refocus.current) return;
    cardOf(refocus.current)?.focus();
    refocus.current = '';
  });

  useEffect(() => {
    // Added before any touch begins and not passive, or Safari scrolls the page under a lifted card.
    const hold = (e: Event) => {
      if (live.current) e.preventDefault();
    };
    const el = list.current;
    el?.addEventListener('touchmove', hold, { passive: false });
    el?.addEventListener('contextmenu', hold);
    return () => {
      el?.removeEventListener('touchmove', hold);
      el?.removeEventListener('contextmenu', hold);
      release.current?.();
    };
  }, []);

  useLayoutEffect(() => {
    const s = settle.current;
    if (!s || drag) return;
    settle.current = null;
    const card = cardOf(s.id);
    if (!card?.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const dy = s.top - card.getBoundingClientRect().top;
    card.animate([{ transform: `translateY(${dy}px)`, zIndex: 1 }, { transform: 'none', zIndex: 1 }], SETTLE);
  });

  const press = (e: PointerEvent, id: string) => {
    if (e.button !== 0 || !e.isPrimary || release.current) return;
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const touch = e.pointerType === 'touch';
    const pointer = e.pointerId;
    const start = { x: e.clientX, y: e.clientY };
    // Measured against the list, so a scroll during the drag doesn't pull the card off the pointer.
    const top = () => list.current!.getBoundingClientRect().top;
    const startIn = e.clientY - top();
    let y = e.clientY;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const lift = () => {
      const ids = shownIds();
      const from = ids.indexOf(id);
      const li = list.current?.children[from];
      if (!li) return;
      swallow.current = id;
      document.body.classList.add('dragging');
      getSelection()?.removeAllRanges();
      show({ id, ids, from, to: from, dy: 0, height: li.getBoundingClientRect().height });
    };
    const follow = () => {
      // Read again: a campaign can leave the list mid-drag, which moves every slot below it.
      const ids = shownIds();
      const from = ids.indexOf(id);
      if (from < 0) return;
      const to = [...list.current!.children].filter((li, i) => {
        const r = li.getBoundingClientRect();
        return i !== from && y > r.top + r.height / 2;
      }).length;
      show({ ...live.current!, ids, from, to, dy: y - top() - startIn });
    };
    const move = (ev: PointerEvent) => {
      if (ev.pointerId !== pointer) return;
      y = ev.clientY;
      if (!live.current) {
        const far = Math.hypot(ev.clientX - start.x, ev.clientY - start.y);
        if (touch) {
          if (far > HOLD_SLOP) done();
          return;
        }
        if (far < DRAG_THRESHOLD) return;
        lift();
      }
      if (live.current) follow();
    };
    const end = (ev: PointerEvent) => {
      if (ev.pointerId !== pointer) return;
      const d = live.current;
      if (d) settle.current = { id, top: cardOf(id)?.getBoundingClientRect().top ?? 0 };
      done();
      if (d && ev.type === 'pointerup' && d.to !== d.from) commit(moved(d.ids, id, d.to));
    };
    const done = () => {
      clearTimeout(timer);
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', end);
      window.removeEventListener('pointercancel', end);
      release.current = null;
      if (swallow.current) window.addEventListener('pointerdown', () => (swallow.current = ''), { capture: true, once: true });
      document.body.classList.remove('dragging');
      if (live.current) show(null);
    };
    release.current = done;
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', end);
    window.addEventListener('pointercancel', end);
    if (touch) timer = setTimeout(lift, HOLD_MS);
  };

  const key = (e: KeyboardEvent, id: string) => {
    if (!e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return;
    // Also at either end, where the browser would otherwise scroll.
    e.preventDefault();
    const ids = shownIds();
    const to = ids.indexOf(id) + (e.key === 'ArrowUp' ? -1 : 1);
    if (release.current || to < 0 || to >= ids.length) return;
    refocus.current = id;
    commit(moved(ids, id, to));
  };

  /** The transform that makes room for the lifted card, or carries it with the pointer. */
  const offset = (id: string): string | undefined => {
    if (!drag) return undefined;
    if (id === drag.id) return `translateY(${drag.dy}px) scale(1.02)`;
    const at = drag.ids.indexOf(id);
    if (at > drag.from && at <= drag.to) return `translateY(${-drag.height}px)`;
    if (at < drag.from && at >= drag.to) return `translateY(${drag.height}px)`;
    return undefined;
  };

  return {
    list,
    /** While a card is lifted, the order it was lifted from: a refresh must not reshuffle the cards under it. */
    held: drag?.ids,
    lifted: drag?.id,
    offset,
    press,
    key,
    swallowed: (e: MouseEvent, id: string) => swallow.current === id && e.detail !== 0,
  };
}
