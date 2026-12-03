import { useEffect, useRef } from 'preact/hooks';

/** Undoes a passing change after a delay, or at once on flush; a newer change undoes the one before it first. */
export function useRevert(ms: number): { later: (undo: () => void) => void; flush: () => void } {
  const pending = useRef<{ timer: ReturnType<typeof setTimeout>; undo: () => void } | null>(null);
  useEffect(() => () => clearTimeout(pending.current?.timer), []);
  const flush = () => {
    const now = pending.current;
    if (!now) return;
    clearTimeout(now.timer);
    pending.current = null;
    now.undo();
  };
  const later = (undo: () => void) => {
    flush();
    const timer = setTimeout(() => {
      pending.current = null;
      undo();
    }, ms);
    pending.current = { timer, undo };
  };
  return { later, flush };
}
